package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// multipartForm builds a multipart/form-data body with extra fields and
// one file part — the shape the catalog upload forms post.
func multipartForm(t *testing.T, fields map[string]string, fileName, content string) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if e := w.WriteField(k, v); e != nil {
			t.Fatal(e)
		}
	}
	if fileName != "" {
		part, e := w.CreateFormFile("pdf", fileName)
		if e != nil {
			t.Fatal(e)
		}
		if _, e := part.Write([]byte(content)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.String(), w.FormDataContentType()
}

// doCT is do() with an explicit Content-Type (multipart uploads).
func (f *fixture) doCT(cookie *http.Cookie, method, path, body, ct string, want int) string {
	f.t.Helper()
	req := httptest.NewRequest(method, f.g.Origin+path, strings.NewReader(body))
	req.Header.Set("Origin", f.g.Origin)
	req.Header.Set("Content-Type", ct)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.p.routes().ServeHTTP(w, req)
	if w.Code != want {
		f.t.Fatalf("%s %s: got %d want %d — %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.String()
}

// The portal brand is the synced school name — never the -title room name.
// It shows on the login page, the portal header and the classroom header.
func TestBrandIsSchoolName(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()

	login := f.do(nil, "GET", "/", "", 200)
	if !strings.Contains(login, "دبیرستان نمونه") {
		t.Fatalf("login page misses the school brand: %s", login)
	}
	if strings.Contains(login, "کلاس ۴۵") {
		t.Fatalf("login page still shows the room title as brand: %s", login)
	}

	portal := f.do(ids["teacher"], "GET", "/portal", "", 200)
	if !strings.Contains(portal, "<bdi>دبیرستان نمونه</bdi>") {
		t.Fatalf("portal header misses the school brand: %s", portal)
	}

	settings := f.do(ids["super"], "GET", "/admin/settings", "", 200)
	if !strings.Contains(settings, "دبیرستان نمونه") {
		t.Fatalf("settings page misses the school brand: %s", settings)
	}

	classroom := f.do(ids["teacher"], "GET", "/lesson?slot=28", "", 200)
	if !strings.Contains(classroom, `class="school-name">دبیرستان نمونه<`) {
		t.Fatalf("classroom header misses the school brand: %s", classroom)
	}
}

// The class page carries the bell chosen in the weekly program: staff get
// the centered «شروع زنگ» button (no second period picker) while the
// pupil's page never offers it.
func TestClassPageCarriesStartBell(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()

	page := f.do(ids["teacher"], "GET", "/lesson?slot=28", "", 200)
	for _, want := range []string{`data-slot="28"`, `data-slot-title="A · ریاضی"`, `id="start-bell"`, `id="start-open"`, "شروع زنگ"} {
		if !strings.Contains(page, want) {
			t.Fatalf("class page misses %q: %s", want, page)
		}
	}
	student := f.do(ids["student"], "GET", "/lesson?slot=28", "", 200)
	if strings.Contains(student, `id="start-open"`) {
		t.Fatalf("pupil page offers the bell start: %s", student)
	}
}

// The teacher's and the pupil's weekly pages exist to start or join
// today's class: bells from the rest of the week stay hidden for both
// while admins keep the overview.
func TestTeacherWeeklyShowsOnlyToday(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()

	teacher := f.do(ids["teacher"], "GET", "/portal", "", 200)
	student := f.do(ids["student"], "GET", "/portal", "", 200)
	for role, page := range map[string]string{"teacher": teacher, "student": student} {
		if strings.Contains(page, "سایر زنگ‌های هفته") {
			t.Fatalf("%s sees the rest-of-the-week group: %s", role, page)
		}
	}
	// The pupil's board is the single «ورود به کلاس» button — no
	// timetable at all, so no bell can be tapped by mistake (nothing is
	// running in this fixture, so no join link either).
	if !strings.Contains(student, "ورود به کلاس") || strings.Contains(student, "slot=28") {
		t.Fatalf("pupil board must be the single join button: %s", student)
	}
	now := time.Now().In(tehran)
	if sameDay("شنبه", now) {
		// Today is the fixture's day: the teacher must reach the bell.
		if !strings.Contains(teacher, "slot=28") {
			t.Fatalf("teacher cannot reach today's bell: %s", teacher)
		}
		return
	}
	// Any other day: the other-day bell is out of the teacher's way but
	// still listed for the admin.
	if strings.Contains(teacher, "slot=28") {
		t.Fatalf("teacher sees another day's bell: %s", teacher)
	}
	admin := f.do(ids["super"], "GET", "/portal", "", 200)
	// The manager sees the whole week as one grid — days down the side,
	// bells across the top — not the old card list.
	if !strings.Contains(admin, "week-grid") || !strings.Contains(admin, "slot=28") {
		t.Fatalf("admin lost the week overview: %s", admin)
	}
}

// Attendance reports: one accordion per session with a people count chip —
// a large history never dumps every name onto the page at once.
func TestReportsAccordion(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()
	h := historical{ID: "rep-acc", Subject: "ریاضی", Class: "۴/۱", Started: 1700000000, Minimum: 5,
		Roster: map[string]string{"student-1": "علی", "student-2": "مریم"}, Seconds: map[string]int64{"student-1": 600, "student-2": 60}}
	raw, e := json.Marshal(h)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.db.Exec(`INSERT INTO history(id,started,payload) VALUES(?,?,?)`, h.ID, h.Started, string(raw)); e != nil {
		t.Fatal(e)
	}
	body := f.do(ids["super"], "GET", "/portal?view=reports", "", 200)
	for _, want := range []string{`<details class="session"`, "۴/۱ · ریاضی", "2 نفر", "مریم", "چاپ گزارش‌ها"} {
		if !strings.Contains(body, want) {
			t.Fatalf("reports page missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, "سوابق Class42") {
		t.Fatal("the duplicate Class42 archive title is back")
	}
}

// The user list reads as class categories with counts, not one flat wall.
func TestAccountsGrouped(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()
	body := f.do(ids["super"], "GET", "/portal?view=students", "", 200)
	if strings.Count(body, `class="group-head"`) < 2 {
		t.Fatalf("students are not categorized by class: %s", body)
	}
	for _, want := range []string{`<bdi>A</bdi>`, `<bdi>B</bdi>`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing category %q in %s", want, body)
		}
	}
	// Teachers have no classes: one unheaded list, still paginated.
	body = f.do(ids["super"], "GET", "/portal?view=teachers", "", 200)
	if !strings.Contains(body, "دانش‌آموزان") || !strings.Contains(body, "گزارش حضور") {
		t.Fatalf("teacher list lost its navigation: %s", body)
	}
}

// The book catalog is part of the new portal: categories per grade —
// the textbooks.php grade:slug era — with counts, open to admins and
// teachers, and the name dropdown fed by the weekly program.
func TestBooksCatalogGroups(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()
	year := f.p.loadSchool().Year
	f.p.books = shelf{
		"text-1": edition{File: "edition-" + strings.Repeat("a", 64) + ".pdf", Year: year, Name: "ریاضی هفتم", Code: "705", Grade: 7},
		"text-2": edition{File: "edition-" + strings.Repeat("b", 64) + ".pdf", Year: year, Name: "علوم تجربی هفتم", Code: "706", Grade: 7},
		"text-3": edition{File: "edition-" + strings.Repeat("c", 64) + ".pdf", Year: year, Name: "فارسی دوازدهم", Code: "743", Grade: 12},
	}
	body := f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	for _, want := range []string{"عنوان کتاب در 2 پایه", "پایهٔ هفتم", "پایهٔ دوازدهم", "ریاضی هفتم", "فارسی دوازدهم", "دانش‌آموزان", `list="book-subjects"`, `<option value="ریاضی">`} {
		if !strings.Contains(body, want) {
			t.Fatalf("books page missing %q in %s", want, body)
		}
	}
	// Teachers get the catalog read-only through the rail link.
	body = f.do(ids["teacher"], "GET", "/portal?view=books", "", 200)
	if !strings.Contains(body, "ریاضی هفتم") {
		t.Fatalf("teacher cannot read the catalog: %s", body)
	}
}

// windowReason names the real obstacle instead of the old blanket refusal.
func TestWindowReason(t *testing.T) {
	slot := row{"day_of_week": "شنبه", "period_num": "زنگ اول"}
	// No bell hours at all.
	msg := windowReason(&school{}, slot, time.Date(2026, 1, 5, 9, 0, 0, 0, tehran))
	if !strings.Contains(msg, "ثبت نشده") || !strings.Contains(msg, "شروع دستی") {
		t.Fatalf("missing-hours message: %q", msg)
	}
	s := &school{Bells: json.RawMessage(`{"1":{"start":"08:00","end":"08:45"}}`)}
	// Find a Saturday and a non-Saturday in tehran wall clock.
	sat := time.Date(2026, 1, 3, 0, 0, 0, 0, tehran)
	for sat.Weekday() != time.Saturday {
		sat = sat.AddDate(0, 0, 1)
	}
	other := sat
	for other.Weekday() == time.Saturday {
		other = other.AddDate(0, 0, 1)
	}
	// Wrong weekday: the message names both days.
	msg = windowReason(s, slot, other.Add(12*time.Hour))
	if !strings.Contains(msg, "شنبه") || !strings.Contains(msg, persianDay(other)) {
		t.Fatalf("wrong-day message: %q", msg)
	}
	// Right day, outside the window: the message carries the window and now.
	noon := sat.Add(12 * time.Hour)
	msg = windowReason(s, slot, noon)
	if !strings.Contains(msg, "08:00 – 08:45") || !strings.Contains(msg, noon.Format("15:04")) {
		t.Fatalf("outside-window message: %q", msg)
	}
	// Inside the window the caller must not block at all.
	if got := windowReason(s, slot, sat.Add(8*time.Hour+15*time.Minute)); got != "" {
		t.Fatalf("in-window message should be empty: %q", got)
	}
}

// Enabling strict mode surfaces the informative reason, not the old
// "شروع فقط در روز و ساعت زنگ مدرسه" dead end.
func TestStrictStartShowsReason(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()
	f.do(ids["super"], "POST", "/admin/options", "strict=yes&minimum=5&seats=40&recordDelay=180", 303)
	// The refusal lives on the start path: pion-open answers JSON with the
	// real reason; plain entry (ticket/waiting) is never blocked.
	body := f.do(ids["teacher"], "POST", "/lesson?slot=28", `{"action":"pion-open"}`, 409)
	for _, want := range []string{"ثبت نشده", "شروع دستی"} {
		if !strings.Contains(body, want) {
			t.Fatalf("strict refusal missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "شروع فقط در روز و ساعت زنگ مدرسه") {
		t.Fatalf("old dead-end message is back: %s", body)
	}
	// Regression: a pupil's ticket is never blocked by the window — even
	// strict and even outside it. Without a started lesson the answer is
	// the graceful waiting JSON, not a text refusal.
	waiting := f.do(ids["student"], "POST", "/lesson?slot=28", `{"action":"pion-ticket"}`, 200)
	if !strings.Contains(waiting, "waiting") {
		t.Fatalf("student entry must wait, not refuse: %s", waiting)
	}
}

// An overdue lesson that was never closed stays visible to the pulse and
// can be stopped from the monitor — the "توقف کلاس" path.
func TestCloseStuckLesson(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()
	epoch := "deadbeefdeadbeefdeadbeef"
	if _, e := f.db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES(?,'28:stuck','کلاس گیرکرده','7',unixepoch()-7200,unixepoch()-600,0)`, epoch); e != nil {
		t.Fatal(e)
	}
	pulse := f.do(ids["super"], "GET", "/admin/pulse", "", 200)
	var d map[string]any
	if e := json.Unmarshal([]byte(pulse), &d); e != nil {
		t.Fatal(e)
	}
	stuck, _ := d["stuck"].(map[string]any)
	if stuck[epoch] != "کلاس گیرکرده" {
		t.Fatalf("stuck lesson missing from pulse: %s", pulse)
	}
	monitor := f.do(ids["super"], "GET", "/portal?view=monitor", "", 200)
	if !strings.Contains(monitor, "توقف کلاس") {
		t.Fatalf("monitor has no stop button: %s", monitor)
	}
	f.do(ids["super"], "POST", "/admin/close", "epoch="+epoch+"&confirm=yes", 303)
	var closed int
	if e := f.db.QueryRow(`SELECT closed FROM lessons WHERE epoch=?`, epoch).Scan(&closed); e != nil || closed != 1 {
		t.Fatalf("stop did not close the lesson: %d %v", closed, e)
	}
	// Stopping twice is a clean refusal, not a crash.
	f.do(ids["super"], "POST", "/admin/close", "epoch="+epoch+"&confirm=yes", 409)
}

// Only a confirmed successful delivery deletes the film and the session's
// files; the report row and the delivery receipt survive.
func TestDeliveredPurge(t *testing.T) {
	f := newFixture(t, true)
	t.Chdir(t.TempDir())
	epoch := "cafebabecafebabecafebabe"
	for _, path := range []string{filepath.Join("movies", epoch, "film.mp4"), filepath.Join("lessons", epoch, "page.png")} {
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte("x"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	stmts := []string{
		`INSERT INTO films(epoch,state,delivery) VALUES('` + epoch + `','ready','ارسال تأیید شد · گروه')`,
		`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES('` + epoch + `','28:m','x','7',1,2,0)`,
		`INSERT INTO docs(doc,epoch,name,mime,pages,bytes) VALUES('d1','` + epoch + `','page.png','image/png',1,1)`,
		`INSERT INTO selected(epoch,book) VALUES('` + epoch + `','b1')`,
		`INSERT INTO guest_links(epoch,code,expires) VALUES('` + epoch + `','c1',1)`,
		`INSERT INTO guest_sessions(token,epoch,identity,expires) VALUES(x'01','` + epoch + `','u',1)`,
	}
	for _, q := range stmts {
		if _, e := f.db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	f.p.lessonDir = "lessons"
	f.p.purgeDelivered(epoch)
	for _, path := range []string{filepath.Join("movies", epoch), filepath.Join("lessons", epoch)} {
		if _, e := os.Stat(path); !os.IsNotExist(e) {
			t.Fatalf("%s survived the confirmed delivery", path)
		}
	}
	for _, table := range []string{"docs", "selected", "guest_links", "guest_sessions"} {
		var n int
		if e := f.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE epoch=?`, epoch).Scan(&n); e != nil || n != 0 {
			t.Fatalf("%s rows survived: %d %v", table, n, e)
		}
	}
	var n int
	if e := f.db.QueryRow(`SELECT count(*) FROM films WHERE epoch=? AND delivery LIKE 'ارسال تأیید شد%'`, epoch).Scan(&n); e != nil || n != 1 {
		t.Fatalf("delivery receipt lost: %d %v", n, e)
	}
	if e := f.db.QueryRow(`SELECT count(*) FROM lessons WHERE epoch=?`, epoch).Scan(&n); e != nil || n != 1 {
		t.Fatalf("report row lost: %d %v", n, e)
	}
}

// The duplicate «سوابق Class42» route is gone; the attendance report is the
// single archive and old links land on the reports page instead of a dead end.
func TestHistoryRouteRemoved(t *testing.T) {
	f := newFixture(t, true)
	ids := f.identities()
	f.do(ids["super"], "GET", "/admin/history", "", 404)
	body := f.do(ids["super"], "GET", "/portal?view=reports", "", 200)
	if !strings.Contains(body, "گزارش حضور") {
		t.Fatalf("reports page missing: %s", body)
	}
	// The rail must not advertise the removed page.
	portal := f.do(ids["super"], "GET", "/portal", "", 200)
	if strings.Contains(portal, "/admin/history") || strings.Contains(portal, "سوابق") {
		t.Fatalf("rail still links the removed archive: %s", portal)
	}
}

// The manager catalog is fully editable — textbooks.php parity: books and
// categories CRUD, PDF upload, and role-gated downloads.
func TestBooksCatalogCRUD(t *testing.T) {
	f := newFixture(t, true)
	// The CRUD writes books/index.json and PDFs — keep the repo clean.
	t.Chdir(t.TempDir())
	ids := f.identities()
	year := f.p.loadSchool().Year

	pdf := "%PDF-1.4 crud-test"
	file := fmt.Sprintf("edition-%x.pdf", sha256.Sum256([]byte(pdf)))
	wantID := fmt.Sprintf("text-%x", sha256.Sum256([]byte(file)))

	// Add a book with its PDF (multipart form): پایه and شناسه are the
	// identity fields — publisher and author are gone.
	body, ct := multipartForm(t, map[string]string{
		"action": "add-book", "name": "ریاضی آزمون",
		"code": "999", "grade": "7", "pages": "120",
	}, file, pdf)
	f.doCT(ids["super"], "POST", "/admin/books", body, ct, 303)

	page := f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	for _, want := range []string{"پایهٔ هفتم", "ریاضی آزمون", "پایه 7", "120 صفحه", "دریافت PDF"} {
		if !strings.Contains(page, want) {
			t.Fatalf("catalog missing %q after add: %s", want, page)
		}
	}
	if _, e := os.Stat(filepath.Join("books", file)); e != nil {
		t.Fatalf("pdf not stored: %v", e)
	}

	// Admin and teacher download it; students and visitors may not.
	if got := f.do(ids["super"], "GET", "/books/pdf?book="+wantID, "", 200); got != pdf {
		t.Fatalf("admin pdf = %q, want %q", got, pdf)
	}
	if got := f.do(ids["teacher"], "GET", "/books/pdf?book="+wantID, "", 200); got != pdf {
		t.Fatalf("teacher pdf = %q, want %q", got, pdf)
	}
	f.do(ids["student"], "GET", "/books/pdf?book="+wantID, "", 403)
	f.do(nil, "GET", "/books/pdf?book="+wantID, "", 401)

	// Editing moves the book to another grade — and its شناسه with it.
	form := url.Values{"action": {"edit-book"}, "book": {wantID}, "name": {"ریاضی ویرایش‌شده"},
		"code": {"888"}, "grade": {"8"}, "pages": {"130"}}
	f.do(ids["super"], "POST", "/admin/books", form.Encode(), 303)
	page = f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	if !strings.Contains(page, "ریاضی ویرایش‌شده") || !strings.Contains(page, "پایهٔ هشتم") {
		t.Fatalf("edit not visible: %s", page)
	}
	if strings.Contains(page, "پایهٔ هفتم") {
		t.Fatalf("old grade group should be gone after the move: %s", page)
	}

	// A second book joins the same grade group.
	otherID := fmt.Sprintf("text-%x", sha256.Sum256([]byte("علوم آزمون\x00707\x00"+year+"\x008")))
	f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"add-book"}, "name": {"علوم آزمون"}, "code": {"707"}, "grade": {"8"}}.Encode(), 303)
	page = f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	if !strings.Contains(page, "علوم آزمون") || !strings.Contains(page, "پایهٔ هشتم") {
		t.Fatalf("second book not grouped by grade: %s", page)
	}

	// A book without its identity fields is refused — پایه و شناسه
	// are mandatory (cl_book_key's contract).
	got := f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"add-book"}, "name": {"بدون پایه"}}.Encode(), 400)
	if !strings.Contains(got, "پایه") {
		t.Fatalf("missing grade message: %s", got)
	}
	got = f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"add-book"}, "name": {"بدون شناسه"}, "grade": {"7"}}.Encode(), 400)
	if !strings.Contains(got, "شناسه") {
		t.Fatalf("missing code message: %s", got)
	}

	// Removing the book takes its file off the disk; removing the last
	// book of a grade clears the group.
	f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"remove-book"}, "book": {wantID}}.Encode(), 303)
	if _, e := os.Stat(filepath.Join("books", file)); !os.IsNotExist(e) {
		t.Fatalf("pdf still on disk after remove: %v", e)
	}
	f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"remove-book"}, "book": {otherID}}.Encode(), 303)
	page = f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	if strings.Contains(page, "علوم آزمون") || strings.Contains(page, "پایهٔ هشتم") {
		t.Fatalf("grade group not removed: %s", page)
	}

	// A school admin who is not super_admin still manages the catalog.
	managerID := fmt.Sprintf("text-%x", sha256.Sum256([]byte("کتاب مدیر کلاس\x00708\x00"+year+"\x009")))
	f.do(ids["manager"], "POST", "/admin/books", url.Values{"action": {"add-book"}, "name": {"کتاب مدیر کلاس"}, "code": {"708"}, "grade": {"9"}}.Encode(), 303)
	page = f.do(ids["manager"], "GET", "/portal?view=books", "", 200)
	if !strings.Contains(page, "کتاب مدیر کلاس") {
		t.Fatalf("manager cannot see the catalog: %s", page)
	}
	f.do(ids["manager"], "POST", "/admin/books", url.Values{"action": {"remove-book"}, "book": {managerID}}.Encode(), 303)

	// Gates: only managers mutate the catalog.
	f.do(ids["teacher"], "POST", "/admin/books", "action=remove-book&book=x", 403)
	f.do(nil, "POST", "/admin/books", "action=remove-book&book=x", 401)
}

// textbooksForSlot ports cl_book_for_slot: the room shelf carries only
// the class's grade books, fails closed without a grade, and links the
// lesson's subject when a title matches.
func TestTextbooksForSlot(t *testing.T) {
	year := "1405/1406"
	books := shelf{
		"text-7":   edition{Year: year, Name: "ریاضی", Code: "705", Grade: 7},
		"text-8":   edition{Year: year, Name: "علوم", Code: "706", Grade: 8},
		"text-10":  edition{Year: year, Name: "ریاضی", Code: "707", Grade: 10},
		"text-old": edition{Year: "1404/1405", Name: "ریاضی", Code: "705", Grade: 7},
		"text-0":   edition{Year: year, Name: "عمومی", Code: "100", Grade: 0},
	}
	// The seventh-grade class sees its own grade only, with the lesson
	// subject linked when the title matches.
	items, linked := textbooksForSlot(row{"class_name": "هفتم ۱", "subject_name": "ریاضی"}, books, year)
	if len(items) != 1 || items[0]["id"] != "text-7" || linked != "text-7" {
		t.Fatalf("grade-7 shelf = %v linked=%q, want only text-7 linked", items, linked)
	}
	// A subject without a matching book stays unlinked.
	if _, linked := textbooksForSlot(row{"class_name": "هفتم ۱", "subject_name": "ادبیات"}, books, year); linked != "" {
		t.Fatalf("linked = %q, want none", linked)
	}
	// A class whose name carries no grade fails closed (cl_book_grade).
	if items, _ := textbooksForSlot(row{"class_name": "A", "subject_name": "ریاضی"}, books, year); len(items) != 0 {
		t.Fatalf("gradeless class shelf = %v, want empty", items)
	}
	// The grade xclass names carry their grade too.
	items, _ = textbooksForSlot(row{"class_name": "کلاس پایه‌ای دهم", "subject_name": "ریاضی"}, books, year)
	if len(items) != 1 || items[0]["id"] != "text-10" {
		t.Fatalf("tenth-grade xclass shelf = %v, want only text-10", items)
	}
}

// The chap.sch.ir mechanism from the reference: a book is registered by
// its identification code plus the official publisher link, assigned to
// a grade, and the PDF is fetched once into the local shelf.
func TestOfficialBookImport(t *testing.T) {
	f := newFixture(t, true)
	t.Chdir(t.TempDir())
	ids := f.identities()
	year := f.p.loadSchool().Year

	// An empty catalog still offers the official add form — the page the
	// manager actually lands on after a fresh install.
	page := f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	if !strings.Contains(page, "هنوز کتابی ثبت نشده") || !strings.Contains(page, `name="pdfurl"`) {
		t.Fatalf("empty catalog must offer the official add form: %s", page)
	}

	// Register a book by شناسه code + official link, assigned to grade 7.
	official := "http://chap.sch.ir/sites/default/files/lbooks/1405-1406/555/C705.pdf"
	detail := "http://chap.sch.ir/books/14199"
	form := url.Values{"action": {"add-book"}, "name": {"ریاضی هفتم"},
		"code": {"705"}, "grade": {"7"}, "pdfurl": {official}, "detail": {detail}}
	f.do(ids["super"], "POST", "/admin/books", form.Encode(), 303)

	page = f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	for _, want := range []string{"ریاضی هفتم", "پایه 7", "فایل PDF ندارد", "دریافت PDF از chap.sch.ir", "صفحهٔ کتاب در chap.sch.ir"} {
		if !strings.Contains(page, want) {
			t.Fatalf("catalog missing %q: %s", want, page)
		}
	}

	// Non-official hosts and mismatched years are refused.
	bad := url.Values{"action": {"add-book"}, "name": {"کتاب خارجی"}, "pdfurl": {"http://evil.test/x.pdf"}}
	if got := f.do(ids["super"], "POST", "/admin/books", bad.Encode(), 400); !strings.Contains(got, "رسمی") {
		t.Fatalf("foreign host message: %s", got)
	}
	wrongYear := url.Values{"action": {"add-book"}, "name": {"کتاب قدیمی"}, "year": {year},
		"pdfurl": {"http://chap.sch.ir/sites/default/files/lbooks/1404-1405/555/C705.pdf"}}
	if got := f.do(ids["super"], "POST", "/admin/books", wrongYear.Encode(), 400); !strings.Contains(got, "هم‌خوانی") {
		t.Fatalf("year mismatch message: %s", got)
	}

	// Fetch: a local server stands in for chap.sch.ir (the dial is pinned
	// in production; tests redirect it, exactly like CURLOPT_RESOLVE).
	wantID := fmt.Sprintf("text-%x", sha256.Sum256([]byte("ریاضی هفتم\x00705\x00"+year+"\x007")))
	data := "%PDF-1.4\n" + strings.Repeat("a", 200) + "\n%%EOF"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sites/default/files/lbooks/1405-1406/555/C705.pdf" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(data))
	}))
	defer srv.Close()
	f.p.bookDial = func(network, addr string) (net.Conn, error) {
		return net.Dial("tcp", srv.Listener.Addr().String())
	}
	f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"fetch-pdf"}, "book": {wantID}}.Encode(), 303)

	file := fmt.Sprintf("edition-%x.pdf", sha256.Sum256([]byte(data)))
	fetchedID := fmt.Sprintf("text-%x", sha256.Sum256([]byte(file)))
	if _, e := os.Stat(filepath.Join("books", file)); e != nil {
		t.Fatalf("fetched pdf not stored: %v", e)
	}
	page = f.do(ids["super"], "GET", "/portal?view=books", "", 200)
	if !strings.Contains(page, "دریافت PDF</a>") || strings.Contains(page, "فایل PDF ندارد") {
		t.Fatalf("fetched book must offer the local pdf: %s", page)
	}
	if got := f.do(ids["super"], "GET", "/books/pdf?book="+fetchedID, "", 200); got != data {
		t.Fatalf("local pdf = %q, want %q", got, data)
	}

	// A redirecting link is refused with the reference message.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://chap.sch.ir/next.pdf")
		w.WriteHeader(302)
	}))
	defer srv2.Close()
	f.p.bookDial = func(network, addr string) (net.Conn, error) {
		return net.Dial("tcp", srv2.Listener.Addr().String())
	}
	f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"add-book"}, "name": {"علوم هفتم"},
		"code": {"706"}, "grade": {"7"}, "pdfurl": {"http://chap.sch.ir/sites/default/files/lbooks/1405-1406/555/C706.pdf"}}.Encode(), 303)
	otherID := fmt.Sprintf("text-%x", sha256.Sum256([]byte("علوم هفتم\x00706\x00"+year+"\x007")))
	got := f.do(ids["super"], "POST", "/admin/books", url.Values{"action": {"fetch-pdf"}, "book": {otherID}}.Encode(), 502)
	if !strings.Contains(got, "تغییرمسیر") {
		t.Fatalf("redirect message: %s", got)
	}

	// Teachers may read but never fetch or mutate.
	f.do(ids["teacher"], "POST", "/admin/books", "action=fetch-pdf&book=x", 403)

	// Port of cl_book_url: only clean, direct, official links.
	for _, ok := range []string{
		"http://chap.sch.ir/sites/default/files/lbooks/1405-1406/555/C705.pdf",
		"https://www.chap.sch.ir/sites/default/files/new/book.pdf",
		"http://chap.sch.ir/books/14199",
	} {
		kind := "pdf"
		if strings.Contains(ok, "/books/") {
			kind = "detail"
		}
		if bookURL(ok, kind) == "" {
			t.Errorf("bookURL rejected official %q", ok)
		}
	}
	for _, bad := range []string{
		"http://evil.test/x.pdf",
		"http://chap.sch.ir@evil.test/a.pdf",
		"http://chap.sch.ir:80/sites/default/files/a.pdf",
		"http://chap.sch.ir/sites/default/files/../a.pdf",
		"http://chap.sch.ir/sites/default/files/%2E%2E/a.pdf",
		"http://chap.sch.ir/sites/default/files/a.pdf?proxy=1",
		"http://chap.sch.ir/sites/default/files/a.html",
		"http://chap.sch.ir/books/abc",
	} {
		if bookURL(bad, "pdf") != "" {
			t.Errorf("bookURL accepted hostile %q", bad)
		}
	}

	// Port of cl_book_public_ip: only global unicast answers.
	for _, s := range []string{"8.8.8.8", "2.16.1.1"} {
		if !bookPublicIP(net.ParseIP(s)) {
			t.Errorf("bookPublicIP rejected %s", s)
		}
	}
	for _, s := range []string{"10.0.0.1", "192.168.1.1", "127.0.0.1", "169.254.1.1",
		"100.64.0.1", "198.18.0.1", "192.0.2.1", "198.51.100.7", "203.0.113.9", "0.0.0.0", "224.0.0.1"} {
		if bookPublicIP(net.ParseIP(s)) {
			t.Errorf("bookPublicIP accepted %s", s)
		}
	}
}
