<?php
$token='<input type="hidden" name="csrf" value="'.$csrf.'">';
$title=cl_school_name($db) ?: 'کلاس مجازی';
?>
<!doctype html><html lang="fa" dir="rtl"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title><?=cl_html($title)?></title><link rel="stylesheet" href="/portal.css?v=511">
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
$classes=array_filter(cl_all_classes($s,$config,$db,$year),fn($c)=>cl_access_class($db,$c,$actor,false)); ?>
<small><?=ROLES[$actor['role']]?> · سال تحصیلی <?=cl_html($year)?></small><h1><?=cl_html($actor['name'])?>، خوش آمدید</h1>
<nav><a href="/?app=room&view=classes">کلاس‌های من</a>
<?php if (cl_is_staff($actor)): ?><a href="/?app=room&view=reports">جلسات برگزارشده و مدت حضور</a><?php endif ?>
<?php if ($admin): ?><a href="/?app=room&view=textbooks">کتاب‌های درسی</a><a href="#manage">مدیریت سرور</a><?php endif ?></nav>
<h2><?=$admin?'مانیتور کلاس‌ها':'برنامهٔ امروز'?></h2><div class="grid">
<?php foreach ($classes as $class): $live=cl_active($s,$class['id']); ?>
<section><small><?=$live?'● در حال برگزاری':'بدون جلسهٔ فعال'?></small><h2><?=cl_html($class['name'])?></h2>
<?php if ($live): ?><p><?=cl_html($live['subject'])?> · <?=cl_duration($live['active_seconds'])?></p><?php endif ?>
<?php if (empty($class['kind'])): foreach (cl_slots_for_date($db,$class,time()) as $slot):
if ($actor['role']==='teacher' && !cl_assigned($actor,$slot['teacher'])) continue; ?>
<p>زنگ <?=cl_html($slot['period'])?> · <?=cl_html($slot['subject'])?></p><?php endforeach; endif ?>
<a href="/?app=room&class=<?=(int)$class['id']?>">مشاهدهٔ کلاس ←</a></section>
<?php endforeach ?></div>
<?php if ($admin): ?>
<h2 id="manage">مدیریت سرور</h2>
<details><summary>تنظیمات کلاس</summary><form method="post"><?=$token?>
<label>حداکثر افراد هر اتاق<input name="capacity" type="number" required min="4" max="220" value="<?=(int)($config['max_participants']??4)?>"></label>
<label>حداقل حضور معتبر (دقیقه)<input type="number" name="attendance_min_minutes" required min="0" max="120" value="<?=cl_attendance_minimum($config)?>"></label><button>ذخیره</button></form></details>
<details><summary>همگام‌سازی با مدرسه</summary><p>آخرین دریافت: <?=cl_day($snapshot['time'])->format('Y-m-d H:i')?> · گزارش‌های در صف: <?=iterator_count($s->scan('portal-outbox'))?></p>
<form method="post"><?=$token?><p>اطلاعات مدرسه جایگزین می‌شود و همه باید دوباره وارد شوند. فقط خارج از ساعات کلاس اجرا کنید.</p><button name="sync">دریافت اطلاعات جدید</button></form></details>
<details><summary>مدیریت کاربران</summary>
<?php $blocked=iterator_to_array($s->scan('blocked'));
foreach (['student','teacher'] as $role): ?>
<h3><?=ROLES[$role]?></h3>
<?php foreach ($db->query("SELECT id,login_name FROM `{$role}s` ORDER BY login_name") as $row): $identity=$role.'-'.$row['id']; ?>
<form class="row" method="post"><?=$token?><?=cl_html($row['login_name'])?><button name="toggle" value="<?=cl_html($identity)?>"><?=isset($blocked[$identity])?'رفع مسدودی':'مسدود کردن'?></button></form>
<?php endforeach; endforeach ?></details>
<?php endif; endif ?></main></html>
