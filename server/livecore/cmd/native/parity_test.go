package main

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Phase 1 contract of release/native/PARITY.fa.md: every reference role must
// have a defined answer for every native route. The table below is the
// executable half of release/native/PARITY-MATRIX.fa.md — when a row changes,
// the matrix changes with it.
func TestRouteAuthorizationMatrix(t *testing.T) {
	f := newFixture(t, true)
	cookies := f.identities()

	routes := []struct {
		method, path, body string
		want               map[string]int
	}{
		// The classroom entry point: anonymous visitors get the login page,
		// every school session is sent to the dashboard and local sessions by
		// the student/teacher staff level render their room shell.
		{"GET", "/", "", map[string]int{
			"anon": 200, "student": 303, "studentOther": 303, "blocked": 403, "teacher": 303,
			"super": 303, "manager": 303, "local0": 200, "local1": 200, "local2": 303,
		}},
		{"GET", "/portal", "", map[string]int{
			"anon": 303, "student": 200, "studentOther": 200, "blocked": 403, "teacher": 200,
			"super": 200, "manager": 200, "local0": 303, "local1": 303, "local2": 200,
		}},
		// Slot 28 belongs to class A: the class-A student, the assigned
		// teacher and manage-classes administrators may open it; the class-B
		// student may not. Local sessions have no school identity — except
		// staff-2, the portal super admin, who opens any class (TestLocalAdminOpensClass).
		{"GET", "/lesson?slot=28", "", map[string]int{
			"anon": 401, "student": 200, "studentOther": 403, "blocked": 403, "teacher": 200,
			"super": 200, "manager": 200, "local0": 401, "local1": 401, "local2": 200,
		}},
		{"POST", "/lesson?slot=28", `{"action":"pion-ticket"}`, map[string]int{
			"anon": 401, "student": 200, "studentOther": 403, "blocked": 403, "teacher": 200,
			"super": 200, "manager": 200, "local0": 401, "local1": 401, "local2": 200,
		}},
		// Monitoring and administration stay super-administrator or local
		// staff-2 territory; blocked school accounts never reach the mux.
		{"GET", "/admin/pulse", "", map[string]int{
			"anon": 401, "student": 403, "studentOther": 403, "blocked": 403, "teacher": 403,
			"super": 200, "manager": 403, "local0": 403, "local1": 403, "local2": 200,
		}},
		{"GET", "/admin/settings", "", map[string]int{
			"anon": 200, "student": 403, "studentOther": 403, "blocked": 403, "teacher": 403,
			"super": 200, "manager": 403, "local0": 403, "local1": 403, "local2": 200,
		}},
		// Without a bridge URL the sync action refuses with 400 — but only
		// for identities that may reach the settings handler at all.
		{"POST", "/admin/settings", "action=sync", map[string]int{
			"anon": 401, "student": 403, "studentOther": 403, "blocked": 403, "teacher": 403,
			"super": 400, "manager": 403, "local0": 403, "local1": 403, "local2": 400,
		}},
		// Blocking is idempotent: student-8 starts blocked in the fixture.
		{"POST", "/admin/users/toggle", "identity=student-8&action=block", map[string]int{
			"anon": 401, "student": 403, "studentOther": 403, "blocked": 403, "teacher": 403,
			"super": 303, "manager": 403, "local0": 403, "local1": 403, "local2": 303,
		}},
		// Logout is deliberately reachable for everyone (even blocked and
		// anonymous visitors) and therefore always runs last.
		{"POST", "/logout", "", map[string]int{
			"anon": 303, "student": 303, "studentOther": 303, "blocked": 303, "teacher": 303,
			"super": 303, "manager": 303, "local0": 303, "local1": 303, "local2": 303,
		}},
	}

	for identity, cookie := range cookies {
		for _, route := range routes {
			want, ok := route.want[identity]
			if !ok {
				t.Fatalf("route %s %s has no expectation for identity %q", route.method, route.path, identity)
			}
			got := f.request(cookie, route.method, route.path, route.body)
			if got.code != want {
				t.Errorf("%s %s %s body=%q: got %d want %d — %s",
					identity, route.method, route.path, route.body, got.code, want, strings.TrimSpace(got.body))
			}
		}
	}
}

// Authentication must fail closed for inactive school accounts, expired and
// revoked sessions, while the serial-proof student path keeps working.
func TestAuthenticationLifecycle(t *testing.T) {
	f := newFixture(t, true)

	login := func(values url.Values) result {
		t.Helper()
		return f.request(nil, "POST", "/login", values.Encode())
	}
	expectRejected := func(name string, got result) {
		t.Helper()
		if got.code != 401 || len(got.cookies) != 0 || !strings.Contains(got.body, "ورود انجام نشد") {
			t.Fatalf("%s: got %d, cookies %d — %s", name, got.code, len(got.cookies), strings.TrimSpace(got.body))
		}
	}
	expectRejected("wrong administrator password", login(url.Values{"role": {"admin"}, "user": {"director"}, "password": {"wrong"}}))
	expectRejected("inactive teacher", login(url.Values{"role": {"teacher"}, "user": {"456"}, "password": {"SchoolPass"}}))
	expectRejected("inactive administrator", login(url.Values{"role": {"admin"}, "user": {"retired"}, "password": {"SchoolPass"}}))
	expectRejected("unknown student serial", login(url.Values{"role": {"student"}, "user": {"321"}, "password": {"99999"}}))

	// With a snapshot staged, the anonymous entry advertises the school roles.
	page := f.do(nil, "GET", "/", "", 200)
	if !strings.Contains(page, `name="role"`) {
		t.Fatal("staged login page is missing the school role choices")
	}

	// The serial proof of student 4 / 012345 opens a session even though the
	// stored hash is the shared school password.
	student := f.schoolLogin("student", "321", "012345")
	f.do(student, "GET", "/portal", "", 200)

	// An expired school session behaves exactly like no session at all.
	if _, err := f.db.Exec(`UPDATE school_sessions SET expires=unixepoch()-1`); err != nil {
		t.Fatal(err)
	}
	f.do(student, "GET", "/portal", "", 303)
	f.do(student, "GET", "/lesson?slot=28", "", 401)

	// Logout revokes the server-side session, not just the cookie.
	student = f.schoolLogin("student", "321", "012345")
	f.do(student, "POST", "/logout", "", 303)
	f.do(student, "GET", "/portal", "", 303)
	f.do(student, "GET", "/lesson?slot=28", "", 401)

	// A fresh sign-in after logout works again.
	student = f.schoolLogin("student", "321", "012345")
	f.do(student, "GET", "/portal", "", 200)
}

// Fresh data contract: a brand-new installation serves the login page, refuses
// every school role until the first signed snapshot arrives, and stays fully
// manageable through the local administrator account.
func TestFreshInstallation(t *testing.T) {
	f := newFixture(t, false)

	page := f.do(nil, "GET", "/", "", 200)
	if !strings.Contains(page, `type="password"`) {
		t.Fatal("anonymous entry did not render the login form")
	}
	if strings.Contains(page, `name="role"`) {
		t.Fatal("fresh login page offered school roles before any snapshot")
	}
	got := f.request(nil, "POST", "/login", url.Values{"role": {"student"}, "user": {"321"}, "password": {"012345"}}.Encode())
	if got.code != 503 || len(got.cookies) != 0 || !strings.Contains(got.body, "اطلاعات مدرسه") {
		t.Fatalf("school login without snapshot: got %d, cookies %d — %s", got.code, len(got.cookies), strings.TrimSpace(got.body))
	}

	hash, err := bcryptForTest("LocalPass")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(`INSERT INTO users(id,login,hash,staff) VALUES(99,'localadmin',?,2)`, hash); err != nil {
		t.Fatal(err)
	}
	admin := f.request(nil, "POST", "/login", url.Values{"user": {"localadmin"}, "password": {"LocalPass"}}.Encode())
	if admin.code != 303 || len(admin.cookies) == 0 {
		t.Fatalf("local administrator login: got %d — %s", admin.code, strings.TrimSpace(admin.body))
	}
	cookie := admin.cookies[0]

	f.do(cookie, "GET", "/portal", "", 200)
	f.do(cookie, "GET", "/admin/settings", "", 200)
	sync := f.request(cookie, "POST", "/admin/settings", "action=sync")
	if sync.code != 400 || !strings.Contains(sync.body, "اتصال مدرسه تنظیم نشده است") {
		t.Fatalf("sync without bridge: got %d — %s", sync.code, strings.TrimSpace(sync.body))
	}
	pulse := f.do(cookie, "GET", "/admin/pulse", "", 200)
	if !strings.Contains(pulse, `"seatLimit"`) {
		t.Fatal("pulse on a fresh installation is incomplete")
	}
	// Blocking works before any snapshot exists because it is local state.
	f.do(cookie, "POST", "/admin/users/toggle", "identity=student-4&action=block", 303)
	f.do(cookie, "POST", "/admin/users/toggle", "identity=student-4&action=unblock", 303)
	// No school identity means no slot access, even for the local admin.
	f.do(cookie, "GET", "/lesson?slot=28", "", 401)
}

// Snapshot contract: staged data only advances on a real change, invalid
// payloads never replace good data, and every school session is bound to the
// version it signed in with.
func TestSchoolSnapshotLifecycle(t *testing.T) {
	f := newFixture(t, true)

	revision := func() int64 {
		t.Helper()
		var n int64
		if err := f.db.QueryRow(`SELECT revision FROM school_stage WHERE singleton=1`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	payload := func() string {
		t.Helper()
		var raw string
		if err := f.db.QueryRow(`SELECT payload FROM school_stage WHERE singleton=1`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if revision() != 1 {
		t.Fatalf("first stage revision = %d, want 1", revision())
	}

	// Re-staging the identical snapshot must not invalidate caches or sessions.
	if _, err := stage(f.db, f.snapshot); err != nil {
		t.Fatal(err)
	}
	if revision() != 1 {
		t.Fatalf("identical payload advanced revision to %d", revision())
	}

	first := f.p.loadSchool().Version
	modified := strings.Replace(f.snapshot, "دبیرستان نمونه", "مدرسهٔ تازه", 1)
	if modified == f.snapshot {
		t.Fatal("fixture does not contain the school name to modify")
	}
	if _, err := stage(f.db, modified); err != nil {
		t.Fatal(err)
	}
	if revision() != 2 {
		t.Fatalf("changed payload revision = %d, want 2", revision())
	}
	if second := f.p.loadSchool().Version; second == first {
		t.Fatal("school session version did not follow the snapshot change")
	}
	if payload() != modified {
		t.Fatal("staged payload does not match the changed snapshot")
	}

	// An invalid snapshot is rejected and the previous data survives.
	if _, err := stage(f.db, `{}`); err == nil {
		t.Fatal("invalid snapshot was accepted")
	}
	if revision() != 2 || payload() != modified {
		t.Fatal("invalid snapshot replaced staged data")
	}

	// Sessions follow the CURRENT snapshot's data instead of being bound to
	// its version: a sync (manual or the auto-sync, during the operating
	// day) keeps the school signed in, while accounts the new snapshot
	// deactivates or removes stop on the next request — personFromRow
	// re-checks status, year and permissions against the live school.
	student := f.schoolLogin("student", "321", "012345")
	f.do(student, "GET", "/portal", "", 200)
	if _, err := stage(f.db, strings.Replace(modified, "مدرسهٔ تازه", "مدرسهٔ سوم", 1)); err != nil {
		t.Fatal(err)
	}
	f.do(student, "GET", "/portal", "", 200)
	f.do(student, "GET", "/lesson?slot=28", "", 200)

	// Deactivating this account in a further sync ends its session at once.
	blocked := strings.Replace(f.snapshot,
		`"academic_year": "1405/1406", "status": "active", "class_name": "A", "serial_proofs"`,
		`"academic_year": "1405/1406", "status": "blocked", "class_name": "A", "serial_proofs"`, 1)
	if blocked == f.snapshot {
		t.Fatal("fixture student row not found")
	}
	if _, err := stage(f.db, blocked); err != nil {
		t.Fatal(err)
	}
	f.do(student, "GET", "/portal", "", 303)
	f.do(student, "GET", "/lesson?slot=28", "", 401)
}

// Local staff-2 is the portal's super admin without a school session. The
// dashboard must show the class links on the schedule cards, and the lesson
// itself (page + open) must work under that identity — otherwise the admin
// who configured the school sees the timetable as plain text with no way
// into the class (user report: «دکمهٔ ورود به کلاسی نیست»).
func TestLocalAdminOpensClass(t *testing.T) {
	f := newFixture(t, true)
	admin := f.localSession(2, 90, "admin")

	page := f.do(admin, "GET", "/portal", "", 200)
	if !strings.Contains(page, `href="/lesson?slot=`) {
		t.Fatal("local admin dashboard has no class link")
	}
	if body := f.do(admin, "GET", "/lesson?slot=28", "", 200); !strings.Contains(body, `data-api="/lesson?slot=28"`) {
		t.Fatal("lesson page did not render for local admin")
	}
	body := f.do(admin, "POST", "/lesson?slot=28", `{"action":"pion-open"}`, 200)
	if !strings.Contains(body, `"ticket"`) {
		t.Fatalf("pion-open for local admin: %s", body)
	}
}

// Class42 CL_TEACHER_BOARD_KEEP: within 20 minutes of the bell ending the
// teacher's ticket request answers with the read-only board (keep:true)
// instead of waiting; pupils and out-of-window requests wait as before.
func TestFinishedBoardKeep(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()
	teacher := ids["teacher"]
	key := f.p.loadSchool().Version + ":28"
	if _, e := f.db.Exec(`INSERT INTO lessons(epoch,slot,title,started,deadline,closed,closed_at) VALUES('fin1',?, 'ریاضی', unixepoch()-3600, unixepoch()-3000, 1, unixepoch()-60)`, key); e != nil {
		t.Fatal(e)
	}
	body := f.do(teacher, "POST", "/lesson?slot=28", `{"action":"pion-ticket"}`, 200)
	if !strings.Contains(body, `"keep":true`) {
		t.Fatalf("teacher got no keep snapshot: %s", body)
	}
	// With repeat enabled the staff seat must get the waiting state so the
	// class page offers the centered «شروع زنگ» button again — the bell
	// can be held again instead of only read.
	var origFeatures string
	f.db.QueryRow(`SELECT coalesce(features,'{}') FROM preferences WHERE id=1`).Scan(&origFeatures)
	if _, e := f.db.Exec(`UPDATE preferences SET features='{"repeatBells":true}' WHERE id=1`); e != nil {
		t.Fatal(e)
	}
	body = f.do(teacher, "POST", "/lesson?slot=28", `{"action":"pion-ticket"}`, 200)
	if !strings.Contains(body, `"waiting":true`) || strings.Contains(body, `"keep":true`) {
		t.Fatalf("repeat-enabled teacher got no start path: %s", body)
	}
	if _, e := f.db.Exec(`UPDATE preferences SET features=? WHERE id=1`, origFeatures); e != nil {
		t.Fatal(e)
	}
	// Pupils keep waiting — the board is supervision-side reading only.
	student := ids["student"]
	body = f.do(student, "POST", "/lesson?slot=28", `{"action":"pion-ticket"}`, 200)
	if !strings.Contains(body, `"waiting":true`) {
		t.Fatalf("pupil saw the keep snapshot: %s", body)
	}
	// Outside the window the teacher waits again.
	if _, e := f.db.Exec(`UPDATE lessons SET closed_at=unixepoch()-1201 WHERE epoch='fin1'`); e != nil {
		t.Fatal(e)
	}
	body = f.do(teacher, "POST", "/lesson?slot=28", `{"action":"pion-ticket"}`, 200)
	if !strings.Contains(body, `"waiting":true`) {
		t.Fatalf("keep window never closed: %s", body)
	}
}

// The keep window also bounds the leftovers: 20 minutes after the bell, the
// uploads and per-lesson scratch rows are purged while the report rows
// (lessons, roll, history) stay forever (Class42 cl_purge_finished).
func TestKeepSweepPurges(t *testing.T) {
	f := newFixture(t, true)
	f.p.lessonDir = "lessons"
	t.Chdir(t.TempDir())
	for _, epoch := range []string{"old1", "new1"} {
		if e := os.MkdirAll(filepath.Join("lessons", epoch), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join("lessons", epoch, "page.png"), []byte("x"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, row := range []string{
		`INSERT INTO lessons(epoch,slot,title,started,deadline,closed,closed_at) VALUES('old1','s:1','x',unixepoch()-7200,unixepoch()-6600,1,unixepoch()-1300)`,
		`INSERT INTO lessons(epoch,slot,title,started,deadline,closed,closed_at) VALUES('new1','s:1','x',unixepoch()-3600,unixepoch()-3000,1,unixepoch()-60)`,
	} {
		if _, e := f.db.Exec(row); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := f.db.Exec(`INSERT INTO docs(doc,epoch,name,mime,pages,bytes) VALUES('d1','old1','page.png','image/png',1,1)`); e != nil {
		t.Fatal(e)
	}
	f.p.purgeFinished()
	if _, e := os.Stat(filepath.Join("lessons", "old1")); !os.IsNotExist(e) {
		t.Fatal("finished lesson files survived the keep window")
	}
	if _, e := os.Stat(filepath.Join("lessons", "new1", "page.png")); e != nil {
		t.Fatal("files inside the keep window were purged")
	}
	var n int
	if e := f.db.QueryRow(`SELECT count(*) FROM lessons`).Scan(&n); e != nil || n != 2 {
		t.Fatalf("report rows: %d %v", n, e)
	}
	if e := f.db.QueryRow(`SELECT count(*) FROM docs`).Scan(&n); e != nil || n != 0 {
		t.Fatalf("stale docs rows: %d %v", n, e)
	}
}
