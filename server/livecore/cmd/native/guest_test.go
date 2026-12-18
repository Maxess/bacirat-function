package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGuestScope(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(schema + `INSERT INTO lessons(epoch,slot,title,deadline) VALUES('abc','s','Math',unixepoch()+3600)`); e != nil {
		t.Fatal(e)
	}
	p := portal{db: db}
	w := httptest.NewRecorder()
	p.invite(w, "abc", "s")
	var d struct{ Invite string }
	json.Unmarshal(w.Body.Bytes(), &d)
	var cookie *http.Cookie
	for _, want := range []int{303, 410} {
		r := httptest.NewRequest("POST", "/guest", strings.NewReader("code="+strings.TrimPrefix(d.Invite, "/guest#")))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w = httptest.NewRecorder()
		p.guest(w, r)
		if w.Code != want {
			t.Fatal(w.Code)
		}
		if want == 303 {
			cookie = w.Result().Cookies()[0]
		}
	}
	for _, want := range []int{403, 410} {
		w = httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/guest/room", strings.NewReader(`{"action":"pion-open"}`))
		r.AddCookie(cookie)
		p.guest(w, r)
		if w.Code != want {
			t.Fatal(w.Code)
		}
		db.Exec(`UPDATE lessons SET closed=1`)
	}
}
