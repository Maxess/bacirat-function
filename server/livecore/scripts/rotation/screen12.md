# Screen / recording regression, class12

Use the disposable portal fixture described in `../portal-browser.cjs`, Chromium with synthetic devices, `PORTAL_FIXTURE=... MOVIE_TEST=1 SCREEN_SYNC=1 node scripts/browser.cjs /tmp/baci` from livecore. Never uses a real account or screen. A short fake getDisplayMedia check precedes recording. The timed probe instead supplies a canvas (960×540, explicit frame requests every 83 ms) and Web Audio via the same sharing interface. A moving block, alternating light and tone, camera and board run concurrently. Decode the deferred MP4 with `check_sync.py DIR screen`; positive offsets mean video later than audio. Excludes first 10 seconds of warmup and final 400 ms of teardown. 15 fps video and 20 ms audio windows limit time resolution.

Before disabling graph reinitialization, a changing-resolution VP8 input had zero measured brightness changes in the final window despite continued audio. With the graph fix alone, an overloaded automatic 1280×720 canvas still lagged; this is not proof that external desktop capture can never backlog. The final fixture uses explicit sampling rather than the original free-running source. The independent `test_resolution_switch_does_not_reset_overlays` covers changing VP8 dimensions.

| Run | MP4 seconds | video minus audio (ms) | duration difference (ms) |
|---|---:|---|---:|
| local binary |27.07|53,13,73,33,93,53,80,40|−27|
| packaged engine and portal JS |27.00|53,53,73,53,93,73,100,60|13|

The packaged receiver counted 292 decoded frames over ~24.2 seconds. This is a local two-browser regression, not a WAN or 300-person test. Separate publisher sessions do not trust each other's wall clocks. Missing or implausible RTCP sender references fall back to server timing.
