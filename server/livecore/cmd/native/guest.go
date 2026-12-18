package main

import (
	"baci/livecore"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"time"
)

func (p *portal) invite(w http.ResponseWriter, epoch, slot string) {
	secret := token(32)
	hash := sha256.Sum256([]byte(secret))
	result, e := p.db.Exec(`INSERT INTO guests(code,epoch,expires) SELECT ?,epoch,min(deadline,unixepoch()+300) FROM lessons WHERE epoch=? AND slot=? AND closed=0 AND deadline>unixepoch()`, hash[:], epoch, slot)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		w.WriteHeader(410)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{"ok": true, "invite": "/guest#" + secret})
}
func (p *portal) guest(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/guest" {
		if r.Method == "GET" {
			pages.ExecuteTemplate(w, "guest.html", nil)
			return
		}
		code := sha256.Sum256([]byte(r.PostFormValue("code")))
		secret := token(32)
		session := sha256.Sum256([]byte(secret))
		var until int64
		e := p.db.QueryRow(`UPDATE guests SET session=?,identity=? WHERE code=? AND session IS NULL AND expires>unixepoch() AND epoch IN (SELECT epoch FROM lessons WHERE closed=0 AND deadline>unixepoch()) RETURNING (SELECT deadline FROM lessons WHERE lessons.epoch=guests.epoch)`, session[:], "guest-"+token(10), code[:]).Scan(&until)
		if e != nil {
			http.Error(w, "دعوت منقضی شده یا قبلاً استفاده شده است.", 410)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "__Host-guest", Value: secret, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: time.Unix(until, 0)})
		http.Redirect(w, r, "/guest/room", 303)
		return
	}
	c, e := r.Cookie("__Host-guest")
	if e != nil {
		w.WriteHeader(401)
		return
	}
	session := sha256.Sum256([]byte(c.Value))
	var q livecore.Request
	var title string
	var rec bool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.db.QueryRow(`SELECT identity,epoch,deadline,title,recording FROM guests JOIN lessons USING(epoch) WHERE session=? AND closed=0 AND deadline>unixepoch()`, session[:]).Scan(&q.User, &q.Epoch, &q.Deadline, &title, &rec) != nil {
		w.WriteHeader(410)
		return
	}
	if r.Method == "GET" {
		pages.ExecuteTemplate(w, "student.html", actor{Guest: true, ID: q.User, Title: title})
		return
	}
	var b lessonInput
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Action != "pion-ticket" || b.Record || b.Epoch != "" && b.Epoch != q.Epoch {
		w.WriteHeader(403)
		return
	}
	q.SID = token(16)
	q.Limit = p.seats()
	q.Name = "مهمان"
	q.Lesson = "pion:bell-1-" + q.Epoch
	t, e := p.g.AdmitNative(q)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{"ok": true, "epoch": q.Epoch, "endsAt": q.Deadline, "ticket": t, "subject": title, "period": "مهمان", "recording": rec})
}
