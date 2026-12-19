<?php
declare(strict_types=1);

const CL_FILE_COUNT = 12;

function cl_resource_bucket(array $class): string
{
    return 'resources:' . cl_book_class_key($class);
}

function cl_resource_dir(array $class, bool $create): ?string
{
    return cl_private_subdir(['class-resources',cl_book_class_key($class)],$create);
}

function cl_resource_owner(array $row, array $actor): bool
{
    return $actor['office'] !== null || $row['by'] === $actor['identity'];
}

function cl_resource_list(ClassroomStore $s, array $class, array $actor): array
{
    return ['resources'=>array_values(array_map(static fn($row) => cl_board_doc_summary($row) + ['remove'=>cl_resource_owner($row,$actor)],
        $s->rows(cl_resource_bucket($class),CL_FILE_COUNT)))];
}

/** The library is never a content URL. Copy one bounded, vetted entry into the live bell first. */
function cl_resource_copy(string $from, string $to, int $bytes): void
{
    if ($bytes < 1 || $bytes > CL_FILE_LIMIT || is_link($from) || !is_file($from) || filesize($from) !== $bytes || file_exists($to) || is_link($to)) {
        throw new ClassroomError(404,'فایل خصوصی پیدا نشد یا کامل نیست.');
    }
    if (!@copy($from,$to)) {
        @unlink($to);
        throw new ClassroomError(503,'کپی فایل خصوصی کامل نشد.');
    }
    @chmod($to,0600);
}

function cl_resource_action(ClassroomStore $s, array $class, array $lesson, array $actor, array $body, string $action): array
{
    if (cl_is_friday_test($lesson)) throw new ClassroomError(403,'منابع ذخیره‌شده در زنگ آزمایشی ارائه نمی‌شوند.');
    if ($action === 'resources') return cl_resource_list($s,$class,$actor);
    $key = $body['doc'] ?? null;
    if (!is_string($key) || !preg_match('/\A[a-f0-9]{32}\z/',$key)) throw new ClassroomError(404,'فایل پیدا نشد.');
    $id = $lesson['id'];
    $bucket = cl_resource_bucket($class);
    $resource = $s->get($bucket,$key);
    if ($action === 'resource-remove') {
        if (!$resource || !cl_resource_owner($resource,$actor)) throw new ClassroomError(403,'حذف منبع فقط برای ذخیره‌کننده یا مسئول مدرسه مجاز است.');
        $dir = cl_resource_dir($class,false);
        if ($dir !== null && !@unlink($dir . '/' . $key) && file_exists($dir . '/' . $key)) throw new ClassroomError(503,'حذف منبع خصوصی کامل نشد.');
        $s->delete($bucket,$key);
        return cl_resource_list($s,$class,$actor);
    }
    $state = cl_activity($s,$id);
    if ($action === 'resource-save') {
        $doc = $state['docs'][$key] ?? null;
        if ($doc === null || isset($doc['source'])) throw new ClassroomError(422,'تنها فایل بارگذاری‌شدهٔ این زنگ قابل ذخیره است؛ کتاب رسمی موقت می‌ماند.');
        if ($resource === null) {
            cl_file_budget($s->rows($bucket,CL_FILE_COUNT),$doc['bytes']);
            $dir = cl_lesson_dir($id,false) ?? throw new ClassroomError(404,'فایل زنگ در دسترس نیست.');
            $target = cl_resource_dir($class,true) . '/' . $key;
            cl_resource_copy($dir . '/' . $key,$target,$doc['bytes']);
            try { $s->put($bucket,$key,$doc + ['by'=>$actor['identity']]); }
            catch (Throwable $error) { @unlink($target); throw $error; }
        }
        return cl_resource_list($s,$class,$actor);
    }
    if ($resource === null) throw new ClassroomError(404,'این منبع در همین کلاس و سال وجود ندارد.');
    if (($body['board'] ?? null) !== cl_board_rev($state,$body)) throw new ClassroomError(409,'تخته تغییر کرده؛ دوباره امتحان کن.');
    foreach ($state['docs'] as $doc) if (($doc['resource'] ?? null) === $key) {
        return cl_board_action($s,$lesson,['doc'=>$doc['id'],'page'=>1] + $body,'board-page');
    }
    if (isset($state['docs'][$key])) return cl_board_action($s,$lesson,['doc'=>$key,'page'=>1] + $body,'board-page');
    cl_file_budget($state['docs'],$resource['bytes']);
    $dir = cl_resource_dir($class,false) ?? throw new ClassroomError(404,'پوشهٔ منابع خصوصی در دسترس نیست.');
    $doc = bin2hex(random_bytes(16));
    $target = cl_lesson_dir($id,true) . '/' . $doc;
    cl_resource_copy($dir . '/' . $key,$target,$resource['bytes']);
    $state['docs'][$doc] = ['id'=>$doc,'source'=>'resource','resource'=>$key] + cl_board_doc_summary($resource);
    cl_book_hold($state);
    cl_select_board_doc($state,$doc);
    try { cl_commit_page($s,$lesson,$state,null); }
    catch (Throwable $error) { @unlink($target); throw $error; }
    return ['boardRev'=>cl_board_rev($state,$body),'docId'=>$doc];
}
