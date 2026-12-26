<?php
declare(strict_types=1);
// Fixed machine endpoint for the installed, catalog-pinned classroom plugin.
require_once __DIR__.'/school-plugins.php';
$_GET = ['plugin'=>'school-classroom','route'=>'bridge'];
mpm_run();
