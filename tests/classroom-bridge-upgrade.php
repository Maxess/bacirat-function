<?php
declare(strict_types=1);
function ensureBridge(bool $valid):void {if (!$valid) throw new RuntimeException('Bridge migration failed');}
$work=sys_get_temp_dir().'/bridge-test-'.bin2hex(random_bytes(6));
$root=$work.'/public_html';
mkdir($root.'/plugins',0755,true);
mkdir($root.'/includes');
copy(__DIR__.'/../plugin-manager/plugins/school-plugins.php',$root.'/plugins/school-plugins.php');
copy(__DIR__.'/../school-addon/upload/online-classroom/calendar.php',$root.'/includes/classroom-calendar.php');
require $root.'/plugins/school-plugins.php';
try {
    $_SERVER['DOCUMENT_ROOT']=$root;
    $_SERVER['HTTP_HOST']='school.example.org';
    $_SERVER['HTTPS']='on';
    $_SERVER['SCRIPT_NAME']='/school-classroom-settings.php';
    $_SESSION=['admin_id'=>1];
    foreach (['https://class.siteadress.ir','class.siteadress.ir',"\u{200F}HTTPS://CLASS.siteadress.ir/\u{00A0}"] as $address) {
        ensureBridge(mpm_portal_origin($address,'https://siteadress.ir')==='https://class.siteadress.ir');
    }
    foreach (['siteadress.ir','http://class.siteadress.ir','class.siteadress.ir/path','user@class.siteadress.ir','',null] as $invalid) {
        try { mpm_portal_origin($invalid,'https://siteadress.ir'); ensureBridge(false); } catch (MpmNotice $e) {}
    }
    $db=new PDO('sqlite::memory:');
    $origin=mpm_origin();
    $site=mpm_initialize($db,$origin,$work.'/private');
    $dir=$site['private_dir'];
    $slug='school-classroom';
    $packages=__DIR__.'/../artifacts/school-classroom-plugin-v';
    mpm_install($db,$dir,$packages.'0.4.44.zip');
    $row=mpm_row($db,$slug);
    mpm_write_settings($db,$dir,$row,['bell_hours'=>['1'=>['start'=>'08:00']]]);
    $table=mpm_data_table($slug);
    $ledger=mpm_check_store($db,$row);
    $db->exec("UPDATE `$table` SET runtime='retired-vps' WHERE id=1");
    $db->exec("INSERT INTO `$ledger` (bucket,item,payload) VALUES ('active','99','{}')");
    try { mpm_install($db,$dir,$packages.'0.4.44.zip'); ensureBridge(false); }
    catch (MpmNotice $e) { ensureBridge(str_contains($e->getMessage(),'نشانگر')); }
    ensureBridge(mpm_install($db,$dir,$packages.'0.5.0.zip'));
    ensureBridge(mpm_install($db,$dir,$packages.'0.5.1.zip'));
    ensureBridge(mpm_install($db,$dir,$packages.'0.5.2.zip'));
    ensureBridge(mpm_install($db,$dir,$packages.'0.5.3.zip'));
    ensureBridge(mpm_install($db,$dir,$packages.'0.5.4.zip'));
    ensureBridge(mpm_row($db,$slug)['owner']===$row['owner']);
    $_POST=['slug'=>$slug,'csrf'=>'test','action'=>'bridge-save','portal_origin'=>'https://class.example.org'];
    foreach (MPM_BRIDGE_TABLES as $table=>$label) $_POST['mapping'][$table]=['login_name'=>'username','login_hash'=>'password'];
    mpm_post($db,$site,$origin,'test');
    $settings=mpm_settings($db,$dir,mpm_row($db,$slug));
    ensureBridge(strlen($settings['bridge_key'])===64 && $settings['bell_hours'][1]['start']==='08:00');
    ob_start();
    mpm_render_settings($db,$site,'test','');
    $disabled=ob_get_clean();
    ensureBridge(str_contains($disabled,'value="enable"') && !str_contains($disabled,'تلاش دوباره برای بستن'));
    $_POST['action']='enable';
    mpm_post($db,$site,$origin,'test');
    ob_start();
    mpm_render_settings($db,$site,'test','');
    $html=ob_get_clean();
    ensureBridge(str_contains($html,'plugins/class-bridge.php') && !str_contains($html,$settings['bridge_key']) && !str_contains($html,'route=events'));
    ensureBridge(mpm_owned_row($db,$row)['runtime']==='retired-vps');
    ensureBridge(mpm_store_json_row($db,$ledger,'active','99')['exists']);
    mpm_dispatch($db,$site,$slug,'job',PHP_SAPI==='cli'?'cli':'after-response');
    echo "PASS manager 0.4.44 -> 0.5.0 -> 0.5.1 -> 0.5.2 -> 0.5.3 -> 0.5.4, encrypted settings, existing ledger, activation and job\n";
} finally {mpm_remove_tree($work);}
