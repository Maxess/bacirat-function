/* Deliberately ES5: if the room script cannot run, offer the same class link in another browser. */
(function () {
    'use strict';
    document.addEventListener('DOMContentLoaded', function () {
        var root = document.getElementById('classroom');
        if (!root) return;
        if ((root.getAttribute('data-api') || '').indexOf('/?app=room&') === 0) {
            var panel = document.getElementById('waiting');
            var retry = document.createElement('button');
            retry.type = 'button'; retry.hidden = true;
            retry.textContent = 'تلاش دوباره برای ورود';
            retry.onclick = function () { window.location.reload(); };
            panel.querySelector('.waiting-copy').appendChild(retry);
            var check = function () {
                if (root.getAttribute('data-live') === 'yes') { retry.hidden = true; return; }
                var step = root.getAttribute('data-entry-step');
                retry.hidden = step === 'idle' || step === 'paused' || step === 'reserved';
                if (!step) document.getElementById('wait-message').textContent = 'اجرای کلاس در مرورگر کامل نشد (BOOT)';
            };
            var timer = setTimeout(check, 18000);
            if (window.MutationObserver) new MutationObserver(function (changes) {
                if (changes[0].oldValue === root.getAttribute('data-live')) return;
                clearTimeout(timer); retry.hidden = true;
                if (root.getAttribute('data-live') !== 'yes') timer = setTimeout(check,18000);
            }).observe(root,{attributes:true,attributeFilter:['data-live'],attributeOldValue:true});
        }
        if (root.getAttribute('data-entry-ready') === 'yes') return;
        var waiting = document.getElementById('waiting');
        if (waiting) waiting.setAttribute('data-wait', 'no');
        var status = document.getElementById('wait-message');
        if (status) status.textContent = 'مرورگر نتوانست کلاس را آماده کند';
        var link = document.getElementById('other-browser');
        if (link) link.hidden = false;
        var devices = [
            ['microphone', 'میکروفون'],
            ['camera', 'دوربین']
        ];
        for (var i = 0; i < devices.length; i++) {
            var device = document.getElementById('device-' + devices[i][0]);
            var label = document.getElementById('device-' + devices[i][0] + '-label');
            if (device) device.setAttribute('data-state', 'error');
            if (label) label.textContent = devices[i][1] + ' «نامشخص»: بررسی نشد';
        }
    });
}());
