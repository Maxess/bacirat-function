package main

import (
	"baci/livecore"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSchoolRoles(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("SchoolPass"), 4)
	php := "$2y$" + string(hash[4:])
	key := strings.Repeat("a", 64)
	snap := strings.ReplaceAll(`{"academic_years":[{"year_name":"۱۴۰۵-۱۴۰۶","status":"1","is_default":"1"}],"settings":[{"key_name":"current_academic_year","key_value":"stale"}],"admins":[{"id":1,"name":"Principal","role":"super_admin","login_name":"director","status":1,"login_hash":"HASH"},{"id":2,"role":"admin","permissions":"[\"manage_classes\"]","login_name":"manager","status":1,"login_hash":"HASH"},{"id":3,"role":"admin","login_name":"blocked","status":1,"login_hash":"HASH"}],"teachers":[{"id":"7","login_name":"123","login_hash":"HASH","status":"1"}],"students":[{"id":4,"login_name":"321","login_hash":"disabled","academic_year":"1405/1406","status":"active","class_name":"A","serial_proofs":["`+sign(key, "portal-serial-v1:4:12345")+`"]}],"subjects":[],"classes":[{"id":3,"name":"A","academic_year":"1405/1406"}],"class_schedules":[{"id":"28","teacher_id":7,"academic_year":"1405/1406","class_name":"A","subject_name":"Math"}],"books":{},"bells":[]}`, "HASH", php)
	if e = validateSchool(snap); e != nil {
		t.Fatal(e)
	}
	if _, e = stage(db, snap); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	p := portal{db: db, g: g, schoolBridge: bridge{Key: key}, jobs: make(chan struct{}, 2)}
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
			t.Fatalf("%s got %d expected %d", path, w.Code, code)
		}
		if path == "/login" && code == 303 {
			cookie = w.Result().Cookies()[0]
		}
		return w.Body.String()
	}
	for _, tc := range []struct {
		role, user, pass  string
		code, admin, open int
	}{{"admin", "director", "badpass", 401, 0, 0}, {"admin", "blocked", "SchoolPass", 401, 0, 0}, {"admin", "director", "SchoolPass", 303, 200, 200}, {"admin", "manager", "SchoolPass", 303, 403, 200}, {"teacher", "۱۲۳", "SchoolPass", 303, 403, 200}, {"student", "۳۲۱", "۰۱۲۳۴۵", 303, 403, 403}} {
		cookie = nil
		body := call("POST", "/login", url.Values{"role": {tc.role}, "user": {tc.user}, "password": {tc.pass}}.Encode(), tc.code)
		if tc.code == 401 {
			if !strings.Contains(body, `role="alert"`) || !strings.Contains(body, `value="admin" checked`) || strings.Contains(body, tc.pass) {
				t.Fatal("inline login error")
			}
			continue
		}
		if html := call("GET", "/admin/settings", "", tc.admin); tc.admin == 200 && !strings.Contains(html, `name="seats"`) {
			t.Fatal("incomplete settings")
		}
		pulse := call("GET", "/admin/pulse", "", tc.admin)
		if tc.admin == 200 && (!strings.Contains(pulse, `"seatLimit":220`) || strings.Contains(pulse, "login_hash")) {
			t.Fatal("unexpected pulse")
		}
		if tc.admin != 200 {
			call("POST", "/admin/close", "", 403)
		}
		if !strings.Contains(call("GET", "/portal", "", 200), "slot=28") {
			t.Fatal("missing lesson")
		}
		room := call("GET", "/lesson?slot=28", "", 200)
		if tc.open == 200 && !strings.Contains(room, `value="28" selected`) {
			t.Fatal("no scheduled start")
		}
		call("POST", "/lesson?slot=28", `{"action":"pion-open"}`, tc.open)
	}
	cookie = nil
	call("POST", "/login", url.Values{"role": {"admin"}, "user": {"director"}, "password": {"SchoolPass"}}.Encode(), 303)
	call("POST", "/admin/users/toggle", url.Values{"identity": {"student-4"}, "action": {"block"}}.Encode(), 303)
	cookie = nil
	call("POST", "/login", url.Values{"role": {"student"}, "user": {"۳۲۱"}, "password": {"۰۱۲۳۴۵"}}.Encode(), 303)
	call("GET", "/portal", "", 403)
	cookie = nil
	call("POST", "/login", url.Values{"role": {"admin"}, "user": {"director"}, "password": {"SchoolPass"}}.Encode(), 303)
	call("POST", "/admin/users/toggle", url.Values{"identity": {"student-4"}, "action": {"unblock"}}.Encode(), 303)
	cookie = nil
	call("POST", "/login", url.Values{"role": {"student"}, "user": {"۳۲۱"}, "password": {"۰۱۲۳۴۵"}}.Encode(), 303)
	call("GET", "/portal", "", 200)

	// The fresh local administrator must remain usable after a school snapshot
	// is staged, so the bridge can be configured without importing old accounts.
	localHash, err := bcrypt.GenerateFromPassword([]byte("LocalPass"), 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO users(login,hash,staff) VALUES(?,?,?)`, "localadmin", localHash, 2); err != nil {
		t.Fatal(err)
	}
	cookie = nil
	call("POST", "/login", url.Values{"user": {"localadmin"}, "password": {"LocalPass"}}.Encode(), 303)
	call("GET", "/admin/settings", "", 200)
	cookie = nil
	call("POST", "/login", url.Values{"user": {"localadmin"}, "password": {"wrong"}}.Encode(), 400)
}
func TestArgonPHP(t *testing.T) {
	salt := []byte("1234567890123456")
	encode := base64.RawStdEncoding.EncodeToString
	h := "$argon2id$v=19$m=1024,t=2,p=1$" + encode(salt) + "$" + encode(argon2.IDKey([]byte("secret"), salt, 2, 1024, 1, 32))
	if !verifyPassword(h, "secret") || verifyPassword(h, "wrong") {
		t.Fatal("argon verification")
	}
}

func TestAdminNameResolution(t *testing.T) {
	h, _ := bcrypt.GenerateFromPassword([]byte("p@ss"), 4)
	admin := func(id, name string) row {
		return row{"id": id, "login_name": name, "login_hash": string(h), "role": "super_admin", "status": "1"}
	}
	s := school{Admins: []row{admin("1", "Principal01"), admin("2", "علي&#039;ك"), admin("3", "Office"), admin("4", "office")}}
	for input, id := range map[string]string{"principal۰۱": "1", "Principal01": "1", "علی'ک": "2", "office": "4"} {
		u, why := s.adminLogin(input)
		if u == nil || u.ID != id {
			t.Fatal(input, why)
		}
	}
	if u, why := s.adminLogin("OFFICE"); u != nil || why != "ambiguous-username" {
		t.Fatal(why)
	}
	s.Admins[3]["role"] = "limited"
	if u, why := s.adminLogin("office"); u != nil || why != "class-permission-missing" {
		t.Fatal(why)
	}
}

func TestLoginRateLimitAndRemember(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("LocalPass"), 4)
	if _, e = db.Exec(`INSERT INTO users(login,hash,staff) VALUES('localadmin',?,2)`, hash); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	p := portal{db: db, g: g, jobs: make(chan struct{}, 2)}
	handler := p.routes()
	var cookie *http.Cookie
	login := func(form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, g.Origin+"/login", strings.NewReader(form.Encode()))
		r.Header.Set("Origin", g.Origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookie = nil
		for _, c := range w.Result().Cookies() {
			if c.Name == "__Host-baci" {
				cookie = c
			}
		}
		return w
	}
	// httptest peers are 192.0.2.1. Class42 allows twenty attempts per address
	// per minute; distinct usernames keep the per-user counter out of the way.
	ipKey := sha256.Sum256([]byte("login-ip:192.0.2.1"))
	align := func() {
		t.Helper()
		if _, e := db.Exec(`UPDATE attempts SET minute=unixepoch()/60 WHERE name=?`, ipKey[:]); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 20; i++ {
		align()
		if w := login(url.Values{"user": {fmt.Sprintf("ghost%d", i)}, "password": {"wrong"}}); w.Code != 401 {
			t.Fatalf("attempt %d: got %d, want 401", i+1, w.Code)
		}
	}
	align()
	if w := login(url.Values{"user": {"ghost20"}, "password": {"wrong"}}); w.Code != 429 {
		t.Fatalf("address window: got %d, want 429", w.Code)
	}
	// A successful Class42 login clears the window and honours remember-me.
	if _, e = db.Exec(`DELETE FROM attempts`); e != nil {
		t.Fatal(e)
	}
	w := login(url.Values{"user": {"localadmin"}, "password": {"LocalPass"}, "remember": {"1"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("remembered login: got %d, want 303", w.Code)
	}
	var remembered *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-baci" {
			remembered = c
		}
	}
	if remembered == nil {
		t.Fatal("missing session cookie")
	}
	if !remembered.Expires.After(time.Now().Add(13*24*time.Hour)) || !remembered.Expires.Before(time.Now().Add(14*24*time.Hour+2*time.Minute)) {
		t.Fatalf("remember cookie expires at %v", remembered.Expires)
	}
	if remembered.MaxAge != 14*86400 {
		t.Fatalf("remember cookie max-age %d", remembered.MaxAge)
	}
	var ttl int64
	if e = db.QueryRow(`SELECT expires-unixepoch() FROM sessions`).Scan(&ttl); e != nil {
		t.Fatal(e)
	}
	if ttl < 13*86400 || ttl > 14*86400+120 {
		t.Fatalf("remembered server ttl %d", ttl)
	}
	var attempts int
	if e = db.QueryRow(`SELECT count(*) FROM attempts`).Scan(&attempts); e != nil {
		t.Fatal(e)
	}
	if attempts != 0 {
		t.Fatalf("successful login left %d attempt rows", attempts)
	}
	w = login(url.Values{"user": {"localadmin"}, "password": {"LocalPass"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("plain login: got %d, want 303", w.Code)
	}
	var short *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-baci" {
			short = c
		}
	}
	if short == nil || !short.Expires.IsZero() || short.MaxAge != 0 {
		t.Fatalf("default login must set a session cookie: %+v", short)
	}
	if e = db.QueryRow(`SELECT expires-unixepoch() FROM sessions`).Scan(&ttl); e != nil {
		t.Fatal(e)
	}
	if ttl < 11*3600 || ttl > 12*3600+120 {
		t.Fatalf("default server ttl %d", ttl)
	}
}
