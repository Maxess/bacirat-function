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
func (p *portal) schoolLogin(w http.ResponseWriter, r *http.Request, role string) bool {
	s := p.loadSchool()
	if s == nil {
		p.loginPage(w, r, 503, "اطلاعات مدرسه یا سال تحصیلی فعال در دسترس نیست. با مدیر مدرسه تماس بگیرید.")
		return false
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
		if !ok && role == "student" && len(p.schoolBridge.Key) == 64 {
			n := strings.TrimLeft(strings.Map(func(c rune) rune {
				if c >= '0' && c <= '9' {
					return c
				}
				return -1
			}, pass), "0")
			if len(n) >= 4 {
				proof := sign(p.schoolBridge.Key, "portal-serial-v1:"+u.ID+":"+n)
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
		return false
	}
	p.logoutTokens(r)
	t := token(32)
	h := sha256.Sum256([]byte(t))
	ttl := loginTTL(r)
	_, e := p.db.Exec(`INSERT INTO school_sessions VALUES(?,?,?,?,unixepoch()+?)`, h[:], role, u.ID, u.School.Version, ttl)
	if e != nil {
		p.loginPage(w, r, 503, "ایجاد نشست انجام نشد. دوباره تلاش کنید.")
		return false
	}
	http.SetCookie(w, sessionCookie(t, ttl))
	http.Redirect(w, r, "/portal", 303)
	return true
}
func (p *portal) schoolSession(t string) *person {
	h := sha256.Sum256([]byte(t))
	var role, id, v string
	if p.db.QueryRow(`SELECT role,person,version FROM school_sessions WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&role, &id, &v) != nil {
		return nil
	}
	s := p.loadSchool()
	if s == nil || s.Version != v {
		return nil
	}
	return s.account(role, "id", id)
}

type schoolSessionContextKey struct{}
type schoolSessionContext struct{ person *person }

// identifySchoolRequest memoizes only the current HTTP request. It is not a
// cross-request authentication cache: logout, expiry, blocking and school
// version changes are still checked by the normal request path.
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
func (p *portal) lesson(w http.ResponseWriter, r *http.Request) {
	_, e := r.Cookie("__Host-baci")
	if e != nil {
		w.WriteHeader(401)
		return
	}
	u := p.requestSchoolSession(r)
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
		w.WriteHeader(403)
		return
	}
	opt := p.options()
	a := actor{ID: u.Role + "-" + u.ID, Staff: u.Role == "teacher" || u.Role == "admin", CameraAllowed: opt.CameraShare, Title: slot.S("class_name") + " · " + slot.S("subject_name"), Slot: id}
	friday := time.Now().In(tehran).Weekday() == time.Friday && sameDay(slot.S("day_of_week"), time.Now().In(tehran))
	if r.Method == "POST" && r.URL.Query().Get("slot") != "" {
		if friday && ((u.Role == "student" && !opt.FridayStudents) || (u.Role != "student" && !opt.FridayClasses)) {
			http.Error(w, "برگزاری جمعه در تنظیمات مدیر فعال نیست.", 403)
			return
		}
		if opt.Strict && !friday {
			_, _, ok := u.School.window(slot, time.Now().In(tehran))
			if !ok {
				daily := opt.ManualBells && u.Role != "student" && sameDay(slot.S("day_of_week"), time.Now().In(tehran))
				weekly := opt.WeeklyBells && u.Role != "student"
				if !daily && !weekly {
					http.Error(w, "زمان این زنگ نیست یا ساعت آن تنظیم نشده است.", 409)
					return
				}
			}
		}
	}
	if r.Method == "GET" {
		tmpl := "student.html"
		if a.Staff {
			tmpl = "teacher.html"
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
		p.invite(w, b.Epoch, u.School.Version+":"+id)
		return
	}
	if b.Action == "pion-document" || a.Staff && (b.Action == "pion-books" || b.Action == "pion-select") {
		p.book(w, b, u, slot)
		return
	}
	if b.Action != "pion-ticket" && b.Action != "pion-open" && b.Action != "pion-close" || !a.Staff && (b.Action != "pion-ticket" || b.Record) {
		w.WriteHeader(403)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if current := p.freshSchoolSession(r); current == nil || current.School.Version != u.School.Version {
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
			out.Encode(response{"ok": true, "waiting": true})
			return
		}
		q.Epoch = token(12)
		q.Deadline = now.Add(90 * time.Minute).Unix()
		opt = p.options()
		if opt.Strict {
			_, end, valid := u.School.window(slot, now)
			if !valid && !(opt.ManualBells && sameDay(slot.S("day_of_week"), now)) && !(opt.WeeklyBells && u.Role != "student") {
				w.WriteHeader(409)
				out.Encode(response{"message": "زمان این زنگ نیست یا ساعت زنگ تنظیم نشده است."})
				return
			}
			if valid {
				q.Deadline = end.Unix()
			}
		}
		meta := makeRoll(u.School, slot, now, opt.Minimum)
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

func (p *portal) dashboard(w http.ResponseWriter, r *http.Request) {
	c, e := r.Cookie("__Host-baci")
	if e != nil {
		http.Redirect(w, r, "/", 303)
		return
	}
	h := sha256.Sum256([]byte(c.Value))
	var access int
	admin := p.db.QueryRow(`SELECT staff FROM users JOIN sessions ON users.id=sessions.uid WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&access) == nil && access == 2
	u := p.requestSchoolSession(r)
	admin = admin || u.super()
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
	data := response{"Manager": u != nil && u.Role == "admin", "CanJoin": u != nil, "Name": name, "Admin": admin, "View": view, "Teacher": u != nil && u.Role == "teacher"}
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
		for _, v := range s.Settings {
			if v.S("key_name") == "school_name" {
				data["School"] = v.S("key_value")
			}
		}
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
			items = append(items, response{"Group": group, "Label": label, "Available": available, "ID": v.S("id"), "Day": v.S("day_of_week"), "Period": v.S("period_num"), "Class": v.S("class_name"), "Subject": v.S("subject_name")})
		}
		data["Slots"] = items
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
			case "books":
				for _, v := range p.books {
					if v.Year == s.Year {
						people = append(people, v.Label+" · "+v.Name+" · "+v.Code)
					}
				}
			}
			data["People"] = people
		}
	}
	if admin && s != nil && (view == "students" || view == "teachers") {
		selected := s.Students
		if view == "teachers" {
			selected = s.Teachers
		}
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
	if view == "reports" {
		// Class42 rejects every non-staff account with 403 before rendering.
		if !admin && (u == nil || u.Role != "teacher" && u.Role != "admin") {
			http.Error(w, "گزارش حضور فقط برای مسئولان مجاز مدرسه است.", http.StatusForbidden)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 0 || page > 100000 {
			page = 0
		}
		// Teachers receive their own bucket and managers the whole office
		// bucket, matching the Class42 report scoping.
		query := `SELECT epoch,title,teacher,started,deadline,recording,slot,coalesce(meta,'{}'),coalesce(sent,0) FROM lessons LEFT JOIN roll USING(epoch) WHERE (closed=1 OR deadline<=unixepoch())`
		var args []any
		if !admin && u.Role != "admin" {
			query += ` AND teacher=? AND substr(slot,1,?)=?`
			args = append(args, u.ID, len(u.School.Version)+1, u.School.Version+":")
		}
		query += ` ORDER BY started DESC LIMIT ? OFFSET ?`
		args = append(args, 21, page*20)
		rows, err := p.db.Query(query, args...)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer rows.Close()
		var reports []response
		more := false
		for rows.Next() {
			if len(reports) == 20 {
				more = true
				break
			}
			var epoch, title, teacher, slot string
			var start, end int64
			var rec bool
			var meta string
			var sent int64
			if rows.Scan(&epoch, &title, &teacher, &start, &end, &rec, &slot, &meta, &sent) != nil {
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
			reports = append(reports, response{"Title": title, "Date": time.Unix(start, 0).In(time.FixedZone("Tehran", 12600)).Format("2006/01/02 15:04"), "People": people, "Min": roll.Minimum, "Sent": sent > 0, "Epoch": epoch, "Ready": roll.ready() && final.Active > 0 && !final.Recovered, "Recorded": rec, "Pending": err != nil})
		}
		data["Reports"] = reports
		data["Prev"] = max(0, page-1)
		data["Next"] = page + 1
		data["Back"] = page > 0
		data["More"] = more
	}
	pages.ExecuteTemplate(w, "dashboard.html", data)
}
