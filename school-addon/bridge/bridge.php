<?php
declare(strict_types=1);
require_once __DIR__.'/notifications.php';
require_once __DIR__.'/data.php';
require_once __DIR__.'/transport.php';
require_once __DIR__.'/exchange.php';
header('Cache-Control: private, no-store');
header('Content-Type: application/json');
try {
    cl_require_post();
    $body = file_get_contents('php://input',false,null,0,2097153);
    $reply = cl_bridge_exchange(cl_store(),cl_context()['config'],$body,$_SERVER['HTTP_X_BACI'] ?? '',time());
    echo json_encode($reply,JSON_THROW_ON_ERROR);
} catch (Throwable $e) {
    http_response_code($e instanceof ClassroomError ? $e->status : 503);
    echo '{"ok":false}';
}
