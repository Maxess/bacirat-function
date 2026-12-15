# پرتال مستقل کلاس — نسخه آزمایشگاهی

برای VPS خام از [نصب یکپارچه](../../docs/portal-full.fa.md) استفاده کنید. مراحل دستی سمت سرور در این صفحه برای نصب جداگانه است. ابتدا روی یک کپی مستقل با حساب‌های ساختگی و ربات آزمایشی امتحان کنید. قبل از مهاجرت نسخه پشتیبان بگیرید. دو سامانه هم‌زمان یک زنگ را برگزار نکنند. شناسهٔ دانش‌آموز نباید دوباره به شخص دیگری تخصیص یابد.

## سمت مدرسه با مدیر افزونه‌های فعلی

[راهنمای بستهٔ سایت ۰٫۵٫۱](../../docs/baci-classroom-site-v0.5.1.fa.txt) را دنبال کنید. در این روش نشانی پل `plugins/class-bridge.php` است؛ کلید در پنل مدیرکل تولید می‌شود و به تنظیمات یا SQL جداگانه نیازی نیست. مراحل بخش بعدی را انجام ندهید.

## روش دستی قدیمی، فقط برای نصب‌های بدون مدیر افزونه

`school.sql` را در بانک کپی اجرا کنید. فایل‌های `bridge.php`، `transport.php` و `data.php` را کنار هم خارج از پوشه عمومی قرار دهید. تنها `bridge.php` را از یک مسیر HTTPS مجاز برای IP سرور فراخوانی کنید. ثبت بدنه درخواست/پاسخ، نمایش خطا و کش را خاموش کنید. مسیر فایل تنظیمات خصوصی در `bridge.php` برابر `/etc/baci/school.php` است؛ در هاست اشتراکی آن را به یک مسیر خصوصی تغییر دهید. این فایل باید آرایه زیر را با مقادیر واقعی برگرداند:

```php
<?php
// اتصال PDO سایت و تنظیمات واقعی افزونه را از bootstrap خصوصی خود مدرسه بگیرید.
$login = ['login_name'=>'username','login_hash'=>'password']; // فقط مثال، برای هر نقش بررسی شود
return [
 'pdo'=>$pdo, 'key'=>$sharedKey, 'store'=>$pluginStoreTable,
 'classroom'=>$absoluteClassroomDirectory, 'config'=>$pluginSettings,
 'mapping'=>['students'=>$login,'teachers'=>$login,'admins'=>$login],
];
```

`store` نام جدول ClassroomStore افزونه مدرسه است. `classroom` پوشه حاوی store.php است. `config` شامل bell_hours و notify_school_bale/telegram/rubika است. کران تحویل پیام مدیر افزونه و حداقل یک ربات باید فعال باشند. تأیید پل یعنی ثبت در صف، نه تحویل پیام به اولیا. نسخهٔ جدید notifications.php مهلت ۴۸ ساعته را برای گزارش راه دور از زمان دریافت می‌شمارد؛ نسخهٔ قبلی از پایان جلسه. برای تأخیر طولانی باید نسخهٔ جدید روی سایت نیز بسته‌بندی و نصب شود.

نام فیلدهای مورد نیاز در `data.php` است. نام کاربری باید در هر نقش یکتا باشد؛ هش همه حساب‌ها باید با password_verify سازگار باشد. قبل از اتصال، الگوریتم و ستون‌های واقعی، نام‌های تکراری، حساب‌های غیرفعال و وجود last_name و is_deputy را بررسی کنید. هش‌ها نیز محرمانه‌اند. کلید تصادفی مشترک مستقل (خروجی `openssl rand -hex 32`) و ساعت هماهنگ لازم است. هیچ رمز خامی را منتقل نکنید.

## سرور

PHP 8.3 با PDO MySQL، curl، zip و افزونه‌های لازم کلاس، MariaDB محلی، PHP-FPM و Nginx لازم است. کد را در `/opt/baci` قرار دهید. فقط پوشه public ریشه وب است. یک بانک **خالی و اختصاصی** `baci_classroom` با utf8mb4 و کاربر محدود به همین بانک ایجاد کنید. هرگز به بانک اصلی مدرسه وصل نکنید؛ همگام‌سازی ردیف‌های جداول محلی مدرسه را جایگزین می‌کند. مجوز CREATE فقط هنگام نصب لازم است. `/etc/baci/portal.php` فقط برای کاربر سرویس و مدیر سیستم خواندنی باشد:

```php
<?php
return [
 'dsn'=>'mysql:unix_socket=/run/mysqld/mysqld.sock;dbname=baci_classroom;charset=utf8mb4',
 'user'=>'baci_portal','password'=>'CHANGE_ME','private'=>'/var/lib/baci-portal',
 'url'=>'https://school.example.org/class-bridge','key'=>'CHANGE_ME',
 'config'=>[
   'site_origin'=>'https://class.example.org','signal_url'=>'wss://media.example.org',
   'enabled'=>true,'room_prefix'=>'test-0123456789abcdef0123',
   'api_key'=>'CHANGE_ME','api_secret'=>'CHANGE_ME','max_participants'=>40,
   'attendance_min_minutes'=>5,'general_class'=>true,'grade_classes'=>true,
 ],
];
```

تنظیمات رسانه و قابلیت‌های مورد نیاز را از نصب معتبر خودتان وارد کنید. برای room_prefix مقدار یکتای سازگار با core.php انتخاب کنید. از نمونه `nginx.example` با دامنه و TLS واقعی استفاده کنید؛ مسیر /login محدودیت نرخ دارد. برای فایل‌های بزرگ upload_max_filesize و post_max_size را تنظیم کنید. دامنه رسانه جدا بماند. مسیر رویداد LiveKit برابر `/?route=events` و مسیر سرویس ضبط `/?route=recording` روی دامنه پرتال است؛ توکن و تنظیمات ضبط جداگانه لازم‌اند.

```sh
cd /opt/baci
sudo install -d -m 0750 -o www-data -g www-data /var/lib/baci-portal
sudo unzip -jo artifacts/school-classroom-plugin-v0.4.44.zip assets/livekit-client.umd.js assets/pdf-resources.zip -d /var/lib/baci-portal
sudo -u www-data php server/portal/cli.php install
sudo -u www-data php server/portal/cli.php initial
```

دریافت اولیه فقط پیش از اولین snapshot ممکن است. دفعات بعد فقط مدیرکل در پنل، بیرون از زمان کلاس، همگام‌سازی می‌کند. نشست‌ها پس از دریافت موفق باطل می‌شوند. هیچ دریافت دوره‌ای وجود ندارد. دو کار مستقل در crontab کاربر سرویس:

```cron
* * * * * flock -n /var/lib/baci-portal/tick.lock php /opt/baci/server/portal/cli.php tick
* * * * * flock -n /var/lib/baci-portal/deliver.lock php /opt/baci/server/portal/cli.php deliver
```

## پذیرش آزمایشی و محدودیت‌ها

با هر سه نقش وارد شوید. سایت را قطع کنید، زنگ را برگزار و تمام کنید، مدت حضور را در گزارش دبیر و صف مدیر بررسی کنید. سایت را وصل کنید، deliver را دوبار اجرا و یک‌بار ثبت شدن گزارش در baci_received و ارسال ربات را بررسی کنید. تغییر حساب مدرسه پیش از sync نباید بر ورود محلی اثر بگذارد. آزمون فشار را با ظرفیت واقعی، ضبط و تخته هم‌زمان اجرا کنید.

این مرحله نگاشت و مشخصات کتاب را منتقل می‌کند، نه آرشیو PDF، تصاویر کاربران یا تاریخچه حضور قبلی. واردکننده کتاب قبلی ممکن است به منبع بیرونی کتاب نیاز داشته باشد. مانیتور نمای لحظه‌ای هنگام باز کردن صفحه است. ارسال فایل ضبط به ربات، پیوند مهمان بدون ورود، پیش‌نمایش تغییرات و بازیابی snapshot قبلی در این پرتال پیاده نشده‌اند. پیش از تولید، تطبیق ورود واقعی، آزمون MariaDB و تست سرتاسری سایت، رسانه و ربات ضروری است.
