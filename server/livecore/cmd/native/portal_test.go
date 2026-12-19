package main

import (
	"baci/livecore"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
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
	call("GET", "/lesson?slot=5", "", 401)
}

func TestReportsScopeAndPaging(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	pass, _ := bcrypt.GenerateFromPassword([]byte("SchoolPass"), 4)
	snap := `{"academic_years":[{"year_name":"Y","status":1,"is_default":1}],"settings":[],"admins":[{"id":2,"role":"admin","status":1,"permissions":"[\"manage_classes\"]","login_name":"manager","login_hash":"` + string(pass) + `"}],"classes":[{"id":3,"name":"A","academic_year":"Y"}],"subjects":[],"books":{},"bells":[],"class_schedules":[],"students":[{"id":4,"login_name":"s","login_hash":"` + string(pass) + `","academic_year":"Y","class_name":"A","status":"active"}],"teachers":[{"id":7,"login_name":"t","login_hash":"` + string(pass) + `","status":1},{"id":8,"login_name":"t2","login_hash":"` + string(pass) + `","status":1}]}`
	if _, e = stage(db, snap); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	p := portal{db: db, g: g, jobs: make(chan struct{}, 2)}
	version := p.loadSchool().Version
	if version == "" {
		t.Fatal("empty school version")
	}
	for i := 0; i < 25; i++ {
		if _, e = db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES(?,?,?,?,?,?,1)`, fmt.Sprintf("own%02d", i), version+":28", fmt.Sprintf("own-lesson-%02d", i), "7", 1700000000+i, 1700036000+i); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 3; i++ {
		if _, e = db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES(?,?,?,?,?,?,1)`, fmt.Sprintf("other%02d", i), version+":29", fmt.Sprintf("other-lesson-%02d", i), "8", 1699999000+i, 1699999900+i); e != nil {
			t.Fatal(e)
		}
	}
	adminHash, _ := bcrypt.GenerateFromPassword([]byte("LocalPass"), 4)
	if _, e = db.Exec(`INSERT INTO users(login,hash,staff) VALUES('localadmin',?,2)`, adminHash); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256([]byte("local-admin-token"))
	if _, e = db.Exec(`INSERT INTO sessions(token,uid,expires) VALUES(?,?,unixepoch()+3600)`, sum[:], 1); e != nil {
		t.Fatal(e)
	}
	handler := p.routes()
	cookie := &http.Cookie{Name: "__Host-baci", Value: "local-admin-token"}
	call := func(path string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, g.Origin+path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("GET %s: got %d, want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	login := func(values url.Values) {
		t.Helper()
		cookie = nil
		r := httptest.NewRequest(http.MethodPost, g.Origin+"/login", strings.NewReader(values.Encode()))
		r.Header.Set("Origin", g.Origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("login %v: got %d, want 303", values, w.Code)
		}
		cookie = w.Result().Cookies()[0]
	}
	// Local administrator: the whole bucket, twenty reports per page.
	body := call("/portal?view=reports", 200)
	if n := strings.Count(body, "<section><h2>"); n != 20 {
		t.Fatalf("admin page 0 rendered %d reports", n)
	}
	if !strings.Contains(body, "own-lesson-24") || strings.Contains(body, "own-lesson-04") || strings.Contains(body, "other-lesson") {
		t.Fatal("admin page 0 scope")
	}
	if !strings.Contains(body, "view=reports&page=1") {
		t.Fatal("admin page 0 missing next link")
	}
	body = call("/portal?view=reports&page=1", 200)
	if n := strings.Count(body, "<section><h2>"); n != 8 {
		t.Fatalf("admin page 1 rendered %d reports", n)
	}
	if !strings.Contains(body, "other-lesson-02") || !strings.Contains(body, "view=reports&page=0") {
		t.Fatal("admin page 1 scope or prev link")
	}
	// Teacher: own bucket only, without the office send form.
	login(url.Values{"role": {"teacher"}, "user": {"t"}, "password": {"SchoolPass"}})
	body = call("/portal?view=reports", 200)
	if n := strings.Count(body, "<section><h2>"); n != 20 {
		t.Fatalf("teacher page 0 rendered %d reports", n)
	}
	if !strings.Contains(body, "own-lesson-24") || strings.Contains(body, "own-lesson-04") || strings.Contains(body, "other-lesson") {
		t.Fatal("teacher saw a foreign report")
	}
	if strings.Contains(body, "/admin/send") {
		t.Fatal("teacher received the office send form")
	}
	body = call("/portal?view=reports&page=1", 200)
	if n := strings.Count(body, "<section><h2>"); n != 5 {
		t.Fatalf("teacher page 1 rendered %d reports", n)
	}
	if strings.Contains(body, "other-lesson") {
		t.Fatal("teacher page 1 leaked office reports")
	}
	// School manager: the whole office bucket.
	login(url.Values{"role": {"admin"}, "user": {"manager"}, "password": {"SchoolPass"}})
	body = call("/portal?view=reports&page=1", 200)
	if n := strings.Count(body, "<section><h2>"); n != 8 {
		t.Fatalf("manager page 1 rendered %d reports", n)
	}
	if !strings.Contains(body, "other-lesson-02") {
		t.Fatal("manager missed office reports")
	}
	// Student: Class42 rejects the view outright.
	login(url.Values{"role": {"student"}, "user": {"s"}, "password": {"SchoolPass"}})
	call("/portal?view=reports", 403)
}

func TestAccountsPagination(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	var snap strings.Builder
	snap.WriteString(`{"academic_years":[{"year_name":"Y","status":1,"is_default":1}],"settings":[],"admins":[{"id":1,"role":"super_admin","login_name":"director","login_hash":"x"}],"classes":[{"id":1,"name":"A","academic_year":"Y"}],"subjects":[],"books":{},"bells":[],"class_schedules":[],"teachers":[],"students":[`)
	for i := 1; i <= 60; i++ {
		if i > 1 {
			snap.WriteString(",")
		}
		fmt.Fprintf(&snap, `{"id":%d,"academic_year":"Y","class_name":"A","status":"active","login_name":"s%d","login_hash":"x"}`, i, i)
	}
	snap.WriteString(`]}`)
	if _, e = stage(db, snap.String()); e != nil {
		t.Fatal(e)
	}
	adminHash, _ := bcrypt.GenerateFromPassword([]byte("LocalPass"), 4)
	if _, e = db.Exec(`INSERT INTO users(login,hash,staff) VALUES('localadmin',?,2)`, adminHash); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256([]byte("local-admin-token"))
	if _, e = db.Exec(`INSERT INTO sessions(token,uid,expires) VALUES(?,?,unixepoch()+3600)`, sum[:], 1); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	p := portal{db: db, g: g, jobs: make(chan struct{}, 2)}
	handler := p.routes()
	call := func(path string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, g.Origin+path, nil)
		r.AddCookie(&http.Cookie{Name: "__Host-baci", Value: "local-admin-token"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: got %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	// Class42 pages the account list fifty rows at a time.
	body := call("/portal?view=students")
	if n := strings.Count(body, `<section class="line">`); n != 50 {
		t.Fatalf("page 0 rendered %d accounts", n)
	}
	if !strings.Contains(body, "view=students&page=50") || strings.Contains(body, "view=students&page=0") {
		t.Fatal("page 0 links")
	}
	body = call("/portal?view=students&page=50")
	if n := strings.Count(body, `<section class="line">`); n != 10 {
		t.Fatalf("page 1 rendered %d accounts", n)
	}
	if !strings.Contains(body, "view=students&page=0") {
		t.Fatal("page 1 missing prev link")
	}
}
