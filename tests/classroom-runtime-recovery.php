<?php
declare(strict_types=1);

require_once __DIR__ . '/../release/classroom-runtime-repair/school-plugins.php';

function check(bool $condition, string $message): void
{
    if (!$condition) throw new RuntimeException($message);
}

function reject(callable $work, string $message): MpmNotice
{
    try { $work(); }
    catch (MpmNotice $error) { return $error; }
    throw new RuntimeException($message);
}

function package_manifest(string $path): string
{
    $zip = new ZipArchive();
    if ($zip->open($path, ZipArchive::RDONLY) !== true) throw new RuntimeException('Cannot open fixture ZIP: ' . $path);
    try {
        $raw = $zip->getFromName('plugin.json');
        if (!is_string($raw)) throw new RuntimeException('Missing plugin.json');
        return $raw;
    } finally { $zip->close(); }
}

$packages = [
    __DIR__ . '/../artifacts/school-classroom-plugin-v0.4.32-base-669d5ab6.zip',
    __DIR__ . '/../artifacts/school-classroom-plugin-v0.4.32.zip',
];
foreach ($packages as $path) {
    if (!is_file($path)) continue;
    $manifest = mpm_manifest(package_manifest($path));
    check($manifest['version'] === '0.4.32', 'published 0.4.32 manifest is trusted');
}

$db = new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]);
$owner = str_repeat('a', 32);
$pluginTable = mpm_data_table('school-classroom');
$store = mpm_store_table(['owner'=>$owner]);
$db->exec("CREATE TABLE `$pluginTable` (id INTEGER PRIMARY KEY,owner TEXT,settings TEXT,runtime TEXT);
    CREATE TABLE `$store` (bucket TEXT,item TEXT,payload TEXT,PRIMARY KEY(bucket,item))");
$stmt = $db->prepare("INSERT INTO `$pluginTable` (id,owner,settings,runtime) VALUES (1,?,?,NULL)");
$stmt->execute([$owner, 'encrypted-settings-keep']);
$db->prepare("INSERT INTO `$store` (bucket,item,payload) VALUES ('!owner','1',?)")->execute([$owner]);
$row = ['slug'=>'school-classroom','owner'=>$owner,'version'=>'0.4.32','state'=>'disabled'];

$report = mpm_classroom_idle_report($db, $row);
check($report === ['busy'=>[], 'stale'=>[]], 'empty classroom ledger is idle');
mpm_require_classroom_idle($db, $row);

// Exact reproduction of the bug: deactivate.php can leave record-slot/current
// when the pointer has no recording row. The old manager counted this as busy.
$orphanId = str_repeat('b', 32);
$orphanSlot = json_encode(['id'=>$orphanId], JSON_THROW_ON_ERROR);
$db->prepare("UPDATE `$pluginTable` SET runtime='unconfirmed' WHERE id=1")->execute();
$db->prepare("INSERT INTO `$store` VALUES ('record-slot','current',?)")->execute([$orphanSlot]);
$report = mpm_classroom_idle_report($db, $row);
check($report['busy'] === [] && count($report['stale']) === 1 && $report['stale'][0]['bucket'] === 'record-slot',
    'dangling record-slot is a stale pointer, not a live queue');
$message = reject(fn()=>mpm_require_classroom_idle($db, $row), 'stale slot must be diagnosed');
check(str_contains($message->getMessage(), 'نشانگر یتیم'), 'stale slot does not raise the generic active-bell warning');
reject(fn()=>mpm_reconcile_idle_runtime($db, $row, false), 'runtime repair needs explicit VPS confirmation');
check(mpm_owned_row($db, $row)['runtime'] === 'unconfirmed'
    && mpm_store_json_row($db, $store, 'record-slot', 'current')['raw'] === $orphanSlot,
    'no-confirmation path leaves all state unchanged');
check(mpm_reconcile_idle_runtime($db, $row, true), 'confirmed stale pointer reconciliation runs');
check(mpm_owned_row($db, $row)['runtime'] === null
    && !mpm_store_json_row($db, $store, 'record-slot', 'current')['exists']
    && mpm_owned_row($db, $row)['settings'] === 'encrypted-settings-keep',
    'repair removes only the pointer and runtime marker, preserving settings');

// A real active lesson cannot be bypassed even with explicit confirmation.
$activeId = str_repeat('c', 32);
$lesson = json_encode(['id'=>$activeId,'phase'=>'active','room'=>'test-room'], JSON_THROW_ON_ERROR);
$db->prepare("INSERT INTO `$store` VALUES ('active','22',?),('lesson',?,?)")->execute([$lesson,$activeId,$lesson]);
$db->prepare("UPDATE `$pluginTable` SET runtime='live' WHERE id=1")->execute();
$report = mpm_classroom_idle_report($db, $row);
check(count($report['busy']) === 1 && $report['busy'][0]['kind'] === 'active' && $report['stale'] === [],
    'active lesson is a hard blocker');
reject(fn()=>mpm_reconcile_idle_runtime($db, $row, true), 'valid active lesson must not be reconciled');
check(mpm_owned_row($db, $row)['runtime'] === 'live'
    && mpm_store_json_row($db, $store, 'active', '22')['exists'], 'active state and runtime remain untouched');
$db->exec("DELETE FROM `$store` WHERE bucket IN ('active','lesson')");
$db->prepare("UPDATE `$pluginTable` SET runtime=NULL WHERE id=1")->execute();

// Even without an active index, a live lesson row is fail-closed.
$db->prepare("INSERT INTO `$store` VALUES ('lesson',?,?)")->execute([$activeId,$lesson]);
$report = mpm_classroom_idle_report($db, $row);
check(count($report['busy']) === 1 && $report['busy'][0]['kind'] === 'lesson-unindexed',
    'unindexed active lesson is still detected');
$db->exec("DELETE FROM `$store` WHERE bucket='lesson'");

// Valid recording work blocks reconciliation; orphan index does not.
$jobId = str_repeat('d', 32);
$job = json_encode(['id'=>$jobId,'state'=>'queued'], JSON_THROW_ON_ERROR);
$db->prepare("INSERT INTO `$store` VALUES ('record-pending',?,?),('recording',?,?)")->execute([$jobId,$job,$jobId,$job]);
$report = mpm_classroom_idle_report($db, $row);
check(count($report['busy']) === 1 && $report['busy'][0]['kind'] === 'record-pending', 'queued recording stays busy');
reject(fn()=>mpm_reconcile_idle_runtime($db, $row, true), 'valid recording queue must not be bypassed');
check(mpm_store_json_row($db, $store, 'recording', $jobId)['exists'], 'queued recording data is retained');
$db->exec("DELETE FROM `$store` WHERE bucket IN ('record-pending','recording')");

$orphanPending = str_repeat('e', 32);
$db->prepare("INSERT INTO `$store` VALUES ('record-pending',?,?)")
    ->execute([$orphanPending, json_encode(['id'=>$orphanPending], JSON_THROW_ON_ERROR)]);
$report = mpm_classroom_idle_report($db, $row);
check($report['busy'] === [] && count($report['stale']) === 1, 'orphan record-pending is repairable only as a pointer');
mpm_reconcile_idle_runtime($db, $row, true);
check(!mpm_store_json_row($db, $store, 'record-pending', $orphanPending)['exists'], 'orphan pending pointer removed');

// A job row without its queue index is not silently ignored.
$unindexedJob = str_repeat('f', 32);
$db->prepare("INSERT INTO `$store` VALUES ('recording',?,?)")
    ->execute([$unindexedJob, json_encode(['id'=>$unindexedJob,'state'=>'recording'], JSON_THROW_ON_ERROR)]);
$report = mpm_classroom_idle_report($db, $row);
check(count($report['busy']) === 1 && $report['busy'][0]['kind'] === 'recording-unindexed',
    'unindexed recording row is fail-closed');
$db->exec("DELETE FROM `$store` WHERE bucket='recording'");

// Notifications are distinct from recorder pointers and are never purged here.
$db->exec("INSERT INTO `$store` VALUES ('host-pending','notice-1','{}')");
reject(fn()=>mpm_reconcile_idle_runtime($db, $row, true), 'notification queue blocks repair');
check(mpm_store_json_row($db, $store, 'host-pending', 'notice-1')['exists'], 'notification row is retained');

fwrite(STDOUT, "PASS runtime queue recovery: orphan detection, explicit VPS gate, hard blockers, and data preservation\n");
