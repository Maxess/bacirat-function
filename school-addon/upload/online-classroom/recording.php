<?php
declare(strict_types=1);

// Job mutations hold the class lock (or the exclusive plugin lifecycle lock).
// The separate recorder lock serializes admission and registration of the one VPS worker.
const CL_REC_PROTOCOL = 2;
const CL_REC_RELEASE = '0.4.23';
const CL_REC_RETENTION = 86400;
// The job/lease protocol stays at 2. Only discovery and admission negotiate the paged format.
const CL_REC_PAGED_PLAN = 3;
const CL_REC_PAGE = 128;
const CL_REC_DELAY = 180; // Minutes after confirmed closure, not the timetable deadline.
// Once a teacher has pressed record, the bell's clock must not be what destroys the film. A bell
// that runs into its deadline, or is closed by the outage path, still hands its film over.
const CL_REC_LATE_CLOSE = 900;  // Close is still accepted this long after the bell's deadline.
const CL_REC_SETTLE = 900;      // A running capture may be sealed this long after its deadline.
const CL_REC_FAULT_TRIES = 6;   // A render that keeps failing is not retried for ever.
// Backoff grows from 20 s to a ceiling, so a renderer that is down for ten minutes still has
// attempts left when it comes back. The knobs are here because tests pin the schedule.
const CL_REC_BACKOFF_BASE = 20;
const CL_REC_BACKOFF_CAP = 600;

function cl_rec_parse_delay(mixed $input): ?int
{
    if (!is_string($input)) return null;
    $value = strtr(trim($input), ['۰'=>'0','۱'=>'1','۲'=>'2','۳'=>'3','۴'=>'4','۵'=>'5','۶'=>'6','۷'=>'7','۸'=>'8','۹'=>'9',
        '٠'=>'0','١'=>'1','٢'=>'2','٣'=>'3','٤'=>'4','٥'=>'5','٦'=>'6','٧'=>'7','٨'=>'8','٩'=>'9']);
    return preg_match('/^[0-9]{1,3}$/D',$value) && (int)$value >= 1 && (int)$value <= 720 ? (int)$value : null;
}

function cl_rec_delay(array $cfg): int
{
    $value = $cfg['recording_delay_minutes'] ?? null;
    return is_int($value) && $value >= 1 && $value <= 720 ? $value : CL_REC_DELAY;
}

/** When the next automatic attempt may run: 20 s, then doubling, capped at ten minutes. */
function cl_rec_backoff(int $tries): int
{
    return min(CL_REC_BACKOFF_CAP, CL_REC_BACKOFF_BASE * (2 ** max(0, min(10, $tries - 1))));
}
const CL_REC_MAX_PARTS = 48; // Must match the recorder's safety rail, not a per-class budget.
const CL_REC_PROVIDERS = ['bale'=>'بله', 'rubika'=>'روبیکا', 'telegram'=>'تلگرام'];
const CL_REC_CONTROL_NOTICE = [
    'retry-capture'=>'ضبط از همین فیلم ادامه می‌یابد؛ بخش‌های قبلی حفظ شد.',
    'retry-render'=>'ساخت فیلم دوباره در صف قرار گرفت.',
    'retry-send'=>'ارسال دوباره در صف قرار گرفت.',
    'stop-capture'=>'ضبط تمام شد و کلاس بسته شد؛ فیلم در صف ساخت و ارسال ماند.',
    'drop-film'=>'فیلم کنار گذاشته شد؛ چیزی ساخته یا ارسال نمی‌شود.',
    'drop-send'=>'ارسال این فیلم لغو شد.',
    'confirm-film'=>'برای حذف دائم فیلم، یک بار دیگر روی دکمهٔ تأیید بزن.',
    'confirm-send'=>'برای لغو ارسال، یک بار دیگر روی دکمهٔ تأیید بزن.',
];

function cl_rec_enabled(array $cfg): bool
{
    return ($cfg['record_lessons'] ?? null) === true
        && is_string($cfg['recording_secret'] ?? null) && preg_match('/^[A-Za-z0-9_-]{32,128}$/D', $cfg['recording_secret'])
        && !hash_equals((string)($cfg['api_secret'] ?? ''), $cfg['recording_secret']);
}

function cl_rec_id(mixed $value): bool
{
    return is_string($value) && preg_match('/^[a-f0-9]{32}$/D', $value);
}

function cl_rec_chat(string $provider, string $chat): bool
{
    return isset(CL_REC_PROVIDERS[$provider]) && (bool)preg_match($provider === 'rubika'
        ? '/^[A-Za-z0-9_-]{2,64}$/D' : '/^-?[1-9][0-9]{0,19}$/D', $chat);
}

function cl_rec_bot(string $provider): ?array
{
    $adapter = cl_manager_context()['recording_bot'] ?? null;
    return is_callable($adapter) && isset(CL_REC_PROVIDERS[$provider]) ? $adapter($provider) : null;
}

function cl_rec_inventory(PDO $db, string $provider, ?string $chat = null): array
{
    if (!empty(cl_manager_context()['portal'])) return portalInventory(cl_store(),$provider,$chat);
    // Older Rubika updates don't include chat_type, so Baci can store a group GUID as 'private'.
    // These are candidates only. Never authorize a destination from a webhook row alone.
    try {
        return cl_query($db, "SELECT chat_id,title FROM bot_chats WHERE platform=? AND status='member'
            AND (chat_type IN ('group','supergroup') OR (platform='rubika' AND chat_id LIKE 'g0%'))"
            . ($chat === null ? ' ORDER BY title,chat_id' : ' AND chat_id=?'), $chat === null ? [$provider] : [$provider, $chat])->fetchAll(PDO::FETCH_ASSOC);
    } catch (PDOException $error) {
        if (in_array((string)$error->getCode(), ['42S02','HY000'], true)) return []; // No bot inventory yet.
        throw $error;
    }
}

function cl_rec_provider_request(string $url, array $data): array
{
    $raw = '';
    $curl = curl_init($url);
    curl_setopt_array($curl, [CURLOPT_POST=>true, CURLOPT_POSTFIELDS=>json_encode((object)$data, JSON_THROW_ON_ERROR),
        CURLOPT_HTTPHEADER=>['Content-Type: application/json'], CURLOPT_PROTOCOLS=>CURLPROTO_HTTPS, CURLOPT_FOLLOWLOCATION=>false,
        CURLOPT_CONNECTTIMEOUT_MS=>1800, CURLOPT_TIMEOUT_MS=>3500, CURLOPT_WRITEFUNCTION=>static function ($unused, $bytes) use (&$raw) {
            if (strlen($raw) + strlen($bytes) > 131072) return 0;
            $raw .= $bytes;
            return strlen($bytes);
        }]);
    $ok = curl_exec($curl);
    $code = curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
    // Never include provider responses, URLs or tokens in an error.
    $reply = $ok && $code === 200 ? json_decode($raw, true, 24, JSON_BIGINT_AS_STRING) : null;
    if (!is_array($reply)) throw new ClassroomError(502, 'پیام‌رسان ارتباط ربات با این گروه را تأیید نکرد.');
    return $reply;
}

function cl_rec_scalar_id(mixed $value): string
{
    return is_string($value) || is_int($value) ? (string)$value : '';
}

function cl_rec_verify_group(string $provider, array $bot, string $id, ?callable $request = null): string
{
    $request ??= 'cl_rec_provider_request';
    $reply = $request($bot['prefix'] . 'getChat', ['chat_id'=>$id]);
    $info = ($reply['ok'] ?? null) === true ? ($reply['result'] ?? null) : null;
    if ($provider === 'rubika') $info = ($reply['status'] ?? null) === 'OK' ? ($reply['data']['chat'] ?? null) : null;
    $type = is_array($info) ? ($info[$provider === 'rubika' ? 'chat_type' : 'type'] ?? '') : '';
    if (!is_string($type) || !in_array(strtolower($type), ['group','supergroup'], true)
        || cl_rec_scalar_id($info[$provider === 'rubika' ? 'chat_id' : 'id'] ?? null) !== $id) {
        throw new ClassroomError(409, 'نشانی گروه یا دسترسی ربات به آن تأیید نشد.');
    }
    // Telegram supports checking the bot itself even as an ordinary member. Bale documents
    // getChatMember as admin-only; Rubika has no equivalent. Neither is an admin prerequisite.
    if ($provider === 'telegram') {
        $self = $request($bot['prefix'] . 'getMe', []);
        $user = ($self['ok'] ?? null) === true ? cl_rec_scalar_id($self['result']['id'] ?? null) : '';
        if (!preg_match('/^[1-9][0-9]{0,19}$/D', $user)) throw new ClassroomError(409, 'هویت ربات تأیید نشد.');
        $member = $request($bot['prefix'] . 'getChatMember', ['chat_id'=>$id,'user_id'=>$user]);
        $record = ($member['ok'] ?? null) === true ? ($member['result'] ?? []) : [];
        $role = $record['status'] ?? null;
        if (cl_rec_scalar_id($record['user']['id'] ?? null) !== $user || (!in_array($role, ['member','administrator','creator'], true)
            && !($role === 'restricted' && ($record['is_member'] ?? null) === true))) {
            throw new ClassroomError(409, 'عضویت ربات در این گروه تأیید نشد.');
        }
    }
    return cl_safe_label(is_string($info['title'] ?? null) ? $info['title'] : '', 120) ?: $id;
}

function cl_rec_link_key(array $class): string
{
    return $class['year'] . ':' . $class['id'];
}

function cl_rec_link(ClassroomStore $s, array $class): ?array
{
    $link = $s->get('record-links', cl_rec_link_key($class));
    return ($link['class_key'] ?? null) === $class['key'] ? $link : null;
}

function cl_rec_set_link(ClassroomStore $s, array $cfg, array $class, string $choice, ?callable $request = null): void
{
    $link = null;
    if ($choice !== '') {
        [$provider,$id] = array_pad(explode(':', $choice, 2), 2, '');
        if (!cl_rec_chat($provider, $id) || !cl_rec_inventory($s->db, $provider, $id) || !($bot = cl_rec_bot($provider))) {
            throw new ClassroomError(409, 'یکی از گروه‌های ثبت‌شدهٔ ربات‌های همین مدرسه را انتخاب کن.');
        }
        $link = ['provider'=>$provider,'chat'=>$id,'title'=>cl_rec_verify_group($provider, $bot, $id, $request),
            'bot'=>$bot['revision'],'class_key'=>$class['key'],'rev'=>bin2hex(random_bytes(16))];
    }
    cl_class_lock($s, $cfg, $class['id'], static function () use ($s, $class, $link) {
        $year = cl_current_year($s->db);
        if ($class !== (cl_classes($s->db, $year)[$class['id']] ?? null)) throw new ClassroomError(409, 'کلاس یا سال جاری تغییر کرده است.');
        if ($link !== null && ((!cl_rec_inventory($s->db, $link['provider'], $link['chat']))
            || (cl_rec_bot($link['provider'])['revision'] ?? null) !== $link['bot'])) {
            throw new ClassroomError(409, 'ربات یا فهرست گروه‌ها تغییر کرده است؛ دوباره بررسی کن.');
        }
        foreach (cl_rec_pending($s) as $job) {
            if ($job['class'] === $class['id'] && ($job['flight']['until'] ?? 0) > time()) {
                throw new ClassroomError(409, 'یک بخش در حال ارسال است؛ پس از مشخص‌شدن نتیجه، گروه را تغییر بده.');
            }
        }
        if ($link === null) $s->delete('record-links', cl_rec_link_key($class));
        else {
            $previous = cl_rec_link($s, $class);
            $fields = array_flip(['provider','chat','title','bot','class_key']);
            if (!$previous || array_intersect_key($previous, $fields) !== array_intersect_key($link, $fields)) {
                $s->put('record-links', cl_rec_link_key($class), $link);
            }
        }
    });
}

function cl_rec_operator(array $lesson, array $actor): bool
{
    // cl_school_user only marks active admins with classroom access as office=admin.
    return match ($actor['role'] ?? null) {
        'admin' => ($actor['office'] ?? null) === 'admin',
        'teacher' => $actor['id'] === $lesson['teacher'],
        default => false,
    };
}

function cl_rec_health(ClassroomStore $s, array $cfg, int $now): bool
{
    $beat = $s->get('record-worker', 'heartbeat');
    return cl_rec_enabled($cfg) && ($beat['protocol'] ?? null) === CL_REC_PROTOCOL
        && ($beat['available'] ?? false) === true && ($beat['at'] ?? 0) >= $now - 18;
}

function cl_rec_pending_page(ClassroomStore $s, string $cursor = '', int $limit = CL_REC_PAGE): array
{
    return $s->linkedRows('record-pending', 'recording', $limit, $cursor);
}

function cl_rec_pending(ClassroomStore $s, ?array $first = null): Generator
{
    $rows = $first ?? cl_rec_pending_page($s);
    while ($rows) {
        foreach ($rows as $id=>$job) if (($job['id'] ?? null) === $id) yield $id=>$job;
        if (count($rows) < CL_REC_PAGE) break;
        $rows = cl_rec_pending_page($s, (string)array_key_last($rows));
    }
}

function cl_rec_terminal(ClassroomStore $s, array $job, string $state, string $reason = ''): void
{
    $write = static function () use ($s, $job, $state, $reason) {
        $s->put('recording', $job['id'], array_replace($job, ['state'=>$state,'reason'=>$reason,'live'=>false]));
        $s->delete('record-pending', $job['id']);
        if (($s->get('record-slot', 'current')['id'] ?? null) === $job['id']) $s->delete('record-slot', 'current');
    };
    if ($s->db->inTransaction()) $write();
    else $s->tx($write);
}

function cl_rec_history(array $class): string
{
    return 'record-list:' . cl_rec_link_key($class);
}

function cl_rec_title(ClassroomStore $s, array $lesson): array
{
    return ['school'=>cl_school_name($s->db), 'subject'=>cl_safe_label($lesson['subject'] ?? '', 100)];
}

function cl_rec_start(ClassroomStore $s, array $cfg, array $class, array $lesson, array $actor, int $now): array
{
    if (!cl_rec_enabled($cfg) || !cl_rec_operator($lesson, $actor)) {
        throw new ClassroomError(403, 'شروع ضبط فقط برای دبیر همین زنگ، دبیرِ آغازکنندهٔ آزمایش یا مدیر مجاز امکان‌پذیر است.');
    }
    $friday = cl_is_friday_test($lesson);
    // The grant can cover all Friday, but the Recorder's input/retention budgets cannot.
    $deadline = $friday ? min($lesson['deadline'], $now + CL_MAX_LESSON_SECONDS) : $lesson['deadline'];
    if (cl_lesson_expired($cfg, $lesson, $now) || $now + 5 >= $deadline) throw new ClassroomError(409, 'برای شروع ضبط زمان کافی باقی نمانده است.');
    if ($deadline - $now > CL_MAX_LESSON_SECONDS) throw new ClassroomError(409, 'ضبط برای زنگِ حداکثر دو ساعته است.');
    if (isset($lesson['recorder'])) {
        // A dropped or otherwise dead film is not a reason to deny the class a second one. The row
        // itself is kept for the record; only the pointer on the bell is cleared.
        $previous = $s->get('recording', $lesson['id']);
        if (($previous['state'] ?? null) === 'recording') return cl_rec_status($s, $cfg, $lesson, $actor);
        if (in_array($previous['state'] ?? null, ['discarded','failed','delivered'], true)) {
            unset($lesson['recorder'], $lesson['recording_consent']);
            $s->put('lesson', $lesson['id'], $lesson);
            $lesson = $s->get('lesson', $lesson['id']);
        } else {
            return cl_rec_status($s, $cfg, $lesson, $actor);
        }
    }
    $link = cl_rec_link($s, $class);
    if (!$link || (cl_rec_bot($link['provider'])['revision'] ?? null) !== $link['bot']
        || !cl_rec_inventory($s->db, $link['provider'], $link['chat'])) {
        throw new ClassroomError(409, 'مدیر مدرسه باید برای این کلاس یک گروه معتبر پیام‌رسان ثبت کند.');
    }
    cl_room_lock($s->db, $cfg['room_prefix'] . ':recorder', static function () use ($s, $cfg, $class, $lesson, $link, $now, $deadline, $friday) {
        $beat = $s->get('record-worker', 'heartbeat');
        if (($beat['protocol'] ?? null) !== CL_REC_PROTOCOL || ($beat['at'] ?? 0) < $now - 18) {
            throw new ClassroomError(503, 'سرویس ضبط VPS آماده نیست. مدیر مدرسه وضعیت سرویس را بررسی کند.');
        }
        if (($beat['plan_format'] ?? null) !== CL_REC_PAGED_PLAN) {
            throw new ClassroomError(503, 'برای شروع ضبط تازه، Recorder روی VPS را هم به نسخهٔ هماهنگ به‌روزرسانی کنید.');
        }
        if (($beat['capture_space'] ?? null) === false) {
            throw new ClassroomError(503, 'فضای موقت VPS برای شروع ضبط تازه کافی نیست.');
        }
        if (($beat['available'] ?? false) !== true) throw new ClassroomError(503, 'سرویس ضبط VPS آماده نیست. مدیر مدرسه وضعیت سرویس را بررسی کند.');
        // Pin the displayed names once so every part and reconnect of this recording agrees.
        $title = cl_rec_title($s, $lesson);
        $worker = $beat['worker'];
        $s->tx(static function () use ($s, $class, $lesson, $link, $now, $title, $worker, $deadline, $friday) {
            $id = $lesson['id'];
            $s->put('recording', $id, ['id'=>$id,'class'=>$lesson['class_id'],'year'=>$lesson['year'], 'target'=>$link,
                'teacher'=>$lesson['teacher'],'title'=>$title,'begin'=>$now + 5, 'deadline'=>$deadline,'expires'=>$deadline + CL_REC_RETENTION,
                'state'=>'recording','live'=>false,'sent'=>0,'total'=>0,'worker'=>$worker,'protocol'=>CL_REC_PROTOCOL,
                'plan_format'=>CL_REC_PAGED_PLAN,'started_at'=>$now]
                + ($friday ? ['friday'=>true] : []));
            $s->put('lesson', $id, $lesson + ['recorder'=>'recorder-' . $id]);
            $s->put('record-pending', $id, ['id'=>$id]);
            $s->put(cl_rec_history($class), sprintf('%012d:%s', $now, $id), ['id'=>$id]);
        });
    });
    return cl_rec_status($s, $cfg, $s->get('lesson', $lesson['id']), $actor);
}

function cl_rec_source_prefs(array $job, array $lesson): array
{
    $epoch = cl_epoch($lesson);
    return isset($job['source_prefs']['epoch']) && $job['source_prefs']['epoch'] === $epoch
        ? $job['source_prefs'] : ['epoch'=>$epoch];
}

function cl_rec_camera_eligible(array $cfg, array $lesson, array $choice): bool
{
    $id = $choice['identity'];
    return cl_media_identity($id) && cl_sid($choice['sid']) && cl_sid($choice['track']) && str_starts_with($choice['track'], 'TR_')
        && ($lesson['seen'][$id] ?? null) === $choice['sid'] && cl_webcam_codec($cfg, $lesson, $id) !== null
        && cl_access_enabled($lesson, 'camera', $id);
}

function cl_rec_camera_published(array $lesson, array $choice, callable $rpc): bool
{
    // Only an explicit selection queries the SFU. Board/worker polling stays unchanged.
    $room = $lesson['room'];
    $peers = cl_live_media_peers($rpc('ListParticipants', $room, ['room'=>$room]), $lesson['recorder']);
    $peer = $peers[$choice['identity']] ?? [];
    if (($peer['sid'] ?? null) !== $choice['sid'] || !is_array($peer['tracks'] ?? null)) return false;
    foreach ($peer['tracks'] as $track) {
        if (is_array($track) && ($track['sid'] ?? null) === $choice['track']
            && cl_track_source($track['source'] ?? null) === 'CAMERA' && ($track['muted'] ?? false) === false) return true;
    }
    return false;
}

function cl_rec_layout(array $cfg, array $job, array $lesson, bool $worker = false): array
{
    $prefs = cl_rec_source_prefs($job, $lesson);
    $owner = cl_screen_state($cfg, $lesson);
    $screen = $prefs['screen'] ?? null;
    $camera = $prefs['camera'] ?? null;
    $screen = $screen && $screen['owner'] === $owner ? $screen['track'] : null;
    $camera = ($job['camera_layout'] ?? false) === true && $camera && cl_rec_camera_eligible($cfg, $lesson, $camera) ? $camera : null;
    // The board is the default source. It is only hidden when the operator explicitly turned it
    // off AND another live source (teacher screen or webcam) is actually feeding the film.
    // With no other source the board is always shown, so a class is never recorded as a blank
    // "board is ready" placeholder.
    $explicitOff = array_key_exists('board', $prefs) && $prefs['board'] === false;
    $hasOther = $screen !== null || $camera !== null;
    $board = !$explicitOff || !$hasOther;
    return ['board'=>$board, 'screen'=>$screen]
        + (($job['camera_layout'] ?? false) === true ? ['camera'=>$camera] : [])
        + ($worker ? ['screenOwner'=>$owner] : []);
}

// Called only with a confirmed participant, a checked transport and the class lock held.
function cl_rec_set_source(ClassroomStore $s, array $cfg, array $lesson, array $actor, array $body, int $now, ?callable $rpc = null): array
{
    cl_require_board_control($lesson, $actor, $body, $now);
    $job = isset($lesson['recorder']) ? $s->get('recording', $lesson['id']) : null;
    if (!cl_rec_enabled($cfg) || ($job['state'] ?? null) !== 'recording' || $job['deadline'] <= $now
        || ($job['layout_capable'] ?? false) !== true) {
        throw new ClassroomError(409, 'کنترل نمای فیلم فقط در ضبط فعال و با نسخهٔ سازگار در دسترس است.');
    }
    $source = $body['source'] ?? null;
    $enabled = $body['enabled'] ?? null;
    if (!in_array($source, ['board','screen','camera'], true) || !is_bool($enabled)) {
        throw new ClassroomError(400, 'منبع یا وضعیت نمایش در ضبط معتبر نیست.');
    }
    $prefs = cl_rec_source_prefs($job, $lesson);
    if ($source === 'board') $prefs['board'] = $enabled;
    elseif ($source === 'screen') {
        $owner = cl_screen_state($cfg, $lesson);
        $track = $body['track'] ?? null;
        if (!$owner || $owner['sid'] !== ($body['publisherSid'] ?? null) || !cl_sid($track) || !str_starts_with($track, 'TR_')) {
            throw new ClassroomError(409, 'صفحهٔ اشتراکی عوض شده است؛ نمای کلاس را دوباره بررسی کن.');
        }
        // A new publication (even by the same account) must not inherit a prior click.
        // The recorder compares this SID to its actual subscribed LiveKit screen track.
        $choice = ['owner'=>$owner,'track'=>$track];
        if ($enabled) $prefs['screen'] = $choice;
        elseif (($prefs['screen'] ?? null) === $choice) unset($prefs['screen']);
    } else {
        if (($job['camera_layout'] ?? false) !== true) {
            throw new ClassroomError(409, 'نسخهٔ سازندهٔ فیلم از نمایش بزرگ وب‌کم پشتیبانی نمی‌کند.');
        }
        $choice = ['identity'=>$body['identity'] ?? null,'sid'=>$body['publisherSid'] ?? null,'track'=>$body['track'] ?? null];
        if ($enabled) {
            if (!$rpc || !cl_rec_camera_eligible($cfg, $lesson, $choice) || !cl_rec_camera_published($lesson, $choice, $rpc)) {
                throw new ClassroomError(409, 'وب‌کم خاموش شده، عوض شده یا مجاز نیست؛ دوباره بررسی کن.');
            }
            $prefs['camera'] = $choice;
        } elseif (($prefs['camera'] ?? null) === $choice) unset($prefs['camera']);
    }
    $job['source_prefs'] = $prefs;
    $s->put('recording', $job['id'], $job);
    return ['archive'=>cl_rec_layout($cfg, $job, $lesson)];
}

function cl_rec_status(ClassroomStore $s, array $cfg, array $lesson, array $actor, bool $archiveControl = false): array
{
    $job = isset($lesson['recorder']) ? $s->get('recording', $lesson['id']) : null;
    $on = ($job['state'] ?? null) === 'recording' && $lesson['phase'] !== 'closing';
    $staff = cl_is_staff($actor);
    $operator = cl_rec_operator($lesson, $actor);
    $out = $on ? ['notice'=>($job['live'] ?? false) && $lesson['phase'] === 'live' ? 'live' : 'preparing'] : [];
    if ($staff && $job) $out += ['id'=>$job['id'],'confirm'=>$on,'state'=>$job['state'], 'canSend'=>$operator,
        'group'=>$job['target']['title'],'messenger'=>CL_REC_PROVIDERS[$job['target']['provider']], 'delayMinutes'=>cl_rec_delay($cfg)];
    if ($archiveControl && $on && cl_rec_enabled($cfg) && ($job['layout_capable'] ?? false) === true) {
        $out['archive'] = cl_rec_layout($cfg, $job, $lesson);
    }
    if ($staff && ($job['state'] ?? null) === 'discarded' && ($job['reason'] ?? '') !== '') $out['notice'] = 'stopped';
    if (!$job && $operator && cl_rec_enabled($cfg)) $out['start'] = true;
    return ['recording'=>$out ?: null];
}

/** Save consent before attempting room retirement, but never deliver before the existing close commits. */
function cl_rec_close_choice(ClassroomStore $s, array $cfg, array $lesson, array $actor, array $body, int $now): ?string
{
    $job = isset($lesson['recorder']) ? $s->get('recording', $lesson['id']) : null;
    if (($job['state'] ?? null) !== 'recording') return null;
    if ($lesson['phase'] === 'closing') return ($lesson['recording_consent'] ?? false) ? 'queued' : 'discarded';
    if (($body['recording'] ?? null) !== $job['id'] || !is_bool($body['sendRecording'] ?? null)) {
        throw new ClassroomError(409, 'برای بستن کلاس، تکلیف ارسال فیلم را با «بله» یا «خیر» مشخص کن.');
    }
    if ($body['sendRecording'] && !cl_rec_operator($lesson, $actor)) throw new ClassroomError(403, 'فقط دبیر همین زنگ یا مدیر مجاز می‌تواند ارسال فیلم را تأیید کند.');
    // The bell's own deadline is a timetable fact, not a verdict on the film. A teacher who runs
    // over by a minute used to lose the whole class here; a close is still accepted for a while
    // after the deadline, and the film is queued whether it was whole or only half done.
    if ($now > $job['deadline'] + CL_REC_LATE_CLOSE) {
        throw new ClassroomError(409, 'این زنگ خیلی وقت است که تمام شده؛ از صفحهٔ ضبط‌ها وضعیت فیلم را ببین.');
    }
    // Check the bound destination both now and when dispatching each part. No automatic rerouting.
    return $body['sendRecording'] && cl_rec_enabled($cfg) && cl_rec_destination($s, $job) !== null ? 'queued' : 'discarded';
}

function cl_rec_caption(array $lesson): string
{
    $title = cl_is_friday_test($lesson) ? 'فیلم ' . CL_FRIDAY_TITLE . ' · ' . $lesson['class_name']
        : 'فیلم کلاس ' . $lesson['class_name'] . ' · ' . $lesson['subject'];
    return cl_safe_label($title . ' · ' . cl_display_day($lesson['date']), 180);
}

function cl_rec_closed_caption(ClassroomStore $s, array $job): ?string
{
    if (!isset($job['closed_at'])) return null;
    // Practice sessions and settled bells pin the caption at closure, because their lesson row may
    // no longer be the one that made the film. A pinned caption is always authoritative.
    if (($job['friday'] ?? false) === true || isset($job['caption'])) return $job['caption'] ?? null;
    $lesson = $s->get('lesson', $job['id']);
    return ($lesson['phase'] ?? null) === 'finished' ? cl_rec_caption($lesson) : null;
}

function cl_rec_finish(ClassroomStore $s, array $cfg, array $lesson, int $now): void
{
    if (!isset($lesson['recorder']) || !($job = $s->get('recording', $lesson['id'])) || $job['state'] !== 'recording') return;
    // The film belongs to the film. Consent is what the teacher asked for on the close dialog, and
    // it is written just before this runs; the other conditions are sanity checks that can only be
    // false in states where the recording never really began. Once parts are on disk the teacher's
    // consent alone decides, so a late setting change or a hiccup at close cannot erase a class.
    // The deadline is deliberately absent from this test: running past the bell does not unrecord
    // the lesson, and the teacher's own decision is what hands the film to the bot.
    $captured = cl_rec_resume($job);
    // Pressing record is itself the teacher's decision that this class should become a film. A
    // close that says "no" drops it on purpose; an expired bell, an abandoned bell or a close that
    // never arrived is not a decision at all, and used to erase the hour. Once a film exists on
    // disk it is kept and sent, which is the single promise this whole feature makes.
    $wanted = ($lesson['recording_consent'] ?? null);
    // A practice is a test run: it may only ever become a film when the teacher explicitly said so
    // on its close dialog. A real bell is the opposite - pressing record was the decision, and a
    // close that never asked permission (expiry, abandon, lost request) must not undo it.
    if (cl_is_friday_test($lesson)) $wanted = $wanted === true;
    if (($wanted !== false && cl_rec_enabled($cfg)
            && ($job['protocol'] ?? null) === CL_REC_PROTOCOL && ($captured || ($lesson['started'] ?? null) !== null))) {
        // Pin the setting at successful close. A later setting change affects only later closures.
        $s->put('recording', $job['id'], array_replace($job, ['state'=>'queued','live'=>false,
            'closed_at'=>$now,'not_before'=>$now + 60 * cl_rec_delay($cfg),
            'expires'=>max((int)($job['expires'] ?? 0), $now + CL_REC_RETENTION)]
            + (cl_is_friday_test($lesson) ? ['caption'=>cl_rec_caption($lesson),'consented_at'=>$now] : [])));
    } elseif ($captured && $wanted !== false) {
        // Recording was enabled and a film exists, but the job could not be queued the ordinary way
        // (an old protocol, a settings change at the wrong moment). Keep it for a person.
        cl_rec_settle($s, $cfg, $job, $lesson, $now);
        if (($settled = $s->get('recording', $job['id'])) !== null) {
            $s->put('recording', $job['id'], array_replace($settled, ['settled_by'=>'outage']));
        }
    } else cl_rec_terminal($s, $job, 'discarded');
}

function cl_rec_destination(ClassroomStore $s, array $job): ?array
{
    try { $year = cl_current_year($s->db); } catch (ClassroomError $error) { return null; }
    $class = $year === $job['year'] ? (cl_classes($s->db, $year)[$job['class']] ?? null) : null;
    $link = $class ? cl_rec_link($s, $class) : null;
    if ($link === null || $link !== $job['target'] || !cl_rec_inventory($s->db, $link['provider'], $link['chat'])) return null;
    $bot = cl_rec_bot($link['provider']);
    return ($bot['revision'] ?? null) === $link['bot'] ? $bot : null;
}

/**
 * True when this job already has film on disk. The recorder must then keep writing the same
 * generation instead of cutting: a disconnect is not a new film, only the abandon is.
 */
function cl_rec_resume(array $job): bool
{
    // `parts` is a contract the worker now reports, but a film can also exist on disk before any
    // part is known: the capture is live, or the teacher asked for it and the bell has started.
    // `resume_from_disk` is set by a manual continuation, and covers the bell whose capture was
    // interrupted before the server had ever been told a single part existed.
    return ($job['parts'] ?? 0) > 0 || ($job['live'] ?? false) === true
        || ($job['resume_from_disk'] ?? false) === true || ($job['started_at'] ?? null) !== null;
}

/**
 * Hand the film of a bell to the queue. This never asks whether the capture stage "failed":
 * a teacher who pressed record has spent an hour in front of the class, and whatever reached the
 * disk is that hour. Only an unrecorded bell - record never pressed - has nothing to hand over.
 */
function cl_rec_settle(ClassroomStore $s, array $cfg, array $job, array $lesson, int $now): bool
{
    // A deliberate drop is the one thing settlement must never undo: the teacher decided the film
    // is not wanted. A disabled plugin or an incompatible old job is not ours to keep either.
    if (in_array($job['reason'] ?? '', ['dropped','disabled','upgrade'], true)) return false;
    // A Friday practice only becomes a film through its own consented closure, which pins a caption
    // and closes the bell first. Past its cap or its grant it is unapproved input, so settlement
    // must not quietly turn it into something that may be published to a group.
    if (($job['friday'] ?? false) === true && !isset($job['closed_at'])) return false;
    $started = ($job['parts'] ?? 0) > 0 || ($job['live'] ?? false) === true
        || ($job['started_at'] ?? null) !== null || $job['state'] === 'recording';
    if (!$started || !in_array($job['state'], ['recording','discarded'], true)) return false;
    if (($job['friday'] ?? false) === true && !isset($job['caption'])) return false;
    $closed = $job['closed_at'] ?? $now;
    // The caption is pinned here, because a bell that never finished may not have a lesson row
    // left to build one from later - and a film without a caption can never be rendered. A Friday
    // practice must arrive already captioned by its consented close; nothing invents one here.
    $friday = ($job['friday'] ?? false) === true;
    $caption = $job['caption'] ?? ((($lesson['class_name'] ?? null) !== null) ? cl_rec_caption($lesson) : null);
    // A settled film waits the configured delay from the moment the bell really ended, never from
    // the moment this row happened to be written. Settlement can run minutes or hours after the
    // close (an outage, an unreachable media service), and the school's render window is counted
    // from the timetable, so the delay is always anchored on `closed_at`.
    $s->put('recording', $job['id'], array_replace($job, [
        'state'=>'queued', 'live'=>false, 'reason'=>null, 'flight'=>null,
        'closed_at'=>$closed, 'not_before'=>$closed + 60 * cl_rec_delay($cfg),
        'expires'=>max((int)($job['expires'] ?? 0), $now + CL_REC_RETENTION),
        'settled_at'=>$now, 'settled_from'=>$job['state'],
    ] + ($friday ? ['friday'=>true] : []) + ($caption !== null ? ['caption'=>$caption] : [])));
    // The queue row is what makes the film discoverable when the recorder asks for work. Dropping
    // it here left a settled film invisible to every plan scan: it waited for a poll by id that
    // only the same worker process could still make, so a restart stranded the class forever.
    $s->put('record-pending', $job['id'], ['id'=>$job['id']]);
    return true;
}

function cl_rec_capture_room(array $cfg, array $job, ?array $lesson, int $now): bool
{
    // A capture ends at exactly three things: the teacher's explicit close, the deadline plus the
    // settle window, or a retired/foreign room. The bell's own `closing` phase is deliberately not
    // one of them - the close retires the transport and the room first, and the film must keep
    // writing until the recorder itself has sealed it. Cutting it here is what left a "not
    // completed" recording for a class that had simply been ended.
    if ($job['state'] !== 'recording' || $now < $job['begin'] || $now >= $job['deadline'] + CL_REC_SETTLE
        || !$lesson || $lesson['id'] !== $job['id'] || !is_string($lesson['room'])
        || cl_room_class($cfg, $lesson['room']) !== $job['class']) return false;
    // A real bell may run over into its settle window; a Friday practice may not. Its grant is what
    // made it admissible, and a revoked grant expires it on the spot - not only at the cap.
    if (($job['friday'] ?? false) === true) return $now < $job['deadline'] && !cl_lesson_expired($cfg, $lesson, $now);
    // A genuine pause (an invalid bell that was never recorded over) still ends it.
    if (in_array($lesson['phase'], ['paused','starting'], true)) return false;
    // A teacher outage must not cut the film. The recorder keeps writing one continuous file while
    // the bell is waiting for the teacher (up to the abandon deadline), so a reconnecting teacher
    // resumes the same recording instead of starting a new part.
    $age = cl_outage_age($lesson, $now);
    if ($age !== null) return in_array($lesson['phase'], ['live','waiting-teacher','closing'], true) && $age < CL_TEACHER_ABANDON;
    // A capture already running is not stopped by a bad sample. The room is still the room, the
    // recorder is still connected, and the film must not hinge on one poll of the media service.
    return cl_lesson_live($lesson, $now) || in_array($lesson['phase'], ['live','closing'], true) || cl_rec_resume($job)
        || ($lesson['started'] ?? null) !== null;
}

function cl_rec_worker_auth(array $cfg, mixed $authorization): void
{
    if (!cl_rec_enabled($cfg) || !is_string($authorization) || !hash_equals('Bearer ' . $cfg['recording_secret'], $authorization)) {
        throw new ClassroomError(403, 'درخواست سرویس ضبط معتبر نیست.');
    }
}

// An open bell (even a room without recording) has priority. An abandoned, expired
// bell cannot block the queue forever; the ordinary room cleanup still applies.
function cl_rec_offpeak(ClassroomStore $s, array $cfg, int $now): bool
{
    // Expiry only needs bell metadata, never individual attendance pulses.
    $cursor = '';
    while ($rows = $s->rows('active', 16, $cursor)) {
        foreach ($s->scheduledLessons(array_unique(array_column($rows, 'id'))) as $lesson) {
            if (!cl_lesson_expired($cfg, $lesson, $now)) return false;
        }
        $cursor = (string)array_key_last($rows);
        if (count($rows) < 16) break;
    }
    return true;
}

function cl_rec_eligible(array $job, int $now): bool
{
    return $job['state'] === 'queued' && isset($job['not_before']) && $job['not_before'] <= $now
        && $job['expires'] > $now && !isset($job['flight']) && ($job['retry_at'] ?? 0) <= $now;
}

function cl_rec_needs_settlement(array $job, int $now): bool
{
    return $job['state'] !== 'recording' && ($job['expires'] <= $now || ($job['flight']['until'] ?? PHP_INT_MAX) <= $now);
}

function cl_rec_discovery(array $rows, string $worker, int $now): array
{
    $capture = $settle = $pending = [];
    foreach ($rows as $id=>$job) {
        if (($job['id'] ?? null) !== $id || ($job['worker'] ?? null) !== $worker) continue;
        $pending[] = $id;
        if ($job['state'] === 'recording') $capture[] = $id;
        elseif (cl_rec_needs_settlement($job, $now)) $settle[] = $id;
    }
    return ['capture'=>$capture,'pending'=>$pending,'settle'=>$settle];
}

function cl_rec_plan_page(ClassroomStore $s, string $worker, int $now, string $cursor = '', ?array $first = null): array
{
    $rows = $first ?? cl_rec_pending_page($s, $cursor);
    // This is a response-size bound, not a queue or capture bound. If the page is full,
    // visit the next one even if this page contained only other/missing records.
    return cl_rec_discovery($rows, $worker, $now) + ['plan_format'=>CL_REC_PAGED_PLAN,
        'next'=>count($rows) === CL_REC_PAGE ? (string)array_key_last($rows) : null];
}

function cl_rec_work(ClassroomStore $s, string $worker, int $now, ?array $current, ?array $first = null): ?array
{
    if ($current && cl_rec_eligible($current, $now)) return $current;
    $work = null;
    $rank = static fn($job) => [isset($job['manual_render']) ? 0 : 1, $job['manual_render'] ?? $job['closed_at'], $job['id']];
    foreach (cl_rec_pending($s, $first) as $job) {
        if (($job['worker'] ?? null) === $worker && cl_rec_eligible($job, $now)
            && ($work === null || $rank($job) < $rank($work))) $work = $job;
    }
    return $work;
}

function cl_rec_plan(ClassroomStore $s, array $cfg, array $input, string $worker, int $now): array
{
    $format = $input['plan_format'] ?? 2;
    $currentId = $input['current'] ?? null;
    if (!in_array($format, [2, CL_REC_PAGED_PLAN], true) || ($currentId !== null && !cl_rec_id($currentId))) {
        throw new ClassroomError(400, 'نسخه یا شناسهٔ برنامهٔ ضبط معتبر نیست.');
    }
    $legacy = cl_room_lock($s->db, $cfg['room_prefix'] . ':recorder', static function () use ($s, $input, $worker, $now, $format) {
        $beat = $s->get('record-worker', 'heartbeat');
        if (isset($beat['worker']) && $worker !== $beat['worker']
            && ($beat['at'] >= $now - 18 || $s->rows('record-pending', 1) || $s->get('record-slot', 'current'))) {
            throw new ClassroomError(409, 'این مدرسه به سرویس ضبط دیگری متصل است.');
        }
        $old = null;
        if ($format === 2) {
            // Let a stock Recorder drain its previous jobs during a staged upgrade.
            // Never send it a truncated list or silently switch it over with paged jobs pending.
            $rows = cl_rec_pending_page($s, '', 25);
            $old = cl_rec_discovery($rows, $worker, $now);
            if (count($rows) > 24 || count($old['capture']) > 3 || array_filter($rows, static fn($job) =>
                ($job['plan_format'] ?? null) === CL_REC_PAGED_PLAN)) {
                throw new ClassroomError(409, 'کارهای ضبط به نسخهٔ تازهٔ Recorder نیاز دارند.');
            }
        }
        $s->put('record-worker', 'heartbeat', ['at'=>$now,'worker'=>$worker,'protocol'=>CL_REC_PROTOCOL,'plan_format'=>$format,
            'available'=>($input['available'] ?? false) === true,
            'capture_space'=>is_bool($input['capture_space'] ?? null) ? $input['capture_space'] : null,
            'native_release'=>($input['native_release'] ?? null) === CL_REC_RELEASE ? CL_REC_RELEASE : null]);
        return $old;
    });
    // The global lock protects admission and identity, not a scan of all recorded classes.
    $current = $currentId !== null && $s->get('record-pending', $currentId) ? $s->get('recording', $currentId) : null;
    if (($current['worker'] ?? null) !== $worker) $current = null;
    // Share discovery with scheduling. A complete page with no due work
    // needs no class scan. A full page can hide older work on a later page.
    $first = $format === 2 ? null : cl_rec_pending_page($s);
    $possible = $first === null || count($first) === CL_REC_PAGE || $current !== null;
    if (!$possible) foreach ($first as $job) {
        if (($job['worker'] ?? null) === $worker && cl_rec_eligible($job, $now)) { $possible = true; break; }
    }
    $work = $possible && cl_rec_offpeak($s, $cfg, $now) ? cl_rec_work($s, $worker, $now, $current, $first) : null;
    $permit = ['work'=>$work['id'] ?? null,'lease'=>$work ? min($now + 6, $work['expires']) : 0];
    if ($format === 2) {
        // A closure may have happened after the legacy snapshot. Don't grant work outside that complete plan.
        return $legacy + ($work && !in_array($work['id'], array_merge($legacy['capture'], $legacy['settle']), true)
            && in_array($work['id'], $legacy['pending'], true) ? $permit : ['work'=>null,'lease'=>0]);
    }
    return $permit + ['current_ok'=>$current !== null && $current['state'] === 'queued' && !cl_rec_needs_settlement($current, $now)]
        + cl_rec_plan_page($s, $worker, $now, first:$first);
}

function cl_rec_worker(ClassroomStore $s, array $cfg, array $input, int $now, callable $rpc, ?callable $request = null): array
{
    $action = $input['action'] ?? null;
    $worker = $input['worker'] ?? null;
    $id = $input['id'] ?? null;
    if (($input['protocol'] ?? null) !== CL_REC_PROTOCOL || !cl_rec_id($worker) || ($id !== null && !cl_rec_id($id))) {
        throw new ClassroomError(400, 'نسخه یا شناسهٔ سرویس ضبط معتبر نیست.');
    }
    if ($action === 'maintenance' && $id === null) {
        // Read-only preflight; never creates a heartbeat, render lease or delivery claim.
        $beat = $s->get('record-worker', 'heartbeat');
        $recent = ($beat['at'] ?? 0) >= $now - 18;
        $same = ($beat['worker'] ?? null) === $worker;
        return ['release'=>CL_REC_RELEASE,
            'idle'=>cl_rec_offpeak($s, $cfg, $now) && !$s->rows('record-pending', 1) && !$s->get('record-slot', 'current'),
            'worker_ok'=>!$recent || $same,
            'native_ready'=>$recent && $same && ($beat['plan_format'] ?? null) === CL_REC_PAGED_PLAN
                && ($beat['native_release'] ?? null) === CL_REC_RELEASE && cl_rec_health($s, $cfg, $now)];
    }
    if ($action === 'plan' && $id === null) return cl_rec_plan($s, $cfg, $input, $worker, $now);
    if ($action === 'plan-page' && $id === null) {
        $cursor = $input['after'] ?? null;
        $beat = $s->get('record-worker', 'heartbeat');
        if (!cl_rec_id($cursor) || ($beat['plan_format'] ?? null) !== CL_REC_PAGED_PLAN
            || ($beat['worker'] ?? null) !== $worker || ($beat['at'] ?? 0) < $now - 18) {
            throw new ClassroomError(409, 'برنامهٔ صفحه‌بندی‌شدهٔ ضبط تأیید نشده است.');
        }
        return cl_rec_plan_page($s, $worker, $now, $cursor);
    }
    $record = $id !== null ? $s->get('recording', $id) : null;
    if (!$record) {
        if ($action !== 'poll') throw new ClassroomError(410, 'ضبط در دسترس نیست.');
        return ['command'=>$id === null ? 'idle' : 'purge','id'=>$id];
    }
    $bot = null;
    $verified = false;
    // No provider network calls under the classroom's media/attendance lock.
    if ($action === 'claim') {
        if (($record['worker'] ?? null) !== $worker || !cl_rec_claimable($record, $input, $now) || !cl_rec_offpeak($s, $cfg, $now)) {
            throw new ClassroomError(409, 'مجوز ارسال این بخش معتبر نیست.');
        }
        $bot = cl_rec_destination($s, $record);
        if ($bot) {
            try {
                cl_rec_verify_group($record['target']['provider'], $bot, $record['target']['chat'], $request);
                $verified = true;
            } catch (ClassroomError $error) { /* A safe, bounded retry; no media was sent. */ }
        }
    }
    return cl_class_lock($s, $cfg, $record['class'], static function () use ($s, $cfg, $record, $input, $now, $rpc, $bot, $verified, $action, $worker, $id) {
        $job = $s->get('recording', $id) ?? throw new ClassroomError(404, 'ضبط در دسترس نیست.');
        // Never treat an existing v1 MP4 as deferred inputs or permit it to send after upgrade.
        if (($job['protocol'] ?? null) !== CL_REC_PROTOCOL && in_array($job['state'], ['recording','queued'], true)) {
            if ($action !== 'poll' || ($job['worker'] ?? $worker) !== $worker) throw new ClassroomError(409, 'نسخهٔ ضبط سازگار نیست.');
            $job['worker'] = $worker;
            cl_rec_terminal($s, $job, isset($job['flight']) ? 'uncertain' : 'discarded', 'upgrade');
            return ['command'=>isset($job['flight']) ? 'retain' : 'purge','id'=>$id];
        }
        if (($job['worker'] ?? null) !== $worker) throw new ClassroomError(409, 'ضبط به سرویس دیگری اختصاص دارد.');
        if ($action === 'result') return cl_rec_result($s, $job, $input, $now);
        if ($action === 'cleaned') {
            if (!in_array($job['state'], ['discarded','delivered','failed','uncertain'], true)) throw new ClassroomError(409, 'ضبط هنوز پایان نیافته است.');
            if (!isset($job['cleaned'])) $s->put('recording', $id, $job + ['cleaned'=>$now]);
            return [];
        }
        if ($action === 'fault' && in_array($job['state'], ['recording','queued'], true) && !isset($job['flight'])) {
            // `size` is its own fault: the film is intact, one part was larger than the messenger
            // accepts. It retries like a capture fault but must stay distinguishable to a person.
            $reason = in_array($input['reason'] ?? '', ['space','size'], true) ? $input['reason'] : 'capture';
            // Only running out of disk ends a capture: there is nowhere left to write. Everything
            // else - a media hiccup, a worker restart, a renderer that would not start - is a gap,
            // not the end of the film. The parts already on disk are the class so far, and the
            // recorder resumes the same generation on the next plan. Destroying them here is what
            // left teachers with "the recording was not completed" for a momentary glitch.
            if ($reason === 'space' && $job['state'] === 'recording') {
                cl_rec_terminal($s, $job, 'discarded', 'space');
                return [];
            }
            $faults = ($job['faults'] ?? 0) + 1;
            $job['faults'] = $faults;
            $job['fault_reason'] = $reason;
            $job['fault_at'] = $now;
            if ($job['state'] === 'recording') {
                // Keep capturing. The recorder re-plans and continues the same film.
                $s->put('recording', $id, $job);
                return ['command'=>'hold'];
            }
            // A closed film that has not been rendered yet gets another render attempt, with a
            // backoff that doubles up to ten minutes. The old 20 s steps spent every attempt inside
            // the first hundred seconds, so a renderer that was restarting lost the whole film.
            if (!isset($job['rendered_at']) && $faults <= CL_REC_FAULT_TRIES) {
                $s->put('recording', $id, array_replace($job, ['retry_at'=>$now + cl_rec_backoff($faults)]));
                return ['command'=>'hold'];
            }
            // Out of automatic attempts. The raw material stays on the VPS and the row stays failed,
            // so the teacher can still render or send it by hand; only a space fault wipes it,
            // because there is nowhere left to read it from.
            cl_rec_terminal($s, $job, isset($job['rendered_at']) ? 'failed' : ($reason === 'space' ? 'discarded' : 'failed'), $reason);
            return [];
        }
        if ($action === 'parts') {
            // Advisory: the recorder has N parts (or sources) on disk for this film. It is what
            // makes a continuation after a worker restart provably "the same film", and it never
            // changes the stage by itself.
            $parts = $input['parts'] ?? null;
            if (is_int($parts) && $parts > 0 && $parts <= CL_REC_MAX_PARTS && $job['state'] === 'recording') {
                $s->put('recording', $id, array_replace($job, ['parts'=>$parts]));
            }
            return [];
        }
        if ($action === 'claim') {
            if (!cl_rec_offpeak($s, $cfg, $now)) return ['command'=>'hold'];
            return cl_rec_claim($s, $job, $input, $now, $bot, $verified);
        }
        if ($action === 'rendered') {
            $total = $input['total'] ?? null;
            if (!cl_rec_eligible($job, $now) || !cl_rec_offpeak($s, $cfg, $now) || cl_rec_closed_caption($s, $job) === null
                || !is_int($total) || $total < 1 || $total > CL_REC_MAX_PARTS || !in_array($job['total'], [0,$total], true)) {
                throw new ClassroomError(409, 'ساخت این فیلم هنوز مجاز نیست یا تعداد بخش‌ها معتبر نیست.');
            }
            if (cl_rec_destination($s, $job) === null) {
                cl_rec_terminal($s, $job, 'discarded', 'destination');
                return ['command'=>'purge'];
            }
            $s->put('recording', $id, array_replace($job, ['total'=>$total, 'parts'=>$total,
                'rendered_at'=>$job['rendered_at'] ?? $now]));
            return ['command'=>'deliver'];
        }
        $lesson = cl_active($s, $record['class']);
        if ($action === 'board' || $action === 'document') {
            if (($input['room'] ?? null) !== ($lesson['room'] ?? null) || !cl_rec_capture_room($cfg, $job, $lesson, $now)) {
                throw new ClassroomError(409, 'اتاق ضبط فعال نیست.');
            }
            $state = cl_activity($s, $id);
            if ($action === 'board') {
                $view = cl_board_view($s, $id, null, $input, $state, $lesson);
                foreach ($view['ops'] ?? [] as $i=>$op) unset($view['ops'][$i]['author']);
                return ['board'=>$view,'archive'=>cl_rec_layout($cfg, $job, $lesson, true)];
            }
            $doc = $input['doc'] ?? null;
            // Copy a displayed file even if the presenter flips to a different one before the fetch.
            // The default book is a board source like any other: the film has to show it.
            if (!cl_rec_id($doc) || !isset($state['docs'][$doc])) throw new ClassroomError(404, 'فایل تختهٔ این زنگ پیدا نشد.');
            return ['file'=>cl_board_file($lesson, $state, $doc)];
        }
        if ($action !== 'poll') throw new ClassroomError(400, 'عملیات سرویس ضبط معتبر نیست.');
        if ($job['state'] === 'recording') {
            // The bell is past its own deadline. End it the way the outage path does - closing, so
            // the film is sealed and queued - instead of deleting an hour of classwork. The extra
            // settle window keeps the recorder writing while that close is confirmed.
            if ($job['deadline'] <= $now && ($lesson === null || $lesson['id'] === $id) && ($job['friday'] ?? false) !== true
                && !($lesson && cl_lesson_expired($cfg, $lesson, $now) && $lesson['phase'] !== 'closing')) {
                if ($now < $job['deadline'] + CL_REC_SETTLE) {
                    if ($lesson && $lesson['phase'] !== 'closing') {
                        cl_pause($lesson, 'closing');
                        $s->put('lesson', $id, $lesson);
                        $lesson = $s->get('lesson', $id);
                    }
                    if ($lesson && $now - ($lesson['last_attempt'] ?? 0) >= CL_SAMPLE_INTERVAL) {
                        try { cl_close_lesson($s, $cfg, $lesson, $now, $rpc); }
                        catch (ClassroomError $error) { return ['command'=>'hold','id'=>$id]; }
                    }
                    $job = $s->get('recording', $id) ?? $job;
                }
                if ($job['state'] === 'recording') {
                    // The close could not be confirmed inside the window. Keep what is on disk.
                    cl_rec_settle($s, $cfg, $job, $lesson ?? [], $now);
                    $job = $s->get('recording', $id) ?? $job;
                }
                if ($job['state'] !== 'recording') {
                    // The recorder asked about a capture and gets an answer about a film: purge if
                    // it has nothing, otherwise the settled job's own next step. Returning `hold`
                    // here left a sealed film waiting for a second poll that never came.
                    return cl_rec_command($s, $cfg, $job, $now);
                }
            }
            if ($job['state'] !== 'recording') {
                // Fall through to the ordinary command below with the settled job.
            } elseif (($job['friday'] ?? false) === true && ($now >= $job['deadline']
                || ($lesson && cl_lesson_expired($cfg, $lesson, $now)))) {
                // A Friday room can continue; the unapproved video inputs cannot. The practice keeps
                // its original ending - retire the room, throw the capture away - and its settle
                // window never applies.
                cl_rec_terminal($s, $job, 'discarded', 'limit');
                $job['state'] = 'discarded';
                // The capture ceiling ends the video input, not the practice room. Only a session
                // that is genuinely over (revoked grant, past midnight) retires the room with it.
                if ($lesson && $lesson['id'] === $id && cl_lesson_expired($cfg, $lesson, $now)) {
                    try { cl_close_lesson($s, $cfg, $lesson, $now, $rpc); }
                    catch (ClassroomError $error) {}
                }
            } elseif ($lesson && $lesson['id'] === $id && ($lesson['phase'] === 'closing' || cl_lesson_expired($cfg, $lesson, $now))) {
                if ($now - ($lesson['last_attempt'] ?? 0) >= CL_SAMPLE_INTERVAL) {
                    try { cl_close_lesson($s, $cfg, $lesson, $now, $rpc); }
                    catch (ClassroomError $error) { return ['command'=>'hold','id'=>$id]; }
                }
                $job = $s->get('recording', $id);
            } elseif (!$lesson || $lesson['id'] !== $id || cl_rec_destination($s, $job) === null) {
                cl_rec_terminal($s, $job, 'discarded', $lesson ? 'destination' : 'capture');
                $job['state'] = 'discarded';
            } elseif (cl_rec_capture_room($cfg, $job, $lesson, $now)) {
                $running = ($input['running'] ?? null) === $lesson['room'];
                $layout = true; // Protocol 2 always captures the layout and laser timeline.
                $camera = ($input['archiveCamera'] ?? false) === true;
                if ($running !== $job['live'] || $layout !== ($job['layout_capable'] ?? false) || $camera !== ($job['camera_layout'] ?? false)) {
                    $job = array_replace($job, ['live'=>$running, 'layout_capable'=>$layout, 'camera_layout'=>$camera]);
                    $s->put('recording', $id, $job);
                }
                // A real bell may keep writing into its settle window, so the lease follows it; a
                // Friday practice ends at its own cap and never outlives it.
                $settle = ($job['friday'] ?? false) === true ? 0 : CL_REC_SETTLE;
                $cmd = ['command'=>'record','id'=>$id,'room'=>$lesson['room'],'expires'=>$job['expires'],
                    'lease'=>min($now + 8, max($lesson['deadline'], $job['deadline'] + $settle), $job['deadline'] + $settle),
                    'parts'=>(int)($job['parts'] ?? 0)];
                // Tell the recorder explicitly that this is the same film continuing, so a teacher
                // coming back after an outage never restarts the capture or opens a new generation.
                if (cl_rec_resume($job)) $cmd['resume'] = true;
                if (!$running) {
                    $cmd['title'] = $job['title'] ?? cl_rec_title($s, $lesson);
                    if ($layout) {
                        $teacher = $job['teacher'] ?? $lesson['teacher'] ?? 0;
                        $cmd['teacher'] = $teacher > 0 ? 'teacher-' . $teacher : null;
                        $cmd['mediaMode'] = cl_media_mode($lesson);
                        $cmd['archive'] = cl_rec_layout($cfg, $job, $lesson, true);
                    }
                    $cmd['token'] = cl_jwt($cfg, ['roomJoin'=>true, 'room'=>$lesson['room'], 'canSubscribe'=>true,
                        'canPublish'=>false,'canPublishData'=>false,'canUpdateOwnMetadata'=>false,'hidden'=>true,'recorder'=>true],
                        25, ['identity'=>'recorder-' . $id, 'name'=>'Recorder'], $now);
                }
                return $cmd;
            } elseif ($job['live']) $s->put('recording', $id, array_replace($job, ['live'=>false]));
        }
        return cl_rec_command($s, $cfg, $job, $now);
    });
}

function cl_rec_command(ClassroomStore $s, array $cfg, array $job, int $now): array
{
    $out = ['id'=>$job['id'],'expires'=>$job['expires'],'sent'=>$job['sent'],'state'=>$job['state']];
    if ($job['state'] === 'recording') return ['command'=>'hold'] + $out;
    // A Friday practice is not a class: its grant is what made it admissible, and a practice that
    // reached its cap or lost its grant kept nothing that may be published. Only a consented,
    // confirmed closure of a Friday room can become a film (it queues with a caption), so a queued
    // practice without that caption is expired input and is thrown away.
    if (($job['friday'] ?? false) === true && $job['state'] === 'queued' && !isset($job['consented_at'])) {
        cl_rec_terminal($s, $job, 'discarded', 'limit');
        return ['command'=>'purge'] + array_replace($out, ['state'=>'discarded']);
    }
    if ($job['state'] === 'queued') {
        if (isset($job['flight']) && $job['flight']['until'] <= $now) {
            cl_rec_terminal($s, $job, 'uncertain', 'receipt');
            $job['state'] = $out['state'] = 'uncertain';
        } elseif ($job['expires'] <= $now) {
            cl_rec_terminal($s, $job, 'failed', 'expired');
            $job['state'] = $out['state'] = 'failed';
        } elseif ($job['closed_at'] > $now || !cl_rec_eligible($job, $now) || !cl_rec_offpeak($s, $cfg, $now)) {
            return ['command'=>'hold'] + $out;
        } elseif (cl_rec_closed_caption($s, $job) === null || cl_rec_destination($s, $job) === null) {
            cl_rec_terminal($s, $job, 'discarded', 'destination');
            return ['command'=>'purge'] + array_replace($out, ['state'=>'discarded']);
        } else return ['command'=>isset($job['rendered_at']) ? 'deliver' : 'render',
            'retry_fault'=>isset($job['control_at']) || !empty($job['faults'])] + $out;
    }
    // A failed render is retryable until retention ends. Purging its inputs defeats manual recovery.
    return ['command'=>in_array($job['state'], ['delivered','discarded'], true) || $job['expires'] <= $now ? 'purge' : 'retain'] + $out;
}

/**
 * Manual control over one recording from the recordings page. Each stage of the film - capture,
 * render, delivery - can be retried, stopped or dropped on its own, so a class that went wrong
 * half way is not a dead end. Everything here is scoped to the school's own class and year, and
 * only a supervisor of that class may act.
 */
function cl_rec_control(ClassroomStore $s, array $cfg, array $class, array $actor, array $body, int $now): array
{
    $id = $body['recording'] ?? null;
    $op = $body['op'] ?? null;
    if (!is_string($id) || !cl_rec_id($id)) throw new ClassroomError(400, 'شناسهٔ ضبط معتبر نیست.');
    if (!in_array($op, ['retry-capture','retry-render','retry-send','stop-capture','drop-film','drop-send'], true)) {
        throw new ClassroomError(400, 'عملیات درخواستی برای ضبط معتبر نیست.');
    }
    $job = $s->get('recording', $id);
    // The job must belong to this class and year; the class comes from the signed session, never
    // from the request, so a valid recording of another class cannot be touched.
    if (!$job || ($job['class'] ?? null) !== $class['id'] || ($job['year'] ?? null) !== $class['year']) {
        throw new ClassroomError(404, 'این ضبط برای این کلاس ثبت نشده است.');
    }
    if (!cl_is_staff($actor) || (($actor['office'] ?? null) === null && ($actor['id'] ?? null) !== ($job['teacher'] ?? null))) {
        throw new ClassroomError(403, 'کنترل ضبط فقط برای دبیر همین زنگ یا مدیر مجاز است.');
    }
    $state = $job['state'];
    $path = (static fn() => array_replace($job,
        ['retry_at'=>null, 'faults'=>0, 'fault_reason'=>null, 'fault_at'=>null,
         'control_by'=>$actor['identity'], 'control_at'=>$now]))();
    if ($op === 'retry-capture') {
        // Continue the same film: the parts already on disk stay, the recorder appends a new
        // generation. `resume_from_disk` is the server's promise that a film exists on the VPS even
        // though no part has been reported yet - without it the recorder refuses an interrupted
        // capture marker and the button could never do what its label says.
        if (!in_array($state, ['recording','discarded','failed'], true)) {
            throw new ClassroomError(409, 'ادامهٔ ضبط فقط برای ضبط در جریان یا نیمه‌کاره ممکن است.');
        }
        $lesson = $s->get('lesson', $id);
        if ($lesson && cl_lesson_expired($cfg, $lesson, $now)) {
            throw new ClassroomError(409, 'زنگ این کلاس تمام شده و ضبط تازه‌ای برای آن ممکن نیست.');
        }
        $path['state'] = 'recording';
        $path['reason'] = null;
        $path['live'] = false;
        $path['resume_from_disk'] = true;
        $path['faults'] = 0;
        $path['expires'] = max((int)($job['expires'] ?? 0), $now + CL_REC_RETENTION);
        $s->put('recording', $id, $path);
        if ($lesson) {
            $lesson['recorder'] = 'recorder-' . $id;
            $lesson['recording_consent'] = true;
            if ($lesson['phase'] === 'closing') { $lesson['phase'] = 'live'; }
            $s->put('lesson', $id, $lesson);
        }
        $s->put('record-pending', $id, ['id'=>$id]);
        return ['state'=>'recording', 'op'=>$op];
    }
    if ($op === 'retry-render') {
        // `failed` is included on purpose: the raw material is exactly what a person wants a film
        // out of after the automatic attempts ran out, and the previous code refused them the one
        // action that could still save the class. A delivered film is never re-rendered.
        if (!in_array($state, ['queued','failed'], true) || isset($job['rendered_at'])) {
            throw new ClassroomError(409, 'ساخت فیلم فقط برای ضبط بسته‌شده و ساخته‌نشده ممکن است.');
        }
        if (isset($job['cleaned'])) throw new ClassroomError(409, 'فایل خام این ضبط پاک شده است.');
        if (!isset($job['closed_at'])) throw new ClassroomError(409, 'پایان ضبط هنوز ثبت نشده است.');
        $path['state'] = 'queued';
        $path['reason'] = null;
        $path['manual_render'] = $path['not_before'] = $now;
        $path['expires'] = max((int)($job['expires'] ?? 0), $now + CL_REC_RETENTION);
        $s->put('recording', $id, $path);
        // The row alone is not work: the recorder discovers films through this index. Without it
        // the button said "queued" and no worker ever saw the film again after a restart.
        $s->put('record-pending', $id, ['id'=>$id]);
        return ['state'=>'queued', 'op'=>$op];
    }
    if ($op === 'retry-send') {
        // A film sitting in the queue that has stopped moving is exactly what a teacher needs to
        // nudge; a film still being recorded is not. So failed, uncertain and a stuck queue are all
        // fair game, and only a capture still running is refused.
        if (!in_array($state, ['queued','failed','uncertain'], true)) {
            throw new ClassroomError(409, 'تلاش دوبارهٔ ارسال برای ضبطی که هنوز بسته نشده ممکن نیست.');
        }
        if (!isset($job['rendered_at'])) throw new ClassroomError(409, 'فیلم این ضبط هنوز ساخته نشده است.');
        if (($job['flight']['until'] ?? 0) > $now) throw new ClassroomError(409,'ارسال در جریان است؛ منتظر نتیجه بمانید.');
        // A new attempt: the old flight is forgotten, since a manual retry is an explicit decision
        // that the previous outcome was not a successful send.
        unset($path['flight']);
        $path['state'] = 'queued';
        $path['reason'] = null;
        $path['not_before'] = $now;
        $path['retry_at'] = null;
        $path['expires'] = max((int)$job['expires'], $now + CL_REC_RETENTION);
        $s->put('recording', $id, $path);
        // Same rule as retry-render: a resend is only real if the queue can find it.
        $s->put('record-pending', $id, ['id'=>$id]);
        return ['state'=>'queued', 'op'=>$op];
    }
    if ($op === 'stop-capture') {
        // Stop the camera, keep the film: what was captured so far is closed and queued for render.
        // The bell is closed here too - a film whose teacher never closed the class has no finished
        // lesson to caption it, and a captionless film can never be rendered or sent. The room is
        // retired by the normal closing tick (job.php / the next sample), never from an admin page;
        // this handler only writes rows, so it works with no media server reachable.
        if ($state !== 'recording') throw new ClassroomError(409, 'این ضبط در حال ضبط نیست.');
        $lesson = $s->get('lesson', $id);
        if ($lesson && $lesson['id'] === $id) {
            $lesson['recording_consent'] = true;
            if ($lesson['phase'] !== 'closing') cl_pause($lesson, 'closing');
            $lesson['last_attempt'] = 0; // let the next tick retire the room at once
            $s->put('lesson', $id, $lesson);
            $lesson = $s->get('lesson', $id);
            cl_rec_finish($s, $cfg, $lesson, $now);
        }
        $settled = $s->get('recording', $id);
        if (($settled['state'] ?? null) === 'recording') {
            cl_rec_settle($s, $cfg, $settled, $lesson ?? [], $now);
            $settled = $s->get('recording', $id);
        }
        if ($lesson && $lesson['id'] === $id && ($settled['caption'] ?? null) === null) {
            $s->put('recording', $id, $settled + ['caption'=>cl_rec_caption($lesson)]);
        }
        // Keep the film discoverable while it is queued; only a capture that ended up discarded
        // leaves the queue at once.
        $closed = $s->get('recording', $id);
        if (($closed['state'] ?? null) !== 'queued') {
            $s->delete('record-pending', $id);
            throw new ClassroomError(409,'ضبط بسته شد اما فیلم قابل ساختی در صف قرار نگرفت.');
        }
        $s->put('recording',$id,array_replace($closed,['not_before'=>$now,'manual_render'=>$now,
            'control_at'=>$now,'control_by'=>$actor['identity'],'retry_at'=>null]));
        $s->put('record-pending', $id, ['id'=>$id]);
        return ['state'=>'queued', 'op'=>$op];
    }
    if ($op === 'drop-film') {
        // Throw away the captured media, keep the class. Nothing is rendered or sent. A running
        // capture is refused on purpose: the same page offers "end the capture and make the film",
        // and quietly deleting an hour of a live lesson is the one mistake that cannot be undone.
        if ($state === 'delivered') throw new ClassroomError(409, 'فیلم ارسال‌شده از این صفحه حذف نمی‌شود.');
        if ($state === 'recording') throw new ClassroomError(409, 'ضبط در جریان است؛ اول «پایان ضبط و ساخت فیلم» را بزن، بعد اگر لازم بود فیلم را حذف کن.');
        if (($body['confirm'] ?? null) !== 'yes') throw new ClassroomError(409, 'برای حذف فیلم، دوباره با تأیید بزن.');
        // The bell must not keep pointing at a recording that no longer exists; otherwise the class
        // can never record again for the rest of its hour.
        $lesson = $s->get('lesson', $id);
        if ($lesson && ($lesson['recorder'] ?? null) === 'recorder-' . $id) {
            unset($lesson['recorder'], $lesson['recording_consent']);
            $s->put('lesson', $id, $lesson);
        }
        cl_rec_terminal($s, array_replace($job, ['control_by'=>$actor['identity'],'control_at'=>$now]), 'discarded', 'dropped');
        return ['state'=>'discarded', 'op'=>$op];
    }
    // drop-send: keep the film on the VPS until it expires, but never send it.
    if (!in_array($state, ['queued','failed'], true)) throw new ClassroomError(409, 'لغو ارسال فقط برای فیلم ساخته‌شده یا در صف ممکن است.');
    if (($body['confirm'] ?? null) !== 'yes') throw new ClassroomError(409, 'برای لغو ارسال، دوباره با تأیید بزن.');
    cl_rec_terminal($s, array_replace($job, ['control_by'=>$actor['identity'],'control_at'=>$now]), 'discarded', 'dropped');
    return ['state'=>'discarded', 'op'=>$op];
}

function cl_rec_retry(ClassroomStore $s, array $job, int $now, string $reason): void
{
    $job['tries'] = ($job['tries'] ?? 0) + 1;
    // A send that keeps failing stays failed for a person to look at - the film and the group are
    // still there - and a provider outage is a normal thing to come back from overnight.
    if ($job['tries'] >= 5) cl_rec_terminal($s, $job, 'failed', $reason);
    else $s->put('recording', $job['id'], array_replace($job, ['retry_at'=>$now + cl_rec_backoff($job['tries'])]));
}

function cl_rec_claimable(array $job, array $input, int $now): bool
{
    $part = $input['part'] ?? null;
    $total = $input['total'] ?? null;
    return cl_rec_eligible($job, $now) && isset($job['rendered_at'])
        && $part === $job['sent'] + 1 && is_int($total) && $total >= $part && $job['total'] === $total;
}

function cl_rec_claim(ClassroomStore $s, array $job, array $input, int $now, ?array $bot, bool $verified): array
{
    if (!cl_rec_claimable($job, $input, $now)) throw new ClassroomError(409, 'مجوز ارسال این بخش معتبر نیست.');
    $part = $input['part'];
    $total = $input['total'];
    $caption = cl_rec_closed_caption($s, $job);
    if ($caption === null || !$bot || cl_rec_destination($s, $job) !== $bot) {
        cl_rec_terminal($s, $job, 'discarded', 'destination');
        return ['command'=>'purge'];
    }
    if (!$verified) {
        cl_rec_retry($s, $job, $now, 'destination');
        return ['command'=>'hold'];
    }
    $target = $job['target'];
    $attempt = bin2hex(random_bytes(16));
    $job['total'] = $total;
    unset($job['retry_at']);
    // Reserve before handing out any credential. A lost response cannot cause a second send.
    $job['flight'] = ['part'=>$part,'attempt'=>$attempt,'until'=>$now + 240];
    $s->put('recording', $job['id'], $job);
    if ($total > 1) $caption .= " · بخش $part از $total";
    return ['command'=>'send','attempt'=>$attempt,'provider'=>$target['provider'],'chat'=>$target['chat'],'prefix'=>$bot['prefix'],'caption'=>$caption];
}

function cl_rec_result(ClassroomStore $s, array $job, array $input, int $now): array
{
    $attempt = $input['attempt'] ?? null;
    $part = $input['part'] ?? null;
    $result = $input['result'] ?? null;
    $message = $input['message'] ?? '';
    if (!cl_rec_id($attempt) || !is_int($part) || !in_array($result, ['accepted','rejected','retry','uncertain'], true)
        || !is_string($message) || ($result === 'accepted' && !preg_match('/^[A-Za-z0-9_-]{1,96}$/D', $message))) {
        throw new ClassroomError(400, 'رسید ارسال معتبر نیست.');
    }
    $receipt = ['attempt'=>$attempt,'part'=>$part,'result'=>$result,'message'=>$result === 'accepted' ? $message : ''];
    if (($job['last'] ?? null) === $receipt) return [];
    if (!in_array($job['state'], ['queued','uncertain'], true) || ($job['flight']['attempt'] ?? null) !== $attempt
        || $part !== $job['flight']['part'] || $part !== $job['sent'] + 1) throw new ClassroomError(410, 'این رسید برای ارسال جاری نیست.');
    // A persisted receipt can settle a late part but cannot restart a terminal job.
    $terminal = $job['state'] === 'uncertain';
    if ($terminal && $now >= $job['expires']) throw new ClassroomError(410, 'مهلت تسویهٔ این ارسال پایان یافته است.');
    unset($job['flight']);
    $job['last'] = $receipt;
    if ($result === 'accepted') {
        $job['sent'] = $part;
        $job['receipts'][(string)$part] = $message;
        unset($job['tries'], $job['retry_at']);
        if ($part === $job['total']) cl_rec_terminal($s, $job, 'delivered');
        else $s->put('recording', $job['id'], $job);
    } elseif ($terminal) $s->put('recording', $job['id'], $job);
    elseif ($result === 'retry') cl_rec_retry($s, $job, $now, 'provider');
    else cl_rec_terminal($s, $job, $result === 'uncertain' ? 'uncertain' : 'failed', 'provider');
    return [];
}
