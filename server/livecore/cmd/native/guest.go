package main

import (
	"baci/livecore"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"time"
)

// invite is the staff guest toggle (Class42 cl_set_guest_access): one
// lesson-scoped link, reusable by every guest until the bell ends, revocable
// at any time. enable=false only revokes the current link; existing guest
// sessions keep working until the lesson closes, exactly like Class42's
// entered guests.
func (p *portal) invite(w http.ResponseWriter, epoch, slot string, enable bool) {
	w.Header().Set("Content-Type", "application/json")
	if !enable {
		p.db.Exec(`DELETE FROM guest_links WHERE epoch=?`, epoch)
		json.NewEncoder(w).Encode(response{"ok": true, "enabled": false})
		return
	}
	var secret string
	if e := p.db.QueryRow(`SELECT code FROM guest_links WHERE epoch=? AND expires>unixepoch()`, epoch).Scan(&secret); e != nil {
		secret = token(32)
		// The link lives exactly as long as the open bell; a stale row from a
		// previous bell of the same slot is rotated by the conflict branch.
		result, e := p.db.Exec(`INSERT INTO guest_links(epoch,code,expires) SELECT ?,?,deadline FROM lessons WHERE epoch=? AND slot=? AND closed=0 AND deadline>unixepoch() ON CONFLICT(epoch) DO UPDATE SET code=excluded.code,expires=excluded.expires`, epoch, secret, epoch, slot)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		if n, _ := result.RowsAffected(); n != 1 {
			w.WriteHeader(410)
			return
		}
	}
	json.NewEncoder(w).Encode(response{"ok": true, "enabled": true, "invite": "/guest#" + secret})
}

func (p *portal) guest(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/guest" {
		if r.Method == "GET" {
			pages.ExecuteTemplate(w, "guest.html", nil)
			return
		}
		code := r.PostFormValue("code")
		var epoch string
		var until int64
		e := p.db.QueryRow(`SELECT epoch,expires FROM guest_links WHERE code=? AND expires>unixepoch() AND epoch IN (SELECT epoch FROM lessons WHERE closed=0 AND deadline>unixepoch())`, code).Scan(&epoch, &until)
		if e != nil {
			http.Error(w, "دعوت منقضی شده یا لغو شده است.", 410)
			return
		}
		secret := token(32)
		session := sha256.Sum256([]byte(secret))
		if _, e := p.db.Exec(`INSERT INTO guest_sessions(token,epoch,identity,expires) VALUES(?,?,?,?)`, session[:], epoch, "guest-"+token(10), until); e != nil {
			w.WriteHeader(503)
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
	if p.db.QueryRow(`SELECT identity,epoch,deadline,title,recording FROM guest_sessions JOIN lessons USING(epoch) WHERE token=? AND closed=0 AND deadline>unixepoch()`, session[:]).Scan(&q.User, &q.Epoch, &q.Deadline, &title, &rec) != nil {
		w.WriteHeader(410)
		return
	}
	if r.Method == "GET" {
		pages.ExecuteTemplate(w, "student.html", actor{Guest: true, ID: q.User, Title: title, School: p.brand()})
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
