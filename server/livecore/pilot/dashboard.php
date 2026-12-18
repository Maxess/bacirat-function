<?php
$token='<input type="hidden" name="csrf" value="'.$csrf.'">';
if (!empty($admin) && isset($_GET["monitor"])) {require __DIR__."/monitor.php";exit;}
$title=cl_school_name($db) ?: 'کلاس مجازی';
?>
<!doctype html><html lang="fa" dir="rtl"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title><?=cl_html($title)?></title><link rel="stylesheet" href="/portal.css?v=542">
<main class="<?=$actor?'panel':'login'?>">
<header><strong><svg aria-hidden="true" width="36" height="36" viewBox="0 0 36 36"><path fill="#17645a" d="M2 8Q11 6 17 12V32Q10 27 2 28ZM34 8Q25 6 19 12V32Q26 27 34 28Z"/><circle cx="18" cy="5" r="4" fill="#db934c"/></svg> <?=cl_html($title)?></strong>
<?php if ($actor && !cl_is_staff($actor) && !$admin): ?><a class="my-classes" href="/?app=room&amp;view=classes">کلاس‌های من</a><?php endif ?>
<?php if ($actor): ?><form method="post"><?=$token?><button name="logout">خروج</button></form><?php endif ?></header>
<?php if ($error): ?><p role="alert"><?=cl_html($error)?></p><?php endif ?>
<?php if (!$actor): ?>
<div class="welcome">
<div class="intro">
<h1>دفتر کلاس</h1>
<p>برنامهٔ امروز مدرسه و کلاس‌های در حال برگزاری را یک‌جا ببینید.</p>
<svg class="valley" viewBox="0 0 460 212" aria-hidden="true" xmlns="http://www.w3.org/2000/svg">
<defs><clipPath id="spread"><path d="M6 26Q110 -3 230 37Q344 -3 454 26V192Q338 168 230 208Q120 168 6 192Z"/></clipPath></defs>
<g clip-path="url(#spread)"><path fill="#dfeeea" d="M0 0h460v210H0z"/><circle cx="320" cy="70" r="31" fill="#efb369"/>
<path fill="#a6cfc1" d="M0 107Q63 41 162 91T346 90T470 70V215H0Z"/>
<path fill="#629e91" d="M0 144Q95 70 245 130T470 105V215H0Z"/>
<path fill="#296b62" d="M0 106Q136 119 230 194Q329 120 470 127V218H0Z"/>
<path fill="#f9ecd0" d="M122 110h56v30h-56zM141 99l9-12 9 12v40h-18z"/><path fill="#bb6346" d="M113 111l16-15h43l15 15zM138 97l12-18 12 18z"/>
<path stroke="#214f4c" stroke-width="5" d="M131 118v8m9-8v8m10-6v16m11-18v8m9-8v8"/>
<path fill="#f4d69c" d="M150 136Q185 145 166 155T227 207L208 210Q130 172 154 154T150 136"/>
<path fill="#184b47" d="M50 145l14-73 14 73zm31 9 10-50 10 50zm285-12 11-61 11 61zm26 6 14-84 14 84z"/>
<path stroke="#24554e" fill="none" stroke-width="2" d="M76 53q7-2 12 5 2-7 11-8m6 15q6-2 10 3 3-6 9-6"/>
<path stroke="#fff" opacity=".65" stroke-width="3" d="M230 36v179"/></g></svg>
</div>
<section><h2>ورود به مدرسه</h2><p>نقش خود را انتخاب کنید.</p>
<form method="post" action="/login">
<?=$token?><fieldset><legend>نوع حساب</legend><div class="roles"><?php foreach (ROLES as $key=>$label): ?><label><input type="radio" name="role" value="<?=$key?>" <?=($role??'student')===$key?'checked':''?>><span><?=$label?></span></label><?php endforeach ?></div></fieldset>
<label>کد ملی یا نام کاربری مدیر<input required name="user" autocomplete="username" dir="auto"></label>
<label>رمز عبور یا سریال شناسنامه<input required type="password" name="password" autocomplete="current-password" dir="ltr"></label>
<label class="remember"><input type="checkbox" name="remember" value="1">مرا ۱۴ روز در این دستگاه به خاطر بسپار</label>
<button name="login">ورود به پرتال</button></form></section></div>
<?php else:
// Read the timetable once per dashboard, not once per class. Keep shared-bell
// rows intact until the normal slot validator has resolved ambiguity.
$now=time(); $today=[]; $assigned=[]; $liveByClass=[];
$day=(int)cl_day($now)->format('w');
$rows=cl_schedule_rows($db);
while ($slot=$rows->fetch(PDO::FETCH_ASSOC)) {
    if (cl_year($slot['academic_year'])!==$year) continue;
    $key=cl_class_key($slot['class_name']);
    if ((int)$slot['teacher_id']===$actor['id']) $assigned[$key]=true;
    if (cl_schedule_day($slot['day_of_week'])===$day) $today[$key][]=$slot;
}
$classes=array_filter(cl_all_classes($s,$config,$db,$year),static function($c) use ($actor,$assigned,$db) {
    if ($actor['role']==='teacher' && empty($actor['office']) && empty($c['kind'])) return isset($assigned[$c['key']]);
    return cl_access_class($db,$c,$actor,false);
});
foreach ($s->scan('active') as $id=>$index) if (isset($classes[$id])) $liveByClass[$id]=$s->get("lesson",$index["id"]);
foreach ($s->scan('pion_active') as $id=>$bell) if (isset($classes[$id])) $liveByClass[$id]=$bell;
?>
<small><?=ROLES[$actor['role']]?> · سال تحصیلی <?=cl_html($year)?></small><h1><?=cl_html($actor['name'])?>، خوش آمدید</h1>
<?php if (cl_is_staff($actor) || $admin): ?>
<input class="rail-switch" id="rail-switch" type="checkbox" aria-label="منوی پرتال"><label class="rail-handle" for="rail-switch">☰ منوی پرتال</label><nav class="portal-rail"><a href="/?app=room&view=classes">کلاس‌های من</a>
<?php if (cl_is_staff($actor)): ?><a href="/?app=room&view=reports">جلسات برگزارشده و مدت حضور</a><?php endif ?>
<?php if ($admin): ?><a href="/?app=room&view=textbooks">کتاب‌های درسی</a><a href="/?app=room&view=recordings">تخصیص گروه‌ها و ضبط</a><a href="/?monitor=1">مانیتور</a><a href="#manage">مدیریت سرور</a><?php endif ?></nav>
<?php endif ?>
<?php
// Stable partitions: keep the school's order within each group.
$agenda=[[],[],[]];
foreach ($classes as $class) {
    $live=$liveByClass[$class['id']]??null;
    $running=$live && (!isset($live['end']) || $live['end']>$now);
    $slots=[];
    if (empty($class['kind'])) foreach (cl_slots_for_date($db,$class,$now,$today[$class['key']]??[]) as $slot) {
        if ($actor['role']!=='teacher' || cl_assigned($actor,$slot['teacher'])) $slots[]=$slot;
    }
    $agenda[$running?0:($slots?1:2)][]=[$class,$live,$slots];
}
$headings=['در حال برگزاری',$admin?'برنامهٔ امروز مدرسه':($actor['role']==='teacher'?'تدریس امروز':'برنامهٔ امروز'),'سایر کلاس‌ها'];
?>
<?php if (!$classes): ?><p role="status">هنوز کلاسی برای این حساب ثبت نشده است.</p><?php endif ?>
<?php foreach ($agenda as $group=>$entries): if (!$entries) continue; ?>
<div class="daybook" data-group="<?=$group?>">
<h2><?=$headings[$group]?> <small><?=count($entries)?> کلاس</small></h2>
<?php foreach ($entries as [$class,$live,$slots]): ?>
<article><h3><bdi><?=cl_html($class['name'])?></bdi></h3>
<div class="periods">
<?php if ($group===0): ?><p><bdi><?=cl_html($live['subject'])?></bdi> · <?=isset($live['active_seconds'])?cl_duration($live['active_seconds']):'شروع '.cl_day($live['start'])->format('H:i')?></p>
<?php elseif ($live): ?><p>زمان کلاس تمام شده؛ در انتظار بستن</p><?php endif ?>
<?php foreach ($slots as $slot): ?>
<p><span>زنگ <?=cl_html($slot['period'])?></span> <bdi><?=cl_html($slot['subject'])?></bdi></p>
<?php endforeach ?>
</div>
<a href="/?app=room&amp;class=<?=(int)$class['id']?>"><?=$group===0?'ورود به کلاس':($actor['role']==='teacher'?'انتخاب زنگ':'مشاهدهٔ کلاس')?> <span aria-hidden="true">←</span></a></article>
<?php endforeach ?></div><?php endforeach ?>
<?php if ($admin): ?>
<?php if (!empty($_SESSION['syncNotice'])): unset($_SESSION['syncNotice']); ?><p role="status">همگام‌سازی با موفقیت انجام شد.</p><?php endif ?>
<h2 id="manage">مدیریت سرور</h2>
<?php if (!empty($_SESSION['delaySaved'])): unset($_SESSION['delaySaved']); ?><p role="status">تنظیمات ذخیره شد. تأخیر ساخت فیلم: <?=cl_rec_delay($config)?> دقیقه.</p><?php endif ?>
<details><summary>تنظیمات کلاس</summary><form method="post"><?=$token?>
<fieldset><legend>کلاس‌های جمعه (به وقت تهران)</legend>
<label class="remember"><input type="checkbox" name="fridayClasses" <?=!empty($config['friday_classes'])?'checked':''?>> امکان برگزاری کلاس در جمعه از برنامهٔ هفتگی</label>
<label class="remember"><input type="checkbox" name="fridayStudents" <?=!empty($config['friday_students'])?'checked':''?>> اجازهٔ ورود دانش‌آموزان همان کلاس در جمعه</label>
<small>اگر فقط گزینهٔ اول روشن باشد، کلاس جمعه برای کادر مجاز مدرسه باز است.</small></fieldset>
<label class="remember"><input type="checkbox" name="gradeClasses" <?=!empty($config['grade_classes'])?'checked':''?>> امکان ایجاد و برگزاری کلاس پایه‌ای</label>
<label class="remember"><input type="checkbox" name="generalClass" <?=!empty($config['general_class'])?'checked':''?>> امکان ایجاد و برگزاری کلاس کلی</label>
<label class="remember"><input type="checkbox" name="webcam" <?=!empty($config['camera_share'])?'checked':''?>> امکان استفاده از وبکم با اجازهٔ دبیر</label>
<label class="remember"><input type="checkbox" name="manualBells" <?=!empty($config['manual_bells'])?'checked':''?>> شروع دستی زنگ‌های امروز بدون محدودیت ساعت (فقط مدیر و دبیر مجاز)</label>
<label class="remember"><input type="checkbox" name="weeklyBells" <?=!empty($config['weekly_bells'])?'checked':''?>> شروع دستی از کل برنامهٔ هفتگی، بدون محدودیت روز و ساعت (فقط درس‌های مجاز؛ ثبت حضور برای امروز)</label>
<label class="remember"><input type="checkbox" name="repeatBells" <?=!empty($config['repeat_bells'])?'checked':''?>> امکان برگزاری مجدد زنگ‌های پایان‌یافتهٔ امروز با گزارش حضور مستقل</label>
<label>فاصلهٔ پایان کلاس تا شروع خودکار ساخت فیلم برای همهٔ کلاس‌ها (دقیقه)
<input name="recordingDelay" type="text" inputmode="numeric" maxlength="3" pattern="[0-9۰-۹٠-٩]{1,3}" required value="<?=cl_rec_delay($config)?>"></label>
<small>۱ تا ۷۲۰ دقیقه؛ پیش‌فرض ۱۸۰. برای کلاس‌هایی که از این پس بسته می‌شوند. تا پایان تأخیر و خالی شدن کلاس‌های فعال، پردازش فیلم شروع نمی‌شود.</small>
<label>ظرفیت هر کلاس با احتساب دبیر و مدیر (۴ تا ۲۲۰ نفر)<input name="capacity" type="number" required min="4" max="220" value="<?=(int)($config['max_participants']??4)?>"></label>
<?php if (function_exists('pionNoticeBatch')): ?>
<fieldset><legend>اعلان پایان کلاس از طریق ربات مدرسه</legend>
<label class="remember"><input type="checkbox" name="notice_present" <?=!empty($config['notice_present'])?'checked':''?>> ارسال زمان ورود و مدت حضور دانش‌آموزان حاضر</label>
<label class="remember"><input type="checkbox" name="notice_absent" <?=!empty($config['notice_absent'])?'checked':''?>> ارسال غیبت یا حضور کمتر از حد معتبر</label>
<small>برای کلاس‌های جدید موتور Pion، به مخاطبان متصل به ربات‌های فعال مدرسه. گزارش ناقص بازیابی‌شده ارسال نمی‌شود.</small></fieldset>
<?php endif ?>
<label>حداقل حضور معتبر (دقیقه)<input type="number" name="attendance_min_minutes" required min="0" max="120" value="<?=cl_attendance_minimum($config)?>"></label><button>ذخیره</button></form></details>
<details><summary>همگام‌سازی با مدرسه</summary><p>آخرین دریافت: <?=cl_day($snapshot['time'])->format('Y-m-d H:i')?> · گزارش‌های در صف: <?=(int)$db->query("SELECT COUNT(*) FROM ".LOCAL_STORE." WHERE bucket='portal-outbox'")->fetchColumn()?></p>
<form method="post"><?=$token?><p>اگر مشخصات ورود شما تغییر نکند، نشست فعلی مدیر حفظ می‌شود. سایر نشست‌ها پایان می‌یابند. فقط خارج از ساعات کلاس اجرا کنید.</p><button name="sync">دریافت اطلاعات جدید</button></form></details>
<details id="users" <?=isset($_GET['users'])?'open':''?>><summary>مدیریت کاربران</summary>
<?php if (!isset($_GET['users'])): ?><a href="/?users=student#users">نمایش فهرست کاربران</a>
<?php else:
$role=($_GET['users']==='teacher')?'teacher':'student';
$offset=min(1000000,max(0,(int)($_GET['offset']??0)));
$list=cl_query($db,"SELECT u.id,u.login_name,b.item AS blocked FROM `{$role}s` u LEFT JOIN ".LOCAL_STORE." b ON b.bucket='blocked' AND b.item=CONCAT(?,u.id) ORDER BY u.login_name LIMIT 51 OFFSET $offset",[$role.'-'])->fetchAll(PDO::FETCH_ASSOC); ?>
<nav><a href="/?users=student#users">دانش‌آموزان</a><a href="/?users=teacher#users">دبیران</a></nav>
<h3><?=ROLES[$role]?></h3>
<?php foreach (array_slice($list,0,50) as $row): $identity=$role.'-'.$row['id']; ?>
<form class="row" method="post"><?=$token?><?=cl_html($row['login_name'])?><button name="toggle" value="<?=cl_html($identity)?>"><?=$row['blocked']!==null?'رفع مسدودی':'مسدود کردن'?></button></form>
<?php endforeach; ?>
<nav><?php if ($offset): ?><a href="/?users=<?=$role?>&offset=<?=max(0,$offset-50)?>#users">قبلی</a><?php endif ?>
<?php if(count($list)>50): ?><a href="/?users=<?=$role?>&offset=<?=$offset+50?>#users">بعدی</a><?php endif ?></nav>
<?php endif ?></details>
<?php endif; endif ?></main></html>
