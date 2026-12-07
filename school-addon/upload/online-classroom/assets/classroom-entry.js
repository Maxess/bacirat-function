/* Deliberately ES5: if the room script cannot run, offer the same class link in another browser. */
(function () {
    'use strict';
    document.addEventListener('DOMContentLoaded', function () {
        var root = document.getElementById('classroom');
        if (!root || root.getAttribute('data-entry-ready') === 'yes') return;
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
