[برای نصب از صفر به راهنمای ۰٫۵٫۱ مراجعه کنید](portal-full.fa.md)؛ مراحل زیر فقط برای روش جداگانهٔ قدیمی است.

# نصب آزمایشی ۰٫۵٫۰ روی اوبونتو ۲۴٫۰۴ amd64

روی سرور دارای رسانه فقط `--install` را پس از بررسی ظرفیت اجرا کنید. برای VPS کاملاً تازه ابتدا `sudo bash install-portal.sh --fresh-media` را اجرا کنید؛ این فرمان نصب‌کننده قبلی رسانه ۱٫۳٫۷ را فراخوانی می‌کند. قبل از نصب snapshot بگیرید. مخزن باید برای دانلود عمومی قابل دسترس باشد؛ در مخزن خصوصی از checkout احرازهویت‌شده و فایل محلی install-portal.sh استفاده کنید.

```bash
curl -fsSL https://raw.githubusercontent.com/Maxess/bacirat-function/arena/d9fb567b-bacirat-function/install-portal.sh -o install-portal.sh
bash install-portal.sh --check
sudo bash install-portal.sh --install
```

نصب به اینترنت apt نیاز دارد. دامنه مجزای پرتال و رسانه، آدرس پل، کلید مشترک ۶۴ کاراکتر هگز و کلیدهای فعلی LiveKit را فقط در ترمینال وارد کنید. از بانک و کاربر اختصاصی جدید استفاده می‌شود. روی نصب موجود پرتال، تنظیمات خصوصی حفظ می‌شود ولی کد، pool اختصاصی PHP و cron پرتال جایگزین می‌شوند. PHP-FPM بازخوانی می‌شود. مصرف حافظه MariaDB و PHP را قبل از انتقال بار بسنجید. برای پرتال به Nginx دوم نیاز نیست.

۱. مطابق [راهنمای پل](../server/portal/README-fa.md) بخش مدرسه را با فایل‌های `/opt/baci-portal/server/portal` آماده کنید. تنظیمات قابلیت‌ها را در `/etc/baci/portal.php` بررسی کنید؛ پیش‌فرض‌ها کپی تنظیمات افزونه قبلی نیستند.
۲. فقط بار اول `sudo -u www-data php /opt/baci-portal/server/portal/cli.php initial` را اجرا کنید.
۳. پس از تنظیم DNS، یک بار `import /etc/baci/portal.caddy` را در سطح اصلی Caddyfile فعال اضافه کنید. قبل از reload اعتبارسنجی کنید. کاربر Caddy باید به سوکت `/run/php/baci-portal.sock` دسترسی داشته باشد؛ گروه پیش‌فرض caddy و در نبود آن www-data است. اگر reverse proxy دیگری دارید از نمونه nginx با همین سوکت و مسیر نصب جدید استفاده کنید. در لبه برای `/login` محدودیت نرخ بگذارید.
۴. مسیر webhook و ضبط را مطابق راهنما بررسی کنید. هیچ تغییری در مسیرهای رسانه خودکار نیست. ابتدا ورود، تشکیل کلاس، قطع سایت و صف گزارش را روی محیط آزمایشی تست کنید.
