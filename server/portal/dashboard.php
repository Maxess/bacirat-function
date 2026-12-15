<?php
$token='<input type="hidden" name="csrf" value="'.$csrf.'">';
$title=cl_school_name($db) ?: 'کلاس مجازی';
?>
<!doctype html><html lang="fa" dir="rtl"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title><?=cl_html($title)?></title><link rel="stylesheet" href="/portal.css">
<main class="<?=$actor?'panel':'login'?>">
<header><strong><b>ب</b> <?=cl_html($title)?></strong>
<?php if ($actor): ?><form method="post"><?=$token?><button name="logout">خروج</button></form><?php endif ?></header>
<?php if ($error): ?><p role="alert"><?=cl_html($error)?></p><?php endif ?>
<?php if (!$actor): ?>
<section><small>سامانهٔ کلاس مجازی</small><h1>به کلاس خوش آمدید</h1><p>با حساب مدرسه وارد شوید.</p>
<form method="post" action="/login">
<?=$token?><label>نوع حساب<select name="role"><?php foreach (ROLES as $role=>$label): ?><option value="<?=$role?>"><?=$label?></option><?php endforeach ?></select></label>
<label>کد ملی یا نام کاربری مدیر<input required name="user" autocomplete="username" dir="auto"></label>
<label>رمز عبور<input required type="password" name="password" autocomplete="current-password" dir="ltr"></label>
<button name="login">ورود به سامانه ←</button></form></section>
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
