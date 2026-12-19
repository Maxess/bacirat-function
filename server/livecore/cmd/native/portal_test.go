package main

import (
	"baci/livecore"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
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
