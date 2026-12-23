package main

import (
	"baci/livecore"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var tehran = time.FixedZone("Tehran", 12600)

type options struct {
	Seats                                                                int
	Auto                                                                 bool
	SyncState                                                            string
	features                                                             string
	Strict                                                               bool
	Minimum                                                              int
	FridayClasses, FridayStudents, ManualBells, WeeklyBells, RepeatBells bool
	CameraShare, NoticePresent, NoticeAbsent                             bool
	RecordDelay                                                          int
	GeneralClass, GradeClasses                                           bool
	Quality                                                              map[string]string
	Adaptive                                                             *livecore.AdaptiveConfig
}

func (p *portal) options() options {
	o := options{Seats: p.seats(), Strict: true, Minimum: 5}
	p.db.QueryRow(`SELECT enabled,status FROM automation WHERE id=1`).Scan(&o.Auto, &o.SyncState)
	p.db.QueryRow(`SELECT strict,minimum,features FROM preferences WHERE id=1`).Scan(&o.Strict, &o.Minimum, &o.features)
	o.loadFeatures(o.features)
	if o.Adaptive == nil {
		// Safe default (shadow) so the settings form always shows a full,
		// validated block and saves round-trip it.
		cfg := livecore.DefaultAdaptiveConfig()
		o.Adaptive = &cfg
	}
	return o
}

type featureOptions struct {
	FridayClasses  bool                     `json:"fridayClasses"`
	FridayStudents bool                     `json:"fridayStudents"`
	ManualBells    bool                     `json:"manualBells"`
	WeeklyBells    bool                     `json:"weeklyBells"`
	RepeatBells    bool                     `json:"repeatBells"`
	CameraShare    bool                     `json:"camera"`
	NoticePresent  bool                     `json:"noticePresent"`
	NoticeAbsent   bool                     `json:"noticeAbsent"`
	RecordDelay    int                      `json:"recordDelay"`
	GeneralClass   bool                     `json:"generalClass"`
	GradeClasses   bool                     `json:"gradeClasses"`
	Quality        map[string]string        `json:"quality,omitempty"`
	Adaptive       *livecore.AdaptiveConfig `json:"adaptive,omitempty"`
}

func (o *options) loadFeatures(raw string) {
	var f featureOptions
	json.Unmarshal([]byte(raw), &f)
	o.FridayClasses = f.FridayClasses
	o.FridayStudents = f.FridayStudents
	o.ManualBells = f.ManualBells
	o.WeeklyBells = f.WeeklyBells
	o.RepeatBells = f.RepeatBells
	o.CameraShare = f.CameraShare
	o.NoticePresent = f.NoticePresent
	o.NoticeAbsent = f.NoticeAbsent
	o.RecordDelay = f.RecordDelay
	if o.RecordDelay == 0 {
		o.RecordDelay = 180
	}
	o.GeneralClass = f.GeneralClass
	o.GradeClasses = f.GradeClasses
	o.Quality = f.Quality
	o.Adaptive = f.Adaptive
}

// qualityConfig exposes features.quality to the room's set-quality
// resolution — cl_video_profile's admin overrides (L156).
func (p *portal) qualityConfig() map[string]string {
	var raw string
	p.db.QueryRow(`SELECT features FROM preferences WHERE id=1`).Scan(&raw)
	var f struct {
		Quality map[string]string `json:"quality"`
	}
	json.Unmarshal([]byte(raw), &f)
	return f.Quality
}
func (p *portal) saveOptions(w http.ResponseWriter, r *http.Request) {
	n, e := strconv.Atoi(r.PostFormValue("minimum"))
	if e != nil || n < 0 || n > 120 {
		w.WriteHeader(400)
		return
	}
	seats, e := strconv.Atoi(r.PostFormValue("seats"))
	if e != nil || seats < 4 || seats > 220 {
		w.WriteHeader(400)
		return
	}
	tx, e := p.db.Begin()
	if e != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE limits SET seats=? WHERE id=1`, seats); e != nil {
		w.WriteHeader(503)
		return
	}
	f := featureOptions{
		FridayClasses:  r.PostFormValue("fridayClasses") == "yes",
		FridayStudents: r.PostFormValue("fridayStudents") == "yes",
		ManualBells:    r.PostFormValue("manualBells") == "yes",
		WeeklyBells:    r.PostFormValue("weeklyBells") == "yes",
		RepeatBells:    r.PostFormValue("repeatBells") == "yes",
		CameraShare:    r.PostFormValue("camera") == "yes",
		NoticePresent:  r.PostFormValue("noticePresent") == "yes",
		NoticeAbsent:   r.PostFormValue("noticeAbsent") == "yes",
		GeneralClass:   r.PostFormValue("generalClass") == "yes",
		GradeClasses:   r.PostFormValue("gradeClasses") == "yes",
	}
	f.RecordDelay, e = strconv.Atoi(r.PostFormValue("recordDelay"))
	if e != nil || f.RecordDelay < 1 || f.RecordDelay > 720 {
		w.WriteHeader(400)
		return
	}
	// Class42 quality.php: the admin's per-source defaults ride in
	// features.quality — a level, a preset size or an fps in bounds.
	f.Quality = map[string]string{}
	for key, values := range r.PostForm {
		if !strings.HasPrefix(key, "q_") || len(values) == 0 {
			continue
		}
		if v := strings.TrimSpace(values[0]); v != "" {
			f.Quality[strings.TrimPrefix(key, "q_")] = v
		}
	}
	if len(f.Quality) == 0 {
		f.Quality = nil
	}
	if e := livecore.ValidateQualityConfig(f.Quality); e != nil {
		w.WriteHeader(400)
		return
	}
	// Phase-4 adaptive block: absent mode ⇒ nil (defaults ⇒ shadow), a
	// present mode is parsed against safe defaults and strictly validated.
	// The whole block survives restarts inside preferences.features.
	if mode := r.PostFormValue("adaptiveMode"); mode != "" {
		cfg := livecore.DefaultAdaptiveConfig()
		cfg.Mode = livecore.AdaptiveMode(mode)
		num := func(name string, dst func(int64)) error {
			if v := r.PostFormValue(name); v != "" {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					return err
				}
				dst(n)
			}
			return nil
		}
		if e := num("adaptiveMaxClassrooms", func(n int64) { cfg.MaxClassrooms = int(n) }); e != nil {
			w.WriteHeader(400)
			return
		}
		if e := num("adaptiveMaxParticipants", func(n int64) { cfg.MaxParticipants = int(n) }); e != nil {
			w.WriteHeader(400)
			return
		}
		if e := num("adaptiveYellowVoiceMs", func(n int64) { cfg.YellowVoiceMs = n }); e != nil {
			w.WriteHeader(400)
			return
		}
		if e := num("adaptiveRedVoiceMs", func(n int64) { cfg.RedVoiceMs = n }); e != nil {
			w.WriteHeader(400)
			return
		}
		if e := num("adaptiveYellowCPU", func(n int64) { cfg.YellowCPU = float64(n) }); e != nil {
			w.WriteHeader(400)
			return
		}
		if e := num("adaptiveRedCPU", func(n int64) { cfg.RedCPU = float64(n) }); e != nil {
			w.WriteHeader(400)
			return
		}
		cfg.GateStudentCam = r.PostFormValue("adaptiveGateCam") == "yes"
		cfg.GateStudentScreen = r.PostFormValue("adaptiveGateScreen") == "yes"
		cfg.QualityReduce = r.PostFormValue("adaptiveQuality") == "yes"
		if e := cfg.Validate(); e != nil {
			w.WriteHeader(400)
			return
		}
		f.Adaptive = &cfg
	}
	features, _ := json.Marshal(f)
	if _, e = tx.Exec(`UPDATE preferences SET strict=?,minimum=?,features=? WHERE id=1`, r.PostFormValue("strict") == "yes", n, string(features)); e != nil {
		w.WriteHeader(503)
		return
	}
	if _, err := tx.Exec(`UPDATE automation SET enabled=? WHERE id=1`, r.PostFormValue("auto") == "yes"); err != nil {
		w.WriteHeader(503)
		return
	}
	if tx.Commit() != nil {
		w.WriteHeader(503)
		return
	}
	// Apply adaptive configuration to the running engine immediately —
	// active rooms are never restarted (§11).
	if f.Adaptive != nil && p.g != nil {
		_ = p.g.SetAdaptive(*f.Adaptive)
	}
	http.Redirect(w, r, "/admin/settings", 303)
}

// adaptiveConfig reads features.adaptive for boot-time application; absent
// or invalid blocks leave the engine on its safe default (shadow mode).
func (p *portal) adaptiveConfig() *livecore.AdaptiveConfig {
	var raw string
	p.db.QueryRow(`SELECT features FROM preferences WHERE id=1`).Scan(&raw)
	var f struct {
		Adaptive *livecore.AdaptiveConfig `json:"adaptive"`
	}
	if json.Unmarshal([]byte(raw), &f) != nil {
		return nil
	}
	return f.Adaptive
}
func norm(s string) string {
	return strings.NewReplacer(" ", "", "‌", "", "ي", "ی", "ك", "ک").Replace(digits(s))
}

var persianDays = [...]string{"یکشنبه", "دوشنبه", "سهشنبه", "چهارشنبه", "پنجشنبه", "جمعه", "شنبه"}

func persianDay(t time.Time) string { return persianDays[t.Weekday()] }

func sameDay(s string, t time.Time) bool {
	return schoolClassKey(s) == schoolClassKey(persianDay(t))
}

// bellForPeriod accepts the object emitted by PHP for numbered bell hours and
// also a JSON list, whose numeric indexes have the same meaning in PHP.
func bellForPeriod(raw json.RawMessage, period string) (row, bool) {
	var bells map[string]row
	if json.Unmarshal(raw, &bells) == nil {
		pair, ok := bells[period]
		return pair, ok && pair != nil
	}
	var list []row
	if json.Unmarshal(raw, &list) != nil {
		return nil, false
	}
	index, err := strconv.Atoi(period)
	if err != nil || index < 0 || index >= len(list) || list[index] == nil {
		return nil, false
	}
	return list[index], true
}

func (s *school) window(slot row, now time.Time) (string, time.Time, bool) {
	pair, ok := bellForPeriod(s.Bells, schoolPeriodKey(slot.S("period_num")))
	if !ok {
		return "", time.Time{}, false
	}
	date := now.Format("2006-01-02 ")
	start, e := time.ParseInLocation("2006-01-02 15:04", date+digits(pair.S("start")), tehran)
	end, e2 := time.ParseInLocation("2006-01-02 15:04", date+digits(pair.S("end")), tehran)
	if e != nil || e2 != nil || !end.After(start) || end.Sub(start) > 3*time.Hour {
		return "", end, false
	}
	return start.Format("15:04") + " – " + end.Format("15:04"), end, sameDay(slot.S("day_of_week"), now) && !now.Before(start) && now.Before(end)
}

type rollCall struct {
	ID, Class, Year, Subject, Date, Period string
	ClassID, Minimum                       int
	Roster                                 map[string]string
}

func makeRoll(s *school, v row, t time.Time, min int, virtual []xclass) rollCall {
	m := rollCall{token(16), v.S("class_name"), s.Year, v.S("subject_name"), t.Format("2006-01-02"), v.S("period_num"), 0, min, map[string]string{}}
	classKey := schoolClassKey(m.Class)
	seenClass := false
	validClass := classKey != ""
	for _, c := range s.Classes {
		if c.S("academic_year") != m.Year || schoolClassKey(c.S("name")) != classKey {
			continue
		}
		if seenClass {
			validClass = false
			break
		}
		seenClass = true
		id, err := strconv.Atoi(c.S("id"))
		if err != nil || id < 1 {
			validClass = false
			break
		}
		m.ClassID = id
	}
	var vx *xclass
	if !seenClass || !validClass {
		m.ClassID = 0
		// Virtual classes live outside the snapshot: their label resolves to
		// the runtime record and their id stays above xclassBase.
		for i := range virtual {
			if virtual[i].Year == m.Year && schoolClassKey(virtual[i].Name) == classKey {
				vx = &virtual[i]
				m.ClassID = int(virtual[i].ID)
				break
			}
		}
	}
	if vx != nil {
		// Grade classes gather every pupil of one grade; the general class
		// gathers the whole school (cl_class_students for virtual classes).
		for _, u := range s.Students {
			if u.S("academic_year") != m.Year || u.S("status") != "active" {
				continue
			}
			if vx.Kind == "grade" {
				g, ok := gradeNumber(u.S("class_name"))
				if !ok || g != vx.Grade {
					continue
				}
			}
			m.Roster["student-"+u.S("id")] = u.Name()
		}
		return m
	}
	for _, u := range s.Students {
		if classKey != "" && u.S("academic_year") == m.Year && schoolClassKey(u.S("class_name")) == classKey && u.S("status") == "active" {
			m.Roster["student-"+u.S("id")] = u.Name()
		}
	}
	return m
}
func (m rollCall) ready() bool { return len(m.ID) == 32 && m.ClassID > 0 && len(m.Roster) > 0 }
func (p *portal) sendReport(w http.ResponseWriter, r *http.Request) {
	if r.PostFormValue("confirm") != "send" {
		w.WriteHeader(400)
		return
	}
	if !p.syncing.TryLock() {
		w.WriteHeader(409)
		return
	}
	defer p.syncing.Unlock()
	epoch := r.PostFormValue("epoch")
	if err := p.sendAttendance(r.Context(), epoch, true); err != nil {
		http.Error(w, "گزارش هنوز تأیید نشده است؛ بعداً دوباره تلاش کنید.", 502)
		return
	}
	http.Redirect(w, r, "/portal?view=reports", 303)
}

func (p *portal) sendAttendance(ctx context.Context, epoch string, filtered bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var raw string
	var end int64
	if p.db.QueryRowContext(ctx, `SELECT meta,deadline FROM lessons JOIN roll USING(epoch) WHERE epoch=? AND sent=0 AND (closed=1 OR deadline<=unixepoch())`, epoch).Scan(&raw, &end) != nil {
		return fmt.Errorf("report unavailable")
	}
	var m rollCall
	if json.Unmarshal([]byte(raw), &m) != nil || !m.ready() {
		return fmt.Errorf("incomplete report")
	}
	if m.ClassID >= xclassBase {
		// Virtual-class reports stay portal-side: Class42 keeps them in its
		// own store and never pushes them to the school bridge, so marking
		// them sent ends the retry loop without a school round-trip.
		if _, e := p.db.ExecContext(ctx, `UPDATE roll SET sent=unixepoch() WHERE epoch=? AND sent=0`, epoch); e != nil {
			return e
		}
		p.markProgress()
		return nil
	}
	if p.g == nil {
		return fmt.Errorf("engine journal unavailable")
	}
	f, e := p.g.CompletedBell(livecore.Key{Lesson: "pion:bell-1-" + epoch, Epoch: epoch}, end)
	if e != nil || f.Active <= 0 || f.Recovered {
		return fmt.Errorf("incomplete engine journal")
	}
	first := map[string]int64{}
	secs := map[string]int64{}
	for id := range m.Roster {
		secs[id] = f.Seconds[id]
		if at := f.First[id]; at > 0 {
			first[id] = at
		}
	}
	notice := p.options()
	if filtered && (notice.NoticePresent || notice.NoticeAbsent) {
		for id := range m.Roster {
			present := secs[id] > 0 && secs[id] >= int64(m.Minimum*60)
			if present && !notice.NoticePresent || !present && !notice.NoticeAbsent {
				delete(m.Roster, id)
				delete(secs, id)
				delete(first, id)
			}
		}
		if len(m.Roster) == 0 {
			return fmt.Errorf("no recipients selected")
		}
	}
	data := response{"id": m.ID, "notice_present": notice.NoticePresent, "notice_absent": notice.NoticeAbsent, "phase": "finished", "class_id": m.ClassID, "class_name": m.Class, "subject": m.Subject, "year": m.Year, "date": m.Date, "period": m.Period, "started": f.Started, "ended": f.Ended, "active_seconds": f.Active, "attendance_min_minutes": m.Minimum, "first_seen": first, "seconds": secs, "roster": m.Roster}
	b := p.bridge()
	callCtx, cancelCall := context.WithTimeout(ctx, schoolCallTimeout)
	var ans string
	p.runWithProgress(callCtx, func() {
		ans, e = b.exchange(callCtx, http.DefaultTransport, "attendance", data)
	})
	cancelCall()
	var ack struct{ Accepted string }
	if e != nil || json.Unmarshal([]byte(ans), &ack) != nil || ack.Accepted != m.ID {
		return fmt.Errorf("school did not accept report")
	}
	if _, e = p.db.ExecContext(ctx, `UPDATE roll SET sent=unixepoch() WHERE epoch=? AND sent=0`, epoch); e != nil {
		return e
	}
	_, _ = p.db.ExecContext(ctx, `DELETE FROM report_retry WHERE epoch=?`, epoch)
	p.markProgress()
	return nil
}

// Retry automatic school notifications with a bounded exponential backoff.
// The bridge deduplicates by immutable report ID, so a lost acknowledgement is safe.
func (p *portal) attendanceLoop(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.markProgress()
		}
		// Archive finished bells for the portal report views even when the
		// school notices themselves are switched off.
		if rows, e := p.db.QueryContext(ctx, `SELECT l.epoch FROM lessons l LEFT JOIN history h ON h.id=l.epoch WHERE h.id IS NULL AND (l.closed=1 OR l.deadline<=unixepoch()) AND l.started>unixepoch()-86400 ORDER BY l.started LIMIT 6`); e == nil {
			var missing []string
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					missing = append(missing, id)
				}
			}
			rows.Close()
			for _, id := range missing {
				_, _ = p.archiveLesson(id)
			}
		}
		o := p.options()
		if !o.NoticePresent && !o.NoticeAbsent {
			continue
		}
		rows, e := p.db.QueryContext(ctx, `SELECT l.epoch FROM lessons l JOIN roll r USING(epoch) WHERE r.sent=0 AND (l.closed=1 OR l.deadline<=unixepoch()) AND NOT EXISTS(SELECT 1 FROM report_retry q WHERE q.epoch=l.epoch AND q.next_at>unixepoch()) ORDER BY l.started LIMIT 12`)
		if e != nil {
			continue
		}
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			if !p.syncing.TryLock() {
				break
			}
			e = p.sendAttendance(ctx, id, true)
			p.syncing.Unlock()
			if e != nil {
				var attempts int
				p.db.QueryRow(`SELECT attempts FROM report_retry WHERE epoch=?`, id).Scan(&attempts)
				attempts++
				delay := 20 * time.Second * time.Duration(1<<min(attempts, 6))
				if delay > 30*time.Minute {
					delay = 30 * time.Minute
				}
				p.db.Exec(`INSERT INTO report_retry(epoch,attempts,next_at) VALUES(?,?,unixepoch()+?) ON CONFLICT(epoch) DO UPDATE SET attempts=excluded.attempts,next_at=excluded.next_at`, id, attempts, int(delay.Seconds()))
			}
		}
	}
}
