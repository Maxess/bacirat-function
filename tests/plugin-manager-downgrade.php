<?php
declare(strict_types=1);

function expect_downgrade(bool $condition, string $message): void
{
    if (!$condition) throw new RuntimeException($message);
}

function reject_downgrade(callable $work, string $message): MpmNotice
{
    try { $work(); }
    catch (MpmNotice $error) { return $error; }
    throw new RuntimeException($message);
}

$work = sys_get_temp_dir() . '/mpm-downgrade-' . bin2hex(random_bytes(6));
$web = $work . '/public_html';
$root = $web . '/school-test';
mkdir($root . '/plugins', 0700, true);
mkdir($root . '/includes', 0700, true);
copy(__DIR__ . '/../release/classroom-runtime-repair/school-plugins.php', $root . '/plugins/school-plugins.php');
require $root . '/plugins/school-plugins.php';
$_SERVER['DOCUMENT_ROOT'] = $root;
$_SERVER['HTTP_HOST'] = 'test-school.example.ir';
$_SERVER['HTTPS'] = 'on';

try {
    $db = new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]);
    $origin = mpm_origin();
    $site = mpm_initialize($db, $origin, $work . '/private');
    $dir = $site['private_dir'];
    $current = __DIR__ . '/../artifacts/school-classroom-plugin-v0.4.32-base-669d5ab6.zip';
    $older = __DIR__ . '/fixtures/school-classroom-plugin-v0.4.31.zip';

    $result = null;
    expect_downgrade(!mpm_install($db, $dir, $current, $result)
        && ($result['type'] ?? null) === 'installed', 'install the pinned .32 package into a fresh fixture');
    $row = mpm_row($db, 'school-classroom');
    $owner = $row['owner'];
    $pluginTable = mpm_data_table($row['slug']);
    $store = mpm_store_table($row);
    mpm_write_settings($db, $dir, $row, [
        'api_key'=>'test-key-kept', 'future_setting'=>['mode'=>'preserve'], 'record_lessons'=>false,
    ]);
    $settingsBefore = mpm_owned_row($db, $row)['settings'];
    $finishedId = str_repeat('a', 32);
    $finished = json_encode(['id'=>$finishedId,'phase'=>'finished','room'=>null], JSON_THROW_ON_ERROR);
    $db->prepare("INSERT INTO `$store` (bucket,item,payload) VALUES ('lesson',?,?),('reports','report-1',?)")
        ->execute([$finishedId, $finished, '{"attendance":"kept"}']);

    // The same exact ZIP is accepted idempotently instead of raising the old "newer ZIP" error.
    $result = null;
    expect_downgrade(mpm_install($db, $dir, $current, $result)
        && ($result['type'] ?? null) === 'unchanged', 'same healthy release is accepted without rewriting it');

    // If files of that same registered release are damaged, stage/verify/swap a clean copy safely.
    $manifest = mpm_manifest_for($dir, $row);
    $fileName = array_key_first($manifest['files']);
    $release = mpm_release_dir($dir, $row);
    $filePath = $release . '/' . $fileName;
    file_put_contents($filePath, 'damaged fixture file');
    $result = null;
    expect_downgrade(mpm_install($db, $dir, $current, $result)
        && ($result['type'] ?? null) === 'repaired', 'same-version package repairs damaged files through staging');
    $row = mpm_row($db, 'school-classroom');
    expect_downgrade(mpm_release_matches_package($dir, $row, mpm_read_package($current)[1], mpm_read_package($current)[2]),
        'same-version repair restores all files to the approved hashes');

    // Simulate a process stop in the middle of a same-manifest directory swap.
    $release = mpm_release_dir($dir, $row);
    $backup = $release . '.backup-0123456789abcdef';
    expect_downgrade(rename($release, $backup), 'move current release to the simulated recovery backup');
    expect_downgrade(mpm_release_dir($dir, $row) === $backup, 'manager resolves the preserved backup after interruption');
    expect_downgrade(rename($backup, $release), 'restore the interrupted-swap fixture');

    // A reviewed .31 package can roll back .32; runtime pointers and all persisted data remain untouched.
    $result = null;
    expect_downgrade(mpm_install($db, $dir, $older, $result)
        && ($result['type'] ?? null) === 'downgraded', 'approved older package is installed as a rollback');
    $row = mpm_row($db, 'school-classroom');
    expect_downgrade($row['version'] === '0.4.31' && $row['state'] === 'disabled' && $row['owner'] === $owner,
        'rollback switches only the version while retaining disabled state and installation owner');
    expect_downgrade(mpm_owned_row($db, $row)['settings'] === $settingsBefore
        && mpm_settings($db, $dir, $row)['future_setting'] === ['mode'=>'preserve'],
        'rollback preserves encrypted settings, including keys unknown to the older manifest');
    expect_downgrade(mpm_query($db, "SELECT payload FROM `$store` WHERE bucket='lesson' AND item=?", [$finishedId])->fetchColumn() === $finished
        && mpm_query($db, "SELECT payload FROM `$store` WHERE bucket='reports' AND item='report-1'")->fetchColumn() === '{"attendance":"kept"}',
        'rollback preserves lesson and report history');

    // Saving an older form also keeps settings absent from that version's manifest.
    $olderManifest = mpm_manifest_for($dir, $row);
    mpm_save_settings($db, $dir, $row, ['settings'=>[['key'=>'older_switch','type'=>'switch']]], ['older_switch'=>'yes']);
    $saved = mpm_settings($db, $dir, $row);
    expect_downgrade(($saved['older_switch'] ?? false) === true
        && ($saved['future_setting'] ?? null) === ['mode'=>'preserve']
        && ($saved['api_key'] ?? null) === 'test-key-kept', 'saving older settings preserves unknown future keys');

    // Roll forward again, and verify the same-version uploaded package is a harmless no-op.
    $result = null;
    expect_downgrade(mpm_install($db, $dir, $current, $result)
        && ($result['type'] ?? null) === 'upgraded', 'roll forward to the pinned .32 package');
    $row = mpm_row($db, 'school-classroom');
    expect_downgrade($row['version'] === '0.4.32' && $row['owner'] === $owner
        && mpm_owned_row($db, $row)['settings'] !== null
        && mpm_query($db, "SELECT payload FROM `$store` WHERE bucket='lesson' AND item=?", [$finishedId])->fetchColumn() === $finished,
        'roll-forward retains ownership, settings, and classroom history');

    // Version order is no longer a barrier, but live-work and runtime safety gates remain strict.
    mpm_state($db, $row, 'enabled');
    reject_downgrade(fn()=>mpm_install($db, $dir, $older), 'an enabled plugin cannot be rolled back');
    mpm_state($db, $row, 'disabled');
    mpm_query($db, "UPDATE `$pluginTable` SET runtime='unconfirmed-live-runtime' WHERE id=1");
    reject_downgrade(fn()=>mpm_install($db, $dir, $older), 'an unconfirmed runtime marker cannot be bypassed by a rollback');
    mpm_query($db, "UPDATE `$pluginTable` SET runtime=NULL WHERE id=1");
    $activeId = str_repeat('b', 32);
    $active = json_encode(['id'=>$activeId,'phase'=>'active','room'=>'live-room'], JSON_THROW_ON_ERROR);
    $pointer = json_encode(['id'=>$activeId], JSON_THROW_ON_ERROR);
    $db->prepare("INSERT INTO `$store` (bucket,item,payload) VALUES ('active','22',?),('lesson',?,?)")
        ->execute([$pointer, $activeId, $active]);
    reject_downgrade(fn()=>mpm_install($db, $dir, $older), 'valid active classroom work remains a hard rollback blocker');
    expect_downgrade(mpm_row($db, 'school-classroom')['version'] === '0.4.32'
        && mpm_query($db, "SELECT payload FROM `$store` WHERE bucket='lesson' AND item=?", [$activeId])->fetchColumn() === $active,
        'blocked rollback leaves live class and installed release untouched');

    echo "plugin manager downgrade/reinstall tests passed\n";
} finally {
    if (isset($work) && is_dir($work)) {
        $remove = static function (string $path) use (&$remove): void {
            if (is_link($path) || is_file($path)) { @unlink($path); return; }
            if (!is_dir($path)) return;
            foreach (scandir($path) ?: [] as $entry) if ($entry !== '.' && $entry !== '..') $remove($path . '/' . $entry);
            @rmdir($path);
        };
        $remove($work);
    }
}
