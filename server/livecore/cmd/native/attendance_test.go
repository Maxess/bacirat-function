package main

import (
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
	m := makeRoll(&s, v, now, 5)
	if !m.ready() || len(m.Roster) != 1 {
		t.Fatal(m)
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
	form.Set("seats", "221")
	r = httptest.NewRequest("POST", "/admin/options", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	p.saveOptions(w, r)
	if w.Code != 400 {
		t.Fatalf("invalid seats accepted: %d", w.Code)
	}
}
