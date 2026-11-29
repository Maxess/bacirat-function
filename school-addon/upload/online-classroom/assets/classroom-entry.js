/* Deliberately ES5: a browser unable to parse the full classroom can still use the HTML link. */
(function () {
    'use strict';
    document.addEventListener('DOMContentLoaded', function () {
        var root = document.getElementById('classroom');
        if (!root || root.getAttribute('data-entry-ready') === 'yes') return;
        document.getElementById('waiting').setAttribute('data-wait', 'no');
        document.getElementById('wait-title').textContent = 'نمای کامل آماده نشد';
        document.getElementById('wait-message').textContent = 'فایل‌های نمای کامل بارگیری یا اجرا نشدند. برای خواندن درس از نمای سبک استفاده کن. (PAGE-ASSETS)';
        var details = document.getElementById('entry-details');
        if (details) {
            document.getElementById('entry-code').textContent = 'PAGE-ASSETS';
            details.hidden = false;
        }
    });
}());
