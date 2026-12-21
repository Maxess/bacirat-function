package main

import (
	"baci/livecore"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWindowAndRoll(t *testing.T) {
	s := school{Year: "Y", Bells: json.RawMessage(`{"2":{"start":"08:00","end":"09:00"}}`), Classes: []row{{"name": "A", "id": 3, "academic_year": "Y"}}, Students: []row{{"id": 1, "class_name": "A", "status": "active", "academic_year": "Y"}, {"id": 2, "class_name": "B", "status": "active", "academic_year": "Y"}}}
	v := row{"day_of_week": "یک‌شنبه", "period_num": "زنگ دوم", "class_name": "A"}
	now := time.Date(2026, 12, 13, 8, 0, 0, 0, tehran)
	_, end, yes := s.window(v, now)
	if !yes {
		t.Fatal("start")
	}
	if _, _, ok := s.window(v, end); ok {
		t.Fatal("end")
	}
	m := makeRoll(&s, v, now, 5, nil)
	if !m.ready() || len(m.Roster) != 1 {
		t.Fatal(m)
	}
}
func TestClass42ScheduleLabels(t *testing.T) {
	// This is the shape emitted by exportSchool through class-bridge.php:
	// numbered bell hours, school rows and differently formatted class labels.
	s := parseSchool(`{
		"academic_years":[{"year_name":"1405-1406","status":1,"is_default":1}],
		"settings":[],"admins":[{"id":1,"role":"super_admin","status":1,"login_name":"admin","login_hash":"hash"}],
		"classes":[{"id":"3","name":"هفتم ۱","academic_year":"1405-1406"}],
		"class_schedules":[{"id":"5","class_name":"هفتم/۱","academic_year":"1405/1406","day_of_week":"چهار_شنبه","period_num":"زنگ-پنجم","subject_name":"ریاضی","teacher_id":"7"}],
		"students":[{"id":"4","first_name":"مینا","last_name":"امینی","class_name":"هفتم-۱","status":"active","academic_year":"1405-1406","login_name":"4","login_hash":"hash"}],
		"teachers":[{"id":"7","status":1,"login_name":"7","login_hash":"hash"}],
		"subjects":[],"books":{},"bells":{"5":{"start":"08:00","end":"09:00"}}
	}`)
	if s == nil || len(s.Slots) != 1 {
		t.Fatal("valid school snapshot was not parsed")
	}
	slot := s.Slots[0]
	student := s.account("student", "login_name", "4")
	if student == nil || !student.allows(slot) {
		t.Fatal("Class42-equivalent class label was denied")
	}
	now := time.Date(2026, 12, 16, 8, 30, 0, 0, tehran) // Wednesday, Tehran time.
	label, _, available := s.window(slot, now)
	if !available || label != "08:00 – 09:00" {
		t.Fatalf("weekly bell was not recognized: %q, %v", label, available)
	}
	if !sameDay(slot.S("day_of_week"), now) || schoolPeriodKey(slot.S("period_num")) != "5" {
		t.Fatal("day or period normalization differs from Class42")
	}
	roll := makeRoll(s, slot, now, 5, nil)
	if !roll.ready() || roll.ClassID != 3 || len(roll.Roster) != 1 || roll.Roster["student-4"] == "" {
		t.Fatalf("normalized class did not produce the school roster: %+v", roll)
	}
}

func TestBookSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(schema + `INSERT INTO lessons(epoch,slot,deadline) VALUES('abc','v:1',unixepoch()+60);`); e != nil {
		t.Fatal(e)
	}
	id := "text-" + strings.Repeat("a", 64)
	p := portal{db: db, books: shelf{id: {Year: "Y", File: "book.pdf"}}}
	u := person{School: &school{Year: "Y", Version: "v"}}
	os.Mkdir("books", 0700)
	os.WriteFile("books/book.pdf", []byte("%PDF-"), 0600)
	for i, op := range []string{"pion-document", "pion-select", "pion-document"} {
		w := httptest.NewRecorder()
		p.book(w, lessonInput{Action: op, Book: id, Epoch: "abc", Offset: 1, Length: 3}, &u, row{"id": 1})
		if i == 0 && w.Code != 403 || i == 2 && w.Body.String() != "PDF" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestNativeClass42OptionsRoundTrip(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT OR IGNORE INTO preferences(id,strict,minimum,features) VALUES(1,0,5,'{}')`); e != nil {
		t.Fatal(e)
	}
	p := portal{db: db}
	form := url.Values{"seats": {"64"}, "minimum": {"0"}, "strict": {"yes"}, "auto": {"yes"}, "fridayClasses": {"yes"}, "fridayStudents": {"yes"}, "manualBells": {"yes"}, "weeklyBells": {"yes"}, "repeatBells": {"yes"}, "camera": {"yes"}, "noticePresent": {"yes"}, "noticeAbsent": {"yes"}, "recordDelay": {"30"}}
	r := httptest.NewRequest("POST", "/admin/options", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	p.saveOptions(w, r)
	got := p.options()
	if w.Code != http.StatusSeeOther || got.Seats != 64 || got.Minimum != 0 || !got.Strict || !got.Auto || !got.FridayClasses || !got.FridayStudents || !got.ManualBells || !got.WeeklyBells || !got.RepeatBells || !got.CameraShare || !got.NoticePresent || !got.NoticeAbsent || got.RecordDelay != 30 {
		t.Fatalf("save failed: code=%d options=%+v", w.Code, got)
	}
	// Class42 quality.php: per-source defaults save into features.quality
	// and out-of-range values are refused.
	form.Set("q_default_teacher_camera", "high")
	form.Set("q_camera_low_size", "256x256")
	form.Set("q_camera_low_fps", "9")
	r = httptest.NewRequest("POST", "/admin/options", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	p.saveOptions(w, r)
	q := p.options().Quality
	if w.Code != http.StatusSeeOther || q["default_teacher_camera"] != "high" || q["camera_low_size"] != "256x256" || q["camera_low_fps"] != "9" {
		t.Fatalf("quality save: code=%d quality=%v", w.Code, q)
	}
	form.Set("q_camera_low_fps", "99")
	r = httptest.NewRequest("POST", "/admin/options", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	p.saveOptions(w, r)
	if w.Code != 400 {
		t.Fatalf("invalid fps accepted: %d", w.Code)
	}
	form.Del("q_camera_low_fps")
	form.Set("seats", "221")
	r = httptest.NewRequest("POST", "/admin/options", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	p.saveOptions(w, r)
	if w.Code != 400 {
		t.Fatalf("invalid seats accepted: %d", w.Code)
	}
}

// Phase-4: the adaptive capacity block saves, round-trips and validates
// through /admin/options without touching other features.
func TestNativeAdaptiveOptionsRoundTrip(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT OR IGNORE INTO preferences(id,strict,minimum,features) VALUES(1,0,5,'{}')`); e != nil {
		t.Fatal(e)
	}
	p := portal{db: db}
	form := url.Values{"seats": {"64"}, "minimum": {"0"}, "recordDelay": {"180"},
		"adaptiveMode": {"enforce"}, "adaptiveMaxClassrooms": {"9"},
		"adaptiveMaxParticipants": {"180"}, "adaptiveYellowVoiceMs": {"180"},
		"adaptiveRedVoiceMs": {"450"}, "adaptiveYellowCPU": {"78"},
		"adaptiveRedCPU": {"93"}, "adaptiveGateCam": {"yes"}, "adaptiveQuality": {"yes"}}
	r := httptest.NewRequest("POST", "/admin/options", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	p.saveOptions(w, r)
	got := p.options()
	if w.Code != http.StatusSeeOther || got.Adaptive == nil {
		t.Fatalf("save: code=%d adaptive=%+v", w.Code, got.Adaptive)
	}
	a := got.Adaptive
	if a.Mode != livecore.ModeEnforce || a.MaxClassrooms != 9 || a.MaxParticipants != 180 ||
		a.YellowVoiceMs != 180 || a.RedVoiceMs != 450 || a.YellowCPU != 78 || a.RedCPU != 93 ||
		!a.GateStudentCam || a.GateStudentScreen || !a.QualityReduce {
		t.Fatalf("roundtrip = %+v", a)
	}
	if c := p.adaptiveConfig(); c == nil || c.MaxClassrooms != 9 {
		t.Fatalf("boot config = %+v", c)
	}
	// Invalid thresholds are refused and nothing is stored.
	form.Set("adaptiveYellowVoiceMs", "9000")
	r = httptest.NewRequest("POST", "/admin/options", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	p.saveOptions(w, r)
	if w.Code != 400 {
		t.Fatalf("invalid voice threshold accepted: %d", w.Code)
	}
	if c := p.adaptiveConfig(); c == nil || c.YellowVoiceMs != 180 {
		t.Fatalf("stored config changed on rejection: %+v", c)
	}
}
