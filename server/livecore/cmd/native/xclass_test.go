package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// setXClassFeatures flips the two creation gates the way /admin/options does;
// options() re-reads preferences on every call, so the change is live at once.
func setXClassFeatures(t *testing.T, f *fixture, general, grade bool) {
	t.Helper()
	features := `{"generalClass":` + boolLiteral(general) + `,"gradeClasses":` + boolLiteral(grade) + `}`
	if _, e := f.db.Exec(`UPDATE preferences SET features=? WHERE id=1`, features); e != nil {
		t.Fatal(e)
	}
}

func boolLiteral(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func TestXClass(t *testing.T) {
	f := newFixture(t, true)
	id := f.identities()

	// Creation is feature-gated before anything else (cl_create_xclass409s).
	f.do(id["teacher"], http.MethodPost, "/xclass", "kind=grade&grade=10", 409)
	// Students never create virtual classes.
	f.do(id["student"], http.MethodPost, "/xclass", "kind=grade&grade=10", 403)
	// Validation: unknown kind and out-of-range grade are400s.
	f.do(id["teacher"], http.MethodPost, "/xclass", "kind=nope", 400)
	f.do(id["teacher"], http.MethodPost, "/xclass", "kind=grade&grade=13", 400)
	f.do(id["teacher"], http.MethodPost, "/xclass", "kind=grade&grade=0", 400)

	setXClassFeatures(t, f, true, true)

	// Idempotent creation: one record per (kind, grade) and year, refreshed
	// on repeat, attributed to the creating staff identity.
	f.do(id["teacher"], http.MethodPost, "/xclass", "kind=grade&grade=10", 303)
	f.do(id["teacher"], http.MethodPost, "/xclass", "kind=grade&grade=10", 303)
	f.do(id["super"], http.MethodPost, "/xclass", "kind=general", 303)
	var n int
	f.db.QueryRow(`SELECT COUNT(*) FROM xclasses`).Scan(&n)
	if n != 2 {
		t.Fatalf("xclasses = %d, want 2", n)
	}
	var gotID int64
	var createdBy, year string
	if e := f.db.QueryRow(`SELECT id,created_by,year FROM xclasses WHERE kind='grade'`).Scan(&gotID, &createdBy, &year); e != nil {
		t.Fatal(e)
	}
	if gotID != xclassID("grade", 10) || createdBy != "teacher-7" {
		t.Fatalf("id=%d created_by=%q", gotID, createdBy)
	}
	if year != f.p.loadSchool().Year {
		t.Fatalf("year=%q want %q", year, f.p.loadSchool().Year)
	}

	// The classes desk lists them for staff, with the create form.
	page := f.do(id["teacher"], http.MethodGet, "/portal?view=classes", "", 200)
	for _, want := range []string{"کلاس پایه‌ای دهم", "کلاس کلی", "ایجاد کلاس پایه‌ای", "ایجاد کلاس کلی"} {
		if !strings.Contains(page, want) {
			t.Fatalf("classes desk missing %q", want)
		}
	}

	// The pupil keeps only today's bells on the board — the fixture's own
	// شنبه slot appears exactly on Saturdays — while the staff-built
	// virtual rooms stay off it until a lesson runs there (the grade room
	// additionally requires a matching grade — "A" carries none).
	stuPage := f.do(id["student"], http.MethodGet, "/portal", "", 200)
	if !strings.Contains(stuPage, "ورود به کلاس") {
		t.Fatal("pupil board misses the join button")
	}
	if strings.Contains(stuPage, "ریاضی") || strings.Contains(stuPage, "slot=28") {
		t.Fatal("pupil must not get a timetable to mis-tap")
	}
	if strings.Contains(stuPage, "کلاس کلی") {
		t.Fatal("general class visible to a pupil before it runs")
	}
	if strings.Contains(stuPage, "کلاس پایه‌ای دهم") {
		t.Fatal("grade class leaked to a pupil of another grade")
	}
	teaPage := f.do(id["teacher"], http.MethodGet, "/portal", "", 200)
	if !strings.Contains(teaPage, "کلاس پایه‌ای دهم") || !strings.Contains(teaPage, "کلاس کلی") {
		t.Fatal("staff schedule missing the virtual classes")
	}

	// A running lesson opens the room on the pupil's board; closing it
	// takes the room away again. The slot key embeds the school version,
	// so read it fresh at insert time — the grade promotion below rewrites
	// the staged payload and with it the version.
	openLesson := func(kind string, grade int, epoch string) {
		t.Helper()
		slot := f.p.loadSchool().Version + ":x-" + strconv.FormatInt(xclassID(kind, grade), 10)
		if _, e := f.db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES(?,?,'کلاس تجمیعی','7',unixepoch(),unixepoch()+600,0)`, epoch, slot); e != nil {
			t.Fatal(e)
		}
	}
	closeLesson := func(epoch string) {
		t.Helper()
		if _, e := f.db.Exec(`UPDATE lessons SET closed=1 WHERE epoch=?`, epoch); e != nil {
			t.Fatal(e)
		}
	}
	openLesson("general", 0, "e-general")
	stuPage = f.do(id["student"], http.MethodGet, "/portal", "", 200)
	if !strings.Contains(stuPage, "کلاس کلی") {
		t.Fatal("running general class missing from the pupil schedule")
	}
	if strings.Contains(stuPage, "کلاس پایه‌ای دهم") {
		t.Fatal("grade class leaked to a pupil of another grade while live")
	}
	closeLesson("e-general")
	stuPage = f.do(id["student"], http.MethodGet, "/portal", "", 200)
	if strings.Contains(stuPage, "کلاس کلی") {
		t.Fatal("finished general class still on the pupil schedule")
	}

	// Lesson admission mirrors cl_access_class through /lesson.
	f.do(id["teacher"], http.MethodGet, "/lesson?slot=x-2000000010", "", 200)
	f.do(id["student"], http.MethodGet, "/lesson?slot=x-2000000010", "", 403)
	f.do(id["student"], http.MethodGet, "/lesson?slot=x-2000000020", "", 200)
	f.do(id["studentOther"], http.MethodGet, "/lesson?slot=x-2000000020", "", 200)
	f.do(id["anon"], http.MethodGet, "/lesson?slot=x-2000000020", "", 401)

	// A pupil of the right grade meets her grade room the same way: only
	// while it runs. Promote pupil 321 to tenth grade in the staged school
	// (payload edit + revision bump reloads the cache).
	if _, e := f.db.Exec(`UPDATE school_stage SET payload=replace(payload,'"class_name": "A", "serial_proofs"','"class_name": "دهم-الف", "serial_proofs"'),revision=revision+1 WHERE singleton=1`); e != nil {
		t.Fatal(e)
	}
	stuPage = f.do(id["student"], http.MethodGet, "/portal", "", 200)
	if strings.Contains(stuPage, "کلاس پایه‌ای دهم") {
		t.Fatal("grade class visible before it runs")
	}
	openLesson("grade", 10, "e-grade")
	stuPage = f.do(id["student"], http.MethodGet, "/portal", "", 200)
	if !strings.Contains(stuPage, "کلاس پایه‌ای دهم") {
		t.Fatal("running grade class missing from the pupil schedule")
	}
	closeLesson("e-grade")

	// Switching the gates off hides the classes everywhere (cl_virtual_classes).
	setXClassFeatures(t, f, false, false)
	page = f.do(id["teacher"], http.MethodGet, "/portal?view=classes", "", 200)
	if strings.Contains(page, "کلاس پایه‌ای دهم") || strings.Contains(page, "کلاس کلی") {
		t.Fatal("gated virtual classes still listed")
	}
	f.do(id["teacher"], http.MethodGet, "/lesson?slot=x-2000000010", "", 403)
	stuPage = f.do(id["student"], http.MethodGet, "/portal", "", 200)
	if strings.Contains(stuPage, "کلاس کلی") {
		t.Fatal("gated general class still joinable")
	}
}

func TestGradeNumber(t *testing.T) {
	cases := map[string]int{
		"دهم-الف":   10,
		"یازدهم":    11, // «یازدهم» contains «دهم» but must stay eleven
		"دوازدهم":   12,
		"پایه هفتم": 7,
		"7/1":       7,
		"کلاس 12":   12,
		"اول":       1,
		"کلاس۴":     4,
	}
	for name, want := range cases {
		got, ok := gradeNumber(name)
		if !ok || got != want {
			t.Fatalf("gradeNumber(%q) = %d,%v want %d", name, got, ok, want)
		}
	}
	for _, name := range []string{"A", "B", "", "هنرستان"} {
		if got, ok := gradeNumber(name); ok {
			t.Fatalf("gradeNumber(%q) = %d, want no grade", name, got)
		}
	}
}

func TestXClassRoll(t *testing.T) {
	// A snapshot whose class names carry the grade, so grade rosters resolve
	// the way Class42's cl_grade_number does.
	raw := `{"academic_years":[{"year_name":"۱۴۰۵-۱۴۰۶","status":"1","is_default":"1"}],
	"settings":[{"key_name":"current_academic_year","key_value":"۱۴۰۵/۱۴۰۶"}],
	"classes":[{"id":"3","name":"دهم-الف","academic_year":"1405/1406"}],
	"students":[
		{"id":"4","name":"دانش‌آموز یک","academic_year":"1405/1406","status":"active","class_name":"دهم-الف"},
		{"id":"9","name":"دانش‌آموز دو","academic_year":"1405/1406","status":"active","class_name":"یازدهم-ب"}],
	"class_schedules":[]}`
	s := parseSchool(raw)
	if s == nil || s.Year != "1405/1406" {
		t.Fatalf("mini snapshot rejected: %+v", s)
	}
	slot := row{"subject_name": "کلاس تجمیعی", "period_num": "", "academic_year": s.Year}
	now := time.Now()

	// Grade class: only the pupils of that grade (cl_class_students).
	grade := xclass{ID: xclassID("grade", 10), Kind: "grade", Grade: 10, Name: xclassName("grade", 10), Year: s.Year}
	slot["class_name"] = grade.Name
	m := makeRoll(s, slot, now, 5, []xclass{grade})
	if m.ClassID != int(xclassID("grade", 10)) || len(m.Roster) != 1 || m.Roster["student-4"] == "" {
		t.Fatalf("grade roll: %+v", m)
	}
	if !m.ready() {
		t.Fatal("grade roll not ready")
	}

	// General class: the whole school.
	general := xclass{ID: xclassID("general", 0), Kind: "general", Name: xclassName("general", 0), Year: s.Year}
	slot["class_name"] = general.Name
	m = makeRoll(s, slot, now, 5, []xclass{general})
	if m.ClassID != int(xclassID("general", 0)) || len(m.Roster) != 2 {
		t.Fatalf("general roll: %+v", m)
	}

	// Without a matching virtual record the roll stays incomplete.
	m = makeRoll(s, slot, now, 5, nil)
	if m.ClassID != 0 || m.ready() {
		t.Fatalf("unmatched roll should not be ready: %+v", m)
	}
}

func TestXClassReportStaysPortalSide(t *testing.T) {
	f := newFixture(t, true)
	year := f.p.loadSchool().Year
	meta := rollCall{
		ID:      token(16),
		Class:   xclassName("general", 0),
		Year:    year,
		Subject: "کلاس تجمیعی",
		Date:    time.Now().Format("2006-01-02"),
		ClassID: int(xclassID("general", 0)),
		Minimum: 5,
		Roster:  map[string]string{"student-4": "دانش‌آموز یک"},
	}
	payload, e := json.Marshal(meta)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES('vx1','v:1','کلاس کلی','',unixepoch(),unixepoch()+60,1)`); e != nil {
		t.Fatal(e)
	}
	if _, e = f.db.Exec(`INSERT INTO roll(epoch,meta,sent) VALUES('vx1',?,0)`, string(payload)); e != nil {
		t.Fatal(e)
	}
	// The school bridge never sees a virtual-class report: sendAttendance
	// marks it sent in place instead of exchanging with the school.
	if e := f.p.sendAttendance(context.Background(), "vx1", false); e != nil {
		t.Fatal(e)
	}
	var sent int64
	if e := f.db.QueryRow(`SELECT sent FROM roll WHERE epoch='vx1'`).Scan(&sent); e != nil || sent == 0 {
		t.Fatalf("sent=%d err=%v", sent, e)
	}
}
