<?php
declare(strict_types=1);
require __DIR__.'/../server/portal/data.php';
function cl_school_name($db){ return '<school>'; }
function cl_html($value){ return htmlspecialchars($value); }
$db=$actor=null; $csrf='fixture';$error='';
foreach(array_keys(ROLES) as $role) {
    ob_start(); require __DIR__.'/../server/portal/dashboard.php'; $page=ob_get_clean();
    foreach (['&lt;school&gt;', 'action="/login"','name="remember"','name="csrf"','name="role" value="'.$role.'" checked'] as $expected) {
        if (!str_contains($page,$expected)) throw new RuntimeException($expected);
    }
}
foreach (['server/portal/public/index.php','school-addon/upload/online-classroom/room-view.php'] as $path) token_get_all(file_get_contents(__DIR__.'/../'.$path),TOKEN_PARSE);
echo "PASS portal login markup and PHP syntax\n";
