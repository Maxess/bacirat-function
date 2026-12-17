<?php
declare(strict_types=1);

const CL_BOOK_FETCH_LEASE = 55;
const CL_BOOK_STAGE_TTL = 150;
const CL_BOOK_PAGE_LIMIT = 3000;

function cl_book_official(?array $doc): bool
{
    return ($doc['source'] ?? null) === 'official';
}

function cl_book_hold(array &$state): void
{
    if (in_array($state['book']['status'] ?? null,['queued','fetching','staged','failed','unmapped'],true)) $state['book']['hold'] = true;
}

function cl_book_remove_file(string $lesson, string $doc): void
{
    if (!preg_match('/\A[a-f0-9]{32}\z/',$doc)) return;
    $dir = cl_lesson_dir($lesson,false);
    if ($dir !== null && !@unlink($dir . '/' . $doc) && file_exists($dir . '/' . $doc)) {
        throw new ClassroomError(503,'حذف فایل موقت کتاب روی هاست تأیید نشد.');
    }
}

/** Caller holds the class lock; expired pending files are never exposed or revived. */
function cl_book_tick(ClassroomStore $s, array $lesson, array $state, int $now): array
{
    $book = $state['book'] ?? [];
    if (isset($book['until']) && $book['until'] <= $now) {
        cl_book_remove_file($lesson['id'],$book['id']);
        $state['book'] = cl_book_failure($book,'مهلت دریافت یا آماده‌سازی کتاب تمام شد.');
        $s->put('activity',$lesson['id'],$state);
    }
    return $state;
}

function cl_book_failure(array $book, string $reason): array
{
    unset($book['until'],$book['bytes'],$book['id']);
    return array_replace($book,['status'=>'failed','reason'=>$reason]);
}

function cl_book_status(array $book, bool $presenter): array
{
    $status = array_intersect_key($book,array_flip(['year','status','hold','reason']));
    if ($presenter && $book['status'] === 'staged') $status += ['id'=>$book['id'],'bytes'=>$book['bytes']];
    if (isset($book['edition'])) $status['name'] = $book['edition']['name'];
    return $status + ['retry'=>($book['attempts'] ?? 0) < 2];
}

function cl_book_request_lesson(ClassroomStore $s, array $cfg, array $class, array $actor, array $body, int $now): array
{
    $lesson = cl_active($s,$class['id']);
    if (($lesson['year'] ?? null) !== $class['year'] || !cl_access_class($s->db,$class,$actor) || cl_is_friday_test($lesson)) {
        throw new ClassroomError(403,'این زنگ برای دریافت کتاب رسمی مجاز نیست.');
    }
    $lesson = cl_check_live($cfg,$lesson,$actor,$body,$now);
    cl_require_board_control($lesson,$actor,$body,$now);
    return $lesson;
}

/** A background browser request, independent of media, board polling and PHP sessions. */
function cl_book_import(ClassroomStore $s, array $cfg, array $class, array $actor, array $body, ?callable $download = null): array
{
    if (!cl_is_staff($actor)) throw new ClassroomError(403,'دریافت کتاب فقط برای ارائه‌دهندهٔ مجاز است.');
    $slot = cl_book_transfer_slot();
    $fp = null;
    $job = null;
    $keep = false;
    try {
        [$job,$fp] = cl_class_lock($s,$cfg,$class['id'],static function () use ($s,$cfg,$class,$actor,$body) {
            $now = time();
            $lesson = cl_book_request_lesson($s,$cfg,$class,$actor,$body,$now);
            $id = $lesson['id'];
            $state = cl_book_tick($s,$lesson,cl_activity($s,$id),$now);
            $book = $state['book'] ?? [];
            if (($book['status'] ?? null) !== 'queued') return [null,null];
            $doc = bin2hex(random_bytes(16));
            $path = cl_lesson_dir($id,true) . '/' . $doc;
            $book = array_replace($book,['status'=>'fetching','id'=>$doc,'until'=>min($lesson['deadline'],$now + CL_BOOK_FETCH_LEASE),
                'attempts'=>($book['attempts'] ?? 0) + 1]);
            // Journal the path first so expiration can remove it even if the worker is killed.
            $state['book'] = $book;
            $s->put('activity',$id,$state);
            $fp = @fopen($path,'x+b');
            if (!$fp) {
                $state['book'] = cl_book_failure($book,'ساخت فایل موقت کتاب ممکن نشد.');
                $s->put('activity',$id,$state);
                return [null,null];
            }
            @chmod($path,0600);
            return [['lesson'=>$id,'path'=>$path] + $book,$fp];
        });
        if ($job === null) return [];
        $needed = static function () use ($job): bool {
            clearstatcache(true,$job['path']);
            return time() < $job['until'] && is_file($job['path']);
        };
        $priorAbort = ignore_user_abort(true);
        $reason = '';
        $bytes = 0;
        if (!empty(cl_manager_context()['portal'])) $download='cl_portal_book_copy';
        try { $bytes = ($download ?? 'cl_book_download')($job['edition'],$fp,$needed); }
        catch (ClassroomError $error) { $reason = $error->getMessage(); }
        finally { fclose($fp); $fp = null; }
        $keep = cl_class_lock($s,$cfg,$class['id'],static function () use ($s,$cfg,$class,$job,$reason,$bytes,$needed) {
            $now = time();
            $lesson = cl_active($s,$class['id']);
            if (($lesson['id'] ?? null) !== $job['lesson'] || $lesson['year'] !== $job['year'] || $lesson['phase'] === 'closing'
                || cl_lesson_expired($cfg,$lesson,$now)) return false;
            $state = cl_activity($s,$job['lesson']);
            $book = $state['book'] ?? [];
            if (($book['status'] ?? null) !== 'fetching' || $book['id'] !== $job['id']) return false;
            try { $year = cl_current_year($s->db); } catch (ClassroomError $ignored) { $year = ''; }
            $valid = $reason === '' && $needed() && $year === $job['year'];
            if (!$valid) {
                cl_book_remove_file($job['lesson'],$job['id']);
                $state['book'] = cl_book_failure($book,$reason ?: 'سال فعال مدرسه یا مهلت دریافت عوض شد.');
            } else {
                $state['book'] = array_replace($book,['status'=>'staged','bytes'=>$bytes,'until'=>min($now + CL_BOOK_STAGE_TTL,$lesson['deadline'])]);
            }
            $s->put('activity',$lesson['id'],$state);
            return $valid;
        });
        return [];
    } finally {
        if (is_resource($fp)) fclose($fp);
        if ($job !== null && !$keep) @unlink($job['path']);
        fclose($slot);
        if (isset($priorAbort)) ignore_user_abort((bool)$priorAbort);
    }
}

function cl_book_pdf(array $book, int $pages): array
{
    return ['id'=>$book['id'],'name'=>$book['edition']['name'],'mime'=>'application/pdf','pages'=>$pages,'bytes'=>$book['bytes'],
        'source'=>'official','editionYear'=>$book['year']];
}

function cl_book_action(ClassroomStore $s, array $class, array $lesson, array $body, string $action, ?array $preview): array
{
    if (cl_is_friday_test($lesson)) throw new ClassroomError(403,'کتاب رسمی برای زنگ آزمایشی نیست.');
    $id = $lesson['id'];
    $now = time();
    $state = cl_book_tick($s,$lesson,cl_activity($s,$id),$now);
    $book = $state['book'] ?? [];
    $status = $book['status'] ?? null;
    if ($action === 'book-hold') {
        cl_book_hold($state);
        if (($state['book'] ?? []) !== $book) $s->put('activity',$id,$state);
        return [];
    }
    if ($action === 'book-retry') {
        if (!in_array($status,['failed','unmapped'],true) || ($book['attempts'] ?? 0) >= 2 || ($book['retried'] ?? 0) >= $now-10) {
            throw new ClassroomError(409,'تلاش دوباره برای این کتاب فعلاً ممکن نیست.');
        }
        $state['book'] = cl_book_for_slot($s,$class,$lesson['subject']) + ['attempts'=>$book['attempts'] ?? 0,'retried'=>$now,'hold'=>$book['hold'] ?? false];
        $s->put('activity',$id,$state);
        return [];
    }
    if ($status !== 'staged' || ($body['book'] ?? null) !== $book['id']) throw new ClassroomError(409,'نسخهٔ موقت دیگر آماده نیست.');
    if ($action === 'book-reject') {
        cl_book_remove_file($id,$book['id']);
        $state['book'] = cl_book_failure($book,'نمایش صفحهٔ اول PDF کامل نشد.');
        $s->put('activity',$id,$state);
        return [];
    }
    $pages = cl_id($body['pages'] ?? null);
    if (!$pages || $pages > CL_BOOK_PAGE_LIMIT || $preview === null) throw new ClassroomError(422,'PDF یا تصویر سبک صفحهٔ اول معتبر نیست.');
    fclose(cl_open_private_file($id,$book['id']));
    $state['docs'][$book['id']] = cl_book_pdf($book,$pages);
    $state['book'] = ['status'=>'ready','id'=>$book['id'],'year'=>$book['year'],'edition'=>['name'=>$book['edition']['name']]];
    // A slow download/renderer may finish after a manual choice, a blank-board selection or ink.
    $auto = empty($book['hold']) && ($body['hold'] ?? null) !== '1' && $state['doc'] === null && $state['rev'] === 1 && $state['ink_ops'] === 0;
    if ($auto) cl_select_board_doc($state,$book['id']);
    if ($auto) cl_commit_page($s,$lesson,$state,$preview);
    else $s->put('activity',$id,$state);
    return ['boardRev'=>cl_board_rev($state,$body),'docId'=>$book['id'],'selected'=>$auto];
}

/** Remove book material immediately at closing, even if SFU deletion needs a later retry. */
function cl_book_close(ClassroomStore $s, array $lesson): void
{
    $id = $lesson['id'];
    $state = cl_activity($s,$id);
    if (!isset($state['book'])) return;
    if (isset($state['book']['until'])) cl_book_remove_file($id,$state['book']['id']);
    foreach ($state['docs'] as $key=>$doc) if (cl_book_official($doc)) {
        if (($state['preview']['doc'] ?? null) === $key) {
            cl_book_remove_file($id,$state['preview']['id']);
            unset($state['preview']);
        }
        cl_book_remove_file($id,$key);
        unset($state['docs'][$key]);
        if ($state['doc'] === $key) cl_select_board_doc($state,null);
    }
    unset($state['book']);
    $s->put('activity',$id,$state);
}

// Portal rooms only read published local PDFs. Never hold a PHP web worker waiting
// on the publisher. Key by approved edition, not by a student or live lesson.
function cl_portal_book_path(array $edition): string
{
    $id=hash('sha256',json_encode([$edition['year'],$edition['pdf'],$edition['sha256'] ?? ''],JSON_THROW_ON_ERROR));
    return cl_context()['plugin_dir'].'/edition-'.$id.'.pdf';
}

// Only operate on the private edition cache, never a submitted path.
function cl_local_editions(array $editions): array
{
    $names=[];$files=[];
    foreach($editions as $e)if(!empty($e['pdf']))$names[basename(cl_portal_book_path($e))][]=$e['name'].' · '.$e['code'];
    foreach(glob(cl_context()['plugin_dir'].'/edition-*.pdf')?:[] as $path){
        $base=basename($path);
        if(!preg_match('/^edition-([a-f0-9]{64})\.pdf$/D',$base,$m)||is_link($path)||!is_file($path))continue;
        $files[$m[1]]=['title'=>isset($names[$base])?implode(' / ',$names[$base]):'خارج از فهرست سال جاری · '.substr($m[1],0,10),'size'=>filesize($path)];
    }
    return $files;
}
function cl_remove_local(ClassroomStore $s,string $id): void
{
    if(!preg_match('/^[a-f0-9]{64}$/D',$id))throw new ClassroomError(422,'شناسهٔ نسخه معتبر نیست.');
    $dir=cl_context()['plugin_dir'];
    $lock=@fopen($dir.'/tick.lock','c');
    if(!$lock||!flock($lock,LOCK_EX|LOCK_NB))throw new ClassroomError(409,'همگام‌سازی در حال اجراست؛ کمی بعد تلاش کنید.');
    try{
        cl_room_lock($s->db,'pion-school-import',static function()use($s,$dir,$id){
            if($s->rows('active',1)||$s->rows('pion_active',1))throw new ClassroomError(409,'حذف نسخهٔ محلی فقط پس از بسته شدن کلاس‌ها ممکن است.');
            $path=$dir.'/edition-'.$id.'.pdf';
            if(is_link($path)||!is_file($path)||!@unlink($path))throw new ClassroomError(409,'حذف فایل انجام نشد؛ فهرست را تازه کنید.');
            $s->put('book-removed',$id,['token'=>$s->get('portal','book-request')['token']??'']);
        });
    }finally{fclose($lock);}
}

function cl_portal_book_copy(array $edition,$out,callable $needed): int
{
    $path=cl_portal_book_path($edition);
    $source=is_link($path) ? false : @fopen($path,'rb');
    if (!$source) throw new ClassroomError(409,'نسخهٔ محلی این کتاب هنوز آماده نیست. می‌توانید PDF را روی تخته بارگذاری کنید.');
    try {
        if (!$needed()) throw new ClassroomError(409,'زنگ فعال نیست.');
        $bytes=stream_copy_to_stream($source,$out,CL_BOOK_LIMIT+1);
        if (!$bytes || $bytes!==fstat($source)['size']) throw new ClassroomError(503,'کپی نسخهٔ محلی کامل نشد.');
        cl_book_validate_bytes($out,$bytes);
        return $bytes;
    } finally { fclose($source); }
}

// One background transfer per tick after a new snapshot. Never re-fetch a cached
// edition or start a transfer during class. Failed editions get three attempts.
function cl_portal_book_warm(ClassroomStore $s,string $version,?callable $fetch=null): void
{
    $progress=$s->get('portal','book-cache') ?? [];
    $token=$s->get('portal','book-request')['token'] ?? '';
    if (($progress['version'] ?? null)!==$version || ($progress['token']??null)!==$token)
        $progress=['version'=>$version,'token'=>$token,'failures'=>[]];
    if (!empty($progress['done']) || $s->rows('active',1) || $s->rows('pion_active',1)) return;
    $year=cl_current_year($s->db);
    $editions=iterator_to_array($s->scan('textbook:'.$year));
    foreach (cl_classes($s->db,$year) as $class) {
        $grade=cl_book_grade($s,$class);
        foreach (cl_book_seed($year) as $key=>$edition) {
            if (str_starts_with($key,$grade.':')) $editions[$key] ??= $edition;
        }
    }
    $progress['ready']=0;
    foreach ($editions as $edition) {
        if (($edition['year'] ?? '')!==$year || !cl_book_url($edition['pdf'] ?? '')) continue;
        $path=cl_portal_book_path($edition);
        $key=basename($path);
        if (is_file($path) && !is_link($path) && filesize($path)>0) { $progress['ready']++; continue; }
        if (($s->get('book-removed',substr($key,8,64))['token']??null)===$token) continue;
        if (($progress['failures'][$key] ?? 0)>=3) continue;
        if (disk_free_space(dirname($path)) < CL_BOOK_LIMIT*4) {
            $progress['blocked']='disk';
            $s->put('portal','book-cache',$progress);
            return;
        }
        unset($progress['blocked']);
        $tmp=$path.'.part';
        @unlink($tmp); // protected by tick.lock
        $fp=@fopen($tmp,'x+b');
        if (!$fp) return;
        try {
            chmod($tmp,0600);
            $bytes=($fetch ?? 'cl_book_download')($edition,$fp);
            cl_book_validate_bytes($fp,$bytes);
            if (!rename($tmp,$path)) throw new ClassroomError(503,'ذخیره کتاب کامل نشد.');
            $progress['ready']++;
            unset($progress['failures'][$key]);
        } catch (ClassroomError $error) {
            $progress['failures'][$key]=1+($progress['failures'][$key] ?? 0);
            error_log('Portal book preparation: '.$error->status);
        } finally { fclose($fp); @unlink($tmp); }
        $s->put('portal','book-cache',$progress);
        return;
    }
    $progress['done']=true;
    $s->put('portal','book-cache',$progress);
}
