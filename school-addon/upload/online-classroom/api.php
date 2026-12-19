<?php
declare(strict_types=1);
require_once __DIR__ . '/activity.php';

cl_json_reply(static function (): array {
    cl_require_post();
    $cfg = cl_config();
    $context = cl_context();
    if ((isset($_SERVER['HTTP_ORIGIN']) && $_SERVER['HTTP_ORIGIN'] !== $cfg['site_origin'])
        || !hash_equals($context['csrf'], (string)($_SERVER['HTTP_X_CLASSROOM_CSRF'] ?? ''))) {
        throw new ClassroomError(403, 'نشست صفحه معتبر نیست؛ صفحه را دوباره باز کن.');
    }
    $session = $_SESSION ?? [];
    if (session_status() === PHP_SESSION_ACTIVE) session_write_close();
    $isUpload = str_starts_with(strtolower((string)($_SERVER['CONTENT_TYPE'] ?? '')), 'multipart/form-data;');
    $body = $isUpload ? $_POST + ['action'=>'upload'] : cl_json_body(32768)[1];
    $action = is_array($body) ? ($body['action'] ?? null) : null;
    if (!is_string($action) || ($isUpload && !in_array($action, ['upload','board-page','board-preview','book-accept'], true))) {
        throw new ClassroomError(400, 'عملیات شناخته نشد.');
    }
    // Compress only status JSON, never credentials, files or ticket responses.
    if ($action === 'status' && empty($body['wantTicket']) && !empty($context['portal']) && function_exists('ob_gzhandler')
        && !ini_get('zlib.output_compression') && !headers_sent()) ob_start('ob_gzhandler');
    if ($isUpload) $body['board'] = cl_id($body['board'] ?? null);
    // Compact portal cursors describe capabilities only. Identity, SID, epoch,
    // permissions and the class still go through the normal authorization path.
    if ($action === 'status' && !empty($context['portal']) && ($body['viewWire'] ?? null) === 2) {
        $body += ['compact'=>true,'boardNotice'=>true,'wire'=>1,'pageWire'=>1,'eventView'=>true];
    }
    $s = cl_store();
    $year = cl_current_year($s->db);
    $class = cl_all_classes($s, $cfg, $s->db, $year)[cl_id($body['class'] ?? null)]
        ?? throw new ClassroomError(403, 'این کلاس برای حساب تو در دسترس نیست.');
    $actor = cl_request_actor($s, $session, $year, $class['id']);
    if ($action === 'book-import') return cl_book_import($s,$cfg,$class,$actor,$body);
    $rpc = static fn(string $method, string $room, array $data): array => cl_rpc($cfg, $room, $method, $data);
    $idle = static function (bool $ready) use ($s, $cfg, $class, $actor): array {
        $now = time();
        $result = ['phase'=>'idle', 'ready'=>$ready];
        if (cl_is_staff($actor)) $result['schedule'] = cl_staff_schedule($s, $cfg, $class, $actor, $now);
        elseif (cl_friday_window($cfg, $now)['students'] ?? false) $result['practiceAvailable'] = true;
        return $result;
    };
    // Idle status is advisory only. Open/ticket still recheck access and state under lock.
    $sampleAt = time();
    $portalStatus = $action === 'status' && !empty($context['portal']);
    $index = $portalStatus ? $s->get('active',(string)$class['id']) : null;
    if ($portalStatus && !$index
        && cl_access_class($s->db,$class,$actor,cl_friday_window($cfg,time()) !== null)) {
        return $idle(true);
    }
    // One media sample may be fetched before the class lock: the critical section every status
    // poll shares then never waits on SFU latency. Only status consumes the snapshot; board-sync
    // would just stall the sampling cadence and ticket keeps the inline fallback.
    // Avoid a second lock and loading every pupil pulse just to reject an early
    // sample. This hint never grants access: reconcile still checks current state
    // under the lock, including a changed generation or an elapsed deadline.
    $prime = $action === 'status';
    if ($portalStatus && isset($index['id'])) {
        $id = $index['id'];
        $hint = $s->scheduledLessons([$id])[$id] ?? null;
        if (($hint['phase'] ?? null) === 'live' && !cl_room_sample_due($hint,$sampleAt)) $prime = false;
        unset($hint);
    }
    $presence = $prime ? cl_prime_presence($s, $class, $rpc, time(), $cfg) : null;
    $notifyRoom = null;
    $reply = cl_class_lock($s, $cfg, $class['id'], static function () use (&$notifyRoom, $s, $context, $cfg, $class, $actor, $body, $action, $rpc, $isUpload, $presence, $idle) {
        $now = time();
        $lesson = cl_active($s, $class['id']);
        $expiredTest = $lesson && cl_is_friday_test($lesson) && cl_lesson_expired($cfg, $lesson, $now);
        if (!cl_access_class($s->db, $class, $actor, cl_friday_window($cfg, $now) !== null)) {
            // A teacher in a demo-only class can trigger retirement at midnight, but never read or rejoin it.
            if ($action === 'status' && $expiredTest && cl_is_staff($actor) && cl_match_transport($lesson, $body)) {
                try { cl_reconcile($s, $cfg, $class, $lesson, $now, $rpc, $presence); }
                catch (ClassroomError $error) { error_log('School classroom: expired demo close not confirmed'); }
            }
            throw new ClassroomError(403, 'این کلاس برای حساب تو در دسترس نیست.');
        }
        if ($expiredTest && !in_array($action, ['status','board-sync'], true)) {
            cl_close_lesson($s, $cfg, $lesson, $now, $rpc);
            $lesson = null;
            if ($action !== 'open') throw new ClassroomError(409, 'مهلت این جلسهٔ آزمایشی پایان یافته است.');
        }
        if ($action === 'status') {
            if (!$lesson) return $idle(true);
            $isTest = cl_is_friday_test($lesson);
            $allowedRole = $lesson['year'] === $class['year'] && cl_can_lesson($lesson, $actor);
            if ($allowedRole && !$expiredTest) $lesson = cl_touch($s, $lesson, $actor, $body, $now, !empty($context['portal']));
            $ready = true;
            try { $lesson = cl_reconcile($s, $cfg, $class, $lesson, $now, $rpc, $presence); }
            catch (ClassroomError $error) {
                if ($error->status < 500) throw $error;
                $ready = false; $lesson = cl_active($s, $class['id']);
            }
            if (!$lesson) {
                // A finished bell whose board keep window elapsed is purged here, on the same
                // sample every open tab already makes. No cron and no extra request needed.
                if (!$isTest) cl_purge_finished_for($s, $class['id'], $now);
                if (!$isTest && function_exists('mpm_classroom_delivery_after_response')) mpm_classroom_delivery_after_response();
                return $idle($ready);
            }
            if (!$allowedRole) return ['phase'=>'reserved','ready'=>$ready];
            $now = time(); // A slow SFU call must not extend a previously captured sample's validity.
            $expired = cl_lesson_expired($cfg, $lesson, $now);
            $live = $ready && !$expired && cl_lesson_live($lesson, $now);
            // A teacher outage inside the grace keeps pupils in 'live'; past it the bell reports a
            // dedicated phase so the page can show "waiting for the teacher" instead of a dead class.
            $outage = cl_outage_age($lesson, $now);
            $phase = $expired ? 'closing'
                : ($lesson['phase'] === 'waiting-teacher' ? 'waiting-teacher'
                : ($live ? 'live' : ($lesson['phase'] === 'live' ? 'paused' : $lesson['phase'])));
            $allowed = $live && cl_match_transport($lesson, $body) && cl_entered($lesson, $actor, $body['sid'] ?? null, $now);
            $result = ['phase'=>$phase,'ready'=>$ready, 'lesson'=>$lesson['id'], 'epoch'=>cl_epoch($lesson),
                'callbackMissing'=>$phase === 'paused' && ($lesson['start_failure'] ?? null) === 'callback',
                'period'=>$lesson['period'], 'subject'=>$lesson['subject'], 'slot'=>cl_lesson_choice($lesson), 'bell'=>$lesson['bell'] ?? null, 'admitted'=>$allowed,
                'startTime'=>isset($lesson['started']) ? cl_tehran_clock($lesson['started']) : null,
                'joinable'=>$ready && !$expired && cl_joinable($lesson, $actor, $now),
                'resumable'=>$ready && !$expired && $lesson['phase'] === 'paused' && $lesson['room'] === null,
                // Countdowns for the outage banner: how long pupils stay and when the bell retires.
                'outage'=> $outage === null ? null : ['age'=>$outage,
                    'graceLeft'=>max(0, CL_TEACHER_GRACE - $outage),
                    'abandonLeft'=>max(0, CL_TEACHER_ABANDON - $outage),
                    'boardLeft'=>max(0, CL_TEACHER_BOARD_KEEP - $outage)]];
            // Sign against exactly the generation just reconciled under this lock. Never
            // attach credentials to heartbeats, or to an unauthorized/closed lesson.
            if (!empty($context['portal']) && ($body['wantTicket'] ?? false) === true && !isset($body['sid'])
                && $result['joinable'] && (!$isTest || !cl_is_staff($actor) || ($body['practice'] ?? false) === true)) {
                $result['joinTicket'] = cl_ticket($cfg,$lesson,$actor,$result,$now);
            }
            if ($phase === 'paused' && isset($lesson['start_failure'])) $result['startFailure'] = $lesson['start_failure'];
            $result += cl_rec_status($s, $cfg, $lesson, $actor, $allowed && cl_controls_board($lesson, $actor, $now));
            if ($allowed && !empty($context['portal']) && !cl_is_staff($actor) && $outage === null
                && !empty($body['eventView']) && empty($body['people']) && empty($body['pulseOnly'])) {
                // A lease still passes role, SID, generation, SFU, expiry and recording checks.
                // Only skip building the view when its change keys still match.
                $pulse = $lesson['pulses'][$actor['identity']] ?? [];
                $shared = isset($pulse['room_epoch']) && $pulse['room_epoch'] === cl_epoch($lesson)
                    && cl_room_listener($lesson,$actor['identity']) && cl_has_staff($lesson,$now)
                    && $lesson['sample'] >= $now - CL_SAMPLE_INTERVAL - 1;
                $result['roomWire'] = $shared ? 1 : 0;
                $activity = cl_activity($s, $lesson['id']);
                $version = [$lesson['id'], cl_epoch($lesson), $body['sid'], $lesson['seen'], $lesson['access'] ?? [],
                    cl_screen_state($cfg,$lesson), cl_media_mode($lesson), cl_wake_mode($lesson), $result['recording'] ?? null,
                    cl_board_data_owner($lesson,$now), $activity['view']['seq'] ?? null,
                    $activity['messages'], $activity['rev'], $activity['ink_ops'] ?? 0];
                $rev = substr(hash('sha256', json_encode($version, JSON_THROW_ON_ERROR)),0,24);
                if (empty($body['checkpoint']) && ($body['leaseRev'] ?? null) === $rev) {
                    return ['phase'=>'live','lesson'=>$lesson['id'],'epoch'=>cl_epoch($lesson),'ready'=>true,
                        'admitted'=>true,'roomWire'=>$result['roomWire'],'leaseAck'=>$rev];
                }
                $result['leaseRev'] = $rev;
                $result['viewWire'] = 2;
            }
            if ($allowed) {
                $result += ['cameraCodec'=>cl_webcam_codec($cfg, $lesson), 'screen'=>cl_screen_state($cfg, $lesson),
                    'mediaMode'=>cl_media_mode($lesson), 'cameraTeacher'=>cl_camera_teacher($lesson),
                    'wakeMode'=>cl_wake_mode($lesson), 'wakeControl'=>cl_wake_control($lesson, $actor)]
                    + cl_status_people($lesson, $body) + cl_quality_status($s, $cfg, $class, $lesson, $actor, $body)
                    + (!empty($context['portal']) && ($body['pulseOnly'] ?? false) === true
                        ? ['pulseOnly'=>true] : cl_activity_sync($s, $lesson, $actor, $body, $now, $activity ?? null));
                if (cl_screen_enabled($cfg, $lesson)) {
                    if (cl_is_staff($actor) || cl_pupil_screen_enabled($cfg)) $result['screenEnabled'] = true;
                    if (cl_is_staff($actor) && cl_pupil_screen_enabled($cfg)) $result['pupilScreenEnabled'] = true;
                }
                if (cl_is_staff($actor)) $result += ['access'=>$lesson['access'] ?? [], 'members'=>$lesson['seen'],
                    'guest'=>cl_guest_state($lesson, $class),
                    'mediaPending'=>($lesson['media_pending'] ?? false) === true];
            }
            // Only suppress unchanged snapshots, never the authority checks above.
            if ($allowed && !empty($context['portal']) && isset($result['members']) && ($body['deltaRoster'] ?? false) === true) {
                $result['rosterRev'] = substr(hash('sha256', json_encode([$result['members'], $result['access']], JSON_THROW_ON_ERROR)), 0, 24);
                if (($body['rosterRev'] ?? null) === $result['rosterRev']) unset($result['members'], $result['access']);
            }
            return $result;
        }
        if ($lesson && ($lesson['year'] !== $class['year'] || !cl_can_lesson($lesson, $actor))) {
            throw new ClassroomError(403, 'این زنگ برای این حساب مجاز نیست.');
        }
        if ($action === 'open') {
            $lesson = cl_open_lesson($s, $context, $cfg, $class, $actor, $body, $now, $rpc);
            return cl_ticket($cfg, $lesson, $actor, ['lesson'=>$lesson['id'],'epoch'=>cl_epoch($lesson)], time());
        }
        if ($action === 'ticket') {
            if ($lesson && cl_match_transport($lesson, $body)) $lesson = cl_reconcile($s, $cfg, $class, $lesson, $now, $rpc);
            return cl_ticket($cfg, $lesson, $actor, $body, time());
        }
        if ($action === 'leave') {
            // A leave never tears the room down on the spot. During a teacher outage the room, the
            // board and the film must survive so the teacher can rejoin the same class.
            if ($lesson) cl_leave_lesson($s, $lesson, $actor, $body, $now);
            return [];
        }
        if ($action === 'close') {
            if (!cl_is_staff($actor)) throw new ClassroomError(403, 'پایان کلاس فقط برای دبیر یا مسئول مجاز است.');
            if (!$lesson || ($body['lesson'] ?? null) !== $lesson['id']) throw new ClassroomError(409, 'این زنگ دیگر باز نیست.');
            $decision = cl_rec_close_choice($s, $cfg, $lesson, $actor, $body, $now);
            if ($lesson['phase'] !== 'closing') $lesson['recording_consent'] = $decision === 'queued';
            cl_close_lesson($s, $cfg, $lesson, $now, $rpc);
            if (!cl_is_friday_test($lesson) && function_exists('mpm_classroom_delivery_after_response')) mpm_classroom_delivery_after_response();
            return $decision === null ? [] : ['recording'=>$decision];
        }
        $lesson = cl_check_live($cfg, $lesson, $actor, $body, $now);
        // Use the authoritative room only, never a room name provided by a client.
        if (!empty($context['portal']) && is_file('/etc/baci/full-install') && in_array($action,
            ['chat','screen-access','set-access','set-wake','set-quality','guest-access','start-recording','record-source','board-clear','board-page','upload'], true)) {
            $notifyRoom = $lesson['room'];
        }
        if ($action === 'board-sync') {
            // Drawing latency is independent of the slower presence/attendance poll.
            return ['board'=>cl_board_read($s, $lesson, $actor, $body, $_SERVER['REQUEST_TIME_FLOAT'] ?? null, $now)];
        }
        if ($action === 'chat') {
            cl_chat($s, $lesson, $actor, $body['text'] ?? null, $now);
            return [];
        }
        if ($action === 'board-ink') return cl_board_action($s, $lesson, cl_ink_input($lesson, $actor, $body), $action);
        if ($action === 'screen-access') return cl_set_screen($s, $cfg, $lesson, $actor, $body, $now, $rpc);
        if (!cl_is_staff($actor)) throw new ClassroomError(403, 'این عملیات فقط برای دبیر یا مسئول مجاز است.');
        if ($action === 'start-recording') return cl_rec_start($s, $cfg, $class, $lesson, $actor, $now);
        if ($action === 'record-source') return cl_rec_set_source($s, $cfg, $lesson, $actor, $body, $now, $rpc);
        if ($action === 'set-wake') return cl_set_wake($s, $lesson, $actor, $body);
        if ($action === 'set-quality') return cl_set_quality($s, $cfg, $class, $lesson, $actor, $body, $now);
        if ($action === 'set-access') return cl_set_access($s, $cfg, $lesson, $actor, $body, $now, $rpc);
        if ($action === 'guest-access') return cl_set_guest_access($s, $cfg, $lesson, $class, $actor, $body, $now);
        if (in_array($action,['book-accept','book-hold','book-reject','book-retry'],true)) {
            cl_require_board_control($lesson,$actor,$body,$now);
            return cl_book_action($s,$class,$lesson,$body,$action,$isUpload ? cl_preview_upload($_FILES['preview'] ?? null) : null);
        }
        if (in_array($action,['resources','resource-save','resource-use','resource-remove'],true)) {
            cl_require_board_control($lesson,$actor,$body,$now);
            return cl_resource_action($s,$class,$lesson,$actor,$body,$action);
        }
        if ($action === 'board-page' || ($isUpload && ($action === 'board-preview' || $action === 'upload'))) {
            cl_require_board_control($lesson, $actor, $body, $now);
            $preview = $isUpload ? cl_preview_upload($_FILES['preview'] ?? null) : null;
            return $action === 'upload'
                ? cl_upload($s, $lesson, $body, $_FILES['file'] ?? [], $preview)
                : cl_board_action($s, $lesson, $body, $action, $preview);
        }
        if ($action === 'board-clear') return cl_board_action($s, $lesson, $body, $action);
        throw new ClassroomError(400, 'عملیات شناخته نشد.');
    });
    // Publish after commit and outside the class lock. Delivery is advisory; a lost
    // hint must never turn a successful mutation into an error or a second write.
    if ($notifyRoom !== null) {
        try {
            $rpc('SendData', $notifyRoom, ['room'=>$notifyRoom,'kind'=>0,'data'=>'AQ==','topic'=>'baci.invalidate.1']);
            $reply['notified'] = true;
        } catch (Throwable $ignored) { /* Client hint and reconciliation remain available. */ }
    }
    return $reply;
});
