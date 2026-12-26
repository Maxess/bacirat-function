package main

import (
	"baci/livecore"
	"crypto/sha256"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// Canonical Phase-1 SQLite fixture. testdata/school-snapshot.json is staged
// through the same validateSchool/stage path the bridge uses, so every test
// exercises the real snapshot contract:
//
//   - super administrator `director` (can log in)
//   - manage-classes administrator `manager` (can log in, not super)
//   - inactive administrator `retired` (cannot log in)
//   - active teacher `123` (teaches the fixture slot) and inactive `456`
//   - students `321` (class A, serial-proof login), `999` (class A, the
//     identity tests block) and `654` (class B, no access to the slot)
//   - two classes and one scheduled slot (`28`) for class A
//
// `HASH` is replaced with a PHP-compatible bcrypt hash of "SchoolPass" and
// `PROOF` with the serial proof for student 4 / "012345".
type fixture struct {
	t        *testing.T
	db       *sql.DB
	p        *portal
	g        *livecore.Gateway
	key      string
	snapshot string
}

func loadFixtureSnapshot(t *testing.T, staged bool) (*sql.DB, *portal, *livecore.Gateway, string, string) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("testdata/school-snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 64)
	hash, err := bcrypt.GenerateFromPassword([]byte("SchoolPass"), 4)
	if err != nil {
		t.Fatal(err)
	}
	snap := strings.NewReplacer(
		"HASH", "$2y$"+string(hash[4:]),
		"PROOF", sign(key, "portal-serial-v1:4:12345"),
	).Replace(string(raw))
	if staged {
		if err = validateSchool(snap); err != nil {
			t.Fatal(err)
		}
		if _, err = stage(db, snap); err != nil {
			t.Fatal(err)
		}
	}
	g := livecore.NewGateway("https://school.test", "")
	p := &portal{db: db, g: g, schoolBridge: bridge{Key: key}, jobs: make(chan struct{}, 2)}
	return db, p, g, key, snap
}

// newFixture returns a portal on a fresh in-memory database. staged=false
// models a brand-new installation whose signed school snapshot has not been
// received yet (the "fresh data" contract of PARITY.fa.md).
func newFixture(t *testing.T, staged bool) *fixture {
	t.Helper()
	db, p, g, key, snap := loadFixtureSnapshot(t, staged)
	t.Cleanup(func() { db.Close() })
	t.Cleanup(g.Stop)
	return &fixture{t: t, db: db, p: p, g: g, key: key, snapshot: snap}
}

func bcryptForTest(password string) ([]byte, error) {
	return bcrypt.GenerateFromPassword([]byte(password), 4)
}

type result struct {
	code    int
	body    string
	cookies []*http.Cookie
}

func (f *fixture) request(cookie *http.Cookie, method, path, body string) result {
	f.t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	var req *http.Request
	if reader != nil {
		req = httptest.NewRequest(method, f.g.Origin+path, reader)
	} else {
		req = httptest.NewRequest(method, f.g.Origin+path, nil)
	}
	req.Header.Set("Origin", f.g.Origin)
	switch {
	case body == "":
	case strings.HasPrefix(strings.TrimSpace(body), "{"):
		req.Header.Set("Content-Type", "application/json")
	default:
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.p.routes().ServeHTTP(w, req)
	return result{code: w.Code, body: w.Body.String(), cookies: w.Result().Cookies()}
}

// do performs a request and fails the test unless the response code matches.
func (f *fixture) do(cookie *http.Cookie, method, path, body string, want int) string {
	f.t.Helper()
	got := f.request(cookie, method, path, body)
	if got.code != want {
		f.t.Fatalf("%s %s body=%q: got %d want %d — %s", method, path, body, got.code, want, got.body)
	}
	return got.body
}

// schoolLogin signs in a school role without attaching any earlier session and
// returns the fresh cookie. Every identity must log in this way: schoolLogin
// revokes the cookie carried with the request.
func (f *fixture) schoolLogin(role, user, pass string) *http.Cookie {
	f.t.Helper()
	form := url.Values{"role": {role}, "user": {user}, "password": {pass}}.Encode()
	got := f.request(nil, "POST", "/login", form)
	if got.code != 303 || len(got.cookies) == 0 {
		f.t.Fatalf("school login %s/%s: got %d, cookies %d — %s", role, user, got.code, len(got.cookies), got.body)
	}
	return got.cookies[0]
}

// localSession inserts a local user (staff: 0 student view, 1 teacher view,
// 2 administrator) with an active session and returns its cookie. Local
// credentials are the fresh-install administrator path and never come from the
// school snapshot.
func (f *fixture) localSession(staff, id int, login string) *http.Cookie {
	f.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("LocalPass"), 4)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = f.db.Exec(`INSERT INTO users(id,login,hash,staff) VALUES(?,?,?,?)`, id, login, hash, staff); err != nil {
		f.t.Fatal(err)
	}
	return f.localSessionFor(id)
}

func (f *fixture) localSessionFor(id int) *http.Cookie {
	f.t.Helper()
	value := token(16)
	sum := sha256.Sum256([]byte(value))
	if _, err := f.db.Exec(`INSERT INTO sessions(token,uid,expires) VALUES(?,?,unixepoch()+3600)`, sum[:], id); err != nil {
		f.t.Fatal(err)
	}
	return &http.Cookie{Name: "__Host-baci", Value: value}
}

// identities builds one cookie per role of the Phase-1 authorization matrix.
// The order matters only in that every login starts without a cookie.
func (f *fixture) identities() map[string]*http.Cookie {
	f.t.Helper()
	cookies := map[string]*http.Cookie{"anon": nil}
	cookies["student"] = f.schoolLogin("student", "321", "012345")
	cookies["studentOther"] = f.schoolLogin("student", "654", "SchoolPass")
	cookies["blocked"] = f.schoolLogin("student", "999", "SchoolPass")
	cookies["teacher"] = f.schoolLogin("teacher", "123", "SchoolPass")
	cookies["super"] = f.schoolLogin("admin", "director", "SchoolPass")
	cookies["manager"] = f.schoolLogin("admin", "manager", "SchoolPass")
	cookies["local0"] = f.localSession(0, 10, "local-student")
	cookies["local1"] = f.localSession(1, 11, "local-teacher")
	cookies["local2"] = f.localSession(2, 12, "local-admin")
	if _, err := f.db.Exec(`INSERT INTO blocked(identity,at) VALUES('student-8',unixepoch())`); err != nil {
		f.t.Fatal(err)
	}
	return cookies
}
