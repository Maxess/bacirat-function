package main

import (
	"baci/livecore"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const cacheFixture = `{"academic_years":[{"year_name":"Y","status":1,"is_default":1}],"settings":[],"admins":[{"login_name":"a","login_hash":"x"}],"classes":[{"name":"A"}],"subjects":[],"books":{},"bells":[],"class_schedules":[],"students":[],"teachers":[]}`

func TestSchoolSnapshotCacheUsesRevision(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err = stage(db, cacheFixture); err != nil {
		t.Fatal(err)
	}
	p := portal{db: db}
	first := p.loadSchool()
	if first == nil || first.Version == "" {
		t.Fatal("valid school snapshot was not loaded")
	}
	if second := p.loadSchool(); second != first {
		t.Fatal("unchanged revision did not reuse the parsed snapshot")
	}
	if _, err = stage(db, cacheFixture); err != nil {
		t.Fatal(err)
	}
	if again := p.loadSchool(); again != first {
		t.Fatal("identical sync invalidated an unchanged school snapshot")
	}
	changed := strings.Replace(cacheFixture, `"name":"A"`, `"name":"B"`, 1)
	if _, err = stage(db, changed); err != nil {
		t.Fatal(err)
	}
	third := p.loadSchool()
	if third == nil || third.Version == first.Version {
		t.Fatal("sync revision did not invalidate the parsed snapshot")
	}
}

func TestSchoolAccountIndexKeepsFirstMatchFailClosed(t *testing.T) {
	s := parseSchool(`{"academic_years":[{"year_name":"Y","status":1,"is_default":1}],"students":[{"id":"1","login_name":"۱","status":"inactive","academic_year":"Y","class_name":"A"},{"id":"2","login_name":"1","status":"active","academic_year":"Y","class_name":"A"},{"id":"3","login_name":"۲","status":"active","academic_year":"Y","class_name":"A"}]}`)
	if s == nil {
		t.Fatal("invalid fixture")
	}
	if u := s.account("student", "login_name", "1"); u != nil {
		t.Fatal("an inactive first duplicate became reachable through the index")
	}
	if u := s.account("student", "login_name", "2"); u == nil || u.ID != "3" {
		t.Fatalf("normalized active account lookup failed: %#v", u)
	}
}

func TestStaticAssetsSkipPrivateSessionLookup(t *testing.T) {
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	// A nil DB makes an accidental schoolSession/blocked lookup fail loudly;
	// public embedded assets must not need either lookup.
	p := portal{g: g}
	r := httptest.NewRequest(http.MethodGet, g.Origin+"/web/pion-room.js", nil)
	r.AddCookie(&http.Cookie{Name: "__Host-baci", Value: "not-a-session"})
	w := httptest.NewRecorder()
	p.routes().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("static asset status = %d", w.Code)
	}
	if cache := w.Header().Get("Cache-Control"); !strings.Contains(cache, "public") || !strings.Contains(cache, "max-age=300") {
		t.Fatalf("unexpected static cache policy: %q", cache)
	}
}
