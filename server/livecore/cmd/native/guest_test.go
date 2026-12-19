package main

import (
	"baci/livecore"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Guest parity with Class42 cl_set_guest_access: one lesson-scoped link that
// many guests may use until the bell ends, revocable by staff at any time,
// with entered guests surviving a revoke until the lesson closes.
func TestGuestScope(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(schema + `INSERT INTO lessons(epoch,slot,title,deadline) VALUES('abc','s','Math',unixepoch()+3600)`); e != nil {
		t.Fatal(e)
	}
	p := portal{db: db, g: livecore.NewGateway("https://school.test", "")}
	invite := func(enable bool) (string, bool) {
		t.Helper()
		w := httptest.NewRecorder()
		p.invite(w, "abc", "s", enable)
		var d struct {
			Invite  string
			Enabled bool
		}
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err, w.Body.String())
		}
		return d.Invite, d.Enabled
	}
	join := func(code string) (int, *http.Cookie) {
		t.Helper()
		r := httptest.NewRequest("POST", "/guest", strings.NewReader("code="+code))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		p.guest(w, r)
		var cookie *http.Cookie
		if w.Code == 303 {
			cookie = w.Result().Cookies()[0]
		}
		return w.Code, cookie
	}

	// Enable → a stable lesson-scoped link; asking again returns the SAME
	// link instead of rotating it.
	first, enabled := invite(true)
	if !enabled || first == "" {
		t.Fatalf("enable: %q %v", first, enabled)
	}
	again, _ := invite(true)
	if again != first {
		t.Fatal("re-enable rotated the link")
	}
	code := strings.TrimPrefix(first, "/guest#")

	// The same link admits several guests (each gets their own identity).
	if got, c1 := join(code); got != 303 || c1 == nil {
		t.Fatalf("first guest: %d", got)
	}
	_, c2 := join(code)
	if c2 == nil {
		t.Fatal("second guest refused on the reusable link")
	}

	// Disable revokes new entries …
	if _, enabled := invite(false); enabled {
		t.Fatal("revoke still reports enabled")
	}
	if got, _ := join(code); got != 410 {
		t.Fatalf("revoked link still admits: %d", got)
	}
	// … while guests already inside keep their session until the bell closes.
	room := func(c *http.Cookie) int {
		r := httptest.NewRequest("POST", "/guest/room", strings.NewReader(`{"action":"pion-ticket"}`))
		r.AddCookie(c)
		w := httptest.NewRecorder()
		p.guest(w, r)
		return w.Code
	}
	if code := room(c2); code != 200 {
		t.Fatalf("entered guest evicted by revoke: %d", code)
	}
	if _, e := db.Exec(`UPDATE lessons SET closed=1`); e != nil {
		t.Fatal(e)
	}
	if code := room(c2); code != 410 {
		t.Fatalf("guest outlived the lesson: %d", code)
	}

	// A link can never be minted for a closed or foreign lesson.
	w := httptest.NewRecorder()
	p.invite(w, "abc", "s", true)
	var d struct {
		Invite  string
		Enabled bool
	}
	json.Unmarshal(w.Body.Bytes(), &d)
	if d.Enabled || d.Invite != "" {
		t.Fatalf("closed lesson minted a link: %+v", d)
	}
	if w.Code != 410 {
		t.Fatalf("closed lesson invite: %d", w.Code)
	}
}
