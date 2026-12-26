package main

import (
	"baci/livecore"
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDashboardLocalAdminWithoutSchoolSnapshot(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	if e = ensureSchoolStage(db); e != nil {
		t.Fatal(e)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("testpassword"), 4)
	if _, e = db.Exec(`INSERT INTO users(login,hash,staff) VALUES('local-admin',?,2)`, hash); e != nil {
		t.Fatal(e)
	}
	const rawToken = "local-admin-token"
	sum := sha256.Sum256([]byte(rawToken))
	if _, e = db.Exec(`INSERT INTO sessions(token,uid,expires) VALUES(?,?,unixepoch()+3600)`, sum[:], 1); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	p := portal{db: db, g: g, jobs: make(chan struct{}, 2)}
	handler := p.routes()
	for _, view := range []string{"students", "teachers"} {
		t.Run(view, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, g.Origin+"/portal?view="+view, nil)
			req.AddCookie(&http.Cookie{Name: "__Host-baci", Value: rawToken})
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("got HTTP %d, want 200: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAmbiguousSchoolClassIsDenied(t *testing.T) {
	s := &school{Year: "Y", Classes: []row{
		{"id": "3", "name": "A-1", "academic_year": "Y"},
		{"id": "4", "name": "A/1", "academic_year": "Y"},
	}}
	u := person{Role: "admin", User: row{"role": "super_admin"}, School: s}
	if u.allows(row{"id": "5", "class_name": "A 1", "academic_year": "Y"}) {
		t.Fatal("ambiguous normalized class was granted access")
	}
}

// The pupil panel's join button lives on one server-sent stream: it
// starts dark, lights up on the push from a class the teacher opens —
// no refresh, no polling — and a stranger never gets the stream.
func TestJoinEventsLiveActivation(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("testpassword"), 4)
	snap := `{"academic_years":[{"year_name":"Y","status":1,"is_default":1}],"settings":[],"admins":[{"login_name":"a","login_hash":"x"}],"classes":[{"id":3,"name":"A","academic_year":"Y"}],"subjects":[],"books":{},"bells":[],"class_schedules":[{"id":5,"class_name":"A","academic_year":"Y","teacher_id":7,"subject_name":"Math"}],"students":[{"id":4,"academic_year":"Y","class_name":"A","status":"active","login_name":"s","login_hash":"` + string(hash) + `"}],"teachers":[{"id":7,"status":1,"login_name":"t","login_hash":"` + string(hash) + `"}]}`
	if _, e = stage(db, snap); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	p := portal{db: db, g: g, jobs: make(chan struct{}, 2)}
	p.joinTick = 30 * time.Millisecond
	handler := p.routes()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	// Never follow the login redirect: the test needs the 303 and its
	// cookie, not the page it points at.
	cli := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// No session: the stream is refused.
	anon, _ := http.NewRequest(http.MethodGet, srv.URL+"/portal/join-events", nil)
	anon.Host = "school.test"
	if resp, e := cli.Do(anon); e != nil || resp.StatusCode != 403 {
		t.Fatalf("anon stream: err=%v code=%v", e, resp)
	} else {
		resp.Body.Close()
	}
	login := func(role string) *http.Cookie {
		t.Helper()
		form := url.Values{"role": {role}, "user": {role[:1]}, "password": {"testpassword"}}.Encode()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/login", strings.NewReader(form))
		req.Host = "school.test"
		req.Header.Set("Origin", "https://school.test")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, e := cli.Do(req)
		if e != nil || resp.StatusCode != 303 {
			t.Fatalf("login %s: err=%v code=%v", role, e, resp)
		}
		defer resp.Body.Close()
		for _, c := range resp.Cookies() {
			if c.Name == "__Host-baci" {
				return c
			}
		}
		t.Fatal("no session cookie")
		return nil
	}
	student := login("student")
	teacher := login("teacher")
	// One long-lived stream for the pupil's open dashboard.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	sreq, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/portal/join-events", nil)
	sreq.Host = "school.test"
	sreq.AddCookie(student)
	resp, e := cli.Do(sreq)
	if e != nil || resp.StatusCode != 200 {
		t.Fatalf("stream: err=%v code=%v", e, resp)
	}
	defer resp.Body.Close()
	lines := bufio.NewReader(resp.Body)
	next := func() map[string]any {
		t.Helper()
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				t.Fatalf("stream ended: %v", err)
			}
			if strings.HasPrefix(line, "data: ") {
				var v map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data: "))), &v) != nil {
					t.Fatalf("bad event %q", line)
				}
				return v
			}
		}
	}
	if v := next(); v["slot"] != "" {
		t.Fatalf("started live: %v", v)
	}
	// The teacher opens the class; the stream pushes the button alive.
	open, _ := http.NewRequest(http.MethodPost, srv.URL+"/lesson?slot=5", strings.NewReader(`{"action":"pion-open"}`))
	open.Host = "school.test"
	open.Header.Set("Origin", "https://school.test")
	open.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	open.AddCookie(teacher)
	oresp, e := cli.Do(open)
	if e != nil || oresp.StatusCode != 200 {
		t.Fatalf("pion-open: err=%v code=%v", e, oresp)
	}
	oresp.Body.Close()
	if _, e := db.Exec(`UPDATE lessons SET deadline=unixepoch()+3600 WHERE slot=?`, p.loadSchool().Version+":5"); e != nil {
		t.Fatal(e)
	}
	if v := next(); v["slot"] != "5" || v["title"] != "Math · A" {
		t.Fatalf("push = %v", v)
	}
}

func TestScheduledSchool(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("testpassword"), 4)
	snap := `{"academic_years":[{"year_name":"Y","status":1,"is_default":1}],"settings":[],"admins":[{"login_name":"a","login_hash":"x"}],"classes":[{"id":3,"name":"A","academic_year":"Y"},{"id":4,"name":"B","academic_year":"Y"}],"subjects":[],"books":{},"bells":[],"class_schedules":[{"id":5,"class_name":"A","academic_year":"Y","teacher_id":7,"subject_name":"Math"},{"id":6,"class_name":"B","academic_year":"Y","teacher_id":8}],"students":[{"id":4,"academic_year":"Y","class_name":"A","status":"active","login_name":"s","login_hash":"` + string(hash) + `"}],"teachers":[{"id":7,"status":1,"login_name":"t","login_hash":"` + string(hash) + `"}]}`
	if _, e = stage(db, snap); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	p := portal{db: db, g: g, jobs: make(chan struct{}, 2)}
	handler := p.routes()
	var cookie *http.Cookie
	call := func(method, path, body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, g.Origin+path, strings.NewReader(body))
		r.Header.Set("Origin", g.Origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: got %d wanted %d", path, w.Code, code)
		}
		if path == "/login" {
			cookie = w.Result().Cookies()[0]
		}
		return w.Body.String()
	}
	for _, role := range []string{"teacher", "student"} {
		cookie = nil
		call("POST", "/login", url.Values{"role": {role}, "user": {role[:1]}, "password": {"testpassword"}}.Encode(), 303)
		page := call("GET", "/portal", "", 200)
		if !strings.Contains(page, "Math") || strings.Contains(page, "slot=6") {
			t.Fatal(page)
		}
		call("GET", "/lesson?slot=6", "", 403)
		call("POST", "/lesson?slot=6", `{"action":"pion-ticket"}`, 403)
		if !strings.Contains(call("GET", "/lesson?slot=5", "", 200), `data-api="/lesson?slot=5"`) {
			t.Fatal("bad API")
		}
		want := 200
		if role == "student" {
			want = 403
		}
		call("POST", "/lesson?slot=5", `{"action":"pion-open"}`, want)
		var data response
		json.Unmarshal([]byte(call("POST", "/lesson?slot=5", `{"action":"pion-ticket"}`, 200)), &data)
		if data["ticket"] == nil {
			t.Fatal(data)
		}
	}
	if _, e = stage(db, strings.Replace(snap, "Math", "Math2", 1)); e != nil {
		t.Fatal(e)
	}
	// A sync must not end sessions: the same cookie still opens the lesson
	// against the new snapshot (accounts the new data drops die via
	// personFromRow instead — see TestSchoolSnapshotLifecycle).
	call("GET", "/lesson?slot=5", "", 200)
}
