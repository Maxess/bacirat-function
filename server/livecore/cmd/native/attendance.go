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
}

func (p *portal) options() options {
	o := options{Seats: p.seats(), Strict: true, Minimum: 5}
	p.db.QueryRow(`SELECT enabled,status FROM automation WHERE id=1`).Scan(&o.Auto, &o.SyncState)
	p.db.QueryRow(`SELECT strict,minimum,features FROM preferences WHERE id=1`).Scan(&o.Strict, &o.Minimum, &o.features)
	o.loadFeatures(o.features)
	return o
}

type featureOptions struct {
	FridayClasses  bool `json:"fridayClasses"`
	FridayStudents bool `json:"fridayStudents"`
	ManualBells    bool `json:"manualBells"`
	WeeklyBells    bool `json:"weeklyBells"`
	RepeatBells    bool `json:"repeatBells"`
	CameraShare    bool `json:"camera"`
	NoticePresent  bool `json:"noticePresent"`
	NoticeAbsent   bool `json:"noticeAbsent"`
	RecordDelay    int  `json:"recordDelay"`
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
	f := featureOptions{r.PostFormValue("fridayClasses") == "yes", r.PostFormValue("fridayStudents") == "yes", r.PostFormValue("manualBells") == "yes", r.PostFormValue("weeklyBells") == "yes", r.PostFormValue("repeatBells") == "yes", r.PostFormValue("camera") == "yes", r.PostFormValue("noticePresent") == "yes", r.PostFormValue("noticeAbsent") == "yes", 0}
	f.RecordDelay, e = strconv.Atoi(r.PostFormValue("recordDelay"))
	if e != nil || f.RecordDelay < 1 || f.RecordDelay > 720 {
		w.WriteHeader(400)
		return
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
	http.Redirect(w, r, "/admin/settings", 303)
}
func norm(s string) string {
	return strings.NewReplacer(" ", "", "‌", "", "ي", "ی", "ك", "ک").Replace(digits(s))
}
func sameDay(s string, t time.Time) bool {
	return norm(s) == []string{"یکشنبه", "دوشنبه", "سهشنبه", "چهارشنبه", "پنجشنبه", "جمعه", "شنبه"}[t.Weekday()]
}
func (s *school) window(slot row, now time.Time) (string, time.Time, bool) {
	k := strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(norm(slot.S("period_num")), "زنگ"), "ساعت"), "0")
	for i, v := range strings.Fields("اول دوم سوم چهارم پنجم ششم هفتم هشتم نهم دهم یازدهم دوازدهم") {
		if k == v {
			k = strconv.Itoa(i + 1)
		}
	}
	var bells map[string]row
	json.Unmarshal(s.Bells, &bells)
	pair := bells[k]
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

func makeRoll(s *school, v row, t time.Time, min int) rollCall {
	m := rollCall{token(16), v.S("class_name"), s.Year, v.S("subject_name"), t.Format("2006-01-02"), v.S("period_num"), 0, min, map[string]string{}}
	for _, c := range s.Classes {
		if c.S("academic_year") == m.Year && c.S("name") == m.Class {
			if m.ClassID != 0 {
				m.ClassID = 0
				break
			}
			m.ClassID, _ = strconv.Atoi(c.S("id"))
		}
	}
	for _, u := range s.Students {
		if u.S("academic_year") == m.Year && u.S("class_name") == m.Class && u.S("status") == "active" {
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
	var raw string
	var end int64
	if p.db.QueryRowContext(ctx, `SELECT meta,deadline FROM lessons JOIN roll USING(epoch) WHERE epoch=? AND sent=0 AND (closed=1 OR deadline<=unixepoch())`, epoch).Scan(&raw, &end) != nil {
		return fmt.Errorf("report unavailable")
	}
	var m rollCall
	if json.Unmarshal([]byte(raw), &m) != nil || !m.ready() {
		return fmt.Errorf("incomplete report")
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
	ans, e := p.schoolBridge.exchange(ctx, http.DefaultTransport, "attendance", data)
	var ack struct{ Accepted string }
	if e != nil || json.Unmarshal([]byte(ans), &ack) != nil || ack.Accepted != m.ID {
		return fmt.Errorf("school did not accept report")
	}
	if _, e = p.db.ExecContext(ctx, `UPDATE roll SET sent=unixepoch() WHERE epoch=? AND sent=0`, epoch); e != nil {
		return e
	}
	_, _ = p.db.ExecContext(ctx, `DELETE FROM report_retry WHERE epoch=?`, epoch)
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
