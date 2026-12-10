# 0.4.42 — «زحمت تدریس نباید از بین برود»

Site-only update: classroom 0.4.41 → 0.4.42, Site Manager 0.1.52 → 0.1.53.

## The one rule
If the teacher pressed record once, that hour becomes a film and is delivered.
A bell ending, a forgotten close, a dropped connection, an admin closing late —
none of them may destroy a lesson.

## Fixed
- **Close after the bell deadline** now queues render → bot → group instead of discarding.
  The dead line is no longer a kill switch (`cl_rec_close_choice`/`cl_rec_finish`/poll).
- **Pressing record is consent.** Only an explicit «نه» at close drops the film.
  An expired bell, an abandoned bell, or a lost close request keeps it (`settled_by=outage`).
- **Friday practice** keeps its strict consent and its two-hour cap; a revoked grant purges.
- **Caps** 32→48 parts, 16→48 sources: a runaway guard, not a class budget.
- **Retries** now spread over hours with real backoff; `retry-render` accepts `failed`;
  raw data is never thrown away; `retry-capture` resumes from disk and restores retention.
- **Recorder resilience:** `recover_marker()` seals a worker-killed `.capturing` into
  `source-NNN.baci`; failed starts delete their own leftovers; `parts` is reported after
  each successful start so the server knows the hour exists.
- **Lenient seal:** any checkpoint on disk keeps the film when the room is gone.
- **Admin view:** two-step confirm on drop-film / drop-send; drop-film forbidden while
  recording; honest failure reasons (space/provider/capture/destination); outage stage.
- **Toolchain:** `php-zip` added locally so `classroom-removal-recovery`,
  `classroom-runtime-recovery` and `plugin-manager` tests run (environment only, not shipped).

## Verification
- PHP: 12/12 classroom suites + plugin-manager — PASS
- Python: 200 passed, 8 known pre-existing failures (identical on the 0.4.41 baseline)
- JS: 100/100
- Release geometry: `tests/test_classroom_site_release.py` — 30/30
- Plugin manifest SHA-256: `7a9bf7bc2c84ed8d637569e70f73df86cf118a4d1f91a2202963d26c79114e15`
