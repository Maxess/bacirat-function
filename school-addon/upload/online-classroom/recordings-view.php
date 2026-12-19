<?php
declare(strict_types=1);

// Entered from index.php only; Baci's active super-admin is the only mapping editor.
$notice = $errorMessage = null;
$configuration = [];
$armed = null;
$selected = null;
$classes = [];
$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';
try {
    $year = cl_current_year($s->db);
    $admin = cl_school_user($s->db, $_SESSION ?? [], $year);
    if ($admin['role'] !== 'admin' || cl_query($s->db, 'SELECT role FROM admins WHERE id=? AND status=1', [$admin['id']])->fetchColumn() !== 'super_admin') {
        throw new ClassroomError(403, 'تخصیص گروه‌های کلاس فقط برای مدیر کل مدرسه مجاز است.');
    }
    if (session_status() === PHP_SESSION_ACTIVE) session_write_close();
    $configuration = cl_context();
    $classes = cl_classes($s->db, $year);
    if ($method === 'POST') {
        if ((isset($_SERVER['HTTP_ORIGIN']) && $_SERVER['HTTP_ORIGIN'] !== $cfg['site_origin'])
            || !is_string($_POST['csrf'] ?? null) || !hash_equals($configuration['csrf'], $_POST['csrf'])) {
            throw new ClassroomError(403, 'نشست فرم معتبر نیست؛ صفحه را دوباره باز کن.');
        }
        if (!empty($configuration['portal']) && isset($_POST['registerGroup'])) {
            portalRegisterGroup($s,$cfg['api_secret'],(string)($_POST['provider']??''),baciDigits(trim((string)($_POST['chat']??''))),trim((string)($_POST['botToken']??'')));
            header('Location: '.cl_href(['view'=>'recordings','registered'=>'yes']),true,303);
            return;
        }
        $id = cl_id($_POST['class'] ?? null);
        $selected = $classes[$id] ?? null;
        if (!$selected || ($_POST['year'] ?? null) !== $year) {
            throw new ClassroomError(409, 'کلاس یا گروه برای سال جاری معتبر نیست.');
        }
        // Per-stage recovery for one recording: continue the capture, re-render, re-send, or drop
        // that stage. The class comes from the signed form, so no recording can be reached through
        // a class it does not belong to.
        if (is_string($_POST['recOp'] ?? null)) {
            try {
                cl_class_lock($s,$cfg,$selected['id'],static fn()=>cl_rec_control($s, $cfg, $selected, $admin, [
                    'recording'=>$_POST['recording'] ?? null, 'op'=>$_POST['recOp'],
                    'confirm'=>$_POST['confirm'] ?? null], time()));
            } catch (ClassroomError $error) {
                // The only 409 a person can resolve from this page is the second confirmation.
                if ($error->status !== 409 || ($_POST['confirm'] ?? null) === 'yes') throw $error;
                $again = ['drop-film'=>'confirm-film', 'drop-send'=>'confirm-send'][$_POST['recOp']] ?? null;
                if ($again === null) throw $error;
                header('Location: ' . cl_href(['view'=>'recordings','class'=>$id,'done'=>$again, 'at'=>$_POST['recording'] ?? '']), true, 303);
                return;
            }
            header('Location: ' . cl_href(['view'=>'recordings','class'=>$id,'done'=>$_POST['recOp']]), true, 303);
            return;
        }
        $group = $_POST['group'] ?? null;
        if (!is_string($group) || strlen($group) > 80) {
            throw new ClassroomError(409, 'کلاس یا گروه برای سال جاری معتبر نیست.');
        }
        cl_rec_set_link($s, $cfg, $selected, $group);
        header('Location: ' . cl_href(['view'=>'recordings','class'=>$id,'saved'=>'yes']), true, 303);
        return;
    }
    if ($method !== 'GET' && $method !== 'HEAD') throw new ClassroomError(405, 'نوع درخواست مجاز نیست.');
    $selected = $classes[cl_id($_GET['class'] ?? null)] ?? ($classes[array_key_first($classes)] ?? null);
    if (($_GET['registered']??null)==='yes') $notice='گروه تأیید شد. حالا کلاس را انتخاب و تخصیص را ذخیره کنید.';
    if (($_GET['saved'] ?? null) === 'yes') $notice = 'گروه کلاس ذخیره شد.';
    if (is_string($_GET['done'] ?? null)) $notice = CL_REC_CONTROL_NOTICE[$_GET['done']] ?? 'عملیات انجام شد.';
    $armed = ($_GET['done'] ?? null) === 'confirm-film' || ($_GET['done'] ?? null) === 'confirm-send'
        ? (cl_rec_id($_GET['at'] ?? null) ? $_GET['at'] : null) : null;
} catch (ClassroomError $error) {
    http_response_code($error->status);
    $errorMessage = $error->getMessage();
} catch (Throwable $error) {
    http_response_code(503);
    $errorMessage = 'تنظیمات گروه و ضبط موقتاً در دسترس نیست.';
    error_log('School classroom: recording settings unavailable (' . get_class($error) . ')');
} finally {
    if (session_status() === PHP_SESSION_ACTIVE) session_write_close();
}
header("Content-Security-Policy: default-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'");
$current = $selected ? cl_rec_link($s, $selected) : null;
$known = $current && cl_rec_bot($current['provider']) && cl_rec_inventory($s->db, $current['provider'], $current['chat']);
$labels = ['recording'=>'در حال آماده‌سازی یا ضبط','queued'=>'در انتظار ساخت','delivered'=>'ارسال همهٔ بخش‌ها تأیید شد',
    'discarded'=>'ارسال نشد','failed'=>'ارسال ناموفق','uncertain'=>'نتیجهٔ ارسال نامشخص؛ تکرار خودکار نمی‌شود'];
?>
<!doctype html>
<html lang="fa" dir="rtl"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>گروه‌های پیام‌رسان و ضبط کلاس</title><link rel="stylesheet" href="<?= cl_html(cl_asset('classroom.css')) ?>"></head>
<body><main class="school-main">
    <header class="banner"><nav><a href="<?= cl_html(cl_site_href('other-settings.php?hub_tab=plugins')) ?>">بازگشت به پنل</a>
        <a href="<?= cl_html(cl_href(['view'=>'classes'])) ?>">کلاس‌ها</a></nav><h1>گروه‌های پیام‌رسان و ضبط کلاس</h1></header>
    <?php if ($errorMessage !== null): ?><p class="card" role="alert"><?= cl_html($errorMessage) ?></p><?php endif; ?>
    <?php if ($configuration): ?>
    <section class="card">
        <h2>گروه هر کلاس · سال <?= cl_html(cl_persian_digits($year)) ?></h2>
        <p role="status">سرویس ضبط: <?= cl_rec_health($s, $cfg, time()) ? 'آماده' : (cl_rec_enabled($cfg) ? 'متصل نیست' : 'خاموش') ?></p>
        <p>ساخت فیلم از <?= cl_html(cl_persian_digits((string)cl_rec_delay($cfg))) ?> دقیقه پس از پایان واقعی همان زنگ مجاز است. اگر کلاس دیگری باز باشد، ساخت و شروع ارسال منتظر می‌مانند.</p>
        <?php if ($notice): ?><p role="status"><?= cl_html($notice) ?></p><?php endif; ?>
        <?php if (!empty($configuration['portal'])): ?>
        <?php $sync=$s->get('portal','group-sync'); ?>
        <p><?= $sync ? 'آخرین دریافت ربات‌ها از مدرسه: '.cl_day($sync['at'])->format('Y-m-d H:i').' · تعداد ربات‌ها: '.(int)$sync['providers'] : 'برای دریافت خودکار گروه‌ها، اجازهٔ همگام‌سازی ربات‌ها را در افزونهٔ مدرسه فعال و پورتال را همگام کنید.' ?></p>
        <details><summary>ثبت دستی گروه (اختیاری)</summary>
        <p>ربات را به گروه اضافه کنید. برای ربات همگام‌شده نیازی به درج توکن نیست و در سرور به‌صورت رمز‌شده ذخیره می‌شود. ارسال گزارش حضور از مسیر قبلی انجام می‌شود.</p>
        <form method="post" action="<?= cl_html(cl_href(['view'=>'recordings'])) ?>">
        <input type="hidden" name="csrf" value="<?= cl_html($configuration['csrf']) ?>">
        <label>پیام‌رسان <select name="provider"><?php foreach(CL_REC_PROVIDERS as $provider=>$label): ?><option value="<?=$provider?>"><?=$label?></option><?php endforeach ?></select></label>
        <label>شناسه گروه <input name="chat" dir="ltr" maxlength="64" required></label>
        <label>توکن ربات <input name="botToken" type="password" dir="ltr" autocomplete="new-password" maxlength="180"></label>
        <label><input type="checkbox" name="replaceBot"> تأیید تعویض ربات و بی‌اعتبار شدن تخصیص‌های ربات قبلی</label>
        <button name="registerGroup">بررسی و ثبت گروه</button></form></details>
        <?php else: ?>
        <p>برای هر کلاس یک گروه انتخاب کن. مدیر بودن ربات شرط نیست، اما برای ارسال باید اجازهٔ انتشار ویدیو داشته باشد. اگر گروه در فهرست نیست، در همان گروه ربات را خطاب کن یا گروه را از «گفتگوهای ربات» در پنل پیام‌رسان ثبت کن.</p>
        <?php endif; ?>
        <?php if (!$selected): ?><p>برای سال جاری کلاس قابل تخصیص پیدا نشد.</p><?php else: ?>
        <form class="actions" method="get" action="<?= !empty($configuration['portal']) ? '/' : 'school-plugins.php' ?>">
            <?php if (!empty($configuration['portal'])): ?><input type="hidden" name="app" value="room"><?php endif; ?>
            <input type="hidden" name="plugin" value="school-classroom"><input type="hidden" name="view" value="recordings">
            <label>کلاس <select name="class"><?php foreach ($classes as $class): ?>
                <option value="<?= $class['id'] ?>"<?= $class['id'] === $selected['id'] ? ' selected' : '' ?>><?= cl_html($class['name']) ?></option>
            <?php endforeach; ?></select></label><button type="submit" class="secondary">نمایش تخصیص</button>
        </form>
        <form method="post" action="<?= cl_html(cl_href(['view'=>'recordings','class'=>$selected['id']])) ?>">
            <input type="hidden" name="csrf" value="<?= cl_html($configuration['csrf']) ?>">
            <input type="hidden" name="year" value="<?= cl_html($year) ?>"><input type="hidden" name="class" value="<?= $selected['id'] ?>">
            <p>کلاس <?= cl_html($selected['name']) ?> · گروه فعلی: <?= $current ? cl_html(CL_REC_PROVIDERS[$current['provider']] . ' — ' . $current['title']) : 'تخصیص‌نیافته' ?></p>
            <div class="actions"><label>گروه ثبت‌شده <select name="group">
                <?php if ($current && !$known): ?><option value="" selected disabled>گروه قبلی فعلاً در فهرست نیست</option><?php endif; ?>
                <option value="">بدون گروه</option>
                <?php foreach (CL_REC_PROVIDERS as $provider=>$label): if (!cl_rec_bot($provider)) continue; ?>
                    <optgroup label="<?= $label ?>">
                    <?php foreach (cl_rec_inventory($s->db, $provider) as $entry):
                        $id = (string)$entry['chat_id']; if (!cl_rec_chat($provider, $id)) continue; ?>
                        <option value="<?= cl_html($provider . ':' . $id) ?>"<?= [$provider,$id] === [$current['provider'] ?? null,$current['chat'] ?? null] ? ' selected' : '' ?>>
                            <?= cl_html((cl_safe_label((string)$entry['title'], 120) ?: 'گروه') . ' · ' . $id) ?></option>
                    <?php endforeach; ?>
                    </optgroup>
                <?php endforeach; ?>
            </select></label><button type="submit">ذخیره یا برداشتن تخصیص</button></div>
        </form>
        <?php endif; ?>
    </section>
    <?php if ($selected): ?>
    <section class="card"><h2 id="record-history">وضعیت ضبط کلاس انتخاب‌شده</h2>
        <?php
        $history=[];
        foreach ($s->scan(cl_rec_history($selected)) as $entry) $history[]=$entry['id'];
        $total=count($history);
        $perPage=5;
        $pageCount=max(1,(int)ceil($total/$perPage));
        $moviePage=min($pageCount,max(1,(int)($_GET['moviePage']??1)));
        $offset=($moviePage-1)*$perPage;
        $pageUrl=static fn(int $n)=>cl_html(cl_href(['view'=>'recordings','class'=>$selected['id']]).'&moviePage='.$n.'#record-history');
        $jobs=array_filter(array_map(static fn($id)=>$s->get('recording',$id),
            array_reverse(array_slice($history,max(0,$total-$offset-$perPage),min($perPage,$total-$offset)))));
        $csrf = $configuration['csrf'];
        $now = time();
        $beat = $s->get('record-worker','heartbeat');
        $ready = cl_rec_health($s,$cfg,$now);
        $idle = cl_rec_offpeak($s,$cfg,$now);
        // One row per stage, so a film that stopped half way names the stage it stopped at instead
        // of a single "did not work" line, and offers only the actions that stage allows.
        $stage = static function (array $job) use ($labels): array {
            $state = $job['state'];
            if ($state === 'queued' && !isset($job['rendered_at']) && ($job['settled_by'] ?? null) === 'outage') {
                return ['کلاس نیمه‌کاره بسته شد؛ فیلم نگه داشته شد',
                    'ضبط ادامه داشت اما کلاس با بستن دستی تمام نشد؛ هر چه ضبط شده بود برای ساخت و ارسال در صف است.', 'render', false];
            }
            $reason = $job['reason'] ?? null;
            if ($state === 'recording') {
                $interrupted = (int)($job['faults'] ?? 0) > 0;
                return [$interrupted ? 'ضبط با وقفه' : 'در حال ضبط',
                    $interrupted ? 'یک وقفه ثبت شده و ضبط ادامه یافته است؛ فیلم از همان جا ادامه دارد.' : 'ضبط در جریان است.',
                    'recording', $interrupted];
            }
            if ($state === 'delivered') return [$labels['delivered'], 'همهٔ بخش‌ها به گروه رسید.', 'done', false];
            if ($state === 'queued') {
                if (isset($job['rendered_at'])) return ['فیلم ساخته شد؛ در صف ارسال', 'ارسال به‌زودی آغاز می‌شود.', 'send', false];
                $why = ($job['settled_by'] ?? null) === 'outage'
                    ? 'کلاس بدون بستن دستی تمام شد؛ فیلمی که ضبط شده بود نگه داشته شد و در صف ساخت است.'
                    : 'ضبط بسته شد و فیلم در صف ساخت است.';
                return ['در انتظار ساخت فیلم', $why . ' ساخت از زمان تعیین‌شده آغاز می‌شود.', 'render', false];
            }
            if ($state === 'failed') {
                $why = match ($reason) {
                    'expired' => 'مهلت نگه‌داری فیلم تمام شد.',
                    'space' => 'فضای موقت VPS تمام شد؛ فیلم از منبع دوباره ساخته نمی‌شود.',
                    'provider' => 'ارسال به پیام‌رسان چند بار ناموفق ماند؛ فیلم سالم روی VPS است.',
                    'size' => 'یک بخش فیلم از حجم مجاز پیام‌رسان بزرگ‌تر شد؛ فیلم سالم است و با تلاش دوباره بخش‌های کوچک‌تر ساخته می‌شود.',
                    'capture', 'destination' => 'ساخت فیلم چند بار ناموفق ماند؛ منبع خام روی VPS سالم است.',
                    default => 'این مرحله ناموفق ماند؛ منبع خام روی VPS سالم است.',
                };
                return [$labels['failed'], $why, 'failed', true];
            }
            if ($state === 'uncertain') return [$labels['uncertain'], 'نتیجهٔ ارسال روشن نیست؛ برای پرهیز از ارسال دوباره، خودکار تکرار نمی‌شود.', 'uncertain', true];
            // discarded
            $why = ['capture'=>'ضبط کامل نشد.', 'space'=>'فضای موقت VPS تمام شد.', 'size'=>'حجم یک بخش از سقف پیام‌رسان بیشتر شد.', 'destination'=>'گروه یا دسترسی ربات تأیید نشد.',
                'limit'=>'مهلت ضبط بدون تأیید ارسال پایان یافت.', 'dropped'=>'به‌دست خودتان کنار گذاشته شد.',
                'upgrade'=>'نسخهٔ ضبط سازگار نبود.'][$reason] ?? 'ارسال نشد.';
            return [$labels['discarded'], $why, 'discarded', true];
        };
        ?>
        <?php if (!$jobs): ?><p>هنوز ضبطی ثبت نشده است.</p><?php else: ?>
        <p class="small">هر ضبط تا آخرین مرحله‌ای که رسیده نمایش داده می‌شود. اگر جایی متوقف شد، از همان مرحله می‌توانید ادامه دهید یا کار را کنار بگذارید.</p>
        <ul class="recordings">
        <?php foreach ($jobs as $job):
            [$title, $detail, $where, $trouble] = $stage($job);
            $id = $job['id'];
            $post = static fn(string $op, string $act, string $label, bool $danger = false, ?string $confirm = null): string =>
                '<form method="post" class="inline" action="' . cl_html(cl_href(['view'=>'recordings','class'=>$selected['id']]))
                . '"><input type="hidden" name="csrf" value="' . cl_html($csrf) . '"><input type="hidden" name="year" value="' . cl_html($year)
                . '"><input type="hidden" name="class" value="' . $selected['id'] . '"><input type="hidden" name="recording" value="' . cl_html($id)
                . '"><input type="hidden" name="recOp" value="' . cl_html($op) . '">'
                . ($confirm !== null ? '<input type="hidden" name="confirm" value="' . cl_html($confirm) . '">' : '')
                . '<button type="submit"' . ($danger ? ' class="danger"' : ' class="secondary"') . '>' . cl_html($label) . '</button></form>';
        ?>
            <li<?= $trouble ? ' class="trouble"' : '' ?>>
                <strong><?= cl_html($title) ?></strong>
                <span class="small"><?= cl_html(cl_display_day(cl_day($job['begin'])->format('Y-m-d')) . '، ' . cl_tehran_clock($job['begin'])
                    . (($job['friday'] ?? false) ? ' · ' . CL_FRIDAY_TITLE : '')) ?></span>
                <p><?= cl_html($detail) ?></p>
                <?php if ($job['total']): ?><p class="small">بخش‌های ارسال‌شده: <?= cl_persian_digits($job['sent'] . ' از ' . $job['total']) ?></p><?php endif; ?>
                <?php if ($where === 'render' && isset($job['not_before']) && !isset($job['rendered_at'])): ?>
                    <?php if (!$ready): ?><p role="status">سرویس ضبط آماده نیست؛ درخواست در صف محفوظ است.</p>
                    <?php elseif ($job['worker']!==$beat['worker']): ?><p role="alert">شناسهٔ سرویس ضبط تغییر کرده است؛ فایل روی ضبط‌کنندهٔ قبلی است.</p>
                    <?php elseif (!$idle): ?><p role="status">برای حفظ کیفیت اتصال، ساخت پس از پایان کلاس‌های فعال آغاز می‌شود.</p>
                    <?php elseif (($job['retry_at']??0)>$now): ?><p role="status">تلاش بعدی: <?=cl_tehran_clock($job['retry_at'])?></p>
                    <?php elseif ($job['not_before']<=$now): ?><p role="status">آمادهٔ پردازش در صف ضبط؛ نیازی به کلیک دوباره نیست.</p><?php endif ?>
                    <p class="small">زودترین شروع ساخت: <?= cl_html(cl_display_day(cl_day($job['not_before'])->format('Y-m-d')) . '، ' . cl_tehran_clock($job['not_before'])) ?></p>
                <?php endif; ?>
                <?php if (isset($job['fault_at'])): ?>
                    <p class="small">آخرین وقفه: <?= cl_html(cl_display_day(cl_day($job['fault_at'])->format('Y-m-d')) . '، ' . cl_tehran_clock($job['fault_at']))
                        . ' · ' . cl_persian_digits((string)(int)($job['faults'] ?? 0)) . ' بار' ?></p>
                <?php endif; ?>
                <?php if (isset($job['cleaned'])): ?><p class="small">فایل موقت VPS پاک شد.</p><?php endif; ?>
                <?php if (isset($job['control_at'])): ?><p class="small">آخرین اقدام دستی: <?= cl_html(cl_display_day(cl_day($job['control_at'])->format('Y-m-d')) . '، ' . cl_tehran_clock($job['control_at'])) ?></p><?php endif; ?>
                <div class="actions">
                    <?php $sured = $armed === $id ? 'yes' : null; ?>
                    <?php if ($where === 'recording'): ?>
                        <?= $post('stop-capture', 'stop-capture', 'پایان ضبط و ساخت فیلم') ?>
                        <span class="small">برای حذف، ابتدا ضبط را تمام کنید.</span>
                    <?php elseif ($where === 'render'): ?>
                        <?= $post('retry-render', 'retry-render', 'همین حالا بساز') ?>
                        <?= $post('drop-film', 'drop-film', $armed === $id ? 'تأیید حذف دائم فیلم' : 'حذف فیلم و ارسال نکن', true, $sured) ?>
                    <?php elseif ($where === 'send'): ?>
                        <?= $post('retry-send', 'retry-send', 'ارسال دوباره') ?>
                        <?= $post('drop-send', 'drop-send', $armed === $id ? 'تأیید لغو ارسال' : 'لغو ارسال', true, $sured) ?>
                    <?php elseif ($where === 'failed'): ?>
                        <?= $post('retry-render', 'retry-render', 'دوباره بساز') ?>
                        <?= $post('retry-send', 'retry-send', 'تلاش دوباره برای ارسال') ?>
                        <?= $post('drop-send', 'drop-send', $armed === $id ? 'تأیید لغو ارسال' : 'لغو ارسال', true, $sured) ?>
                    <?php elseif ($where === 'uncertain'): ?>
                        <?= $post('retry-send', 'retry-send', 'ارسال دوباره (ممکن است تکراری شود)') ?>
                    <?php elseif ($where === 'discarded' && in_array($job['reason'] ?? '', ['capture','limit','receipt','provider'], true)): ?>
                        <?= $post('retry-capture', 'retry-capture', 'ادامهٔ ضبط همین فیلم') ?>
                        <?= $post('retry-send', 'retry-send', 'ارسال دوبارهٔ فیلم') ?>
                    <?php endif; ?>
                </div>
            </li>
        <?php endforeach; ?></ul><?php endif; ?>
<?php if ($total): ?>
<footer class="report-pages">
<span>نمایش <?=$offset+1?> تا <?=min($offset+$perPage,$total)?> از <?=$total?> مورد</span>
<?php if ($pageCount>1): ?><div role="navigation" aria-label="صفحه‌های گزارش ضبط">
<?php if ($moviePage>1): ?><a rel="prev" href="<?=$pageUrl($moviePage-1)?>">قبلی</a><?php endif ?>
<?php for($n=1;$n<=$pageCount;$n++):
    if($n!==1 && $n!==$pageCount && abs($n-$moviePage)>1){
        if(abs($n-$moviePage)===2) echo '<span>…</span>';
        continue;
    } ?>
<a href="<?=$pageUrl($n)?>" <?=$n===$moviePage?'aria-current="page"':''?>><?=$n?></a>
<?php endfor ?>
<?php if ($moviePage<$pageCount): ?><a rel="next" href="<?=$pageUrl($moviePage+1)?>">بعدی</a><?php endif ?>
</div><?php endif ?></footer><?php endif ?>
    </section>
    <?php endif; endif; ?>
</main></body></html>
