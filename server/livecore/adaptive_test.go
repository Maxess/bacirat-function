package livecore

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

var errMissing = errors.New("missing fixture")

var errRoomNotDegraded = errors.New("room not degraded")
var errRoomNotRestored = errors.New("room not restored")

func testConfig(mut ...func(*AdaptiveConfig)) AdaptiveConfig {
	cfg := DefaultAdaptiveConfig()
	cfg.Mode = ModeEnforce
	cfg.MinResidenceSec = 0
	cfg.CooldownSec = 0
	cfg.SamplesEnter = 3
	cfg.SamplesExit = 6
	for _, m := range mut {
		m(&cfg)
	}
	return cfg
}

func hotSys(pct float64) systemSample {
	return systemSample{Valid: true, CPUQuotaPct: pct, CPUHostPct: 50, DiskFree: 500 << 30}
}
func coolSys() systemSample {
	return systemSample{Valid: true, CPUQuotaPct: 10, CPUHostPct: 15, DiskFree: 500 << 30}
}

func voiceMedia(ms int64) mediaSample { return mediaSample{Valid: true, VoiceAgeMaxMs: ms} }

// critSys is a RED-level sample that is NOT an emergency override (disk
// below the red line, CPU only elevated) — proves the stepwise ladder
// independently of the emergency path.
func critSys() systemSample {
	return systemSample{Valid: true, CPUQuotaPct: 85, CPUHostPct: 50, DiskFree: 1 << 30}
}
func okMedia() mediaSample { return mediaSample{Valid: true} }

func newTestAdaptive(cfg AdaptiveConfig) (*Adaptive, *[]HealthState) {
	var calls []HealthState
	a := NewAdaptive(cfg, "", func(st HealthState, _ AdaptiveConfig) { calls = append(calls, st) })
	return a, &calls
}

func stateOf(a *Adaptive) HealthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

// ---- configuration ----

func TestAdaptiveConfigValidate(t *testing.T) {
	def := DefaultAdaptiveConfig()
	if e := def.Validate(); e != nil {
		t.Fatal(e)
	}
	cases := []AdaptiveConfig{
		func() AdaptiveConfig { c := DefaultAdaptiveConfig(); c.Mode = "nope"; return c }(),
		func() AdaptiveConfig { c := DefaultAdaptiveConfig(); c.YellowCPU, c.RedCPU = 90, 80; return c }(),
		func() AdaptiveConfig {
			c := DefaultAdaptiveConfig()
			c.YellowVoiceMs, c.RedVoiceMs = 500, 400
			return c
		}(),
		func() AdaptiveConfig { c := DefaultAdaptiveConfig(); c.SamplesEnter = 0; return c }(),
		func() AdaptiveConfig { c := DefaultAdaptiveConfig(); c.MaxClassrooms = -1; return c }(),
		func() AdaptiveConfig { c := DefaultAdaptiveConfig(); c.YellowDiskGB, c.RedDiskGB = 5, 10; return c }(),
	}
	for i, c := range cases {
		if e := c.Validate(); e == nil {
			t.Fatalf("case %d accepted invalid config", i)
		}
	}
}

// ---- state machine ----

func TestAdaptiveHysteresisAndSpikes(t *testing.T) {
	cfg := testConfig()
	a, _ := newTestAdaptive(cfg)
	base := float64(time.Now().UnixMilli()) / 1000
	// A single spike must not change anything.
	a.tick(hotSys(90), okMedia(), base+5)
	if stateOf(a) != StateGreen {
		t.Fatal("single spike changed state")
	}
	// Oscillation around the threshold must not flap: streak resets.
	for i := 0; i < 10; i++ {
		if i%2 == 0 {
			a.tick(hotSys(80), okMedia(), base+float64(10+i*5))
		} else {
			a.tick(coolSys(), okMedia(), base+float64(10+i*5))
		}
	}
	if stateOf(a) != StateGreen {
		t.Fatalf("oscillation flapped to %v", stateOf(a))
	}
	// Three consecutive elevated samples enter YELLOW.
	for i := 0; i < 3; i++ {
		a.tick(hotSys(80), okMedia(), base+100+float64(i*5))
	}
	if stateOf(a) != StateYellow {
		t.Fatalf("state = %v, want YELLOW", stateOf(a))
	}
	// Exit needs SamplesExit consecutive healthy samples (5 is not enough).
	for i := 0; i < 5; i++ {
		a.tick(coolSys(), okMedia(), base+200+float64(i*5))
	}
	if stateOf(a) != StateYellow {
		t.Fatalf("recovered too early: %v", stateOf(a))
	}
	a.tick(coolSys(), okMedia(), base+200+5*5)
	if stateOf(a) != StateGreen {
		t.Fatalf("state = %v, want GREEN", stateOf(a))
	}
}

func TestAdaptiveRedLadderGradualRecovery(t *testing.T) {
	cfg := testConfig()
	a, _ := newTestAdaptive(cfg)
	base := float64(time.Now().UnixMilli()) / 1000
	now := base
	// Sustained critical load: GREEN → YELLOW (one step) → RED (one step).
	for i := 0; i < 3; i++ {
		a.tick(critSys(), okMedia(), now)
		now += 5
	}
	if stateOf(a) != StateYellow {
		t.Fatalf("after first streak: %v want YELLOW", stateOf(a))
	}
	for i := 0; i < 3; i++ {
		a.tick(critSys(), okMedia(), now)
		now += 5
	}
	if stateOf(a) != StateRed {
		t.Fatalf("after second streak: %v want RED", stateOf(a))
	}
	// Recovery is gradual: even a long healthy streak steps RED → YELLOW
	// first; GREEN requires another full exit streak.
	for i := 0; i < 20; i++ {
		a.tick(coolSys(), okMedia(), now)
		now += 5
	}
	if stateOf(a) != StateGreen {
		t.Fatalf("state = %v, want GREEN (via YELLOW)", stateOf(a))
	}
	hist := a.State()["history"].([]transition)
	if len(hist) < 3 {
		t.Fatalf("history = %+v", hist)
	}
	if hist[0].To != "YELLOW" || hist[1].To != "RED" || hist[2].To != "YELLOW" {
		t.Fatalf("ladder = %+v", hist)
	}
}

func TestAdaptiveCooldownPreventsFlapping(t *testing.T) {
	cfg := testConfig(func(c *AdaptiveConfig) { c.CooldownSec = 60; c.MinResidenceSec = 60 })
	a, _ := newTestAdaptive(cfg)
	base := float64(time.Now().UnixMilli()) / 1000
	now := base + 60 // satisfy MinResidence before the first transition
	for i := 0; i < 3; i++ {
		a.tick(hotSys(80), okMedia(), now)
		now += 5
	}
	if stateOf(a) != StateYellow {
		t.Fatalf("want YELLOW, got %v", stateOf(a))
	}
	// Healthy samples arrive but both cooldown and residence block exit.
	for i := 0; i < 6; i++ {
		a.tick(coolSys(), okMedia(), now)
		now += 5
	}
	if stateOf(a) != StateYellow {
		t.Fatalf("cooldown/residence bypassed: %v", stateOf(a))
	}
	// After cooldown+residence elapse, one more exit streak completes.
	now += 60
	for i := 0; i < 6; i++ {
		a.tick(coolSys(), okMedia(), now)
		now += 5
	}
	if stateOf(a) != StateGreen {
		t.Fatalf("state = %v, want GREEN", stateOf(a))
	}
}

func TestAdaptiveEmergencyAudioOverride(t *testing.T) {
	cfg := testConfig() // SamplesEnter = 3
	a, _ := newTestAdaptive(cfg)
	base := float64(time.Now().UnixMilli()) / 1000
	// ONE sample of critical audio latency must reach RED immediately.
	a.tick(coolSys(), voiceMedia(500), base)
	if stateOf(a) != StateRed {
		t.Fatalf("emergency audio latency did not escalate: %v", stateOf(a))
	}
	if !a.State()["emergency"].(bool) {
		t.Fatal("emergency flag not set")
	}
}

func TestAdaptiveMissingMetricsNeverEscalate(t *testing.T) {
	cfg := testConfig()
	a, _ := newTestAdaptive(cfg)
	base := float64(time.Now().UnixMilli()) / 1000
	invalid := systemSample{Valid: false, CPUQuotaPct: 99}
	// System sensor failed: media-only healthy evaluation stays GREEN.
	for i := 0; i < 5; i++ {
		a.tick(invalid, okMedia(), base+float64(i*5))
	}
	if stateOf(a) != StateGreen {
		t.Fatalf("sensor failure escalated: %v", stateOf(a))
	}
	// Everything missing: still GREEN, no reasons, no crash.
	for i := 0; i < 5; i++ {
		a.tick(systemSample{}, mediaSample{}, base+100+float64(i*5))
	}
	st := a.State()
	if st["state"] != "GREEN" || len(st["reasons"].([]string)) != 0 {
		t.Fatalf("state=%v reasons=%v", st["state"], st["reasons"])
	}
}

func TestAdaptiveCaptureAndVoiceThresholdsDistinct(t *testing.T) {
	cfg := testConfig()
	a, _ := newTestAdaptive(cfg)
	base := float64(time.Now().UnixMilli()) / 1000
	// Voice healthy (100 ms < 150 yellow), capture elevated (3 s ≥ 2 s).
	media := mediaSample{Valid: true, VoiceAgeMaxMs: 100, CaptureAgeMaxMs: 3000}
	for i := 0; i < 3; i++ {
		a.tick(coolSys(), media, base+float64(i*5))
	}
	st := a.State()
	if st["state"] != "YELLOW" {
		t.Fatalf("state = %v", st["state"])
	}
	reason := strings.Join(st["reasons"].([]string), " ")
	if !strings.Contains(reason, "capture-age") || strings.Contains(reason, "voice-age") {
		t.Fatalf("reasons = %q", reason)
	}
	// And a 10 s capture queue is NOT treated as a voice emergency:
	// voice stays green even when capture is deep red.
	a2, _ := newTestAdaptive(cfg)
	media2 := mediaSample{Valid: true, VoiceAgeMaxMs: 100, CaptureAgeMaxMs: 10000}
	for i := 0; i < 3; i++ {
		a2.tick(coolSys(), media2, base+float64(i*5))
	}
	if stateOf(a2) == StateRed {
		t.Fatal("capture queue escalated as if it were live audio")
	}
}

// ---- admission ----

func setAdaptiveState(a *Adaptive, st HealthState) {
	a.mu.Lock()
	a.state = st
	a.mu.Unlock()
}

func TestAdaptiveAdmissionModes(t *testing.T) {
	base := float64(time.Now().UnixMilli()) / 1000
	// OFF: no records, always allowed.
	off, _ := newTestAdaptive(testConfig(func(c *AdaptiveConfig) { c.Mode = ModeOff }))
	if v, _ := off.admitTicket("new_room", base); v != VerdictAllowed {
		t.Fatalf("off mode verdict = %v", v)
	}
	if n := len(off.State()["decisions"].([]decision)); n != 0 {
		t.Fatalf("off mode recorded %d decisions", n)
	}
	// SHADOW: RED predicts deferral but still allows; recorded as SHADOW_*.
	shadow, _ := newTestAdaptive(testConfig(func(c *AdaptiveConfig) { c.Mode = ModeShadow }))
	setAdaptiveState(shadow, StateRed)
	if v, _ := shadow.admitTicket("new_room", base); v != VerdictAllowed {
		t.Fatalf("shadow blocked: %v", v)
	}
	d := shadow.State()["decisions"].([]decision)
	if len(d) != 1 || d[0].Verdict != "SHADOW_"+string(VerdictDeferred) {
		t.Fatalf("shadow decision = %+v", d)
	}
	// ENFORCE: RED defers new rooms and recordings, joins always allowed.
	enf, _ := newTestAdaptive(testConfig())
	setAdaptiveState(enf, StateRed)
	if v, r := enf.admitTicket("new_room", base); v != VerdictDeferred || !strings.Contains(r, "RED") {
		t.Fatalf("enforce new_room = %v %q", v, r)
	}
	if v, _ := enf.admitTicket("recording", base); v != VerdictDeferred {
		t.Fatalf("enforce recording = %v", v)
	}
	if v, _ := enf.admitTicket("join", base); v != VerdictAllowed {
		t.Fatalf("existing-classroom join blocked in RED: %v", v)
	}
	// ENFORCE YELLOW: new room allowed with degradation.
	setAdaptiveState(enf, StateYellow)
	if v, r := enf.admitTicket("new_room", base); v != VerdictDegraded || !strings.Contains(r, "YELLOW") {
		t.Fatalf("enforce yellow = %v %q", v, r)
	}
	// Static caps: shadow records the prediction and still admits;
	// enforce blocks. Same config, different behavior.
	capped, _ := newTestAdaptive(testConfig(func(c *AdaptiveConfig) { c.MaxParticipants = 10; c.Mode = ModeShadow }))
	capped.setWorkload(1, 10)
	if v, _ := capped.admitTicket("join", base); v != VerdictAllowed {
		t.Fatalf("shadow cap blocked: %v", v)
	}
	d = capped.State()["decisions"].([]decision)
	if len(d) == 0 || d[0].Verdict != "SHADOW_"+string(VerdictDeferred) ||
		!strings.Contains(d[0].Reason, "participant cap") {
		t.Fatalf("shadow cap decision = %+v", d)
	}
	enfCap, _ := newTestAdaptive(testConfig(func(c *AdaptiveConfig) { c.MaxParticipants = 10; c.Mode = ModeEnforce }))
	enfCap.setWorkload(1, 10)
	if v, r := enfCap.admitTicket("join", base); v != VerdictDeferred || !strings.Contains(r, "participant cap") {
		t.Fatalf("enforce cap = %v %q", v, r)
	}
	// Decisions ring is bounded.
	for i := 0; i < 100; i++ {
		enf.record("join", VerdictAllowed, "x", base)
	}
	if n := len(enf.State()["decisions"].([]decision)); n > 64 {
		t.Fatalf("ring grew to %d", n)
	}
}

// ---- gates + enforcement reconciliation ----

func TestAdaptiveGateMaskAndReconcile(t *testing.T) {
	cfg := testConfig()
	a, calls := newTestAdaptive(cfg)
	if m := a.maskFor(StateGreen, cfg); m != 0 {
		t.Fatalf("green mask = %d", m)
	}
	if m := a.maskFor(StateYellow, cfg); m != 1<<gateClassCam {
		t.Fatalf("yellow mask = %d", m)
	}
	if m := a.maskFor(StateRed, cfg); m != 1<<gateClassCam|1<<gateClassScreen {
		t.Fatalf("red mask = %d", m)
	}
	// Entering enforce applies the current state's mask via the hook.
	setAdaptiveState(a, StateYellow)
	if e := a.SetConfig(cfg); e != nil {
		t.Fatal(e)
	}
	if a.gates.Load() != 1<<gateClassCam {
		t.Fatalf("gates = %d", a.gates.Load())
	}
	if len(*calls) != 1 || (*calls)[0] != StateYellow {
		t.Fatalf("apply calls = %v", *calls)
	}
	// Leaving enforce clears gates and restores quality (GREEN hook).
	cfg2 := cfg
	cfg2.Mode = ModeShadow
	if e := a.SetConfig(cfg2); e != nil {
		t.Fatal(e)
	}
	if a.gates.Load() != 0 {
		t.Fatalf("gates not cleared: %d", a.gates.Load())
	}
	if (*calls)[len(*calls)-1] != StateGreen {
		t.Fatalf("restore hook not called: %v", *calls)
	}
}

func TestAdaptivePersistence(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig()
	a, _ := newTestAdaptive(cfg)
	a.mu.Lock()
	a.state = StateYellow
	a.since = 1234
	a.history = []transition{{From: "GREEN", To: "YELLOW", At: 1234, Reasons: []string{"cpu 80"}}}
	a.mu.Unlock()
	a.save(dir)
	b, _ := newTestAdaptive(cfg)
	b.restore(dir)
	st := b.State()
	if st["state"] != "YELLOW" || st["since"].(float64) != 1234 {
		t.Fatalf("restored = %v", st)
	}
	if len(st["history"].([]transition)) != 1 {
		t.Fatal("history lost")
	}
	// Corrupt file: ignored, stays GREEN.
	if e := os.WriteFile(dir+"/adaptive-v1.json", []byte("{oops"), 0o600); e != nil {
		t.Fatal(e)
	}
	c, _ := newTestAdaptive(cfg)
	c.restore(dir)
	if stateOf(c) != StateGreen {
		t.Fatal("corrupt restore not ignored")
	}
}

// ---- quality override ----

func TestApplyAdaptiveQualityRestore(t *testing.T) {
	g := NewGateway("https://test.invalid", "")
	k := Key{"pion:bell-1-abcdefghijklmnop", "abcdefghijklmnop"}
	r, e := g.core.Open(k, time.Now().Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	orig := map[string]string{"teacherCamera": "medium", "studentCamera": "medium", "teacherScreen": "high", "studentScreen": "medium"}
	if e := r.do(func(s *state) error { s.levels = orig; return nil }); e != nil {
		t.Fatal(e)
	}
	cfg := DefaultAdaptiveConfig()
	g.applyAdaptiveState(StateYellow, cfg)
	var levels map[string]string
	var forced bool
	_ = r.do(func(s *state) error { levels, forced = s.levels, s.adaptiveForced; return nil })
	if !forced || levels["studentCamera"] != "low" || levels["studentScreen"] != "low" ||
		levels["teacherCamera"] != "medium" || levels["teacherScreen"] != "high" {
		t.Fatalf("forced levels = %v forced=%v", levels, forced)
	}
	// Idempotent: applying again must not overwrite the saved originals.
	g.applyAdaptiveState(StateRed, cfg)
	_ = r.do(func(s *state) error {
		if s.adaptiveSaved["teacherCamera"] != "medium" {
			t.Fatalf("saved corrupted: %v", s.adaptiveSaved)
		}
		return nil
	})
	// GREEN restores exactly what the staff had chosen.
	g.applyAdaptiveState(StateGreen, cfg)
	_ = r.do(func(s *state) error {
		if s.adaptiveForced || s.levels["teacherCamera"] != "medium" || len(s.levels) != 4 {
			t.Fatalf("restore failed: forced=%v levels=%v", s.adaptiveForced, s.levels)
		}
		return nil
	})
}

// ---- egress class gate ----

func TestEgressClassGate(t *testing.T) {
	var gates atomic.Uint32
	var recoveries atomic.Int64
	tr := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "cam", "class", func() {
		recoveries.Add(1)
	}, &gates)
	tr.queueCap = 32
	p := newProbe("viewer", 96, 333, webrtc.MimeTypeVP8)
	if _, e := tr.bindClass(p, gateClassCam); e != nil {
		t.Fatal(e)
	}
	// Healthy delivery of two frames.
	for seq := uint16(0); seq < 10; seq++ {
		_ = tr.WriteRTP(videoPacket(seq))
	}
	waitCount(t, p, 10)
	// Gate ON at a frame boundary: whole frames suppressed.
	gates.Store(1 << gateClassCam)
	for seq := uint16(10); seq < 20; seq++ {
		_ = tr.WriteRTP(videoPacket(seq))
	}
	time.Sleep(20 * time.Millisecond)
	if n := p.count(); n != 10 {
		t.Fatalf("gated delivery = %d, want 10", n)
	}
	if st := tr.stats(); st.Muted != 10 {
		t.Fatalf("muted = %d, want 10", st.Muted)
	}
	// Gate OFF: suppression ends at the frame boundary and a keyframe is
	// requested so the subscriber resyncs.
	gates.Store(0)
	for seq := uint16(20); seq < 30; seq++ {
		_ = tr.WriteRTP(videoPacket(seq))
	}
	waitCount(t, p, 20)
	if recoveries.Load() < 1 {
		t.Fatal("no recovery keyframe after gate release")
	}
	// Audio bindings never gate: class 0 path untouched.
	var gatesAll atomic.Uint32
	gatesAll.Store(0xFFFF)
	am := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "mic", "class", nil, &gatesAll)
	ap := newProbe("av", 111, 444, webrtc.MimeTypeOpus)
	bindProbe(t, am, ap)
	for i := 0; i < 5; i++ {
		_ = am.WriteRTP(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(i)}, Payload: []byte{0xf8, 0xff, 0xfe}})
	}
	waitCount(t, ap, 5)
	if am.stats().Muted != 0 {
		t.Fatal("audio was gated")
	}
}

// ---- classed track wiring ----

func TestClassedTrackPassthrough(t *testing.T) {
	et := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "cam", "class", nil, nil)
	if got := classedTrack(et, 0); got != et {
		t.Fatal("class 0 must pass the track through unchanged")
	}
	wrapped := classedTrack(et, gateClassCam)
	ct, ok := wrapped.(*classTrack)
	if !ok || ct.class != gateClassCam {
		t.Fatalf("wrap = %T", wrapped)
	}
	// Audio egress never wraps even with a class (defense in depth).
	ae := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "mic", "class", nil, nil)
	if got := classedTrack(ae, gateClassCam); got != ae {
		t.Fatal("audio egress must never be class-wrapped")
	}
}

// ---- telemetry parsing ----

func TestCollectSystemParsesPressureAndFD(t *testing.T) {
	files := map[string]string{
		"/proc/pressure/cpu":    "some avg10=12.34 avg60=1.00 avg300=0.50 total=1\nfull avg10=0.00\n",
		"/proc/pressure/memory": "some avg10=0.00 avg60=0.00 avg300=0.00 total=0\n",
		"/proc/pressure/io":     "some avg10=3.50 avg60=0.10 avg300=0.05 total=9\n",
		"/proc/sys/fs/file-nr":  "4213\t0\t9223372036854775807\n",
		"/proc/stat":            "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 50 0 25 400 25 0 0 0 0 0\n",
	}
	read := func(path string) ([]byte, error) {
		if v, ok := files[path]; ok {
			return []byte(v), nil
		}
		return []byte{}, errMissing
	}
	// serviceRoot resolves from /proc/self/cgroup (real file) — feed it.
	if b, e := os.ReadFile("/proc/self/cgroup"); e == nil {
		files["/proc/self/cgroup"] = string(b)
	}
	prev := loadPoint{At: 100, CPU: 0, Total: 1000, Idle: 900, UDP: 0, RX: 0, TX: 0, WorkerCPU: -1}
	cur := loadPoint{At: 110, CPU: 5e6, Total: 2000, Idle: 1700, UDP: 0, RX: 1000, TX: 2000, WorkerCPU: -1}
	s := collectSystem(true, prev, cur, read)
	if s.PSICPU != 12.34 || s.PSIIO != 3.5 {
		t.Fatalf("psi = %v %v", s.PSICPU, s.PSIIO)
	}
	if s.FDUsed != 4213 {
		t.Fatalf("fd = %d", s.FDUsed)
	}
	// 5e6 µs over a 10 s window = 0.5 core ≈ 50% of one core.
	if s.CPUQuotaPct < 45 || s.CPUQuotaPct > 55 {
		t.Fatalf("cpu = %v", s.CPUQuotaPct)
	}
	if s.RXbps != 800 || s.TXbps != 1600 {
		t.Fatalf("net = %v %v", s.RXbps, s.TXbps)
	}
	if !s.Valid {
		t.Fatal("valid sample marked invalid")
	}
}

// ---- overhead ----

func BenchmarkAdaptiveTick(b *testing.B) {
	a := NewAdaptive(testConfig(), "", func(HealthState, AdaptiveConfig) {})
	base := float64(time.Now().UnixMilli()) / 1000
	sys := hotSys(50)
	media := mediaSample{Valid: true, VoiceAgeMaxMs: 40, EgressQueued: 120, EgressBindings: 40}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		a.tick(sys, media, base+float64(i)*5)
	}
}

// ---- integration: real rooms, real controller, concurrent access ----

// TestAdaptiveMultiRoomIntegration drives the controller against rooms
// opened through the real gateway: quality overrides land in live rooms,
// enforce mode defers only NEW classrooms while joins keep working, and
// concurrent readers race safely with the tick goroutine.
func TestAdaptiveMultiRoomIntegration(t *testing.T) {
	l := start(t)
	g := l.Gateway
	cfg := testConfig(func(c *AdaptiveConfig) { c.MaxClassrooms = 2 })
	g.adaptive = NewAdaptive(cfg, "", g.applyAdaptiveState)
	// Room A opens through the normal ticket path.
	ticketA := l.ticket(0)

	// Concurrent readers while the controller runs.
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			default:
				_ = g.AdaptiveState()
				g.adaptive.admitTicket("join", float64(time.Now().UnixMilli())/1000)
			}
		}
	}()
	defer close(done)

	base := float64(time.Now().UnixMilli()) / 1000
	// Sustained pressure → YELLOW through the real tick loop.
	for i := 0; i < 3; i++ {
		g.adaptive.tick(hotSys(85), okMedia(), base+float64(i*5))
	}
	if st := g.adaptive.State()["state"]; st != "YELLOW" {
		t.Fatalf("state = %v", st)
	}
	if m := g.adaptive.gates.Load(); m != 1<<gateClassCam {
		t.Fatalf("yellow gates = %d", m)
	}
	// Live rooms got the quality reduction with their originals saved.
	g.core.mu.Lock()
	var rooms []*Room
	for _, r := range g.core.rooms {
		rooms = append(rooms, r)
	}
	g.core.mu.Unlock()
	if len(rooms) == 0 {
		t.Fatal("no room opened")
	}
	for i, r := range rooms {
		if e := r.do(func(s *state) error {
			if !s.adaptiveForced || s.levels["studentCamera"] != "low" {
				return errRoomNotDegraded
			}
			return nil
		}); e != nil {
			t.Fatalf("room %d not degraded: %v", i, e)
		}
	}

	// RED: a NEW classroom is deferred, joining room A still succeeds.
	for i := 0; i < 3; i++ {
		g.adaptive.tick(critSys(), okMedia(), base+100+float64(i*5))
	}
	if st := g.adaptive.State()["state"]; st != "RED" {
		t.Fatalf("state = %v", st)
	}
	body, _ := json.Marshal(Request{false, "test2", "epoch", "1", "PA_1", true, l.deadline, "", 0})
	w := httptest.NewRecorder()
	g.Control(w, httptest.NewRequest("POST", "/ticket", bytes.NewReader(body)))
	if w.Code == 200 {
		t.Fatalf("new classroom admitted in RED: %s", w.Body.String())
	}
	// Existing classroom join: still 200 (protect the experience).
	w2 := httptest.NewRecorder()
	bodyA, _ := json.Marshal(Request{false, "test", "epoch", "0", "PA_0", true, l.deadline, "", 0})
	g.Control(w2, httptest.NewRequest("POST", "/ticket", bytes.NewReader(bodyA)))
	if w2.Code != 200 {
		t.Fatalf("existing join blocked in RED: %d %s", w2.Code, w2.Body.String())
	}
	_ = ticketA

	// GREEN again: rooms restored verbatim, gates cleared.
	for i := 0; i < 12; i++ {
		g.adaptive.tick(coolSys(), okMedia(), base+200+float64(i*5))
	}
	if st := g.adaptive.State()["state"]; st != "GREEN" {
		t.Fatalf("state = %v", st)
	}
	if m := g.adaptive.gates.Load(); m != 0 {
		t.Fatalf("green gates = %d", m)
	}
	for i, r := range rooms {
		if e := r.do(func(s *state) error {
			if s.adaptiveForced || len(s.levels) != 4 {
				return errRoomNotRestored
			}
			return nil
		}); e != nil {
			t.Fatalf("room %d restore failed: %v", i, e)
		}
	}
}
