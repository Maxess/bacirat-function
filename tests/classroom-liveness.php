<?php
// Prove that a stale sample clock alone can no longer report a live bell as paused.
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
$fail = 0;
function must(bool $ok, string $what): void { global $fail; if (!$ok) { $fail++; fwrite(STDERR, "FAIL $what\n"); } }
// Mirror the phase expression api.php builds for the pupil page.
$phaseOf = static function (array $l, int $now): string {
    $expired = $now >= $l['deadline'] || $l['date'] !== cl_day($now)->format('Y-m-d');
    $live = !$expired && cl_lesson_live($l, $now);
    return $expired ? 'closing' : ($l['phase'] === 'waiting-teacher' ? 'waiting-teacher'
        : ($live ? 'live' : ($l['phase'] === 'live' ? 'paused' : $l['phase'])));
};
$now = 1_800_000_000;
$base = ['id'=>'L','phase'=>'live','deadline'=>$now + 3600, 'date'=>cl_day($now)->format('Y-m-d'),
    'staff'=>['teacher-1'=>'PA_t'], 'pulses'=>['teacher-1'=>['sid'=>'PA_t','at'=>$now-2]], 'room'=>'r'];

// 1) A teacher who is pulsing keeps the bell live however long since the last sample. A background
//    pupil tab polls every 12 s and the sample TTL was 11 s, so this used to read as 'paused'.
$l = $base + ['sample'=>$now - 45];
must(cl_has_staff($l,$now), 'the teacher pulse is fresh');
must($phaseOf($l,$now) === 'live', 'a stale sample does not pause a bell whose teacher is present');

// 2) A teacher who has gone quiet: the bell stays live for the pupils through the grace.
$l = ['pulses'=>['teacher-1'=>['sid'=>'PA_t','at'=>$now-40]]] + $base + ['sample'=>$now-40];
must(!cl_has_staff($l,$now), 'the teacher pulse has expired');
must($phaseOf($l,$now) === 'live', 'a teacher drop reports live inside the grace, never paused');

// 3) The same, four minutes deep, with a very stale sample.
$l['outage_since'] = $now - 240; $l['sample'] = $now - 240;
must($phaseOf($l,$now) === 'live', 'four minutes into an outage the class is still live to pupils');

// 4) Past the grace the page is finally allowed to say the teacher is gone.
$l['outage_since'] = $now - CL_TEACHER_GRACE - 1;
must($phaseOf($l,$now) === 'waiting-teacher' || $phaseOf($l,$now) === 'paused',
    'past the grace the waiting state is correct');

// 5) A real deadline still closes it: the sample clock is not the only guard.
$l = $base; $l['sample'] = $now-1; $l['deadline'] = $now;
must($phaseOf($l,$now) === 'closing', 'the bell deadline still closes the class');

echo $fail ? "FAILED $fail\n" : "PASS the sample clock no longer decides whether a class is live\n";
exit($fail ? 1 : 0);
