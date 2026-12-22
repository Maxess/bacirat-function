package livecore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// Adaptive capacity controller (Phase 4).
//
// One evaluation per existing 5-second SampleCapacity tick: system + media
// telemetry in, an explainable GREEN/YELLOW/RED decision out, then — only
// when Mode == "enforce" — reversible actions: role-aware video class gates,
// temporary student quality reduction and admission verdicts. Shadow mode
// computes and logs the same decisions without touching classroom behavior;
// "off" preserves pre-Phase-4 behavior exactly.

type HealthState uint8

const (
	StateGreen HealthState = iota
	StateYellow
	StateRed
)

func (s HealthState) String() string {
	switch s {
	case StateYellow:
		return "YELLOW"
	case StateRed:
		return "RED"
	default:
		return "GREEN"
	}
}

type AdaptiveMode string

const (
	ModeOff     AdaptiveMode = "off"
	ModeShadow  AdaptiveMode = "shadow"
	ModeEnforce AdaptiveMode = "enforce"
)

type Verdict string

const (
	VerdictAllowed  Verdict = "ALLOWED"
	VerdictDegraded Verdict = "ALLOWED_WITH_DEGRADATION"
	VerdictDeferred Verdict = "DEFERRED"
	VerdictRejected Verdict = "REJECTED"
)

// Video subscription classes (bitmask in Adaptive.gates). Only these two
// exist: audio, teacher content and the board are never classed, so they
// can never be gated.
const (
	gateClassCam uint8 = 1 << iota
	gateClassScreen
)

// AdaptiveConfig is validated, bounded, has safe defaults and round-trips
// through preferences.features JSON (absent block ⇒ defaults ⇒ shadow).
type AdaptiveConfig struct {
	Mode AdaptiveMode `json:"mode"`

	// Resource entry/exit thresholds. Percent of engine quota unless noted.
	YellowCPU, RedCPU             float64 // cgroup CPU % of quota
	YellowHost, RedHost           float64 // whole-VPS CPU %
	YellowMem, RedMem             float64 // cgroup memory % of memory.max
	YellowPSI, RedPSI             float64 // PSI some avg10
	YellowVoiceMs, RedVoiceMs     int64   // live voice drain age (audio protection)
	YellowDepth, RedDepth         int     // avg egress video queue depth per binding
	YellowCaptureMs, RedCaptureMs int64   // recording queue age — SEPARATE from voice
	YellowUDP, RedUDP             int64   // UDP buffer errors per sample
	YellowDiskGB, RedDiskGB       int64   // free disk floor (lower is worse)

	// Hysteresis.
	SamplesEnter, SamplesExit    int
	MinResidenceSec, CooldownSec int

	// Admission caps (0 = unlimited; the static seat limits always apply).
	MaxClassrooms, MaxParticipants int

	// Shedding policy (role-aware; teacher content is never touched).
	GateStudentCam    bool `json:"gateStudentCam"`
	GateStudentScreen bool `json:"gateStudentScreen"`
	QualityReduce     bool `json:"qualityReduce"`
}

func DefaultAdaptiveConfig() AdaptiveConfig {
	return AdaptiveConfig{
		Mode:      ModeShadow, // safe default: compute and log, never act
		YellowCPU: 75, RedCPU: 92,
		YellowHost: 85, RedHost: 95,
		YellowMem: 80, RedMem: 95,
		YellowPSI: 15, RedPSI: 40,
		YellowVoiceMs: 150, RedVoiceMs: 400,
		YellowDepth: 48, RedDepth: 96,
		YellowCaptureMs: 2000, RedCaptureMs: 6000,
		YellowUDP: 2, RedUDP: 10,
		YellowDiskGB: 10, RedDiskGB: 5,
		SamplesEnter: 3, SamplesExit: 6,
		MinResidenceSec: 30, CooldownSec: 15,
		GateStudentCam: true, GateStudentScreen: true, QualityReduce: true,
	}
}

func (c *AdaptiveConfig) Validate() error {
	mode := AdaptiveMode(c.Mode)
	if mode != ModeOff && mode != ModeShadow && mode != ModeEnforce {
		return ErrInvalid
	}
	pct := func(v float64) bool { return v > 0 && v <= 100 }
	if !pct(c.YellowCPU) || !pct(c.RedCPU) || c.YellowCPU >= c.RedCPU ||
		!pct(c.YellowHost) || !pct(c.RedHost) || c.YellowHost >= c.RedHost ||
		!pct(c.YellowMem) || !pct(c.RedMem) || c.YellowMem >= c.RedMem ||
		!pct(c.YellowPSI) || !pct(c.RedPSI) || c.YellowPSI >= c.RedPSI {
		return ErrInvalid
	}
	if c.YellowVoiceMs < 50 || c.YellowVoiceMs >= c.RedVoiceMs || c.RedVoiceMs > 10000 ||
		c.YellowCaptureMs < 100 || c.YellowCaptureMs >= c.RedCaptureMs || c.RedCaptureMs > 60000 {
		return ErrInvalid
	}
	if c.YellowDepth <= 0 || c.YellowDepth >= c.RedDepth || c.RedDepth > 10000 ||
		c.YellowUDP < 0 || c.YellowUDP >= c.RedUDP || c.RedUDP > 10000 ||
		c.YellowDiskGB <= 0 || c.YellowDiskGB <= c.RedDiskGB || c.RedDiskGB > 10000 {
		return ErrInvalid
	}
	if c.SamplesEnter < 1 || c.SamplesEnter > 60 || c.SamplesExit < 1 || c.SamplesExit > 120 ||
		c.MinResidenceSec < 0 || c.MinResidenceSec > 3600 || c.CooldownSec < 0 || c.CooldownSec > 3600 {
		return ErrInvalid
	}
	if c.MaxClassrooms < 0 || c.MaxClassrooms > 1000 || c.MaxParticipants < 0 || c.MaxParticipants > 10000 {
		return ErrInvalid
	}
	return nil
}

// mediaSample aggregates roomHealth into the controller's media dimensions.
// Voice (live delivery) and capture (recording queue) stay distinct — a
// ten-second capture queue is never an acceptable real-time audio latency.
type mediaSample struct {
	Valid           bool
	Rooms           int
	Online          int
	Subscriptions   int
	VoiceAgeMaxMs   int64
	EgressQueued    int
	EgressBindings  int
	EgressSlow      int
	CaptureAgeMaxMs int64
	Recording       int
}

func mediaFrom(rooms map[string]roomHealth) mediaSample {
	m := mediaSample{Valid: true, Rooms: len(rooms)}
	for _, h := range rooms {
		m.Online += h.Online
		m.Subscriptions += h.Subscriptions
		if int64(h.VoiceAgeMs) > m.VoiceAgeMaxMs {
			m.VoiceAgeMaxMs = int64(h.VoiceAgeMs)
		}
		m.EgressQueued += h.EgressQueued
		m.EgressBindings += h.EgressBindings
		m.EgressSlow += h.SlowRx
		if int64(h.CaptureAgeMs) > m.CaptureAgeMaxMs {
			m.CaptureAgeMaxMs = int64(h.CaptureAgeMs)
		}
		if h.Recording {
			m.Recording++
		}
	}
	return m
}

type dimSample struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Yellow float64 `json:"yellow"`
	Red    float64 `json:"red"`
	Level  int     `json:"level"`
	Unit   string  `json:"unit,omitempty"`
}

type transition struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	At      float64  `json:"at"`
	Reasons []string `json:"reasons"`
}

type decision struct {
	At      float64 `json:"at"`
	Kind    string  `json:"kind"`
	Verdict string  `json:"verdict"`
	Reason  string  `json:"reason"`
	State   string  `json:"state"`
}

// Adaptive is the controller owned by one Gateway.
type Adaptive struct {
	mu          sync.Mutex
	cfg         AdaptiveConfig
	state       HealthState
	since       float64 // unix seconds of current state
	lastChange  float64
	enterStreak int
	exitStreak  int
	emergency   bool
	history     []transition // ring ≤64
	decisions   []decision   // ring ≤64
	reasons     []string
	dims        []dimSample
	lastSys     systemSample
	lastMedia   mediaSample

	gates atomic.Uint32 // egress class mask (enforce only)

	apply func(state HealthState, cfg AdaptiveConfig) // gateway hook (rooms/quality)
	dir   string                                      // journal dir for transition persistence

	// Workload counters (SampleCapacity aggregates) + worker backlog pushed
	// by the portal — livecore never touches the database.
	rooms          atomic.Int64
	participants   atomic.Int64
	backlogWorking atomic.Int64
	backlogQueued  atomic.Int64
}

func NewAdaptive(cfg AdaptiveConfig, dir string, apply func(HealthState, AdaptiveConfig)) *Adaptive {
	return &Adaptive{cfg: cfg, dir: dir, state: StateGreen, since: float64(time.Now().UnixMilli()) / 1000, apply: apply}
}

func (a *Adaptive) Config() AdaptiveConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetConfig validates and applies new configuration at runtime (settings
// save / boot). Existing rooms are never restarted.
func (a *Adaptive) SetConfig(cfg AdaptiveConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg = cfg
	mode := cfg.Mode
	st := a.state
	a.mu.Unlock()
	// Mode changes must immediately reconcile enforcement with the current
	// state (leaving enforce ⇒ gates cleared; entering enforce ⇒ applied).
	a.reconcile(mode, st)
	return nil
}

func (a *Adaptive) reconcile(mode AdaptiveMode, st HealthState) {
	switch mode {
	case ModeEnforce:
		a.gates.Store(a.maskFor(st, a.Config()))
		if a.apply != nil {
			a.apply(st, a.Config())
		}
	default:
		a.gates.Store(0)
		if a.apply != nil {
			a.apply(StateGreen, a.Config()) // restore any forced quality
		}
	}
}

// maskFor maps a state to the gated class bitmask under the policy flags.
func (a *Adaptive) maskFor(st HealthState, cfg AdaptiveConfig) uint32 {
	if st < StateYellow {
		return 0
	}
	var mask uint32
	if cfg.GateStudentCam {
		mask |= 1 << gateClassCam
	}
	if st >= StateRed && cfg.GateStudentScreen {
		mask |= 1 << gateClassScreen
	}
	return mask
}

// evaluate is the pure decision core: worst active dimension, with reasons.
// Missing or invalid samples never escalate (a sensor failure is not a
// capacity emergency).
func evaluate(sys systemSample, media mediaSample, cfg AdaptiveConfig) (level int, dims []dimSample, reasons []string, emergency bool) {
	add := func(name string, value, yellow, red float64, unit string, lowerBad bool) {
		if yellow <= 0 && red <= 0 {
			return
		}
		lvl := 0
		switch {
		case lowerBad:
			if value <= red {
				lvl = 2
			} else if value <= yellow {
				lvl = 1
			}
		default:
			if value >= red {
				lvl = 2
			} else if value >= yellow {
				lvl = 1
			}
		}
		d := dimSample{Name: name, Value: value, Yellow: yellow, Red: red, Level: lvl, Unit: unit}
		dims = append(dims, d)
		if lvl > level {
			level = lvl
		}
		if lvl > 0 {
			reasons = append(reasons, reasonLine(d, lowerBad))
		}
	}
	gb := func(v float64) float64 { return v * 1024 * 1024 * 1024 }
	// System dimensions (only when the sample itself is valid).
	if sys.Valid {
		add("cpu", sys.CPUQuotaPct, cfg.YellowCPU, cfg.RedCPU, "%", false)
		add("host-cpu", sys.CPUHostPct, cfg.YellowHost, cfg.RedHost, "%", false)
		add("psi-cpu", sys.PSICPU, cfg.YellowPSI, cfg.RedPSI, "", false)
		if sys.MemMax > 0 {
			add("memory", float64(sys.MemBytes)/float64(sys.MemMax)*100, cfg.YellowMem, cfg.RedMem, "%", false)
		}
		add("udp-errors", float64(sys.UDPErr), float64(cfg.YellowUDP), float64(cfg.RedUDP), "", false)
		add("disk-free", float64(sys.DiskFree), gb(float64(cfg.YellowDiskGB)), gb(float64(cfg.RedDiskGB)), "B", true)
	}
	// Media dimensions.
	if media.Valid {
		// Audio first: the protected signal.
		add("voice-age", float64(media.VoiceAgeMaxMs), float64(cfg.YellowVoiceMs), float64(cfg.RedVoiceMs), "ms", false)
		if media.EgressBindings > 0 {
			depth := float64(media.EgressQueued) / float64(media.EgressBindings)
			add("video-depth", depth, float64(cfg.YellowDepth), float64(cfg.RedDepth), "", false)
		}
		add("capture-age", float64(media.CaptureAgeMaxMs), float64(cfg.YellowCaptureMs), float64(cfg.RedCaptureMs), "ms", false)
	}
	// Critical audio latency or CPU/memory red lines escalate immediately.
	emergency = level >= 2 && (media.Valid && media.VoiceAgeMaxMs >= cfg.RedVoiceMs ||
		sys.Valid && (sys.CPUQuotaPct >= cfg.RedCPU || sys.MemMax > 0 && float64(sys.MemBytes)/float64(sys.MemMax)*100 >= cfg.RedMem))
	return level, dims, reasons, emergency
}

func reasonLine(d dimSample, lowerBad bool) string {
	unit := d.Unit
	switch {
	case lowerBad:
		return d.Name + " " + ftoa(d.Value) + unit + " ≤ " + ftoa(d.Yellow) + unit
	default:
		return d.Name + " " + ftoa(d.Value) + unit + " ≥ " + ftoa(d.Yellow) + unit
	}
}

func ftoa(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// tick runs once per SampleCapacity sample (single goroutine). It applies
// hysteresis: entry needs SamplesEnter consecutive elevated samples (or an
// emergency), exit needs SamplesExit consecutive healthy samples plus the
// cooldown, and recovery steps down one level at a time.
func (a *Adaptive) tick(sys systemSample, media mediaSample, now float64) {
	level, dims, reasons, emerg := evaluate(sys, media, a.Config())

	a.mu.Lock()
	cfg := a.cfg
	if cfg.Mode == ModeOff {
		a.mu.Unlock()
		return
	}
	a.lastSys, a.lastMedia, a.dims, a.reasons = sys, media, dims, reasons
	cur := int(a.state)
	changed := false
	target := cur
	switch {
	case level > cur:
		if emerg {
			a.enterStreak = cfg.SamplesEnter // single-sample escalation
			a.emergency = true
		} else {
			a.enterStreak++
			a.emergency = false
		}
		a.exitStreak = 0
		if a.enterStreak >= cfg.SamplesEnter && (emerg || now-a.since >= float64(cfg.MinResidenceSec)) {
			if emerg {
				target = level // critical override: straight to the critical level
			} else {
				target = cur + 1 // otherwise one step at a time
			}
		}
	case level < cur:
		a.exitStreak++
		a.enterStreak = 0
		a.emergency = false
		if a.exitStreak >= cfg.SamplesExit && now-a.lastChange >= float64(cfg.CooldownSec) && now-a.since >= float64(cfg.MinResidenceSec) {
			target = cur - 1 // RED → YELLOW first; GREEN needs another streak
		}
	default:
		a.enterStreak, a.exitStreak, a.emergency = 0, 0, false
	}
	if target != cur {
		from := a.state
		a.state = HealthState(target)
		a.since = now
		a.lastChange = now
		a.enterStreak, a.exitStreak = 0, 0
		changed = true
		a.history = appendRing(a.history, transition{From: from.String(), To: a.state.String(), At: now, Reasons: reasons}, 64)
	}
	mode := cfg.Mode
	st := a.state
	a.mu.Unlock()

	if changed {
		if mode == ModeEnforce {
			a.gates.Store(a.maskFor(st, cfg))
			if a.apply != nil {
				a.apply(st, cfg)
			}
		} else {
			// Shadow: record what enforcement WOULD do.
			would := a.maskFor(st, cfg)
			a.record("shed", Verdict("SHADOW"), "would gate mask="+utoa(would)+" state="+st.String(), now)
		}
		a.save(a.dir)
	}
}

// record appends an admission/shadow decision to the bounded ring.
func (a *Adaptive) record(kind string, verdict Verdict, reason string, now float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.decisions = appendRing(a.decisions, decision{At: now, Kind: kind, Verdict: string(verdict), Reason: reason, State: a.state.String()}, 64)
}

// admitTicket is the admission controller (§8). Kinds: "new_room", "join",
// "recording". The state-derived verdict is always computed; ModeEnforce
// applies it, ModeShadow records the identical verdict as hypothetical and
// still allows, ModeOff preserves pre-Phase-4 behavior exactly. Static
// caps (MaxClassrooms/MaxParticipants) are configuration and apply in
// every mode.
func (a *Adaptive) admitTicket(kind string, now float64) (Verdict, string) {
	a.mu.Lock()
	cfg := a.cfg
	st := a.state
	a.mu.Unlock()
	if cfg.Mode == ModeOff {
		return VerdictAllowed, ""
	}
	verdict, reason := VerdictAllowed, "within capacity"
	if cfg.MaxClassrooms > 0 && kind == "new_room" && a.rooms.Load() >= int64(cfg.MaxClassrooms) {
		verdict, reason = VerdictDeferred, "classroom cap reached"
	}
	if cfg.MaxParticipants > 0 && kind != "new_room" && a.participants.Load() >= int64(cfg.MaxParticipants) {
		verdict, reason = VerdictDeferred, "participant cap reached"
	}
	if verdict == VerdictAllowed {
		switch {
		case st >= StateRed && kind == "new_room":
			verdict, reason = VerdictDeferred, "critical capacity pressure (RED): new classrooms deferred"
		case st >= StateRed && kind == "recording":
			verdict, reason = VerdictDeferred, "critical capacity pressure (RED): new recordings deferred"
		case st >= StateYellow && kind == "new_room":
			verdict, reason = VerdictDegraded, "elevated pressure (YELLOW): would admit with student video gated and reduced quality"
		}
		// Joins to existing classrooms are always allowed: established
		// rooms must never be disrupted to improve a capacity metric.
	}
	if cfg.Mode != ModeEnforce {
		if verdict != VerdictAllowed {
			// Hypothetical: record the prediction, keep real behavior.
			a.record(kind, Verdict("SHADOW_"+string(verdict)), reason, now)
			return VerdictAllowed, ""
		}
		a.record(kind, verdict, reason, now)
		return verdict, reason
	}
	a.record(kind, verdict, reason, now)
	return verdict, reason
}

// setWorkload feeds the room/participant aggregates (SampleCapacity).
func (a *Adaptive) setWorkload(rooms, participants int64) {
	a.rooms.Store(rooms)
	a.participants.Store(participants)
}

// State exposes everything the administrator pulse needs (§10).
func (a *Adaptive) State() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	dur := float64(0)
	if a.since > 0 {
		dur = a.lastSys.At - a.since
		if dur < 0 {
			dur = 0
		}
	}
	return map[string]any{
		"mode":      string(a.cfg.Mode),
		"state":     a.state.String(),
		"since":     a.since,
		"duration":  dur,
		"reasons":   append([]string(nil), a.reasons...),
		"dims":      append([]dimSample(nil), a.dims...),
		"gates":     a.gates.Load(),
		"emergency": a.emergency,
		"history":   append([]transition(nil), a.history...),
		"decisions": append([]decision(nil), a.decisions...),
		"backlog":   map[string]int64{"working": a.backlogWorking.Load(), "queued": a.backlogQueued.Load()},
		"cpu":       a.lastSys.CPUQuotaPct,
		"psi":       a.lastSys.PSICPU,
		"voiceMs":   a.lastMedia.VoiceAgeMaxMs,
		"note":      "capacity figures are predicted from learned load, not proven limits",
	}
}

func (a *Adaptive) SetBacklog(working, queued int64) {
	a.backlogWorking.Store(working)
	a.backlogQueued.Store(queued)
}

// persistence: transitions only (rare), never per-sample writes.
func (a *Adaptive) save(dir string) {
	if dir == "" {
		return
	}
	a.mu.Lock()
	data, err := json.Marshal(map[string]any{"state": a.state, "since": a.since, "history": a.history})
	a.mu.Unlock()
	if err != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".adaptive-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, _ = f.Write(data)
	if f.Close() == nil {
		_ = os.Rename(f.Name(), filepath.Join(dir, "adaptive-v1.json"))
	}
}

func (a *Adaptive) restore(dir string) {
	if dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "adaptive-v1.json"))
	if err != nil {
		return
	}
	var saved struct {
		State   int          `json:"state"`
		Since   float64      `json:"since"`
		History []transition `json:"history"`
	}
	if json.Unmarshal(data, &saved) != nil || saved.State < 0 || saved.State > int(StateRed) {
		return
	}
	a.mu.Lock()
	a.state = HealthState(saved.State)
	if saved.Since > 0 {
		a.since = saved.Since
	}
	a.history = saved.History
	a.mu.Unlock()
	// Re-derive enforcement from the restored state (idempotent).
	a.reconcile(a.Config().Mode, HealthState(saved.State))
}

func appendRing[T any](ring []T, v T, max int) []T {
	ring = append(ring, v)
	if len(ring) > max {
		ring = ring[len(ring)-max:]
	}
	return ring
}

func utoa(v uint32) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ---- Gateway wiring ----

func (g *Gateway) gateMask() *atomic.Uint32 {
	if g.adaptive == nil {
		return nil
	}
	return &g.adaptive.gates
}

// gatesOf nil-safely extracts the mask from a session's network.
func gatesOf(n *pionNetwork) *atomic.Uint32 {
	if n == nil {
		return nil
	}
	return n.gates
}

// SetAdaptive validates and applies administrator configuration at runtime
// (boot + settings save). Rooms are never restarted.
func (g *Gateway) SetAdaptive(cfg AdaptiveConfig) error {
	if g.adaptive == nil {
		return ErrInvalid
	}
	return g.adaptive.SetConfig(cfg)
}

// AdaptiveState is the administrator view (§10) for /admin/pulse.
func (g *Gateway) AdaptiveState() map[string]any {
	if g.adaptive == nil {
		return nil
	}
	return g.adaptive.State()
}

// SetBacklog pushes worker queue depth from the portal (no DB in livecore).
func (g *Gateway) SetBacklog(working, queued int64) {
	if g.adaptive != nil {
		g.adaptive.SetBacklog(working, queued)
	}
}

// subVideoClass decides which sheddable class one subscription belongs to.
// Teacher content, the board and every audio track return 0 — unclassed
// bindings can never be gated, which is how "protect classroom audio" is
// enforced structurally.
func subVideoClass(sub *Session, pub *link) uint8 {
	if sub == nil || pub == nil || sub.member.Staff {
		return 0
	}
	if pub.peer != nil && pub.peer.member.Staff {
		return 0
	}
	switch {
	case pub.source&(Camera|CameraLow) != 0:
		return gateClassCam
	case pub.source&(Screen|ScreenLow) != 0:
		return gateClassScreen
	}
	return 0
}

// applyAdaptiveState is the enforcement hook: temporary quality reduction
// for student sources at YELLOW+, full restore at GREEN. Runs inside the
// room actor (r.do), journals QualityLevels like any staff change, and is
// a no-op outside ModeEnforce (the state passed in is already reconciled).
func (g *Gateway) applyAdaptiveState(st HealthState, cfg AdaptiveConfig) {
	if g == nil {
		return
	}
	if !g.core.mu.TryLock() {
		// A concurrently opening/closing roster will be retried on the next
		// sample; never let enforcement hold up the capacity watchdog.
		return
	}
	rooms := make([]*Room, 0, len(g.core.rooms))
	for _, r := range g.core.rooms {
		rooms = append(rooms, r)
	}
	g.core.mu.Unlock()
	for _, r := range rooms {
		_ = r.do(func(s *state) error {
			// YELLOW and RED share the same quality reduction inside the
			// existing quality system (RED's extra teeth are the screen
			// gate and admission deferral). Teacher sources are never
			// touched; only student camera/screen drop to low, and the
			// staff's originals are saved for a verbatim restore.
			forceStudent := func() {
				if !cfg.QualityReduce || s.adaptiveForced {
					return
				}
				if s.levels == nil {
					s.levels = map[string]string{
						"teacherCamera": "medium",
						"studentCamera": "medium",
						"teacherScreen": "high",
						"studentScreen": "medium",
					}
				}
				orig := make(map[string]string, len(s.levels))
				for k, v := range s.levels {
					orig[k] = v
				}
				if s.adaptiveSaved == nil {
					s.adaptiveSaved = orig
				}
				s.levels["studentCamera"] = "low"
				s.levels["studentScreen"] = "low"
				s.adaptiveForced = true
				if g.QualityConfig != nil {
					s.profiles = resolveQuality(g.QualityConfig(), s.levels)
				}
				s.emit(Event{Kind: QualityLevels, Levels: s.levels, Profiles: s.profiles})
			}
			switch st {
			case StateRed, StateYellow:
				forceStudent()
			default: // GREEN: restore exactly what the staff had chosen.
				if s.adaptiveForced {
					if s.adaptiveSaved != nil {
						s.levels = s.adaptiveSaved
					}
					s.adaptiveSaved = nil
					s.adaptiveForced = false
					if s.levels != nil && g.QualityConfig != nil {
						s.profiles = resolveQuality(g.QualityConfig(), s.levels)
					} else {
						s.profiles = nil
					}
					s.emit(Event{Kind: QualityLevels, Levels: s.levels, Profiles: s.profiles})
				}
			}
			return nil
		})
	}
}

func levelsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
