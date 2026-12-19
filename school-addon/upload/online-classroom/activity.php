<?php
declare(strict_types=1);
require_once __DIR__ . '/lesson.php';
require_once __DIR__ . '/book-import.php';
require_once __DIR__ . '/class-files.php';

const CL_FILE_LIMIT = 16 * 1024 * 1024;
const CL_PDF_RANGE_LIMIT = 16;
const CL_PREVIEW_LIMIT = 96 * 1024;
const CL_PREVIEW_SIDE = 1440;
const CL_LESSON_FILE_LIMIT = 48 * 1024 * 1024;
const CL_CHAT_LIMIT = 120;
const CL_INK_POINTS = 96;
const CL_INK_BATCH = 6;
const CL_INK_TARGETS = 32;
const CL_INK_HISTORY = 32;
const CL_INK_CUE_SECONDS = 1.1; // A fresh delta can arrive on the approximately one-second idle read.
const CL_LASER_POINTS = 20;
const CL_LASER_TTL_MS = 1900;

function cl_activity(ClassroomStore $s, string $lesson): array
{
    return $s->get('activity', $lesson) ?? ['messages'=>0, 'last_chat'=>[], 'rev'=>1, 'doc'=>null, 'page'=>1, 'docs'=>[], 'ink_ops'=>0];
}

function cl_seq(int $n): string { return sprintf('%08d', max(0, $n)); }

function cl_chat(ClassroomStore $s, array $lesson, array $actor, mixed $body, int $now): void
{
    if (!is_string($body) || strlen($body) > 2400 || !preg_match('/^.{1,600}$/usD', trim($body))) {
        throw new ClassroomError(400, 'متن پیام باید بین ۱ تا ۶۰۰ نویسه باشد.');
    }
    $text = preg_replace('/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\x{202A}-\x{202E}\x{2066}-\x{2069}]/u', '', trim($body));
    if (trim((string)$text) === '') throw new ClassroomError(400, 'پیام خالی است.');
    $id = $lesson['id'];
    $activity = cl_activity($s, $id);
    if (($activity['last_chat'][$actor['identity']] ?? 0) >= $now - 1) throw new ClassroomError(429, 'برای پیام بعدی کمی صبر کن.');
    $activity['last_chat'][$actor['identity']] = $now;
    $item = ++$activity['messages'];
    $s->tx(static function () use ($s, $id, $activity, $item, $actor, $text, $now) {
        $s->put('chat:' . $id, cl_seq($item), ['n'=>$item, 'by'=>cl_room_actor_name($actor), 'author'=>$actor['identity'], 'text'=>$text, 'at'=>$now]);
        if ($item > CL_CHAT_LIMIT) $s->delete('chat:' . $id, cl_seq($item - CL_CHAT_LIMIT));
        $s->put('activity', $id, $activity);
    });
}

function cl_layer_key(array $state): string
{
    return ($state['doc'] ?? 'blank') . ':' . $state['page'];
}

function cl_layer(ClassroomStore $s, string $lesson, array $state): array
{
    $key = cl_layer_key($state);
    // Layer identifiers depend only on the server-selected document and page.
    return $s->get('layers:' . $lesson, $key) ?? ['key'=>substr(hash('sha256', $key), 0, 16), 'seq'=>0];
}

function cl_activity_sync(ClassroomStore $s, array $lesson, array $actor, array $input, ?int $at = null, ?array $snapshot = null): array
{
    $id = $lesson['id'];
    $state = cl_book_tick($s,$lesson,$snapshot ?? cl_activity($s,$id),$at ?? time());
    $n = cl_id($input['chat'] ?? null);
    $chat = $n !== $state['messages'] ? array_values($s->rows('chat:' . $id, ($input['slowLink'] ?? false) === true ? 5 : 40, cl_seq($n))) : [];
    $fresh = time() - 6;
    foreach ($chat as &$row) {
        $posted = $row['at'] ?? null;
        if (!is_int($posted) || $posted <= 0) continue;
        $row['clock'] = cl_tehran_clock($posted);
        if ($posted >= $fresh) $row['recent'] = true;
    }
    unset($row);
    return ['chat'=>$chat, 'chatMore'=>($chat ? $chat[array_key_last($chat)]['n'] : $n) < $state['messages'],
        'board'=>cl_board_view($s, $id, $actor, $input, $state, $lesson, $at)];
}

const CL_VIEW_FULL = ['zoom'=>100, 'crop'=>[0,0,10000,10000]];

function cl_require_board_control(array $lesson, array $actor, array $body, int $now): void
{
    if (!cl_controls_board($lesson, $actor, $now)) throw new ClassroomError(403, 'فایل، صفحه و زوم در اختیار ارائه‌دهندهٔ فعال تخته است.');
    $sid = $body['sid'] ?? null;
    if (!cl_match_transport($lesson, $body) || !cl_sid($sid) || ($lesson['staff'][$actor['identity']] ?? null) !== $sid) {
        throw new ClassroomError(409, 'اتصال ارائه‌دهنده عوض شده است؛ دوباره وارد کلاس شو.');
    }
}

function cl_view_input(mixed $value): array
{
    $zoom = is_array($value) ? ($value['zoom'] ?? null) : null;
    $crop = is_array($value) ? ($value['crop'] ?? null) : null;
    if (!is_int($zoom) || $zoom < 75 || $zoom > 300 || !is_array($crop) || !array_is_list($crop) || count($crop) !== 4
        || count(array_filter($crop, 'is_int')) !== 4 || min($crop) < 0 || max($crop) > 10000
        || $crop[2]-$crop[0] < 3000 || $crop[3]-$crop[1] < 3000 || ($zoom <= 100 && $crop !== CL_VIEW_FULL['crop'])) {
        throw new ClassroomError(400, 'درصد بزرگ‌نمایی یا محدودهٔ نمای تخته معتبر نیست.');
    }
    return ['zoom'=>$zoom, 'crop'=>$crop];
}

// Old readers (including the frozen Recorder) only understand pen/eraser rows.
// A history edit advances their snapshot revision, not the modern page revision.
function cl_board_rev(array $state, array $input): int
{
    return $state['rev'] + (cl_board_wire($input) ? 0 : ($state['history_rev'] ?? 0));
}

function cl_board_writer(ClassroomStore $s, array $lesson, array $state, string $author, mixed $sid): array
{
    $scope = ['epoch'=>cl_epoch($lesson), 'rev'=>$state['rev'], 'sid'=>$sid];
    $writer = $s->get('board-writes:' . $lesson['id'], $author) ?? [];
    return array_intersect_key($writer, $scope) === $scope ? $writer : $scope + ['seq'=>0];
}

// A null actor is the read-only recorder. It gets normalized laser points, never their author or SID.
function cl_board_view(ClassroomStore $s, string $id, ?array $actor, array $input, array $state, ?array $lesson = null, ?int $at = null): array
{
    $doc = $state['docs'][$state['doc'] ?? ''] ?? null;
    // The default book is part of the lesson and must appear in the film. It used to be stripped
    // from the archive because of an old 16 MiB budget, which left the recording showing nothing
    // but the empty-board message while the class was reading from the book.
    $omit = false;
    $layer = $omit ? ['seq'=>0] : cl_layer($s, $id, $state);
    $clock = $layer['clock'] ?? $layer['seq']; // Older rows are one tick each.
    $wire = cl_board_wire($input);
    $rev = cl_board_rev($state, $input);
    $position = cl_id($input['ink'] ?? null);
    $reset = ($input['board'] ?? null) !== $rev || $position > $clock;
    if ($reset) $position = 0;
    $cursor = $position;
    $ops = [];
    $now = microtime(true);
    // A compact reply omits doc/page/docs, and board.js can only merge such a delta on top of a
    // board it has already seen. On a reset it needs that metadata, so a compact request keeps its
    // bounded ink window but is answered with the board metadata included.
    $compact = ($input['compact'] ?? null) === true;
    if ($position < $clock) {
        foreach ($s->rows('ink:' . $id . ':' . $layer['key'], $compact ? 32 : 120, cl_seq($position)) as $end => $op) {
            $from = $cursor;
            $cursor = (int)$end;
            if (!$wire && (in_array($op['tool'], ['undo','redo'], true)
                || ($op['tool'] === 'pen' && isset($layer['undone'][$op['id'] ?? ''])))) continue;
            if ($op['tool'] === 'pen') {
                if (!isset($op['id'])) $op['id'] = 'old-' . cl_seq($cursor);
                else {
                    // A reader may already have part of the tail row. Send only its extension,
                    // with the last shared point to join the two pieces without a gap.
                    $offset = count($op['points']) - ($cursor - $from) - 1;
                    if ($offset > 0) $op['points'] = array_slice($op['points'], $offset);
                }
            }
            if (!$reset && isset($op['author'], $op['at']) && $op['at'] > $now - CL_INK_CUE_SECONDS) $op['live'] = true;
            unset($op['at']);
            if ($wire) $op += ['from'=>$from, 'seq'=>$cursor];
            $ops[] = $op;
        }
    }
    $doc = $omit || $doc === null ? null : cl_board_doc_summary($doc);
    $write = $actor && $lesson && cl_may_write($lesson, $actor);
    $frame = $omit ? null : ($state['view'] ?? null);
    $shared = $actor && $lesson && cl_controls_board($lesson, $actor, $at ?? (int)$now) ? ['navigate'=>true] : [];
    if ($actor && cl_is_staff($actor) && isset($state['book'])) {
        $shared['book'] = cl_book_status($state['book'],!empty($shared['navigate']));
        if ($state['book']['status'] === 'ready') $shared['book']['doc'] = cl_board_doc_summary($state['docs'][$state['book']['id']]);
    }
    if ($actor && $lesson && ($input['pageWire'] ?? null) === 1) {
        $shared['preview'] = cl_public_preview($lesson, $state);
    }
    $checkpoint = $wire && ($reset || ($input['checkpoint'] ?? false) === true);
    if ($wire) {
        $shared['head'] = $clock;
        if ($actor && $lesson) {
            $shared['presenter'] = cl_board_data_owner($lesson, $at ?? (int)$now);
            // Only the presenter has the LiveKit data grant. Keep quick HTTP polling
            // when any other staff member or granted pupil may change durable ink.
            $rule = $lesson['access']['board'] ?? [];
            $owner = $shared['presenter']['identity'] ?? null;
            if (($input['boardNotice'] ?? null) === true && $owner !== null
                && ($lesson['pulses'][$owner]['board_notice'] ?? false) === true && count($lesson['staff']) === 1
                && empty($rule['all']) && !array_filter($rule['members'] ?? [])) {
                $shared['notice'] = true;
            }
        }
        if ($checkpoint) {
            $shared['checkpoint'] = true;
            if ($write) $shared['writeSeq'] = cl_board_writer($s, $lesson, $state, $actor['identity'], $input['sid'] ?? null)['seq'];
        }
    }
    if ($lesson && $frame && $frame['epoch'] === cl_epoch($lesson)) {
        if ($wire) $shared['viewSeq'] = $frame['seq'] ?? 0;
        if ($frame['value'] !== CL_VIEW_FULL) $shared['view'] = $frame['value'];
        if ($frame['at'] > $now - 1.2) $shared['viewMoving'] = true;
    }
    $laser = $omit ? null : ($state['laser'] ?? null);
    $aim = null;
    if ($lesson && isset($laser['points']) && $laser['rev'] === $state['rev'] && $laser['epoch'] === cl_epoch($lesson)
        && ($lesson['staff'][$laser['by']] ?? null) === $laser['sid']) {
        $remaining = CL_LASER_TTL_MS - max(0, (int)(1000 * ($now - $laser['at'])));
        if ($remaining > 0) {
            $points = [];
            foreach ($laser['points'] as [$x, $y, $age]) {
                if ($age < $remaining) $points[] = [$x, $y, $remaining - $age];
            }
            if ($points) $aim = ['points'=>$points] + ($actor ? ['by'=>$laser['by']] : []);
        }
    }
    $moving = ($layer['changed_at'] ?? 0) > $now - 1.6;
    if ($compact && !$reset && !$checkpoint) {
        // A matching revision already implies the same page, document and file list.
        // Write permission is independent of that revision; send it even on an idle read.
        // head is part of the contract on a compact read too: the recorder polls compactly and
        // cannot keep a contiguous history without it.
        return ['rev'=>$rev, 'head'=>$clock, 'cursor'=>$cursor, 'write'=>$write]
            + ($write ? ['owner'=>cl_ink_prefix($id, $actor['identity'])] : [])
            + ($cursor < $clock ? ['more'=>true] : []) + ($ops ? ['ops'=>$ops] : [])
            + ($moving ? ['moving'=>true] : []) + ($aim ? ['laser'=>$aim] : []) + $shared;
    }
    if ($compact && !$checkpoint) {
        // A reset on a compact poll: the bounded window stays, but the board metadata must be
        // present or board.js discards the whole answer and the film keeps its empty board.
        return ['rev'=>$rev, 'head'=>$clock, 'cursor'=>$cursor, 'write'=>$write, 'reset'=>true,
            'doc'=>$doc, 'page'=>$omit ? 1 : $state['page'], 'docs'=>$actor && cl_is_staff($actor)
                ? array_values(array_map('cl_board_doc_summary',$state['docs'])) : []]
            + ($write ? ['owner'=>cl_ink_prefix($id, $actor['identity'])] : [])
            + ($cursor < $clock ? ['more'=>true] : []) + ($ops ? ['ops'=>$ops] : [])
            + ($moving ? ['moving'=>true] : []) + ($aim ? ['laser'=>$aim] : []) + $shared;
    }
    // Every reader gets head as well as cursor. A read-only reader (the recorder) has no `wire`
    // grant, but it must still be able to tell a gap from a clean poll: without head, board.js
    // treats each response as an unrecoverable gap and wipes the canvas, so the film would show
    // "the board is ready" forever even while the class is drawing.
    return ['doc'=>$doc, 'page'=>$omit ? 1 : $state['page'], 'rev'=>$rev, 'head'=>$clock, 'cursor'=>$cursor,
        'more'=>$cursor < $clock, 'reset'=>$reset, 'write'=>$write,
        'owner'=>$write ? cl_ink_prefix($id, $actor['identity']) : null,
        'ops'=>$ops, 'moving'=>$moving, 'laser'=>$aim,
        'docs'=>$actor && cl_is_staff($actor) ? array_values(array_map('cl_board_doc_summary',$state['docs'])) : []] + $shared;
}

function cl_may_write(array $lesson, array $actor): bool
{
    return cl_is_staff($actor) || cl_access_enabled($lesson, 'board', $actor['identity']);
}

// Prefix assigned by PHP on every new pen stroke, never accepted from a browser.
// The remaining 64 bits distinguish gestures; no extra ownership table or lookup is needed.
function cl_ink_prefix(string $lesson, string $identity): string
{
    return substr(hash('sha256', 'ink-owner:' . $lesson . ':' . $identity), 0, 16);
}

function cl_ink_input(array $lesson, array $actor, array $body): array
{
    if (!cl_may_write($lesson, $actor)) throw new ClassroomError(403, 'نوشتن روی تخته هنوز برای تو فعال نیست.');
    $items = $body['strokes'] ?? null;
    if (!is_array($items) || !array_is_list($items) || !$items || count($items) > CL_INK_BATCH) throw new ClassroomError(400, 'مسیر قلم معتبر نیست.');
    $prefix = cl_ink_prefix($lesson['id'], $actor['identity']);
    $staff = cl_is_staff($actor);
    foreach ($items as &$stroke) {
        if (!is_array($stroke)) throw new ClassroomError(400, 'مسیر قلم معتبر نیست.');
        $tool = $stroke['tool'] ?? null;
        if ($tool === 'pen' || ($tool === 'pen-end' && cl_board_wire($body))) {
            if (!is_string($stroke['id'] ?? null) || !preg_match('/^[a-f0-9]{32}$/D', $stroke['id'])) {
                throw new ClassroomError(400, 'شناسهٔ خط معتبر نیست.');
            }
            $stroke['id'] = $prefix . substr($stroke['id'], 16);
        } elseif (!$staff && !(cl_board_wire($body) && in_array($tool, ['undo','redo'], true))) {
            if ($tool !== 'erase-stroke') throw new ClassroomError(403, 'دانش‌آموز فقط می‌تواند خط خودش را پاک کند.');
            $targets = $stroke['targets'] ?? null;
            if (!is_array($targets) || !array_is_list($targets) || !$targets || count($targets) > CL_INK_TARGETS) {
                throw new ClassroomError(400, 'فهرست خطوط پاک‌کن معتبر نیست.');
            }
            foreach ($targets as $id) {
                if (!is_string($id) || !preg_match('/^[a-f0-9]{32}$/D', $id) || !str_starts_with($id, $prefix)) {
                    throw new ClassroomError(403, 'دانش‌آموز فقط می‌تواند خط خودش را پاک کند.');
                }
            }
        }
    }
    unset($stroke);
    $body['strokes'] = $items;
    $body['author'] = $actor['identity'];
    return $body;
}

/** Read the durable page and optionally replace the bounded HTTPS laser fallback. */
function cl_board_read(ClassroomStore $s, array $lesson, array $actor, array $body, ?float $receivedAt = null, ?int $at = null): array
{
    $id = $lesson['id'];
    $now = microtime(true);
    $at ??= (int)$now;
    $state = cl_book_tick($s,$lesson,cl_activity($s,$id),$at);
    $changed = false;
    if (array_key_exists('view', $body)) {
        cl_require_board_control($lesson, $actor, $body, $at);
        $view = cl_view_input($body['view']);
        $prior = $state['view'] ?? null;
        $epoch = cl_epoch($lesson);
        // Do not apply requests from the previous page. Reply with the current board so
        // a delayed read can recover without a second request. One snapshot, not a log.
        $arrived = min($receivedAt ?? $now, $now);
        if (($body['board'] ?? null) === cl_board_rev($state, $body) && (($prior['epoch'] ?? null) !== $epoch
            || ($prior['value'] !== $view && $prior['at'] <= $now - .18 && $arrived >= ($prior['received'] ?? 0)))) {
            $state['view'] = ['epoch'=>$epoch, 'value'=>$view, 'at'=>$now, 'received'=>$arrived, 'seq'=>($prior['seq'] ?? 0)+1];
            $changed = true;
        }
    }
    if (array_key_exists('aim', $body)) {
        if (!cl_is_staff($actor)) throw new ClassroomError(403, 'نشانگر ارائه فقط برای دبیر یا مسئول مجاز است.');
        $points = $body['aim'];
        if (!is_array($points) || !array_is_list($points) || !$points || count($points) > CL_LASER_POINTS) {
            throw new ClassroomError(400, 'مسیر نشانگر معتبر نیست.');
        }
        $older = CL_LASER_TTL_MS - 1;
        foreach ($points as $point) {
            if (!is_array($point) || !array_is_list($point) || count($point) !== 3
                || !is_int($point[0]) || !is_int($point[1]) || !is_int($point[2])
                || min($point) < 0 || max($point[0], $point[1]) > 10000 || $point[2] > $older) {
                throw new ClassroomError(400, 'مختصات یا زمان مسیر نشانگر معتبر نیست.');
            }
            $older = $point[2];
        }
        $sid = $body['sid'] ?? null;
        if (!cl_sid($sid) || ($lesson['staff'][$actor['identity']] ?? null) !== $sid) {
            throw new ClassroomError(409, 'اتصال ارائه‌دهنده عوض شده است.');
        }
        // A request waiting for the classroom lock does not get a fresh pointer lifetime.
        $delay = max(0, (int)ceil(($now - ($receivedAt ?? $now)) * 1000));
        if (($body['board'] ?? null) === cl_board_rev($state, $body) && $older + $delay < CL_LASER_TTL_MS
            && ($state['laser']['at'] ?? 0) <= $now - .18) {
            $points = array_map(static fn(array $point): array => [$point[0], $point[1], $point[2] + $delay], $points);
            $state['laser'] = ['by'=>$actor['identity'], 'sid'=>$sid, 'epoch'=>cl_epoch($lesson),
                'rev'=>$state['rev'], 'points'=>$points, 'at'=>$now];
            $changed = true;
        }
    }
    if ($changed) $s->put('activity', $id, $state);
    return cl_board_view($s, $id, $actor, $body, $state, $lesson, $at);
}

function cl_board_action(ClassroomStore $s, array $lesson, array $input, string $action, ?array $preview = null): array
{
    $id = $lesson['id'];
    $state = cl_activity($s, $id);
    if (($input['board'] ?? null) !== cl_board_rev($state, $input)) throw new ClassroomError(409, 'صفحهٔ تخته تغییر کرده است؛ دوباره امتحان کن.');
    if ($action === 'board-preview') {
        if ($state['doc'] === null || ($input['doc'] ?? null) !== $state['doc'] || cl_id($input['page'] ?? null) !== $state['page']) {
            throw new ClassroomError(409, 'صفحهٔ فعال عوض شده است.');
        }
        if ($preview === null) throw new ClassroomError(400, 'تصویر سبک صفحه ارسال نشد.');
        if (!cl_public_preview($lesson, $state)) cl_commit_page($s, $lesson, $state, $preview);
        return ['boardRev'=>cl_board_rev($state, $input), 'previewReady'=>true];
    }
    if ($action === 'board-page') {
        $doc = $input['doc'] ?? null;
        $page = cl_id($input['page'] ?? null);
        if (!$page || ($doc !== null && (!is_string($doc) || !isset($state['docs'][$doc])))
            || $page > ($doc === null ? 1 : $state['docs'][$doc]['pages'])) throw new ClassroomError(400, 'صفحه یا فایل تخته معتبر نیست.');
        $book = $state['book'] ?? null;
        cl_book_hold($state);
        if ($doc !== $state['doc'] || $page !== $state['page']) {
            cl_select_board_doc($state,$doc,$page);
            cl_commit_page($s, $lesson, $state, $doc === null ? null : $preview);
        } elseif (($doc !== null && $preview !== null && !cl_public_preview($lesson, $state)) || ($state['book'] ?? null) !== $book) {
            cl_commit_page($s, $lesson, $state, $preview);
        }
        return ['boardRev'=>cl_board_rev($state, $input)] + ($doc !== null && $preview !== null ? ['previewReady'=>true] : []);
    }
    $layer = cl_layer($s, $id, $state);
    if ($action === 'board-clear') {
        cl_book_hold($state);
        $state['rev']++;
        unset($state['laser']);
        $s->tx(static function () use ($s, $id, $state, $layer) {
            $s->delete('ink:' . $id . ':' . $layer['key']);
            $s->delete('board-history:' . $id . ':' . $layer['key']);
            $s->delete('layers:' . $id, cl_layer_key($state));
            $state['ink_ops'] -= $layer['seq'];
            $s->put('activity', $id, $state);
        });
        return ['boardRev'=>cl_board_rev($state, $input)];
    }
    $items = $input['strokes'] ?? null;
    if (!is_array($items) || !array_is_list($items) || !$items || count($items) > CL_INK_BATCH) throw new ClassroomError(400, 'مسیر قلم معتبر نیست.');
    $strokes = [];
    $author = $input['author'] ?? null; // Assigned by cl_ink_input at the authenticated entry point.
    $wire = cl_board_wire($input);
    $sid = $input['sid'] ?? null;
    $seq = $input['seq'] ?? null;
    if ($wire && (!cl_media_identity($author) || !cl_sid($sid) || !is_int($seq) || $seq < 1 || $seq > 2147483647)) {
        throw new ClassroomError(400, 'ترتیب بستهٔ تخته معتبر نیست.');
    }
    $stamp = microtime(true);
    foreach ($items as $item) {
        if (!is_array($item)) throw new ClassroomError(400, 'مسیر قلم معتبر نیست.');
        $tool = $item['tool'] ?? null;
        if ($wire && in_array($tool, ['undo','redo'], true)) {
            $strokes[] = ['tool'=>$tool]; // Never accept a client-selected Undo/Redo target.
            continue;
        }
        $part = $item['part'] ?? null;
        if ($wire && in_array($tool, ['pen','pen-end'], true)) {
            if (!is_int($part) || $part < ($tool === 'pen-end' ? 1 : 0) || $part > 2147483647
                || !is_string($item['id'] ?? null) || !preg_match('/^[a-f0-9]{32}$/D', $item['id'])
                || !is_bool($item['end'] ?? false)) {
                throw new ClassroomError(400, 'بخش خط یا شناسهٔ آن معتبر نیست.');
            }
            if ($tool === 'pen-end') {
                $strokes[] = ['tool'=>$tool, 'id'=>$item['id'], 'part'=>$part, 'end'=>true];
                continue;
            }
        }
        if ($tool === 'erase-stroke') {
            $targets = $item['targets'] ?? null;
            if (!is_array($targets) || !array_is_list($targets) || !$targets || count($targets) > CL_INK_TARGETS) {
                throw new ClassroomError(400, 'فهرست خطوط پاک‌کن معتبر نیست.');
            }
            foreach ($targets as $target) {
                if (!is_string($target) || !preg_match('/^(?:[0-9a-f]{32}|old-[0-9]{8})$/D', $target)) {
                    throw new ClassroomError(400, 'شناسهٔ خط معتبر نیست.');
                }
            }
            $strokes[] = ['tool'=>$tool, 'targets'=>array_values(array_unique($targets))];
            continue;
        }
        $color = $item['color'] ?? null; $size = $item['size'] ?? null; $points = $item['points'] ?? null;
        if (!in_array($tool, ['pen','erase'], true) || !is_string($color) || !preg_match('/^#[0-9a-f]{6}$/iD', $color)
            || !is_int($size) || $size < 1 || $size > 36 || !is_array($points) || !array_is_list($points)
            || count($points) < 1 || count($points) > CL_INK_POINTS) throw new ClassroomError(400, 'تنظیم قلم یا مسیر آن معتبر نیست.');
        foreach ($points as $pt) {
            if (!is_array($pt) || !array_is_list($pt) || count($pt) !== 2 || !is_int($pt[0]) || !is_int($pt[1])
                || min($pt) < 0 || max($pt) > 10000) throw new ClassroomError(400, 'مختصات قلم بیرون از تخته است.');
        }
        $op = ['tool'=>$tool, 'size'=>$size, 'color'=>$color, 'points'=>$points];
        if (array_key_exists('id', $item)) {
            if ($tool !== 'pen' || !is_string($item['id']) || !preg_match('/^[0-9a-f]{32}$/D', $item['id'])) {
                throw new ClassroomError(400, 'شناسهٔ خط معتبر نیست.');
            }
            $op['id'] = $item['id'];
        }
        if ($tool === 'pen' && cl_media_identity($author)) $op['author'] = $author;
        if ($wire && $tool === 'pen') $op += ['part'=>$part, 'end'=>$item['end'] ?? false];
        $strokes[] = $op;
    }
    // A retry must have exactly the same normalized content. A lost 200 doesn't
    // duplicate points (or toggle Undo/Redo twice), even after a peer writes.
    $writer = $wire ? cl_board_writer($s, $lesson, $state, $author, $sid) : null;
    $digest = $wire ? hash('sha256', json_encode($strokes, JSON_THROW_ON_ERROR)) : null;
    if ($wire && $seq === $writer['seq'] && hash_equals($writer['digest'], $digest)) return $writer['reply'];
    if ($wire && $seq !== $writer['seq'] + 1) throw new ClassroomError(409, 'ترتیب بسته‌های تخته عوض شده است؛ وضعیت دوباره خوانده می‌شود.');
    return $s->tx(static function () use ($s, $id, $state, $layer, $strokes, $writer, $seq, $digest, $author, $stamp) {
        $bucket = 'ink:' . $id . ':' . $layer['key'];
        $historyBucket = 'board-history:' . $id . ':' . $layer['key'];
        $history = null;
        $start = $clock = $layer['clock'] ?? $layer['seq'];
        $tail = $clock && isset($strokes[0]['id']) ? $s->get($bucket, cl_seq($clock)) : null;
        $track = $writer['track'] ?? null;
        $added = 0;
        foreach ($strokes as $op) {
            $tool = $op['tool'];
            if ($writer !== null && isset($op['part'])) {
                $part = $op['part'];
                if ($part === 0 ? ($track['id'] ?? null) === $op['id']
                    : (($track['id'] ?? null) !== $op['id'] || $track['next'] !== $part
                        || ($tool === 'pen' && ($track['point'] !== $op['points'][0] || $track['size'] !== $op['size'] || $track['color'] !== $op['color'])))) {
                    throw new ClassroomError(409, 'بخشی از خط نرسیده است؛ ترتیب قلم معتبر نیست.');
                }
                if ($op['end']) {
                    $history ??= $s->get($historyBucket, $author) ?? ['undo'=>[], 'redo'=>[]];
                    $history['undo'] = array_slice([...$history['undo'], $op['id']], -CL_INK_HISTORY);
                    $history['redo'] = [];
                    $track = null;
                } else {
                    $track = ['id'=>$op['id'], 'next'=>$part+1, 'point'=>$op['points'][array_key_last($op['points'])],
                        'size'=>$op['size'], 'color'=>$op['color']];
                }
                if ($tool === 'pen-end') continue; // Control marker: no paint row or reader payload.
                unset($op['part'], $op['end']);
            }
            if ($writer !== null && in_array($tool, ['undo','redo'], true)) {
                $history ??= $s->get($historyBucket, $author) ?? ['undo'=>[], 'redo'=>[]];
                if (!$history[$tool]) continue;
                $target = array_pop($history[$tool]);
                $history[$tool === 'undo' ? 'redo' : 'undo'][] = $target;
                if ($tool === 'undo') $layer['undone'][$target] = true;
                else unset($layer['undone'][$target]);
                $op['targets'] = [$target];
                $state['history_rev'] = ($state['history_rev'] ?? 0) + 1;
            }
            if (isset($op['author'])) $op['at'] = $stamp;
            $ticks = isset($op['id']) ? count($op['points']) : 1;
            // Coalesce time-based packets into bounded rows, but never across another
            // gesture or an erasure. Small, slow packets do not exhaust the page budget.
            if (isset($op['id'], $tail['id']) && $op['id'] === $tail['id'] && ($op['author'] ?? null) === ($tail['author'] ?? null) && $op['color'] === $tail['color'] && $op['size'] === $tail['size']
                && $tail['points'][array_key_last($tail['points'])] === $op['points'][0]
                && count($tail['points']) + $ticks - 1 <= CL_INK_POINTS) {
                if ($ticks === 1) continue;
                $s->delete($bucket, cl_seq($clock));
                $op['points'] = array_merge($tail['points'], array_slice($op['points'], 1));
                $ticks--;
            } else {
                $added++;
                if ($layer['seq'] + $added > 1600 || $state['ink_ops'] + $added > 12000) {
                    throw new ClassroomError(409, 'فضای خطوط تخته پر شده است؛ نوشته‌های این صفحه را پاک کن یا صفحه را عوض کن.');
                }
            }
            $clock += $ticks;
            $s->put($bucket, cl_seq($clock), $op);
            $tail = $op;
        }
        if ($clock !== $start) {
            cl_book_hold($state);
            $layer['clock'] = $clock;
            $layer['seq'] += $added;
            $layer['changed_at'] = $stamp;
            $state['ink_ops'] += $added;
            $s->put('layers:' . $id, cl_layer_key($state), $layer);
            if ($added) $s->put('activity', $id, $state);
        }
        $reply = ['ink'=>$clock];
        if ($writer !== null) {
            if ($history !== null) $s->put($historyBucket, $author, $history);
            $reply['seq'] = $seq;
            $s->put('board-writes:' . $id, $author, array_replace($writer, compact('seq', 'digest', 'track', 'reply')));
        }
        return $reply;
    });
}

/** Inclusive byte spans. Reject overlapping, excessive, or out-of-bounds requests. */
function cl_pdf_ranges(string $header, int $size): array
{
    if (!str_starts_with($header, 'bytes=') || strlen($header) > 400) return [];
    $specs = explode(',', substr($header, 6));
    if (count($specs) > CL_PDF_RANGE_LIMIT) return [];
    $spans = [];
    $last = -1;
    foreach ($specs as $spec) {
        if (!preg_match('/^(\d{1,10})-(\d{0,10})$/D', trim($spec), $m)) return [];
        $start = (int)$m[1];
        $end = $m[2] === '' ? $size - 1 : min($size - 1, (int)$m[2]);
        if ($start <= $last || $end < $start) return [];
        $spans[] = [$start,$end];
        $last = $end;
    }
    return $spans;
}

function cl_file_span($file, int $start, int $bytes): void
{
    if (fseek($file, $start) !== 0) throw new ClassroomError(503, '');
    while ($bytes > 0 && !feof($file) && !connection_aborted()) {
        $chunk = fread($file, min($bytes, 65536));
        if ($chunk === false || $chunk === '') break;
        echo $chunk;
        $bytes -= strlen($chunk);
    }
}

function cl_lesson_dir(string $id, bool $create): ?string
{
    if (!preg_match('/^[a-f0-9]{32}$/D', $id)) throw new LogicException('Invalid lesson document directory');
    return cl_private_subdir(['documents',$id],$create);
}

/** All roots are manager-owned, verified, outside the web root. */
function cl_private_subdir(array $parts, bool $create): ?string
{
    $path = cl_manager_context()['plugin_dir'] ?? null;
    if ($path === null && !$create) return null;
    if (!is_string($path) || realpath($path) !== $path) throw new ClassroomError(503, 'فضای خصوصی تخته در دسترس نیست.');
    foreach ($parts as $part) {
        $path .= '/' . $part;
        if (!file_exists($path) && !is_link($path)) {
            if (!$create) return null;
            if (!@mkdir($path, 0700) && !is_dir($path)) throw new ClassroomError(503, 'ساخت پوشهٔ خصوصی فایل ممکن نشد.');
        }
        if (is_link($path) || !is_dir($path) || realpath($path) !== $path) throw new ClassroomError(503, 'مسیر خصوصی فایل قابل اعتماد نیست.');
    }
    return $path;
}

/** Only one derivative, for the exact active document/page/transport, exists per bell. */
function cl_public_preview(array $lesson, array $state): ?array
{
    $preview = $state['preview'] ?? null;
    if (!$preview || $state['doc'] === null || $preview['doc'] !== $state['doc'] || $preview['page'] !== $state['page']
        || $preview['epoch'] !== cl_epoch($lesson)) return null;
    return array_intersect_key($preview, array_flip(['id','width','height','bytes','mime']));
}

/** A private, bounded bitmap supplied by the confirmed presenter, never rendered in PHP. */
function cl_preview_upload(?array $file): ?array
{
    if ($file === null) return null;
    $tmp = $file['tmp_name'] ?? null;
    if (($file['error'] ?? -1) !== UPLOAD_ERR_OK || !is_string($tmp) || !is_uploaded_file($tmp)) {
        throw new ClassroomError(413, 'ارسال تصویر سبک صفحه کامل نشد.');
    }
    $bytes = filesize($tmp);
    if (!$bytes || $bytes > CL_PREVIEW_LIMIT) throw new ClassroomError(413, 'تصویر سبک صفحه بیش از حد بزرگ است.');
    $dim = @getimagesize($tmp);
    if (!$dim || !in_array($dim['mime'], ['image/webp','image/jpeg'], true) || min($dim[0],$dim[1]) < 1
        || max($dim[0],$dim[1]) > CL_PREVIEW_SIDE) throw new ClassroomError(415, 'تصویر سبک صفحه معتبر نیست.');
    return ['tmp'=>$tmp, 'bytes'=>$bytes, 'width'=>$dim[0], 'height'=>$dim[1], 'mime'=>$dim['mime']];
}

/** Publish pixels and their page together under the existing class lock. On failure keep the old page. */
function cl_commit_page(ClassroomStore $s, array $lesson, array $state, ?array $preview): void
{
    $lessonId = $lesson['id'];
    $prior = $state['preview']['id'] ?? null;
    $newPath = null;
    if ($preview !== null && $state['doc'] !== null) {
        $id = bin2hex(random_bytes(16));
        $newPath = cl_lesson_dir($lessonId, true) . '/' . $id;
        if (!move_uploaded_file($preview['tmp'], $newPath)) throw new ClassroomError(503, 'ذخیرهٔ تصویر خصوصی صفحه کامل نشد.');
        @chmod($newPath, 0600);
        unset($preview['tmp']);
        $state['preview'] = $preview + ['id'=>$id, 'doc'=>$state['doc'], 'page'=>$state['page'], 'epoch'=>cl_epoch($lesson)];
    } elseif (!cl_public_preview($lesson, $state)) {
        unset($state['preview']);
    }
    try { $s->put('activity', $lessonId, $state); }
    catch (Throwable $error) { if ($newPath !== null) @unlink($newPath); throw $error; }
    if ($prior !== null && $prior !== ($state['preview']['id'] ?? null)) {
        try {
            $dir = cl_lesson_dir($lessonId, false);
            if ($dir !== null && preg_match('/^[a-f0-9]{32}$/D', $prior)) @unlink($dir . '/' . $prior);
        } catch (ClassroomError $error) { error_log('School classroom: old page preview cleanup not confirmed'); }
    }
}

function cl_board_doc_summary(array $doc): array
{
    return array_intersect_key($doc,array_flip(['id','name','mime','pages','bytes','width','height','source','editionYear']));
}

function cl_select_board_doc(array &$state, ?string $key, int $page = 1): void
{
    $state['doc'] = $key;
    $state['page'] = $page;
    $state['rev']++;
    unset($state['laser'],$state['view']);
}

function cl_file_budget(array $docs, int $bytes): void
{
    $ordinary = array_filter($docs,static fn($doc) => !cl_book_official($doc));
    if ($bytes < 1 || $bytes > CL_FILE_LIMIT || count($ordinary) >= CL_FILE_COUNT
        || array_sum(array_column($ordinary,'bytes')) + $bytes > CL_LESSON_FILE_LIMIT) {
        throw new ClassroomError(413, 'حد هر فایل ۱۶ مگابایت و مجموع فایل‌ها ۴۸ مگابایت (تا ۱۲ فایل) است.');
    }
}

function cl_upload(ClassroomStore $s, array $lesson, array $input, array $file, ?array $preview = null): array
{
    $state = cl_activity($s, $lesson['id']);
    if (cl_id($input['board'] ?? null) !== cl_board_rev($state, $input)) throw new ClassroomError(409, 'صفحهٔ تخته تغییر کرده است؛ دوباره امتحان کن.');
    $tmp = $file['tmp_name'] ?? null;
    if (($file['error'] ?? -1) !== UPLOAD_ERR_OK || !is_string($tmp) || !is_uploaded_file($tmp)) {
        throw new ClassroomError(413, 'فایل دریافت نشد؛ حجم فایل و حد آپلود PHP را بررسی کن.');
    }
    $bytes = filesize($tmp);
    cl_file_budget($state['docs'],(int)$bytes);
    if (!class_exists('finfo')) throw new ClassroomError(503, 'برای بررسی فایل تخته، PHP Fileinfo روی هاست لازم است.');
    $mime = (new finfo(FILEINFO_MIME_TYPE))->file($tmp);
    if ($mime === 'application/pdf') {
        $pages = cl_id($input['pages'] ?? null);
        if (!$pages || !preg_match('~^%PDF-[12]\.\d~', (string)file_get_contents($tmp, false, null, 0, 12))) {
            throw new ClassroomError(400, 'فایل PDF خوانا نیست.');
        }
    } elseif (in_array($mime, ['image/png','image/jpeg','image/webp'], true)) {
        $dimensions = @getimagesize($tmp);
        if (!$dimensions || $dimensions['mime'] !== $mime || min($dimensions[0], $dimensions[1]) < 1 || $dimensions[0] * $dimensions[1] > 24_000_000) {
            throw new ClassroomError(400, 'ابعاد تصویر معتبر نیست یا بیش از حد بزرگ است.');
        }
        $pages = 1;
    } else {
        throw new ClassroomError(415, 'فقط PDF، PNG، JPEG و WebP برای تخته مجاز است.');
    }
    $doc = bin2hex(random_bytes(16));
    $target = cl_lesson_dir($lesson['id'], true) . '/' . $doc;
    if (!move_uploaded_file($tmp, $target)) throw new ClassroomError(503, 'ذخیرهٔ فایل خصوصی تخته ممکن نشد.');
    @chmod($target, 0600);
    $name = cl_safe_label(basename(str_replace('\\', '/', (string)($file['name'] ?? ''))), 110) ?: 'فایل تخته';
    $state['docs'][$doc] = ['id'=>$doc, 'name'=>$name, 'mime'=>$mime, 'pages'=>$pages, 'bytes'=>$bytes];
    if (isset($dimensions)) $state['docs'][$doc] += ['width'=>$dimensions[0], 'height'=>$dimensions[1]];
    cl_book_hold($state);
    cl_select_board_doc($state,$doc);
    try { cl_commit_page($s, $lesson, $state, $preview); }
    catch (Throwable $error) { @unlink($target); throw $error; }
    return ['boardRev'=>cl_board_rev($state, $input), 'docId'=>$doc];
}

function cl_clear_activity(ClassroomStore $s, string $id): void
{
    // More than one layer may exist for a multi-page document. The prefix is an internally generated hex id.
    $s->eraseInk($id);
    $s->delete('layers:' . $id);
    $s->delete('board-writes:' . $id);
    $s->delete('chat:' . $id);
    $s->delete('activity', $id);
}

function cl_clear_files(string $id): void
{
    try {
        $path = cl_lesson_dir($id, false);
        if ($path !== null) {
            foreach (new DirectoryIterator($path) as $file) {
                if (!$file->isDot() && preg_match('/^[a-f0-9]{32}$/D', $file->getFilename()) && !$file->isDir()) @unlink($file->getPathname());
            }
            @rmdir($path);
        }
    } catch (Throwable $ignored) {
        error_log('School classroom: private attachment cleanup not confirmed');
    }
}


/** Open the server-selected attachment while the caller still holds the class lock. */
function cl_board_file(array $lesson, array $state, string $key): array
{
    if (!preg_match('/^[a-f0-9]{32}$/D', $key) || !isset($state['docs'][$key])) throw new ClassroomError(404, '');
    return [$state['docs'][$key], cl_open_private_file($lesson['id'], $key)];
}

function cl_open_private_file(string $lesson, string $key)
{
    if (!preg_match('/^[a-f0-9]{32}$/D', $key)) throw new ClassroomError(404, '');
    $dir = cl_lesson_dir($lesson, false);
    $path = $dir ? $dir . '/' . $key : null;
    if (!$path || is_link($path) || !is_file($path) || realpath($path) !== $path || !($fp = @fopen($path, 'rb'))) throw new ClassroomError(404, '');
    return $fp;
}

function cl_board_preview(array $lesson, array $state, array $input): array
{
    $image = cl_public_preview($lesson, $state);
    if (!$image || ($input['preview'] ?? null) !== $image['id'] || ($input['doc'] ?? null) !== $state['doc']
        || cl_id($input['page'] ?? null) !== $state['page']) throw new ClassroomError(404, '');
    return [$image, cl_open_private_file($lesson['id'], $image['id'])];
}

function cl_reply_board_file(array $doc, $file, bool $preview = false): void
{
    $size = $doc['bytes'];
    $pdf = $doc['mime'] === 'application/pdf';
    $range = $_SERVER['HTTP_RANGE'] ?? null;
    $spans = [[0, $size-1]];
    if ($pdf || $preview) {
        // Preserve the representation and offsets, including on hosts that gzip PHP output.
        ini_set('zlib.output_compression', '0');
        header('Cache-Control: no-store, private, no-transform');
        header('Accept-Ranges: bytes');
        if ($range !== null) {
            $spans = cl_pdf_ranges($range, $size);
            if (!$spans || ($preview && count($spans) !== 1)) {
                header('Content-Range: bytes */' . $size);
                throw new ClassroomError(416, '');
            }
            http_response_code(206);
        }
    }
    header($preview ? 'Content-Disposition: inline' : 'Content-Disposition: attachment; filename="' . ($pdf ? 'board.pdf' : 'board-image') . '"');
    if (count($spans) === 1) {
        [$start,$end] = $spans[0];
        $length = $end - $start + 1;
        header('Content-Type: ' . $doc['mime']);
        if (($pdf || $preview) && $range !== null) header("Content-Range: bytes $start-$end/$size");
        header('Content-Length: ' . $length);
        cl_file_span($file, $start, $length);
    } else {
        $boundary = 'baci-' . bin2hex(random_bytes(12));
        $tail = "--$boundary--\r\n";
        $length = strlen($tail);
        $parts = [];
        foreach ($spans as [$start,$end]) {
            $head = "--$boundary\r\nContent-Type: application/pdf\r\nContent-Range: bytes $start-$end/$size\r\n\r\n";
            $bytes = $end - $start + 1;
            $parts[] = [$head,$start,$bytes];
            $length += strlen($head) + $bytes + 2;
        }
        header('Content-Type: multipart/byteranges; boundary=' . $boundary);
        header('Content-Length: ' . $length);
        foreach ($parts as [$head,$start,$bytes]) {
            if (connection_aborted()) return;
            echo $head;
            cl_file_span($file, $start, $bytes);
            echo "\r\n";
        }
        echo $tail;
    }
}
