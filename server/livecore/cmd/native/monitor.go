package main

import (
	"baci/livecore"
	"context"
	"encoding/json"
	"net/http"
	"time"
)

func (p *portal) pulse(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	rows, e := p.db.QueryContext(ctx, `SELECT epoch,title FROM lessons WHERE closed=0 AND deadline>unixepoch()`)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	names := map[string]string{}
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			names[id] = name
		}
	}
	rows.Close()
	// Overdue rows that were never closed are invisible to the live pulse —
	// exactly the classes an admin must be able to stop.
	stuckRows, e := p.db.Query(`SELECT epoch,title FROM lessons WHERE closed=0 AND deadline<=unixepoch()`)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	stuck := map[string]string{}
	for stuckRows.Next() {
		var id, name string
		if stuckRows.Scan(&id, &name) == nil {
			stuck[id] = name
		}
	}
	stuckRows.Close()
	d := p.g.NativePulse(ctx, names)
	var movies, notices, failed, review int
	if p.db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE recording=1 AND state IS NULL),count(*) FILTER(WHERE state IN ('failed','working')),count(*) FILTER(WHERE delivery LIKE 'نیازمند بررسی%') FROM lessons LEFT JOIN films USING(epoch)`).Scan(&movies, &failed, &review) != nil || p.db.QueryRowContext(ctx, `SELECT count(*) FROM roll JOIN lessons USING(epoch) WHERE sent=0 AND (closed=1 OR deadline<=unixepoch())`).Scan(&notices) != nil {
		w.WriteHeader(503)
		return
	}
	d["movies"] = movies
	d["notices"] = notices
	d["failed"] = failed
	d["review"] = review
	d["recovery"] = map[string]int{
		"finalized": p.recovered.Finalized,
		"corrupt":   p.recovered.Corrupt,
		"skipped":   p.recovered.Skipped,
	}
	// Phase-4 adaptive controller: state, reasons, dimensions, history,
	// decisions, gates and worker backlog — additive, never breaking.
	if p.g != nil {
		if st := p.g.AdaptiveState(); st != nil {
			d["adaptive"] = st
		}
	}
	d["seatLimit"] = p.seats()
	d["active"] = names
	d["stuck"] = stuck
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(d)
}
func (p *portal) seats() int {
	var n int
	if p.db.QueryRow(`SELECT seats FROM limits WHERE id=1`).Scan(&n) != nil {
		return livecore.MaxPeople
	}
	return n
}
func (p *portal) closeLesson(w http.ResponseWriter, r *http.Request) {
	id := r.PostFormValue("epoch")
	if !epochPattern.MatchString(id) || r.PostFormValue("confirm") != "yes" {
		w.WriteHeader(400)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var n int
	if p.db.QueryRow(`SELECT 1 FROM lessons WHERE epoch=? AND closed=0`, id).Scan(&n) != nil {
		http.Error(w, "این جلسه قبلاً بسته شده است.", 409)
		return
	}
	// توقف کلاس: end the room even past its deadline — a stuck bell must
	// still be closable; a room that already ended is success, not an error.
	if err := p.g.EndNative(livecore.Key{Lesson: "pion:bell-1-" + id, Epoch: id}); err != nil && err != livecore.ErrClosed {
		w.WriteHeader(503)
		return
	}
	if _, e := p.db.Exec(`UPDATE lessons SET closed=1,closed_at=unixepoch() WHERE epoch=?`, id); e != nil {
		w.WriteHeader(503)
		return
	}
	// The monitor closed the class: dim the pupils' join buttons too.
	p.joinWake()
	http.Redirect(w, r, "/portal?view=monitor", 303)
}
