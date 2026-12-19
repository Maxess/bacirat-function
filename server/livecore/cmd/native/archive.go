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
)

// Historical reports are isolated from the live outbox: importing never resends them.
type historical struct {
	ID, Subject, Date string
	Class             string `json:"class_name"`
	Started           int64
	Minimum           int `json:"attendance_min_minutes"`
	Roster            map[string]string
	Seconds           map[string]int64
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
