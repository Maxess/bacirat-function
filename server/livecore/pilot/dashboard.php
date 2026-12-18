<?php
$token='<input type="hidden" name="csrf" value="'.$csrf.'">';
if (!empty($admin) && isset($_GET["monitor"])) {require __DIR__."/monitor.php";exit;}
$title=cl_school_name($db) ?: 'کلاس مجازی';
?>
<!doctype html><html lang="fa" dir="rtl"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title><?=cl_html($title)?></title><link rel="stylesheet" href="/portal.css?v=540">
<main class="<?=$actor?'panel':'login'?>">
<header><strong><b>ب</b> <?=cl_html($title)?></strong>
<?php if ($actor): ?><form method="post"><?=$token?><button name="logout">خروج</button></form><?php endif ?></header>
<?php if ($error): ?><p role="alert"><?=cl_html($error)?></p><?php endif ?>
<?php if (!$actor): ?>
<div class="welcome">
<div class="intro">
<small>پرتال آموزش مجازی</small>
<h1>کلاس شما،<br><em>هر جا که هستید.</em></h1>
<p>برنامهٔ امروز را ببینید، وارد کلاس زنده شوید و به کتاب‌ها و گزارش حضور خود دسترسی داشته باشید.</p>
<svg viewBox="0 0 460 202" aria-hidden="true" fill="none" xmlns="http://www.w3.org/2000/svg">
<ellipse cx="219" cy="184" rx="204" ry="11" fill="#c9e5e4"/>
<rect x="92" y="13" width="265" height="158" rx="15" fill="#123b50"/><rect x="104" y="25" width="241" height="130" rx="7" fill="#006e66"/>
<g stroke="#bff5df" stroke-width="3" stroke-linecap="round"><path d="M135 123V51m-8 64h111M144 94q21 38 44-13t40-16"/><circle cx="188" cy="81" r="4" fill="#ffca71"/><path d="M258 60h57m-57 16h40m-40 16h50"/></g>
<path d="M70 166h310q-2 15-22 15H92q-20 0-22-15" fill="#325870"/>
<path d="M253 141q43-19 86 1 40-21 88-4v44q-47-12-88 4-40-14-86 0z" fill="#ffbc5a"/>
<path d="M259 131q43-14 80 6 42-21 81-7v45q-40-12-81 8-36-19-80-5z" fill="#fffaf0" stroke="#e7a342" stroke-width="2"/><path d="M339 137v46" stroke="#e7a342"/>
<path d="M66 140q-50-19-38-61 41 11 38 61M66 139q-10-52 22-66 9 39-22 66" fill="#39ae93"/><path d="M39 136h54l-9 46H48z" fill="#ffbc5a"/></svg>
</div>
<section><h2>ورود به کلاس</h2><p>با حساب مدرسهٔ خود وارد شوید.</p>
<form method="post" action="/login">
<?=$token?><fieldset><legend>نوع حساب</legend><div class="roles"><?php foreach (ROLES as $key=>$label): ?><label><input type="radio" name="role" value="<?=$key?>" <?=($role??'student')===$key?'checked':''?>><span><?=$label?></span></label><?php endforeach ?></div></fieldset>
<label>کد ملی یا نام کاربری مدیر<input required name="user" autocomplete="username" dir="auto"></label>
<label>رمز عبور یا سریال شناسنامه<input required type="password" name="password" autocomplete="current-password" dir="ltr"></label>
<label class="remember"><input type="checkbox" name="remember" value="1">مرا ۱۴ روز در این دستگاه به خاطر بسپار</label>
<button name="login">ورود به پرتال ←</button></form></section></div>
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
<input class="rail-switch" id="rail-switch" type="checkbox" aria-label="منوی پرتال"><label class="rail-handle" for="rail-switch">☰ منوی پرتال</label><nav class="portal-rail"><a href="/?app=room&view=classes">کلاس‌های من</a>
<?php if (cl_is_staff($actor)): ?><a href="/?app=room&view=reports">جلسات برگزارشده و مدت حضور</a><?php endif ?>
<?php if ($admin): ?><a href="/?app=room&view=textbooks">کتاب‌های درسی</a><a href="/?app=room&view=recordings">تخصیص گروه‌ها و ضبط</a><a href="/?monitor=1">مانیتور</a><a href="#manage">مدیریت سرور</a><?php endif ?></nav>
<h2><?=$admin?'مانیتور کلاس‌ها':'برنامهٔ امروز'?></h2><div class="grid">
<?php foreach ($classes as $class): $live=$liveByClass[$class['id']]??null; ?>
<section><small><?=$live?(isset($live['end'])&&$live['end']<=$now?'پایان زمان؛ در انتظار بستن':'● در حال برگزاری'):'بدون جلسهٔ فعال'?></small><h2><?=cl_html($class['name'])?></h2>
<?php if ($live): ?><p><?=cl_html($live['subject'])?> · <?=isset($live['active_seconds'])?cl_duration($live['active_seconds']):'شروع '.cl_day($live['start'])->format('H:i')?></p><?php endif ?>
<?php if (empty($class['kind'])): foreach (cl_slots_for_date($db,$class,$now,$today[$class['key']]??[]) as $slot):
if ($actor['role']==='teacher' && !cl_assigned($actor,$slot['teacher'])) continue; ?>
<p>زنگ <?=cl_html($slot['period'])?> · <?=cl_html($slot['subject'])?></p><?php endforeach; endif ?>
<a href="/?app=room&class=<?=(int)$class['id']?>">مشاهدهٔ کلاس ←</a></section>
<?php endforeach ?></div>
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
