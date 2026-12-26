<?php
declare(strict_types=1);
require_once __DIR__.'/notifications.php';
$ctx = cl_context();
if (!in_array($ctx['job_mode'],['cli','after-response'],true)) throw new ClassroomError(404,'');
cl_delivery_job(cl_store(),$ctx['config'],$ctx['school_bot']);
