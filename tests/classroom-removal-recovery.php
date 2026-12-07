<?php
declare(strict_types=1);

require_once __DIR__ . '/../release/classroom-runtime-repair/school-plugins.php';

function removal_check(bool $condition, string $message): void
{
    if (!$condition) throw new RuntimeException($message);
}

function removal_reject(callable $work, string $message): MpmNotice
{
    try { $work(); }
    catch (MpmNotice $error) { return $error; }
    throw new RuntimeException($message);
}

function removal_remove_tree(string $path): void
{
    if (!file_exists($path)) return;
    if (!is_dir($path) || is_link($path)) { unlink($path); return; }
    foreach (scandir($path) ?: [] as $entry) {
        if ($entry !== '.' && $entry !== '..') removal_remove_tree($path . '/' . $entry);
    }
    rmdir($path);
}

$zip = new ZipArchive();
$package = __DIR__ . '/../artifacts/school-classroom-plugin-v0.4.32-base-669d5ab6.zip';
if ($zip->open($package, ZipArchive::RDONLY) !== true) throw new RuntimeException('Cannot open pinned classroom package');
try { $manifestRaw = $zip->getFromName('plugin.json'); }
finally { $zip->close(); }
if (!is_string($manifestRaw)) throw new RuntimeException('Pinned classroom manifest is missing');
$manifest = mpm_manifest($manifestRaw);
$manifestSha = hash('sha256', $manifestRaw);
$owner = str_repeat('a', 32);
$slug = 'school-classroom';
$pluginTable = mpm_data_table($slug);
$store = mpm_store_table(['owner'=>$owner]);
$work = sys_get_temp_dir() . '/baci-removal-recovery-' . bin2hex(random_bytes(8));
$dir = $work . '/private';
$releaseRoot = $dir . '/plugins/' . $slug . '/' . $owner;
$release = $releaseRoot . '/release-' . $manifestSha;
mkdir($release, 0700, true);
file_put_contents($release . '/plugin.json', $manifestRaw);
file_put_contents($dir . '/settings.key', random_bytes(32));
$GLOBALS['MPM_CLI_SITE_PATH'] = '';
$origin = 'https://school.example.test';
$db = new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]);
$db->exec('CREATE TABLE ' . MPM_REGISTRY . ' (
    slug TEXT PRIMARY KEY, version TEXT NOT NULL, manifest_sha TEXT NOT NULL,
    owner TEXT NOT NULL, state TEXT NOT NULL, installed_at TEXT NOT NULL
)');
$db->exec("CREATE TABLE `$pluginTable` (id INTEGER PRIMARY KEY,owner TEXT,settings TEXT,runtime TEXT)");
$db->exec("CREATE TABLE `$store` (bucket TEXT,item TEXT,payload TEXT,PRIMARY KEY(bucket,item))");
$db->prepare("INSERT INTO `$pluginTable` (id,owner,settings,runtime) VALUES (1,?,NULL,'pending-cleanup')")
    ->execute([$owner]);
$db->prepare("INSERT INTO `$store` (bucket,item,payload) VALUES ('!owner','1',?)")->execute([$owner]);
$db->prepare('INSERT INTO ' . MPM_REGISTRY . ' (slug,version,manifest_sha,owner,state,installed_at) VALUES (?,?,?,?,?,?)')
    ->execute([$slug,'0.4.32',$manifestSha,$owner,'removing',gmdate('c')]);
$row = mpm_row($db, $slug);
$site = ['origin'=>$origin];
$lessonId = str_repeat('b', 32);
$activePointer = json_encode(['id'=>$lessonId], JSON_THROW_ON_ERROR);
$activeLesson = json_encode(['id'=>$lessonId,'phase'=>'closing','room'=>'test-classroom-22'], JSON_THROW_ON_ERROR);
$db->prepare("INSERT INTO `$store` (bucket,item,payload) VALUES ('active','22',?),('lesson',?,?)")
    ->execute([$activePointer,$lessonId,$activeLesson]);

// A valid existing package can leave a stuck 'removing' state recoverable without touching runtime or data.
removal_reject(fn()=>mpm_restore_pending_removal($db,$dir,$row,false), 'restoring pending removal requires explicit keep confirmation');
removal_check(mpm_row($db,$slug)['state'] === 'removing', 'unconfirmed restore does not alter the registry');
mpm_restore_pending_removal($db, $dir, $row, true);
$row = mpm_row($db, $slug);
removal_check($row['state'] === 'disabled', 'pending removal returned to disabled state');
removal_check(mpm_owned_row($db, $row)['runtime'] === 'pending-cleanup', 'restoring status leaves runtime marker unchanged');
removal_check(mpm_query($db,"SELECT payload FROM `$store` WHERE bucket='lesson' AND item=?",[$lessonId])->fetchColumn() === $activeLesson,
    'restoring status preserves active lesson record');
removal_check(is_file($release . '/plugin.json'), 'restoring status preserves installed files');

// Recovery pairing is available only for an explicit old-VPS-idle confirmation and lesson-only work.
$initialSettings = [
    'signal_url'=>'wss://old-media.example.test',
    'api_key'=>str_repeat('a',24),
    'api_secret'=>str_repeat('b',64),
    'recording_secret'=>str_repeat('c',64),
    'notify_school_telegram'=>true,
    'record_lessons'=>false,
    'future_setting'=>['keep'=>true],
];
mpm_write_settings($db, $dir, $row, $initialSettings);
$pair = [
    'format'=>'baci-vps-pairing/1',
    'site'=>$origin,
    'signal_url'=>'wss://new-media.example.test',
    'api_key'=>str_repeat('d',24),
    'api_secret'=>str_repeat('e',64),
    'recording_secret'=>str_repeat('f',64),
];
$pairRaw = json_encode($pair, JSON_THROW_ON_ERROR);
$unchangedSettings = mpm_settings($db, $dir, $row);
removal_reject(fn()=>mpm_apply_vps_pair_recovery($db,$dir,$row,$manifest,$origin,$pairRaw,false),
    'recovery pairing requires explicit confirmation that the old VPS is idle');
removal_check(mpm_settings($db,$dir,$row) === $unchangedSettings, 'missing confirmation leaves encrypted settings unchanged');
removal_check(mpm_apply_vps_pair_recovery($db,$dir,$row,$manifest,$origin,$pairRaw,true), 'confirmed recovery pairing accepts the site-bound file');
$paired = mpm_settings($db, $dir, $row);
removal_check($paired['signal_url'] === 'wss://new-media.example.test'
    && $paired['api_key'] === str_repeat('d',24) && $paired['api_secret'] === str_repeat('e',64)
    && $paired['recording_secret'] === str_repeat('f',64), 'recovery pairing changes only private VPS connection values');
removal_check($paired['notify_school_telegram'] === true && $paired['record_lessons'] === false
    && $paired['future_setting'] === ['keep'=>true], 'recovery pairing preserves school choices and unknown future settings');
removal_check(mpm_owned_row($db,$row)['runtime'] === 'pending-cleanup'
    && mpm_query($db,"SELECT payload FROM `$store` WHERE bucket='lesson' AND item=?",[$lessonId])->fetchColumn() === $activeLesson,
    'recovery pairing keeps runtime marker and lesson ledger intact');

// A recording queue is a hard blocker even after the administrator confirms VPS idleness.
$jobId = str_repeat('c', 32);
$job = json_encode(['id'=>$jobId,'state'=>'queued'], JSON_THROW_ON_ERROR);
$db->prepare("INSERT INTO `$store` (bucket,item,payload) VALUES ('record-pending',?,?),('recording',?,?)")
    ->execute([$jobId,$job,$jobId,$job]);
$settingsBeforeBlock = mpm_owned_row($db,$row)['settings'];
removal_reject(fn()=>mpm_apply_vps_pair_recovery($db,$dir,$row,$manifest,$origin,$pairRaw,true),
    'recovery pairing refuses to bypass a valid recording job');
removal_check(mpm_owned_row($db,$row)['settings'] === $settingsBeforeBlock
    && mpm_query($db,"SELECT payload FROM `$store` WHERE bucket='recording' AND item=?",[$jobId])->fetchColumn() === $job,
    'recording blocker preserves settings and the job');
$db->prepare("DELETE FROM `$store` WHERE bucket IN ('record-pending','recording')")->execute();

// Failed VPS cleanup restores disabled state; it does not drop files, tables, settings, room history, or runtime.
mpm_state($db, $row, 'removing');
$row = mpm_row($db, $slug);
$encryptedSettings = mpm_owned_row($db,$row)['settings'];
$error = removal_reject(function () use ($db,$dir,$row,$site): void {
    mpm_uninstall($db,$dir,$row,$site,static function (PDO $db, array $site, string $dir, array $row): string {
        removal_check(($db->query('SELECT state FROM ' . MPM_REGISTRY)->fetchColumn()) === 'disabled',
            'manager disables the public plugin before remote cleanup');
        return ' old VPS was not reachable.';
    });
}, 'unconfirmed VPS cleanup must stop uninstall');
removal_check(str_contains($error->getMessage(),'حذف انجام نشد'), 'failed cleanup is clearly reported');
$row = mpm_row($db, $slug);
removal_check($row['state'] === 'disabled', 'failed cleanup does not strand an enabled/removing registry row');
removal_check(is_file($release . '/plugin.json') && mpm_table_exists($db,$pluginTable) && mpm_table_exists($db,$store),
    'failed cleanup leaves package and owned tables in place');
removal_check(mpm_owned_row($db,$row)['runtime'] === 'pending-cleanup'
    && mpm_owned_row($db,$row)['settings'] === $encryptedSettings
    && mpm_query($db,"SELECT payload FROM `$store` WHERE bucket='lesson' AND item=?",[$lessonId])->fetchColumn() === $activeLesson,
    'failed cleanup preserves the runtime marker, encrypted settings, and lesson record');

// A hook returning normally without clearing runtime is not enough to authorize destructive removal.
mpm_state($db, $row, 'removing');
$row = mpm_row($db, $slug);
removal_reject(fn()=>mpm_uninstall($db,$dir,$row,$site,static function (PDO $db, array $site, string $dir, array $row): string { return ''; }),
    'uninstall must verify that runtime was actually cleared');
removal_check(mpm_row($db,$slug)['state'] === 'disabled'
    && is_file($release . '/plugin.json') && mpm_table_exists($db,$pluginTable)
    && mpm_owned_row($db,$row)['runtime'] === 'pending-cleanup',
    'runtime verification failure also leaves the disabled installation and all data in place');

removal_remove_tree($work);
fwrite(STDOUT, "PASS removal recovery: recoverable pending state, guarded VPS re-pairing, and fail-closed uninstall\n");
