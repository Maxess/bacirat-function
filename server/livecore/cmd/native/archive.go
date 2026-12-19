package main

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"baci/livecore"
)

// Historical reports are isolated from the live outbox: importing never resends them.
// Teacher attribution (absent from old Class42 exports) scopes the teacher view.
type historical struct {
	ID, Subject, Date string
	Class             string `json:"class_name"`
	Started           int64
	Minimum           int `json:"attendance_min_minutes"`
	Roster            map[string]string
	Seconds           map[string]int64
	Teacher           string `json:"teacher,omitempty"`
}

func importHistory(db *sql.DB, in io.Reader) error {
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 4<<20)
	count := 0
	finished := false
	for scanner.Scan() {
		var h historical
		if finished || json.Unmarshal(scanner.Bytes(), &h) != nil {
			return errors.New("invalid history record")
		}
		if h.ID == "#end" {
			if h.Started != int64(count) {
				return errors.New("history count mismatch")
			}
			finished = true
			continue
		}
		if h.ID == "" || h.Started < 1 {
			return errors.New("invalid lesson")
		}
		if _, e = tx.Exec(`INSERT OR IGNORE INTO history VALUES(?,?,?)`, h.ID, h.Started, scanner.Text()); e != nil {
			return e
		}
		count++
	}
	if e = scanner.Err(); e != nil {
		return e
	}
	if !finished {
		return errors.New("incomplete history")
	}
	if e = tx.Commit(); e == nil {
		fmt.Println("Historical reports read:", count)
	}
	return e
}

// archiveLesson closes the loop between a finished bell and the portal report
// views: once the engine journal can answer, the report becomes a durable,
// read-only history row attributed to the lesson's teacher. The journal read
// mirrors sendAttendance, so a report is archived exactly when the school
// attendance path could run. Failures are retried by attendanceLoop or by the
// next view=reports sample; INSERT OR IGNORE keeps every retry idempotent.
func (p *portal) archiveLesson(epoch string) (*historical, error) {
	var h historical
	var metaRaw string
	var deadline int64
	if p.db.QueryRow(`SELECT l.title,l.teacher,l.started,l.deadline,r.meta FROM lessons l JOIN roll r USING(epoch) WHERE l.epoch=?`, epoch).Scan(&h.Subject, &h.Teacher, &h.Started, &deadline, &metaRaw) != nil {
		return nil, errors.New("lesson report unavailable")
	}
	var m rollCall
	if json.Unmarshal([]byte(metaRaw), &m) != nil {
		return nil, errors.New("incomplete report meta")
	}
	f, e := p.g.CompletedBell(livecore.Key{Lesson: "pion:bell-1-" + epoch, Epoch: epoch}, deadline)
	if e != nil {
		return nil, e
	}
	h.ID = epoch
	h.Subject = m.Subject
	h.Class = m.Class
	h.Date = m.Date
	h.Minimum = m.Minimum
	h.Roster = m.Roster
	h.Seconds = map[string]int64{}
	for id := range m.Roster {
		h.Seconds[id] = f.Seconds[id]
	}
	payload, e := json.Marshal(h)
	if e != nil {
		return nil, e
	}
	if _, e = p.db.Exec(`INSERT OR IGNORE INTO history(id,started,payload) VALUES(?,?,?)`, epoch, h.Started, string(payload)); e != nil {
		return nil, e
	}
	return &h, nil
}

// reportItems builds the ?view=reports list: archived rows first-class, plus
// the most recent finished bells whose journal could not be archived yet, so
// the admin send flow (monitor link) always has a working entry point.
// filter==nil shows every report (admin); a non-nil filter scopes the list to
// that teacher id (an empty string matches only rows attributed to nobody).
func (p *portal) reportItems(filter *string, page int) ([]response, bool) {
	query := `SELECT h.payload, EXISTS(SELECT 1 FROM roll WHERE epoch=h.id), coalesce((SELECT sent FROM roll WHERE epoch=h.id),0) FROM history h`
	var args []any
	if filter != nil {
		query += ` WHERE json_extract(h.payload,'$.teacher')=?`
		args = append(args, *filter)
	}
	query += ` ORDER BY h.started DESC,h.id LIMIT 21 OFFSET ?`
	args = append(args, 20*page)
	rows, e := p.db.Query(query, args...)
	if e != nil {
		return nil, false
	}
	var items []response
	seen := map[string]bool{}
	more := false
	for rows.Next() {
		if len(items) >= 20 {
			more = true
			break
		}
		var raw string
		var hasRoll, sentAt int
		if rows.Scan(&raw, &hasRoll, &sentAt) != nil {
			rows.Close()
			return nil, false
		}
		var h historical
		if json.Unmarshal([]byte(raw), &h) != nil {
			rows.Close()
			return nil, false
		}
		seen[h.ID] = true
		items = append(items, reportResponse(h, hasRoll != 0, sentAt != 0))
	}
	rows.Close()
	if page > 0 {
		return items, more
	}
	// Finished bells without a history row: archive on the same sample (the
	// Class42 status-poll contract) or show them as not-ready yet. The rows
	// are drained before any follow-up query — the fixture database allows a
	// single connection, so an open cursor would deadlock every nested read.
	pending, e := p.db.Query(`SELECT l.epoch,l.title,l.started,r.meta FROM lessons l JOIN roll r USING(epoch) LEFT JOIN history h ON h.id=l.epoch WHERE h.id IS NULL AND (l.closed=1 OR l.deadline<=unixepoch()) ORDER BY l.started DESC LIMIT 8`)
	if e != nil {
		return items, more
	}
	type waitingBell struct {
		epoch, title, metaRaw string
		started               int64
	}
	var bells []waitingBell
	for pending.Next() {
		var b waitingBell
		if pending.Scan(&b.epoch, &b.title, &b.started, &b.metaRaw) != nil {
			break
		}
		bells = append(bells, b)
	}
	pending.Close()
	var waiting []response
	for _, b := range bells {
		if seen[b.epoch] {
			continue
		}
		seen[b.epoch] = true
		if filter != nil {
			var teacher string
			p.db.QueryRow(`SELECT teacher FROM lessons WHERE epoch=?`, b.epoch).Scan(&teacher)
			if teacher != *filter {
				continue
			}
		}
		minimum := 0
		var m rollCall
		if json.Unmarshal([]byte(b.metaRaw), &m) == nil {
			minimum = m.Minimum
		}
		date := time.Unix(b.started, 0).In(tehran).Format("2006/01/02 15:04")
		if h, err := p.archiveLesson(b.epoch); err == nil {
			items = append(items, reportResponse(*h, true, false))
			continue
		}
		waiting = append(waiting, response{"Title": b.title, "Date": date, "Epoch": b.epoch, "Min": minimum, "Pending": true})
	}
	return append(waiting, items...), more
}

func reportResponse(h historical, hasRoll, sent bool) response {
	var people []response
	for id, name := range h.Roster {
		n := h.Seconds[id]
		people = append(people, response{"Name": name, "Min": n / 60, "Present": n > 0 && n >= int64(h.Minimum)*60})
	}
	return response{
		"Title":  h.Class + " · " + h.Subject,
		"Date":   time.Unix(h.Started, 0).In(tehran).Format("2006/01/02 15:04"),
		"People": people,
		"Min":    h.Minimum,
		"Epoch":  h.ID,
		"Ready":  hasRoll && !sent,
		"Sent":   sent,
	}
}

// renderReports serves GET /portal?view=reports with the Class42 role split:
// a teacher sees only bells they taught, admins see every report, students are
// refused, and local staff sessions follow their staff level.
func (p *portal) renderReports(w http.ResponseWriter, r *http.Request, u *person, admin, localOK bool, access int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 0 || page > 100000 {
		page = 0
	}
	var filter *string
	switch {
	case u != nil && u.Role == "student":
		w.WriteHeader(403)
		return
	case u != nil && u.Role == "teacher":
		id := u.ID
		filter = &id
	case u == nil && (!localOK || access < 1):
		w.WriteHeader(403)
		return
	case u == nil && access == 1:
		empty := ""
		filter = &empty
	}
	items, more := p.reportItems(filter, page)
	name := "مدیر مدرسه"
	if u != nil {
		name = u.User.Name()
	}
	pages.ExecuteTemplate(w, "dashboard.html", response{
		"Name":    name,
		"View":    "reports",
		"Archive": true,
		"Admin":   admin,
		"Teacher": u != nil && u.Role == "teacher",
		"Reports": items,
		"Prev":    page - 1,
		"Next":    page + 1,
		"Back":    page > 0,
		"More":    more,
	})
}

func (p *portal) history(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 0 || page > 100000 {
		page = 0
	}
	rows, e := p.db.Query(`SELECT payload FROM history ORDER BY started DESC,id LIMIT 21 OFFSET ?`, 20*page)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	defer rows.Close()
	var items []response
	more := false
	for rows.Next() {
		if len(items) == 20 {
			more = true
			break
		}
		var raw string
		var h historical
		if rows.Scan(&raw) != nil || json.Unmarshal([]byte(raw), &h) != nil {
			w.WriteHeader(500)
			return
		}
		var people []response
		for id, name := range h.Roster {
			n := h.Seconds[id]
			people = append(people, response{"Name": name, "Min": n / 60, "Present": n > 0 && n >= int64(h.Minimum)*60})
		}
		items = append(items, response{"Title": h.Class + " · " + h.Subject, "Date": time.Unix(h.Started, 0).In(tehran).Format("2006/01/02 15:04"), "People": people, "Min": h.Minimum})
	}
	pages.ExecuteTemplate(w, "dashboard.html", response{"Name": "مدیر مدرسه", "Admin": true, "View": "reports", "Archive": true, "Reports": items, "Prev": page - 1, "Next": page + 1, "Back": page > 0, "More": more})
}
