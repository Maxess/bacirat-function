<?php
declare(strict_types=1);
if (PHP_SAPI!=='cli') exit;
require __DIR__.'/bootstrap.php';
if ($argv[1]==='initial') { if (!$snapshot) syncPortal($portal,$s,null); exit; }
if ($argv[1]==='tick') {
    $_SERVER['HTTPS']='on';
    $_SERVER['HTTP_HOST']=parse_url($config['site_origin'],PHP_URL_HOST);
    $GLOBALS['MTAG_PLUGIN_CONTEXT']['job_mode']='cli';
    require $room.'/job.php';
    if ($snapshot) cl_portal_book_warm($s,$snapshot["version"]);
} elseif ($argv[1]==='deliver') {
    foreach ($s->rows('portal-outbox',20) as $id=>$lesson) {
        try {
            $ack = exchangeSchool($portal,'attendance',$lesson);
            if (($ack['accepted'] ?? null)===$id) $s->delete('portal-outbox',$id);
        } catch (Throwable $error) { error_log('Baci: attendance pending'); break; }
    }
} else exit('install | initial | tick | deliver');
