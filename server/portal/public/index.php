<?php
declare(strict_types=1);
ini_set('display_errors','0');
// Static lesson resources must not open a DB connection or lock a session.
$route = $_GET['route'] ?? '';
if ($route==='font') {
    $weight=($_GET['weight']??'')==='700'?'Bold':'Regular';
    header('Content-Type: font/woff2');
    header('Cache-Control: public, max-age=31536000, immutable');
    readfile(dirname(__DIR__).'/fonts/Vazirmatn-FD-'.$weight.'.woff2'); exit;
}
if ($route==='asset' || $route==='pdf') {
    $room=dirname(__DIR__,3).'/school-addon/upload/online-classroom';
    if ($route==='pdf') $portal=require '/etc/baci/portal.php';
    header('X-Content-Type-Options: nosniff');
    header('Cache-Control: private, max-age=3600');
}
if ($route==='asset') {
    $name = $_GET['name'] ?? '';
    if (!preg_match('~^assets/[a-zA-Z0-9.-]+\.(js|css)$~D',$name,$m)) { http_response_code(404); exit; }
    header('Content-Type: '.($m[1]==='css'?'text/css':'application/javascript'));
    $prepared=dirname(__DIR__).'/static-529/'.basename($name);
    $path=is_file($prepared) ? $prepared : ($name==='assets/livekit-client.umd.js'
        ? (require '/etc/baci/portal.php')['private'].'/livekit-client.umd.js' : $room.'/'.$name);
    if (!is_file($path)) { http_response_code(404); exit; }
    if (($_GET['v'] ?? '')==='portal-529') header('Cache-Control: private, max-age=604800, immutable');
    header('Vary: Accept-Encoding');
    if ($path===$prepared && is_file($path.'.gz') && preg_match('/(?:^|,)\s*gzip\s*(?:,|$)/i',$_SERVER['HTTP_ACCEPT_ENCODING'] ?? '')) {
        header('Content-Encoding: gzip');
        readfile($path.'.gz'); exit;
    }
    if (function_exists('ob_gzhandler') && !ini_get('zlib.output_compression')) ob_start('ob_gzhandler');
    readfile($path);
    exit;
}
if ($route==="pdf") {
    $name=$_GET["name"] ?? "";
    if (!preg_match("~^(?:(?:cmaps|standard_fonts|wasm|iccs)/[a-zA-Z0-9_.-]+[.](?:bcmap|pfb|ttf|wasm|icc|js)|runtime/pdf(?:[.]worker)?[.]min[.]mjs)$~D",$name)) { http_response_code(404); exit; }
    $zip=new ZipArchive();
    if ($zip->open($portal["private"]."/pdf-resources.zip",ZipArchive::RDONLY)!==true || ($bytes=$zip->getFromName($name))===false) { http_response_code(404); exit; }
    header("Content-Type: ".match(pathinfo($name,PATHINFO_EXTENSION)){"js","mjs"=>"text/javascript","wasm"=>"application/wasm",default=>"application/octet-stream"});
    echo $bytes; exit;
}
require dirname(__DIR__).'/bootstrap.php';
cl_headers();
cl_config();
if ($route==="recording") { require $room."/recording-api.php"; exit; }
if ($route==='events') { require $room.'/events.php'; exit; }
// Dedicated storage: Ubuntu's global PHP cleanup otherwise removes remembered sessions.
$sessionDir=$portal['private'].'/sessions';
if (!is_dir($sessionDir) && !@mkdir($sessionDir,0700) && !is_dir($sessionDir)) {
    http_response_code(503); exit('ذخیره نشست در دسترس نیست.');
}
session_save_path($sessionDir);
ini_set('session.gc_maxlifetime','1209600');
ini_set('session.gc_probability','1');
ini_set('session.gc_divisor','1000');
session_name('__Host-baci');
session_start(['cookie_secure'=>true,'cookie_httponly'=>true,'cookie_samesite'=>'Lax','use_strict_mode'=>true,'use_only_cookies'=>true]);
if (!$snapshot) { http_response_code(503); exit('همگام‌سازی اولیه انجام نشده است.'); }
if (($_SESSION['version'] ?? null)!==$snapshot['version'] || (isset($_SESSION['until']) && $_SESSION['until']<=time())) $_SESSION=['version'=>$snapshot['version']];
$csrf = $_SESSION['csrf'] ??= bin2hex(random_bytes(32));
$GLOBALS['MTAG_PLUGIN_CONTEXT']['csrf']=$csrf;
// The classroom API performs its own year, account and CSRF checks.
if (($_GET['app'] ?? '')==='room' && in_array($route,['content','api'],true)) {
    try { [$role,$id]=cl_session_identity($_SESSION); }
    catch (ClassroomError $e) { http_response_code(401); exit; }
    if ($s->get('blocked',$role.'-'.$id)) { http_response_code(403); exit; }
    require $room.'/'.$route.'.php'; exit;
}
$year = cl_current_year($db);
$error = '';
$post = $_SERVER['REQUEST_METHOD']==='POST';
if ($post && !hash_equals($csrf,(string)($_POST['csrf'] ?? ''))) { http_response_code(403); exit('نشست منقضی شد. <a href="/">ورود دوباره</a>'); }
function home(): never { header('Location: /',true,303); exit; }
function portalCookie(string $value,int $expires): void {
    setcookie(session_name(),$value,['expires'=>$expires,'path'=>'/','secure'=>true,'httponly'=>true,'samesite'=>'Lax']);
}
if ($post && isset($_POST['logout'])) { session_destroy(); portalCookie('',1); home(); }
if ($post && $_SERVER['REQUEST_URI']==='/login' && isset($_POST['login'])) {
    $window=intdiv(time(),60);
    $address=hash('sha256',$_SERVER['REMOTE_ADDR'] ?? 'unknown');
    $attempts=$s->get('login-limit',$address);
    $count=($attempts['minute'] ?? null)===$window ? $attempts['count'] : 0;
    if ($count>=20) { http_response_code(429); exit('یک دقیقه دیگر تلاش کنید.'); }
    $s->put('login-limit',$address,['minute'=>$window,'count'=>$count+1]);
    $role = $_POST['role'] ?? '';
    if (!isset(ROLES[$role])) exit;
    $login=trim($_POST['user']);
    if ($role!=='admin') $login=baciDigits($login);
    $password=$role==='student' ? baciDigits($_POST['password']) : $_POST['password'];
    $row = cl_query($db,"SELECT id,login_hash FROM `{$role}s` WHERE login_name=?",[$login])->fetch(PDO::FETCH_ASSOC);
    if (!$row && $role==='admin') {
        $row=cl_query($db,'SELECT id,login_hash FROM admins WHERE login_name=?',[htmlspecialchars($login,ENT_QUOTES,'UTF-8')])->fetch(PDO::FETCH_ASSOC);
    }
    $valid=$row && password_verify($password,$row['login_hash']);
    if ($row && !$valid && $role==='student') {
        $proof=baciSerialProof($portal['key'],(int)$row['id'],$password);
        if ($proof!==null) foreach ($s->get('student-serial',(string)$row['id']) ?? [] as $saved) {
            if (hash_equals($saved,$proof)) { $valid=true; break; }
        }
    }
    if ($valid && cl_school_account($db,$role,(int)$row['id'],$year)) {
        $s->delete('login-limit',$address);
        if (!session_regenerate_id(true)) { http_response_code(503); exit; }
        $remember=isset($_POST['remember']);
        $until=time()+($remember ? 14*86400 : 12*3600);
        portalCookie(session_id(),$remember ? $until : 0);
        $_SESSION=['until'=>$until,'version'=>$snapshot['version'],$role.'_id'=>(int)$row['id']];
        home();
    }
    $error='اطلاعات ورود یا نقش انتخابی معتبر نیست.';
}
try { $actor=cl_school_user($db,$_SESSION,$year); } catch (ClassroomError $e) { $actor=null; }
if ($actor && $s->get('blocked',$actor['identity'])) { session_destroy(); http_response_code(403); exit('دسترسی حساب غیرفعال است.'); }
if ($actor && ($_GET['app'] ?? '')==='room') {
    $file = [''=>'index','api'=>'api','content'=>'content'][$route] ?? null;
    if (!$file) { http_response_code(404); exit; }
    $GLOBALS['MTAG_PLUGIN_CONTEXT']['asset_hashes']=array_fill_keys(['assets/classroom.js','assets/classroom-entry.js','assets/board.js','assets/room-attention.js','assets/classroom.css','assets/livekit-client.umd.js'],'portal-529');
    require $room.'/'.$file.'.php'; exit;
}
$admin = cl_is_super_admin($db,$actor);
if ($admin && $post) {
    if (isset($_POST['sync'])) {
        try {
            $identity=static fn()=>cl_query($db,"SELECT login_name,login_hash FROM admins WHERE id=? AND status=1 AND role='super_admin'",[$actor['id']])->fetch(PDO::FETCH_ASSOC);
            $before=$identity();
            syncPortal($portal,$s,$actor['id']);
            $next=$s->get('portal','snapshot');
            // Keep only the initiating administrator, with the original expiry and unchanged credentials.
            if ($before && $before===$identity() && $next && ($_SESSION['until']??0)>time()) {
                $_SESSION['version']=$next['version'];
                $_SESSION['csrf']=bin2hex(random_bytes(32));
                $_SESSION['syncNotice']=true;
            }
            home();
        }
        catch (Throwable $e) { $error='همگام‌سازی ناموفق بود. اطلاعات قبلی حفظ شد.'; }
    }
    if (isset($_POST['capacity'])) {
        $delay=cl_rec_parse_delay($_POST['recordingDelay'] ?? null);
        if ($delay===null) {
            http_response_code(422);
            $error='تنظیمات ذخیره نشد. زمان ساخت فیلم باید عدد صحیح بین ۱ و ۷۲۰ دقیقه باشد.';
            require dirname(__DIR__).'/dashboard.php'; exit;
        }
        $_SESSION['delaySaved']=true;
        $s->put('portal','settings',['recording_delay_minutes'=>$delay,'repeat_bells'=>isset($_POST['repeatBells']),'weekly_bells'=>isset($_POST['weeklyBells']),'manual_bells'=>isset($_POST['manualBells']),'camera_share'=>isset($_POST['webcam']),'max_participants'=>max(4,min(220,(int)$_POST['capacity'])),
            'notice_present'=>isset($_POST['notice_present']),'notice_absent'=>isset($_POST['notice_absent']),
            'attendance_min_minutes'=>cl_attendance_minimum($_POST)]); home();
    }
    if (preg_match('/^(student|teacher)-[1-9][0-9]*$/D',$_POST['toggle'] ?? '')) {
        $id=$_POST['toggle'];
        if ($s->get('blocked',$id)) $s->delete('blocked',$id); else $s->put('blocked',$id,['at'=>time()]);
        home();
    }
}
require dirname(__DIR__).'/dashboard.php';
