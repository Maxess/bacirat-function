package main

import (
	"baci/livecore"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type row map[string]any

func (r row) S(k string) string {
	if r[k] == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(r[k]))
}
func (r row) Name() string {
	if r.S("name") != "" {
		return r.S("name")
	}
	if r.S("full_name") != "" {
		return r.S("full_name")
	}
	return strings.TrimSpace(r.S("first_name") + " " + r.S("last_name"))
}

type school struct {
	Bells                                                   json.RawMessage
	Years                                                   []row `json:"academic_years"`
	Settings, Classes, Students, Teachers, Subjects, Admins []row
	Slots                                                   []row `json:"class_schedules"`
	Books                                                   map[string]json.RawMessage
	Year, Version                                           string `json:"-"`
	accounts                                                map[string]row
}

// brand is the school-facing site name: the synced school_name whenever the
// snapshot carries one, otherwise the generic product name. The -title flag
// stays the room name — it never becomes the brand shown to people.
func (p *portal) brand() string {
	if s := p.loadSchool(); s != nil {
		for _, v := range s.Settings {
			if v.S("key_name") == "school_name" {
				if n := v.S("key_value"); n != "" {
					return n
				}
			}
		}
	}
	return "دفتر کلاس"
}

// windowReason replaces the old blanket "زمان این زنگ نیست" with the actual
// obstacle: missing bell hours, the wrong weekday, or the current clock —
// plus the two settings that would allow a manual start.
func windowReason(s *school, slot row, now time.Time) string {
	label, _, ok := s.window(slot, now)
	remedy := "برای شروع در زمان دیگر، «شروع دستی زنگ‌های برنامهٔ امروز» یا «شروع دستی هر زنگ مجاز از برنامهٔ هفتگی» را در تنظیمات مدیر فعال کنید."
	if label == "" {
		return "ساعت شروع و پایان این زنگ در برنامهٔ هفتگی مدرسه ثبت نشده است؛ در تنظیمات مدرسه ساعت زنگ را کامل کنید. " + remedy
	}
	if ok {
		return ""
	}
	day := slot.S("day_of_week")
	if !sameDay(day, now) {
		return "این زنگ مربوط به " + day + " است؛ امروز " + persianDay(now) + " است و این درس در روز خودش برگزار می‌شود (بازهٔ " + day + ": " + label + "). " + remedy
	}
	return "امروز " + day + " است و بازهٔ این زنگ ساعت " + label + " است؛ اکنون " + now.Format("15:04") + " است و کلاس فقط داخل همین بازه قابل شروع است. " + remedy
}

// loadSchool caches the parsed snapshot by its durable revision. Sync updates
// the revision in the same statement as the payload, so a changed school is
// never served from an old cache after the next read. The common request path
// reads only a small integer instead of decoding the whole school JSON again.
func (p *portal) loadSchool() *school {
	invalidate := func() *school {
		p.schoolMu.Lock()
		p.schoolCache = nil
		p.schoolCacheRevision = 0
		p.schoolCacheValid = false
		p.schoolMu.Unlock()
		return nil
	}
	var revision int64
	// The cache-hit path reads only the small durable revision, not the large
	// school JSON. The second read is atomic with its payload on a cache miss.
	if p.db.QueryRow(`SELECT revision FROM school_stage WHERE singleton=1`).Scan(&revision) != nil {
		return invalidate()
	}
	p.schoolMu.RLock()
	if p.schoolCacheValid && p.schoolCacheRevision >= revision {
		s := p.schoolCache
		p.schoolMu.RUnlock()
		return s
	}
	p.schoolMu.RUnlock()
	var raw string
	if p.db.QueryRow(`SELECT revision,payload FROM school_stage WHERE singleton=1`).Scan(&revision, &raw) != nil {
		return invalidate()
	}
	p.schoolMu.Lock()
	defer p.schoolMu.Unlock()
	// Serialize cache misses so simultaneous first requests do not parse the
	// same large snapshot repeatedly, and an older parse cannot overwrite a
	// newer revision cached while this request was waiting.
	if p.schoolCacheValid && p.schoolCacheRevision >= revision {
		return p.schoolCache
	}
	parsed := parseSchool(raw)
	p.schoolCacheRevision = revision
	p.schoolCache = parsed
	p.schoolCacheValid = true
	return parsed
}
func parseSchool(raw string) *school {
	var s school
	if rejectDuplicateJSONKeys([]byte(raw)) != nil {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&s) != nil {
		return nil
	}
	normalizeYear := func(v string) string {
		return strings.NewReplacer("-", "/", "–", "/", "—", "/", "−", "/", " ", "").Replace(digits(v))
	}
	for _, list := range [][]row{s.Slots, s.Classes, s.Students} {
		for _, r := range list {
			if r != nil {
				r["academic_year"] = normalizeYear(r.S("academic_year"))
			}
		}
	}
	for _, y := range s.Years {
		if y != nil {
			y["year_name"] = normalizeYear(y.S("year_name"))
		}
	}
	// Keep first-row semantics while making authenticated account lookup O(1)
	// for large synchronized school snapshots.
	s.accounts = make(map[string]row)
	for role, list := range map[string][]row{"student": s.Students, "teacher": s.Teachers, "admin": s.Admins} {
		for _, u := range list {
			if u == nil {
				continue
			}
			for _, field := range []string{"id", "login_name"} {
				value := u.S(field)
				if field == "login_name" && role != "admin" {
					value = digits(value)
				}
				if value == "" {
					continue
				}
				key := role + "\x00" + field + "\x00" + value
				if _, exists := s.accounts[key]; !exists {
					s.accounts[key] = u
				}
			}
		}
	}
	stable, _ := json.Marshal(s)
	s.Version = fmt.Sprintf("%x", sha256.Sum256(stable))
	years := map[string][]string{}
	var fallback string
	defaults := 0
	for _, y := range s.Years {
		year := y.S("year_name")
		years[year] = append(years[year], y.S("status"))
		if y.S("is_default") == "1" {
			fallback = year
			defaults++
		}
	}
	for _, v := range s.Settings {
		if v.S("key_name") == "current_academic_year" {
			s.Year = normalizeYear(v.S("key_value"))
		}
	}
	if len(years[s.Year]) == 0 {
		s.Year = fallback
	}
	if defaults <= 1 && s.Year != "" && len(years[s.Year]) == 1 && years[s.Year][0] == "1" {
		return &s
	}
	return nil
}

type person struct {
	Role, ID string
	User     row
	School   *school
}

func (s *school) personFromRow(role string, u row) *person {
	if role == "admin" && (u.S("status") != "1" || !canManageClasses(u)) {
		return nil
	}
	if role == "teacher" && u.S("status") != "1" || role == "student" && (u.S("status") != "active" || u.S("academic_year") != s.Year) {
		return nil
	}
	id := u.S("id")
	if n, err := strconv.Atoi(id); err != nil || n < 1 {
		return nil
	}
	return &person{role, id, u, s}
}

func (s *school) account(role, field, value string) *person {
	if s == nil || value == "" {
		return nil
	}
	if role != "student" && role != "teacher" && role != "admin" {
		return nil
	}
	if u, ok := s.accounts[role+"\x00"+field+"\x00"+value]; ok {
		return s.personFromRow(role, u)
	}
	list := s.Students
	if role == "teacher" {
		list = s.Teachers
	} else if role == "admin" {
		list = s.Admins
	}
	for _, u := range list {
		login := u.S(field)
		if field == "login_name" && role != "admin" {
			login = digits(login)
		}
		if login == value {
			// The first matching row retains the original fail-closed behavior,
			// including when that row is inactive or malformed.
			return s.personFromRow(role, u)
		}
	}
	return nil
}
func (s *school) validClassKey(year, key string) bool {
	if key == "" {
		return false
	}
	found := false
	for _, c := range s.Classes {
		if c.S("academic_year") != year || schoolClassKey(c.S("name")) != key {
			continue
		}
		id, err := strconv.Atoi(c.S("id"))
		if err != nil || id < 1 || id > 2147483647 || found {
			return false
		}
		found = true
	}
	return found
}

func (u *person) allows(v row) bool {
	if kind := v.S("xclass_kind"); kind != "" {
		return u.allowsVirtual(v, kind)
	}
	classKey := schoolClassKey(v.S("class_name"))
	if v.S("academic_year") != u.School.Year || !u.School.validClassKey(u.School.Year, classKey) || v.S("id") == "" {
		return false
	}
	if u.Role == "admin" {
		return canManageClasses(u.User)
	}
	if u.Role == "teacher" {
		return v.S("teacher_id") == u.ID
	}
	studentClass := schoolClassKey(u.User.S("class_name"))
	return u.Role == "student" && studentClass != "" && studentClass == classKey
}

// allowsVirtual mirrors cl_access_class for virtual classes: staff hold them,
// pupils enter grade-by-grade or as one general school class. The feature
// gates and the year filter already ran when the row was built.
func (u *person) allowsVirtual(v row, kind string) bool {
	if u.School == nil || v.S("academic_year") != u.School.Year || v.S("id") == "" {
		return false
	}
	if u.Role != "student" {
		return u.Role == "teacher" || u.Role == "admin"
	}
	if kind == "general" {
		return true
	}
	g, ok := gradeNumber(u.User.S("class_name"))
	if !ok {
		return false
	}
	n, e := strconv.Atoi(v.S("xclass_grade"))
	return e == nil && n == g
}

// xclass creates or refreshes a virtual class (cl_create_xclass): school
// staff only, feature-gated, idempotent per (kind, grade) and academic year.
func (p *portal) xclass(w http.ResponseWriter, r *http.Request) {
	u := p.requestSchoolSession(r)
	if u == nil || (u.Role != "teacher" && u.Role != "admin") {
		w.WriteHeader(403)
		return
	}
	kind := r.PostFormValue("kind")
	grade := 0
	if kind == "grade" {
		n, e := strconv.Atoi(r.PostFormValue("grade"))
		if e != nil || n < 1 || n > 12 {
			w.WriteHeader(400)
			return
		}
		grade = n
	} else if kind != "general" {
		w.WriteHeader(400)
		return
	}
	opt := p.options()
	if kind == "general" && !opt.GeneralClass {
		http.Error(w, "«ورود به صورت کلی» در تنظیمات مدیر فعال نیست.", 409)
		return
	}
	if kind == "grade" && !opt.GradeClasses {
		http.Error(w, "«برگزاری کلاس پایه‌ای» در تنظیمات مدیر فعال نیست.", 409)
		return
	}
	s := u.School
	if s == nil {
		w.WriteHeader(503)
		return
	}
	_, e := p.db.Exec(`INSERT OR REPLACE INTO xclasses(id,kind,grade,name,xkey,year,created_by,created_at)
		VALUES(?,?,?,?,?,?,?,unixepoch())`,
		xclassID(kind, grade), kind, grade, xclassName(kind, grade), xclassKey(kind, grade),
		s.Year, u.Role+"-"+u.ID)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	http.Redirect(w, r, "/portal?view=classes", 303)
}
func digits(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= '۰' && c <= '۹' {
			return c - '۰' + '0'
		}
		if c >= '٠' && c <= '٩' {
			return c - '٠' + '0'
		}
		return c
	}, s)
}
func (p *portal) schoolLogin(w http.ResponseWriter, r *http.Request, role string) {
	s := p.loadSchool()
	if s == nil {
		p.loginPage(w, r, 503, "اطلاعات مدرسه یا سال تحصیلی فعال در دسترس نیست. با مدیر مدرسه تماس بگیرید.")
		return
	}
	login := strings.TrimSpace(r.PostForm.Get("user"))
	var u *person
	reason := "password-not-verified"
	if role == "admin" {
		u, reason = s.adminLogin(login)
	} else {
		u = s.account(role, "login_name", digits(login))
	}
	pass := r.PostForm.Get("password")
	ok := false
	if u != nil {
		if role == "student" {
			pass = digits(pass)
		}
		ok = verifyPassword(u.User.S("login_hash"), pass)
		if !ok && role == "student" && len(p.bridge().Key) == 64 {
			n := strings.TrimLeft(strings.Map(func(c rune) rune {
				if c >= '0' && c <= '9' {
					return c
				}
				return -1
			}, pass), "0")
			if len(n) >= 4 {
				proof := sign(p.bridge().Key, "portal-serial-v1:"+u.ID+":"+n)
				saved, _ := u.User["serial_proofs"].([]any)
				for _, v := range saved {
					ok = ok || hmac.Equal([]byte(proof), []byte(fmt.Sprint(v)))
				}
			}
		}
	}
	if !ok {
		if role == "admin" {
			log.Printf("school-admin-login: %s", reason)
		}
		p.loginPage(w, r, 401, "ورود انجام نشد. نقش، نام کاربری یا کد ملی و رمز را بررسی کنید. حساب باید فعال و دارای دسترسی باشد.")
		return
	}
	p.logoutTokens(r)
	t := token(32)
	h := sha256.Sum256([]byte(t))
	_, e := p.db.Exec(`INSERT INTO school_sessions VALUES(?,?,?,?,unixepoch()+28800)`, h[:], role, u.ID, u.School.Version)
	if e != nil {
		p.loginPage(w, r, 503, "ایجاد نشست انجام نشد. دوباره تلاش کنید.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "__Host-baci", Value: t, Secure: true, HttpOnly: true, Path: "/", SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/portal", 303)
}
func (p *portal) schoolSession(t string) *person {
	h := sha256.Sum256([]byte(t))
	var role, id string
	if p.db.QueryRow(`SELECT role,person FROM school_sessions WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&role, &id) != nil {
		return nil
	}
	s := p.loadSchool()
	if s == nil {
		return nil
	}
	// A sync may replace the snapshot a session was created under at any
	// moment. Binding the session to that snapshot's version logged the whole
	// school out on every sync — including the auto-sync — in the middle of
	// the operating day (and the admin who just synced). Account state is
	// already re-checked against the CURRENT school on this path:
	// personFromRow refuses deactivated teachers, removed people and students
	// of another year, so sessions follow the new data while accounts the new
	// snapshot drops die with it.
	return s.account(role, "id", id)
}

type schoolSessionContextKey struct{}
type schoolSessionContext struct{ person *person }

// identifySchoolRequest memoizes only the current HTTP request. It is not a
// cross-request authentication cache: logout, expiry, blocking and the
// account state of the current snapshot are still checked by the normal
// request path (schoolSession resolves against the live school, so a sync
// keeps sessions alive while deactivating accounts immediately).
func (p *portal) identifySchoolRequest(r *http.Request) *http.Request {
	if _, ok := r.Context().Value(schoolSessionContextKey{}).(schoolSessionContext); ok {
		return r
	}
	var u *person
	if c, err := r.Cookie("__Host-baci"); err == nil {
		u = p.schoolSession(c.Value)
	}
	return r.WithContext(context.WithValue(r.Context(), schoolSessionContextKey{}, schoolSessionContext{u}))
}

func (p *portal) freshSchoolSession(r *http.Request) *person {
	c, err := r.Cookie("__Host-baci")
	if err != nil {
		return nil
	}
	return p.schoolSession(c.Value)
}

func (p *portal) requestSchoolSession(r *http.Request) *person {
	if result, ok := r.Context().Value(schoolSessionContextKey{}).(schoolSessionContext); ok {
		return result.person
	}
	return p.freshSchoolSession(r)
}
func (p *portal) logoutTokens(r *http.Request) {
	if c, e := r.Cookie("__Host-baci"); e == nil {
		h := sha256.Sum256([]byte(c.Value))
		p.db.Exec(`DELETE FROM sessions WHERE token=?`, h[:])
		p.db.Exec(`DELETE FROM school_sessions WHERE token=? OR expires<=unixepoch()`, h[:])
	}
}
func (p *portal) logout(w http.ResponseWriter, r *http.Request) {
	p.logoutTokens(r)
	http.SetCookie(w, &http.Cookie{Name: "__Host-baci", Path: "/", Secure: true, HttpOnly: true, MaxAge: -1})
	http.Redirect(w, r, "/", 303)
}

// finishedBoard answers the read-only board of the latest finished bell of
// this slot while it is inside the keep window (close or deadline + 20 min,
// Class42 CL_TEACHER_BOARD_KEEP).
func (p *portal) finishedBoard(key string) (livecore.Snapshot, bool) {
	var epoch string
	var finished int64
	if p.db.QueryRow(`SELECT epoch, coalesce(closed_at, deadline) FROM lessons WHERE slot=? AND (closed=1 OR deadline<=unixepoch()) ORDER BY started DESC LIMIT 1`, key).Scan(&epoch, &finished) != nil {
		return livecore.Snapshot{}, false
	}
	if time.Now().Unix() >= finished+1200 {
		return livecore.Snapshot{}, false
	}
	snap, e := p.g.FinishedSnapshot(livecore.Key{Lesson: "pion:bell-1-" + epoch, Epoch: epoch})
	if e != nil {
		return livecore.Snapshot{}, false
	}
	return snap, true
}

func (p *portal) lesson(w http.ResponseWriter, r *http.Request) {
	c, e := r.Cookie("__Host-baci")
	if e != nil {
		w.WriteHeader(401)
		return
	}
	h := sha256.Sum256([]byte(c.Value))
	u := p.requestSchoolSession(r)
	// Local staff-2 is the portal's super admin without a school session
	// (PARITY roles: local staff=2 ≡ school super_admin). The dashboard
	// already shows them the schedule; here they open any class for
	// supervision under their own identity instead of hitting a bare 401.
	localAdmin := false
	if u == nil {
		var uid, staff int
		var login string
		if p.db.QueryRow(`SELECT users.id, login, staff FROM users JOIN sessions ON users.id=sessions.uid WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&uid, &login, &staff) == nil && staff == 2 {
			if s := p.loadSchool(); s != nil {
				localAdmin = true
				u = &person{Role: "admin", ID: strconv.Itoa(uid), User: row{"role": "super_admin", "name": login}, School: s}
			}
		}
	}
	if u == nil {
		w.WriteHeader(401)
		return
	}
	id := r.URL.Query().Get("slot")
	var slot row
	for _, v := range u.School.Slots {
		if v.S("id") == id && u.allows(v) {
			slot = v
			break
		}
	}
	if slot == nil {
		for _, v := range p.virtualSlots(u.School) {
			if v.S("id") == id && u.allows(v) {
				slot = v
				break
			}
		}
	}
	if slot == nil {
		w.WriteHeader(403)
		return
	}
	opt := p.options()
	a := actor{ID: u.Role + "-" + u.ID, Staff: u.Role == "teacher" || u.Role == "admin", CameraAllowed: opt.CameraShare, Title: slot.S("class_name") + " · " + slot.S("subject_name"), School: p.brand(), Slot: id}
	friday := time.Now().In(tehran).Weekday() == time.Friday && sameDay(slot.S("day_of_week"), time.Now().In(tehran))
	if r.Method == "POST" && r.URL.Query().Get("slot") != "" {
		if friday && ((u.Role == "student" && !opt.FridayStudents) || (u.Role != "student" && !opt.FridayClasses)) {
			http.Error(w, "برگزاری جمعه در تنظیمات مدیر فعال نیست.", 403)
			return
		}
		// Entry used to be gated here for strict schools, but that blocked
		// pupils from a class the teacher already started (and answered
		// text where the client expects JSON). Strict now lives only on
		// the start path below (pion-open), which carries the reason as
		// JSON; joining and waiting are always allowed.
	}
	if r.Method == "GET" {
		tmpl := "student.html"
		if a.Staff {
			tmpl = "teacher.html"
		}
		// The dashboard's join transition sets a five-second cookie so
		// the classroom can lift the same veil on its first paint — one
		// continuous move, consumed here so a later visit stays plain.
		if _, e := r.Cookie("baci_join_veil"); e == nil && !a.Staff {
			a.Veil = true
			http.SetCookie(w, &http.Cookie{Name: "baci_join_veil", Path: "/", MaxAge: -1, Secure: true, SameSite: http.SameSiteLaxMode})
		}
		pages.ExecuteTemplate(w, tmpl, a)
		return
	}
	var b lessonInput
	if json.NewDecoder(r.Body).Decode(&b) != nil {
		w.WriteHeader(400)
		return
	}
	if a.Staff && b.Action == "pion-invite" {
		// nil Enabled creates-or-returns the lesson link; false revokes it
		// (Class42 guest-access toggle).
		p.invite(w, b.Epoch, u.School.Version+":"+id, b.Enabled == nil || *b.Enabled)
		return
	}
	if b.Action == "pion-document" || b.Action == "pion-docinfo" || a.Staff && (b.Action == "pion-books" || b.Action == "pion-select" || b.Action == "pion-docs" || b.Action == "pion-resources" || b.Action == "pion-resource-save" || b.Action == "pion-resource-use" || b.Action == "pion-resource-remove") {
		p.book(w, b, u, slot)
		return
	}
	if b.Action != "pion-ticket" && b.Action != "pion-open" && b.Action != "pion-close" || !a.Staff && (b.Action != "pion-ticket" || b.Record) {
		w.WriteHeader(403)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if localAdmin {
		// Local sessions are school-version independent; only re-check that
		// the local staff session is still alive.
		var staff int
		if p.db.QueryRow(`SELECT staff FROM users JOIN sessions ON users.id=sessions.uid WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&staff) != nil || staff != 2 {
			w.WriteHeader(401)
			return
		}
	} else if current := p.freshSchoolSession(r); current == nil || current.School.Version != u.School.Version {
		w.WriteHeader(401)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	out := json.NewEncoder(w)
	var q livecore.Request
	var rec bool
	key := u.School.Version + ":" + id
	now := time.Now().In(tehran)
	e = p.db.QueryRow(`SELECT epoch,deadline,recording FROM lessons WHERE slot=? AND closed=0 AND deadline>unixepoch()`, key).Scan(&q.Epoch, &q.Deadline, &rec)
	if e == sql.ErrNoRows {
		if b.Action == "pion-open" && !opt.RepeatBells {
			midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, tehran).Unix()
			var prior int
			if p.db.QueryRow(`SELECT count(*) FROM lessons WHERE slot=? AND started>=?`, key, midnight).Scan(&prior) != nil || prior > 0 {
				http.Error(w, "برگزاری مجدد این زنگ در تنظیمات مدیر غیرفعال است.", 409)
				return
			}
		}
		if b.Action != "pion-open" {
			// Class42 CL_TEACHER_BOARD_KEEP: a finished bell keeps its board
			// readable for 20 minutes so a disconnected teacher can reopen
			// the class and see what was written. Pupils keep waiting — this
			// is supervision-side reading, not a way back into the room.
			// With repeat enabled the staff seat must instead get the
			// waiting state, so the class page shows the centered start
			// button and the bell can be held again.
			if a.Staff && !b.Record && !opt.RepeatBells {
				if snap, ok := p.finishedBoard(key); ok {
					out.Encode(response{"ok": true, "keep": true, "snapshot": snap})
					return
				}
			}
			out.Encode(response{"ok": true, "waiting": true})
			return
		}
		q.Epoch = token(12)
		q.Deadline = now.Add(90 * time.Minute).Unix()
		opt = p.options()
		if opt.Strict && slot.S("xclass_kind") == "" {
			_, end, valid := u.School.window(slot, now)
			if !valid && !(opt.ManualBells && sameDay(slot.S("day_of_week"), now)) && !(opt.WeeklyBells && u.Role != "student") {
				w.WriteHeader(409)
				out.Encode(response{"message": windowReason(u.School, slot, now)})
				return
			}
			if valid {
				q.Deadline = end.Unix()
			}
		}
		meta := makeRoll(u.School, slot, now, opt.Minimum, p.xclasses(u.School.Year))
		payload, _ := json.Marshal(meta)
		tx, err := p.db.Begin()
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer tx.Rollback()
		_, e = tx.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline) VALUES(?,?,?,?,unixepoch(),?)`, q.Epoch, key, a.Title, slot.S("teacher_id"), q.Deadline)
		if e == nil {
			_, e = tx.Exec(`INSERT INTO roll(epoch,meta) VALUES(?,?)`, q.Epoch, string(payload))
		}
		if e == nil {
			e = tx.Commit()
		}
	}
	if e != nil {
		w.WriteHeader(503)
		return
	}
	// The class is open: light up every pupil's join button right now.
	p.joinWake()
	if b.Epoch != "" && b.Epoch != q.Epoch || (b.Action == "pion-close" || b.Record) && b.Epoch == "" {
		w.WriteHeader(410)
		return
	}
	q.Lesson = "pion:bell-1-" + q.Epoch
	if b.Action == "pion-close" {
		e = p.g.EndNative(livecore.Key{Lesson: q.Lesson, Epoch: q.Epoch})
		if e == nil {
			_, e = p.db.Exec(`UPDATE lessons SET closed=1,closed_at=unixepoch() WHERE epoch=?`, q.Epoch)
		}
		if e != nil {
			w.WriteHeader(503)
			return
		}
		// The class is over: the join button dims on its own again.
		p.joinWake()
		// Best-effort archive for the report views; attendanceLoop retries
		// while the engine journal is still settling.
		_, _ = p.archiveLesson(q.Epoch)
		out.Encode(response{"ok": true})
		return
	}
	q.Limit = p.seats()
	q.Name = u.User.Name()
	q.Staff = a.Staff
	q.User = a.ID
	q.SID = token(16)
	var t string
	if a.Staff && (rec || b.Record) {
		t, e = p.g.NativeRecord(q)
		if e == nil && !rec {
			_, e = p.db.Exec(`UPDATE lessons SET recording=1 WHERE epoch=?`, q.Epoch)
			rec = true
		}
	} else {
		t, e = p.g.AdmitNative(q)
	}
	if e != nil {
		w.WriteHeader(503)
		return
	}
	out.Encode(response{"ok": true, "ticket": t, "epoch": q.Epoch, "recording": rec, "endsAt": q.Deadline, "subject": a.Title, "period": slot.S("period_num")})
}

func (p *portal) users(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		id := r.PostFormValue("identity")
		if !regexp.MustCompile(`^(student|teacher)-[1-9][0-9]*$`).MatchString(id) {
			w.WriteHeader(400)
			return
		}
		if r.PostFormValue("action") == "block" {
			p.db.Exec(`INSERT INTO blocked(identity,at) VALUES(?,unixepoch()) ON CONFLICT(identity) DO NOTHING`, id)
		} else if r.PostFormValue("action") == "unblock" {
			p.db.Exec(`DELETE FROM blocked WHERE identity=?`, id)
		} else {
			w.WriteHeader(400)
			return
		}
		http.Redirect(w, r, "/portal?view="+strings.SplitN(id, "-", 2)[0]+"s", 303)
		return
	}
	http.Redirect(w, r, "/portal?view=students", 303)
}

// joinTitle is the JoinSlot caption: subject and class joined, «کلاس شما»
// when the school provides neither. The dashboard template and the live
// push share it so the two can never word it differently.
func joinTitle(subject, class any) string {
	var parts []string
	for _, v := range []any{subject, class} {
		if s, ok := v.(string); ok && s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "کلاس شما"
	}
	return strings.Join(parts, " · ")
}

// joinWake nudges every open «ورود به کلاس» stream; lesson open/close
// hooks call it so a starting class reaches the pupils' panels without
// them refreshing anything.
func (p *portal) joinWake() {
	p.joinMu.Lock()
	defer p.joinMu.Unlock()
	for ch := range p.joinSubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (p *portal) joinSubscribe() chan struct{} {
	ch := make(chan struct{}, 1)
	p.joinMu.Lock()
	if p.joinSubs == nil {
		p.joinSubs = map[chan struct{}]struct{}{}
	}
	p.joinSubs[ch] = struct{}{}
	p.joinMu.Unlock()
	return ch
}

func (p *portal) joinUnsubscribe(ch chan struct{}) {
	p.joinMu.Lock()
	delete(p.joinSubs, ch)
	p.joinMu.Unlock()
}

// pupilJoin recomputes the dashboard's JoinSlot target for this session —
// the same walk the template renders — so the pushed state and a fresh
// page load can never disagree.
func (p *portal) pupilJoin(r *http.Request) (slot, title string, pupil bool) {
	u := p.requestSchoolSession(r)
	if u == nil || u.Role != "student" || u.School == nil {
		return "", "", false
	}
	s := u.School
	active := map[string]bool{}
	rs, e := p.db.Query(`SELECT slot FROM lessons WHERE closed=0 AND deadline>unixepoch()`)
	if e != nil {
		return "", "", true
	}
	for rs.Next() {
		var key string
		if rs.Scan(&key) == nil {
			active[key] = true
		}
	}
	rs.Close()
	for _, v := range s.Slots {
		if v.S("academic_year") != s.Year || !u.allows(v) {
			continue
		}
		if active[s.Version+":"+v.S("id")] {
			return v.S("id"), joinTitle(v.S("subject_name"), v.S("class_name")), true
		}
	}
	for _, v := range p.virtualSlots(s) {
		if !u.allows(v) {
			continue
		}
		if active[s.Version+":"+v.S("id")] {
			return v.S("id"), joinTitle(v.S("subject_name"), v.S("class_name")), true
		}
	}
	return "", "", true
}

// joinEvents is the pupil panel's live join button: one server-sent
// stream per open dashboard. The page never polls — it reacts to a push
// from the class the moment a lesson opens or closes, and a slow recheck
// only covers deadlines that pass on their own.
func (p *portal) joinEvents(w http.ResponseWriter, r *http.Request) {
	flush, ok := w.(http.Flusher)
	if !ok {
		w.WriteHeader(503)
		return
	}
	if _, _, pupil := p.pupilJoin(r); !pupil {
		w.WriteHeader(403)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Write([]byte("retry: 3000\n\n"))
	emit := func(slot, title string) {
		b, _ := json.Marshal(response{"slot": slot, "title": title})
		fmt.Fprintf(w, "data: %s\n\n", b)
		flush.Flush()
	}
	slot, title, _ := p.pupilJoin(r)
	last := slot + "\x00" + title
	emit(slot, title)
	tick := p.joinTick
	if tick <= 0 {
		tick = 5 * time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	sub := p.joinSubscribe()
	defer p.joinUnsubscribe(sub)
	ping := 0
	for {
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
		case <-sub:
		}
		slot, title, pupil := p.pupilJoin(r)
		if !pupil {
			return
		}
		if cur := slot + "\x00" + title; cur != last {
			last = cur
			emit(slot, title)
		}
		if ping++; ping%6 == 0 {
			w.Write([]byte(":_ping\n\n"))
			flush.Flush()
		}
	}
}

func (p *portal) dashboard(w http.ResponseWriter, r *http.Request) {
	c, e := r.Cookie("__Host-baci")
	if e != nil {
		http.Redirect(w, r, "/", 303)
		return
	}
	h := sha256.Sum256([]byte(c.Value))
	var access int
	localOK := p.db.QueryRow(`SELECT staff FROM users JOIN sessions ON users.id=sessions.uid WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&access) == nil
	admin := localOK && access == 2
	u := p.requestSchoolSession(r)
	admin = admin || u.super()
	// The report view is its own page: roles gate it before any schedule work.
	if r.URL.Query().Get("view") == "reports" {
		p.renderReports(w, r, u, admin, localOK, access)
		return
	}
	if !admin && u == nil {
		http.Redirect(w, r, "/", 303)
		return
	}
	var s *school
	name := "مدیر مدرسه"
	if u == nil {
		s = p.loadSchool()
	} else {
		s = u.School
		name = u.User.Name()
	}
	view := r.URL.Query().Get("view")
	// CanJoin drives the «ورود/مشاهدهٔ کلاس» links on every schedule card.
	// Local staff-2 (u == nil, admin == true) must get them too — otherwise
	// the admin who set the school up sees the timetable as dead text.
	data := response{"Manager": u != nil && u.Role == "admin", "CanJoin": u != nil || admin, "Name": name, "Admin": admin, "View": view, "Teacher": u != nil && u.Role == "teacher", "Pupil": u != nil && u.Role == "student", "Brand": p.brand(), "School": p.brand()}
	var items []response
	active := map[string]string{}
	titles := map[string]string{}
	rs, err := p.db.Query(`SELECT slot,epoch,title FROM lessons WHERE closed=0 AND deadline>unixepoch()`)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	for rs.Next() {
		var slot, epoch, title string
		if rs.Scan(&slot, &epoch, &title) == nil {
			active[slot] = epoch
			titles[epoch] = title
		}
	}
	rs.Close()
	data["Titles"] = titles
	data["Options"] = p.options()
	now := time.Now().In(tehran)
	data["Head"] = map[string]string{"students": "دانش‌آموزان", "teachers": "دبیران", "classes": "کلاس‌ها", "subjects": "درس‌ها", "books": "فهرست‌های کتاب"}[view]
	if s != nil {
		data["Year"] = s.Year
		for _, v := range s.Slots {
			if v.S("academic_year") != s.Year || !admin && !u.allows(v) {
				continue
			}
			label, _, available := s.window(v, now)
			group := 2
			if sameDay(v.S("day_of_week"), now) {
				group = 1
			}
			if active[s.Version+":"+v.S("id")] != "" {
				group = 0
			}
			// The staff and pupil weekly pages exist to start or join
			// today's class: other days of the week stay out of the way
			// (admins keep the full-week overview).
			if u != nil && (u.Role == "teacher" || u.Role == "student") && group == 2 && v.S("day_of_week") != "" {
				continue
			}
			items = append(items, response{"Group": group, "Label": label, "Available": available, "ID": v.S("id"), "Day": v.S("day_of_week"), "Period": v.S("period_num"), "Class": v.S("class_name"), "Subject": v.S("subject_name")})
		}
		// Virtual classes carry no timetable: they are joinable as soon as a
		// member opens them, so they sit in the running/today groups.
		for _, v := range p.virtualSlots(s) {
			if !admin && !u.allows(v) {
				continue
			}
			key := s.Version + ":" + v.S("id")
			group := 1
			if active[key] != "" {
				group = 0
			}
			// A pupil meets a virtual class only while it runs: the grade
			// and general rooms are staff-built, so a student's dashboard
			// lists them solely under «در حال برگزاری» — their own class
			// schedule above is untouched and staff keep the full list.
			if u != nil && u.Role == "student" && active[key] == "" {
				continue
			}
			items = append(items, response{"Group": group, "Label": "", "Available": true, "ID": v.S("id"), "Day": "", "Period": "", "Class": v.S("class_name"), "Subject": v.S("subject_name")})
		}
		data["Slots"] = items
		// A pupil's board is one «ورود به کلاس» button — no timetable to
		// mis-tap. It targets the room running right now among the slots
		// allows() already restricted to this pupil's own class and grade.
		if u != nil && u.Role == "student" {
			for _, item := range items {
				if item["Group"] == 0 {
					data["JoinSlot"] = item["ID"]
					data["JoinTitle"] = joinTitle(item["Subject"], item["Class"])
					break
				}
			}
		}
		var groups []response
		for i, title := range []string{"در حال برگزاری", "برنامهٔ امروز", "سایر زنگ‌های هفته"} {
			var list []response
			for _, item := range items {
				if item["Group"] == i {
					list = append(list, item)
				}
			}
			if len(list) > 0 {
				groups = append(groups, response{"Index": i, "Name": title, "List": list, "Live": i == 0})
			}
		}
		data["Groups"] = groups
		// The manager's dashboard carries the whole week as ONE grid:
		// days down the side, bells across the top, every scheduled
		// class in its cell. The two card lists for the week are
		// absorbed into the table; only the running desk and the
		// virtual rooms (no timetable) stay as cards.
		if admin && view == "" {
			days := [...]string{"شنبه", "یکشنبه", "دوشنبه", "سهشنبه", "چهارشنبه", "پنجشنبه", "جمعه"}
			colSet := map[string]bool{}
			byDay := map[string]map[string][]response{}
			for _, item := range items {
				day, _ := item["Day"].(string)
				if day == "" {
					continue
				}
				period, _ := item["Period"].(string)
				key := schoolPeriodKey(period)
				colSet[key] = true
				dk := schoolClassKey(day)
				if byDay[dk] == nil {
					byDay[dk] = map[string][]response{}
				}
				byDay[dk][key] = append(byDay[dk][key], item)
			}
			if len(colSet) > 0 {
				var cols []string
				for k := range colSet {
					cols = append(cols, k)
				}
				sort.Slice(cols, func(i, j int) bool {
					if cols[i] == "" {
						return false
					}
					if cols[j] == "" {
						return true
					}
					a, _ := strconv.Atoi(cols[i])
					b, _ := strconv.Atoi(cols[j])
					return a < b
				})
				fa := func(v string) string {
					east := []rune("۰۱۲۳۴۵۶۷۸۹")
					out := make([]rune, 0, len(v)+4)
					for _, r := range v {
						if r >= '0' && r <= '9' {
							out = append(out, east[r-'0'])
						} else {
							out = append(out, r)
						}
					}
					return string(out)
				}
				var heads []string
				for _, k := range cols {
					if k == "" {
						heads = append(heads, "سایر")
					} else {
						heads = append(heads, "زنگ "+fa(k))
					}
				}
				var rows []response
				for _, d := range days {
					dk := schoolClassKey(d)
					var rowCells []response
					for _, k := range cols {
						var list []response
						live := false
						for _, item := range byDay[dk][k] {
							on := item["Group"] == 0
							live = live || on
							list = append(list, response{"ID": item["ID"], "Subject": item["Subject"], "Class": item["Class"], "Label": item["Label"], "Group": item["Group"], "On": on})
						}
						rowCells = append(rowCells, response{"Live": live, "Items": list})
					}
					rows = append(rows, response{"Day": d, "Today": sameDay(d, now), "Cells": rowCells})
				}
				data["Week"] = rows
				data["WeekCols"] = heads
				// Cards that remain: the running desk, plus virtual
				// rooms that have no place on a timetable.
				var keep []response
				for _, g := range groups {
					if g["Index"] == 0 {
						keep = append(keep, g)
					}
				}
				var virt []response
				for _, item := range items {
					day, _ := item["Day"].(string)
					if day == "" && item["Group"] != 0 {
						virt = append(virt, item)
					}
				}
				if len(virt) > 0 {
					keep = append(keep, response{"Index": 3, "Name": "کلاس‌های مجازی", "List": virt})
				}
				data["Groups"] = keep
			}
		}
		// The classes page doubles as the virtual-class desk for staff
		// (Class42's ?view=classes + action=create-xclass form).
		if view == "classes" && u != nil && (u.Role == "teacher" || u.Role == "admin") {
			opt := p.options()
			data["XGrade"] = opt.GradeClasses
			data["XGeneral"] = opt.GeneralClass
			if opt.GradeClasses || opt.GeneralClass {
				data["XClassForm"] = true
				var grades []response
				for i := 1; i <= 12; i++ {
					grades = append(grades, response{"N": strconv.Itoa(i), "W": gradeWord(i)})
				}
				data["Grades"] = grades
			}
			var list []response
			for _, x := range p.xclasses(s.Year) {
				list = append(list, response{"ID": strconv.FormatInt(x.ID, 10), "Name": x.Name, "Kind": x.Kind, "Grade": x.Grade})
			}
			data["XClasses"] = list
		}
		if admin {
			var people []string
			switch view {
			case "students":
				for _, v := range s.Students {
					if v.S("academic_year") == s.Year {
						people = append(people, v.Name()+" · "+v.S("class_name"))
					}
				}
			case "teachers":
				for _, v := range s.Teachers {
					people = append(people, v.Name())
				}
			case "classes":
				for _, v := range s.Classes {
					if v.S("academic_year") == s.Year {
						people = append(people, v.S("name"))
					}
				}
			case "subjects":
				for _, v := range s.Subjects {
					people = append(people, v.S("name")+" · "+v.S("grade_level"))
				}
			}
			data["People"] = people
		}
	}
	// فهرست کتاب: one accordion per grade — the textbooks.php grade:slug
	// era — current year only, open to admins and teachers. Managers get
	// the full CRUD on top of this listing, and the weekly program feeds
	// the name dropdown of the book forms.
	if s != nil && view == "books" && (admin || (u != nil && (u.Role == "teacher" || u.Role == "admin"))) {
		var order []int
		byGrade := map[int][]response{}
		total := 0
		p.booksMu.RLock()
		for id, v := range p.books {
			if v.Year != s.Year {
				continue
			}
			g := v.Grade
			if _, ok := byGrade[g]; !ok {
				order = append(order, g)
			}
			byGrade[g] = append(byGrade[g], response{
				"ID": id, "Name": v.Name, "Code": v.Code,
				"Grade": v.Grade, "Pages": v.Pages, "HasPDF": v.File != "",
				"PDF": v.PDF, "Detail": v.Detail, "SHA256": v.SHA256,
			})
			total++
		}
		p.booksMu.RUnlock()
		sort.Slice(order, func(i, j int) bool {
			if order[i] == 0 {
				return false
			}
			if order[j] == 0 {
				return true
			}
			return order[i] < order[j]
		})
		var groups []response
		for _, g := range order {
			name := "سایر"
			if g >= 1 && g <= 12 {
				name = "پایهٔ " + gradeWord(g)
			}
			groups = append(groups, response{"Name": name, "List": byGrade[g]})
		}
		data["BookGroups"] = groups
		data["BookCount"] = total
		// The weekly program (distinct subjects of this year) populates
		// the آبشاری name list of the add/edit book forms.
		seen := map[string]bool{}
		var subjects []string
		for _, v := range s.Slots {
			if v.S("academic_year") != s.Year {
				continue
			}
			if t := strings.TrimSpace(v.S("subject_name")); t != "" && !seen[t] {
				seen[t] = true
				subjects = append(subjects, t)
			}
		}
		sort.Strings(subjects)
		data["BookSubjects"] = subjects
		// BookAdmin gates the CRUD forms: super, local staff-2 and any
		// school admin (not only super_admin) manage the catalog.
		data["BookAdmin"] = admin || (u != nil && u.Role == "admin")
	}
	if admin && s != nil && (view == "students" || view == "teachers") {
		selected := append([]row(nil), s.Students...)
		if view == "teachers" {
			selected = append([]row(nil), s.Teachers...)
		}
		// Categories first: students group under their class so a large
		// school reads as sections, not one endless list.
		sort.SliceStable(selected, func(i, j int) bool {
			ci, cj := selected[i].S("class_name"), selected[j].S("class_name")
			if ci != cj {
				return ci < cj
			}
			return selected[i].Name() < selected[j].Name()
		})
		offset, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if offset < 0 {
			offset = 0
		}
		if offset > len(selected) {
			offset = len(selected)
		}
		end := min(offset+50, len(selected))
		var list []response
		for _, v := range selected[offset:end] {
			identity := map[bool]string{true: "teacher-", false: "student-"}[view == "teachers"] + v.S("id")
			var blocked int
			p.db.QueryRow(`SELECT 1 FROM blocked WHERE identity=?`, identity).Scan(&blocked)
			list = append(list, response{"Identity": identity, "Name": v.Name(), "Class": v.S("class_name"), "Blocked": blocked == 1})
		}
		var groups []response
		cur := "\x00"
		var bucket []response
		flush := func() {
			if len(bucket) > 0 {
				groups = append(groups, response{"Name": map[bool]string{true: "", false: cur}[cur == "\x00"], "List": bucket})
				bucket = nil
			}
		}
		for _, item := range list {
			cls := item["Class"].(string)
			if cls != cur {
				flush()
				cur = cls
			}
			bucket = append(bucket, item)
		}
		flush()
		data["AccountGroups"] = groups
		data["Accounts"] = list
		data["Page"] = offset
		data["More"] = end < len(selected)
		data["Prev"] = max(0, offset-50)
		data["Next"] = offset + 50
	}
	if admin && view == "monitor" {
		data["Health"] = p.g.NativeHealth(r.Context())
		counts := map[string]int{"بله": 0, "روبیکا": 0, "تلگرام": 0}
		for _, g := range p.groups() {
			counts[map[string]string{"bale": "بله", "telegram": "تلگرام", "rubika": "روبیکا"}[g.provider]]++
		}
		data["Bots"] = counts
	}
	if view == "reports" && (admin || u.Role == "teacher") {
		var reports []response
		rows, err := p.db.Query(`SELECT epoch,title,teacher,started,deadline,recording,slot,coalesce(meta,'{}'),coalesce(sent,0) FROM lessons LEFT JOIN roll USING(epoch) WHERE closed=1 OR deadline<=unixepoch() ORDER BY started DESC LIMIT 100`)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var epoch, title, teacher, slot string
			var start, end int64
			var rec bool
			var meta string
			var sent int64
			if rows.Scan(&epoch, &title, &teacher, &start, &end, &rec, &slot, &meta, &sent) != nil {
				continue
			}
			if !admin && (teacher != u.ID || !strings.HasPrefix(slot, s.Version+":")) {
				continue
			}
			var roll rollCall
			json.Unmarshal([]byte(meta), &roll)
			final, err := p.g.CompletedBell(livecore.Key{Lesson: "pion:bell-1-" + epoch, Epoch: epoch}, end)
			var people []response
			for id, name := range roll.Roster {
				n := final.Seconds[id]
				people = append(people, response{"Name": name, "Min": n / 60, "Present": n >= int64(roll.Minimum*60)})
			}
			reports = append(reports, response{"Title": title, "Date": time.Unix(start, 0).In(time.FixedZone("Tehran", 12600)).Format("2006/01/02 15:04"), "People": people, "Min": roll.Minimum, "Sent": sent > 0, "Virtual": roll.ClassID >= xclassBase, "Epoch": epoch, "Ready": roll.ready() && final.Active > 0 && !final.Recovered, "Recorded": rec, "Pending": err != nil})
		}
		data["Reports"] = reports
	}
	pages.ExecuteTemplate(w, "dashboard.html", data)
}
