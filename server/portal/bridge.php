<?php
// School only. Expose this script via a dedicated HTTPS endpoint, never the directory.
declare(strict_types=1);
require __DIR__.'/data.php';
require __DIR__.'/transport.php';
header('Cache-Control: no-store');
header('Content-Type: application/json');
try {
    $host = require '/etc/baci/school.php';
    $body = file_get_contents('php://input',false,null,0,2097153);
    if (strlen($body)>2097152 || !hash_equals(bridgeMac($host['key'],$body),$_SERVER['HTTP_X_BACI'] ?? '')) throw new RuntimeException();
    $req = json_decode($body,true,32,JSON_THROW_ON_ERROR);
    if (abs(time()-$req['at'])>120 || !preg_match('/^[a-f0-9]{48}$/D',$req['nonce'])) throw new RuntimeException();
    $db = $host['pdo'];
    $db->setAttribute(PDO::ATTR_ERRMODE,PDO::ERRMODE_EXCEPTION);
    require_once $host['classroom'].'/store.php';
    $store = new ClassroomStore($db,$host['store']);
    $db->exec('DELETE FROM baci_nonce WHERE expires < UNIX_TIMESTAMP()');
    $db->prepare('INSERT INTO baci_nonce VALUES (?,UNIX_TIMESTAMP()+300)')->execute([$req['nonce']]);
    if ($req['action']==='snapshot') {
        $response = exportSchool($db,$host['mapping'],$host['config']['bell_hours'] ?? []);
        $response['books'] = [];
        foreach (['textbook-map','textbook-grades',...array_map(fn($r)=>'textbook:'.$r['year_name'],$response['academic_years'])] as $bucket) {
            $response['books'][$bucket] = iterator_to_array($store->scan($bucket));
        }
    } elseif ($req['action']==='attendance') {
        $lesson = $req['data'];
        $id = $lesson['id'];
        if (!preg_match('/^[a-f0-9]{32}$/D',$id) || $lesson['phase']!=='finished' || !is_array($lesson['roster'])) throw new RuntimeException();
        $providers = array_values(array_filter(['bale','rubika','telegram'],fn($p)=>($host['config']['notify_school_'.$p] ?? false)===true));
        if (!$providers) throw new RuntimeException();
        $store->tx(static function () use ($db,$store,$id,$lesson,$providers) {
            $insert = $db->prepare('INSERT IGNORE INTO baci_received VALUES (?)');
            $insert->execute([$id]);
            if (!$insert->rowCount()) return;
            if ($store->get('lesson',$id)) throw new RuntimeException();
            $lesson['portal_received']=time();
            $store->put('lesson',$id,$lesson);
            $store->put('host-pending',$id,['providers'=>$providers]);
        });
        $response = ['accepted'=>$id];
    } else throw new RuntimeException();
    $json = json_encode($response,JSON_THROW_ON_ERROR);
    echo json_encode(['body'=>$json,'mac'=>bridgeMac($host['key'],$req['nonce'].$json)],JSON_THROW_ON_ERROR);
} catch (Throwable $e) { http_response_code(503); }
