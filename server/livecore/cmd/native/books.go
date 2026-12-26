package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"baci/livecore"
)

var resource = regexp.MustCompile(`^(runtime/pdf(\.worker)?\.min\.mjs|(cmaps|standard_fonts|wasm|iccs)/[a-zA-Z0-9_.-]+\.(bcmap|pfb|ttf|wasm|icc|js))$`)
var editionFile = regexp.MustCompile(`^edition-[0-9a-f]{64}\.pdf$`)

type edition struct {
	File, Year, Name, Code string
	Grade                  int
	Pages                  int
	// Official chap.sch.ir provenance: the direct publisher PDF link, the
	// catalogue detail page and the optional approved-edition fingerprint.
	PDF, Detail, SHA256 string
}
type shelf map[string]edition

// bookKey is the shelf identity: content-addressed for PDFs, field-derived
// for entries that do not carry a file yet (so they survive a reload).
func bookKey(v edition) string {
	if v.File != "" {
		return fmt.Sprintf("text-%x", sha256.Sum256([]byte(v.File)))
	}
	return fmt.Sprintf("text-%x", sha256.Sum256([]byte(v.Name+"\x00"+v.Code+"\x00"+v.Year+"\x00"+strconv.Itoa(v.Grade))))
}

// textbooksForSlot ports cl_book_for_slot's grade scoping: the room shelf
// carries only the books bound to the class's grade, and a class whose
// name carries no grade fails closed (cl_book_grade's rule). The lesson's
// subject marks the linked book when a title matches, and only editions
// of the given school year are eligible.
func textbooksForSlot(slot row, books shelf, year string) ([]response, string) {
	items := []response{}
	grade, ok := gradeNumber(slot.S("class_name"))
	if !ok {
		return items, ""
	}
	ids := make([]string, 0, len(books))
	for id := range books {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return books[ids[i]].Name < books[ids[j]].Name })
	linked := ""
	for _, id := range ids {
		v := books[id]
		if v.Year != year || v.Grade != grade {
			continue
		}
		items = append(items, response{"id": id, "name": v.Name, "grade": v.Grade, "code": v.Code})
		if norm(v.Name) == norm(slot.S("subject_name")) {
			linked = id
		}
	}
	return items, linked
}

func shelfFromList(list []edition) shelf {
	b := shelf{}
	for _, v := range list {
		b[bookKey(v)] = v
	}
	return b
}

// readBooks loads books/index.json: the array is the canonical order and
// the shelf map is the classroom/view index built from it.
func readBooks() (shelf, []edition) {
	var items []edition
	raw, e := os.ReadFile("books/index.json")
	if e != nil || json.Unmarshal(raw, &items) != nil {
		return shelf{}, nil
	}
	var list []edition
	for _, v := range items {
		if v.File != "" && !editionFile.MatchString(v.File) {
			continue
		}
		list = append(list, v)
	}
	return shelfFromList(list), list
}
func pdfResources(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !resource.MatchString(name) {
		w.WriteHeader(404)
		return
	}
	z, e := zip.OpenReader("books/pdf-resources.zip")
	if e != nil {
		w.WriteHeader(404)
		return
	}
	defer z.Close()
	f, e := z.Open(name)
	if e != nil {
		w.WriteHeader(404)
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "private,max-age=86400")
	switch name[len(name)-2:] {
	case "js":
		w.Header().Set("Content-Type", "text/javascript")
	case "sm":
		w.Header().Set("Content-Type", "application/wasm")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	io.Copy(w, io.LimitReader(f, 16<<20))
}

type lessonInput struct {
	Action, Epoch, Book, Edition string
	Record                       bool
	Enabled                      *bool
	Offset, Length               int64
}

func (p *portal) book(w http.ResponseWriter, b lessonInput, u *person, slot row) {
	// Every refusal carries JSON: the room client shows data.message, so a
	// bare status would surface as the opaque «فهرست آماده نیست».
	fail := func(code int, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(response{"ok": false, "message": msg})
	}
	var epoch string
	if b.Epoch == "" {
		fail(403, "شمارهٔ درس ارسال نشده است؛ صفحه را تازه کنید.")
		return
	}
	if p.db.QueryRow(`SELECT epoch FROM lessons WHERE slot=? AND closed=0 AND deadline>unixepoch()`, u.School.Version+":"+slot.S("id")).Scan(&epoch) != nil {
		fail(403, "این زنگ فعال نیست یا به پایان رسیده است.")
		return
	}
	if epoch != b.Epoch {
		fail(403, "شمارهٔ درس منطبق بر زنگ جاری نیست؛ صفحه را تازه کنید.")
		return
	}
	// Class42 cl_check_live + content.php: live-room content (document
	// bytes and metadata, the lesson's file list, the shelf and book
	// selection) only for identities seated in this room — a slot page
	// alone never opens the doorway. The class library panel
	// (pion-resources*) stays a panel action like class-files.php.
	identity := u.Role + "-" + u.ID
	var gate livecore.DocGate
	switch b.Action {
	case "pion-document", "pion-docinfo", "pion-docs", "pion-books", "pion-select":
		if p.g != nil {
			var err error
			gate, err = p.g.DocGate(livecore.Key{Lesson: "pion:bell-1-" + epoch, Epoch: epoch}, identity)
			if err != nil || !gate.Seated {
				fail(403, "صندلی شما در اتاق ثبت نشده است؛ صفحه را تازه کنید و دوباره وارد شوید.")
				return
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	out := json.NewEncoder(w)
	if b.Action == "pion-books" {
		p.booksMu.RLock()
		items, linked := textbooksForSlot(slot, p.books, u.School.Year)
		p.booksMu.RUnlock()
		out.Encode(response{"ok": true, "items": items, "linked": linked, "subject": slot.S("subject_name")})
		return
	}
	if b.Action == "pion-docs" {
		rows, e := p.db.Query(`SELECT doc,name,mime,bytes FROM docs WHERE epoch=? ORDER BY rowid`, epoch)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		items := []response{}
		for rows.Next() {
			var doc, name, mime string
			var bytes int
			if rows.Scan(&doc, &name, &mime, &bytes) != nil {
				rows.Close()
				w.WriteHeader(503)
				return
			}
			items = append(items, response{"doc": doc, "name": name, "mime": mime, "bytes": bytes})
		}
		rows.Close()
		out.Encode(response{"ok": true, "items": items})
		return
	}
	if b.Action == "pion-resources" || strings.HasPrefix(b.Action, "pion-resource-") {
		p.resources(w, b, u, slot, epoch)
		return
	}
	if b.Action == "pion-docinfo" || strings.HasPrefix(b.Book, "doc-") {
		p.doc(w, b, epoch, u, gate, identity)
		return
	}
	p.booksMu.RLock()
	v, ok := p.books[b.Book]
	p.booksMu.RUnlock()
	if !ok || v.Year != u.School.Year {
		fail(404, "کتاب در فهرست این سال نیست.")
		return
	}
	if b.Action == "pion-select" {
		if _, e := p.db.Exec(`INSERT OR IGNORE INTO selected VALUES(?,?)`, epoch, b.Book); e != nil {
			fail(503, "ثبت انتخاب کتاب انجام نشد؛ دوباره تلاش کنید.")
			return
		}
		out.Encode(response{"ok": true, "book": b.Book})
		return
	}
	var allowed int
	if p.db.QueryRow(`SELECT 1 FROM selected WHERE epoch=? AND book=?`, epoch, b.Book).Scan(&allowed) != nil {
		fail(403, "کتاب ابتدا باید با «کتاب درس» روی تخته انتخاب شود.")
		return
	}
	if v.File == "" {
		fail(404, "فایل PDF این کتاب هنوز دریافت نشده است؛ از صفحهٔ کتاب‌ها «دریافت PDF از chap.sch.ir» را بزنید.")
		return
	}
	f, e := os.Open("books/" + v.File)
	if e != nil {
		fail(404, "فایل PDF کتاب روی سرور موجود نیست؛ از صفحهٔ کتاب‌ها دوباره دریافتش کنید.")
		return
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > 64<<20 || b.Offset < 0 || b.Offset >= st.Size() || b.Length < 1 || b.Length > 1<<20 || b.Edition != "" && b.Edition != b.Book[5:] {
		w.WriteHeader(416)
		return
	}
	n := min(st.Size()-b.Offset, b.Length)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("X-Book-Size", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("X-Book-Edition", b.Book[5:])
	w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	io.Copy(w, io.NewSectionReader(f, b.Offset, n))
}

// Class42 class-files: uploaded board documents can be shelved into the
// class library (≤12 files) and copied back into any later bell. The
// library is never a content URL — resource-use copies one vetted entry
// into the live lesson first, exactly like cl_resource_action.
func (p *portal) resources(w http.ResponseWriter, b lessonInput, u *person, slot row, epoch string) {
	class := schoolClassKey(slot.S("class_name"))
	if class == "" {
		w.WriteHeader(404)
		return
	}
	identity := u.Role + "-" + u.ID
	list := func() {
		rows, e := p.db.Query(`SELECT doc,name,mime,bytes,owner FROM classdocs WHERE class=? ORDER BY created DESC,doc LIMIT 12`, class)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		items := []response{}
		for rows.Next() {
			var doc, name, mime, owner string
			var bytes int
			if rows.Scan(&doc, &name, &mime, &bytes, &owner) != nil {
				rows.Close()
				w.WriteHeader(503)
				return
			}
			items = append(items, response{"doc": doc, "name": name, "mime": mime, "bytes": bytes, "remove": owner == identity || u.Role == "admin"})
		}
		rows.Close()
		json.NewEncoder(w).Encode(response{"ok": true, "resources": items})
	}
	if b.Action == "pion-resources" {
		list()
		return
	}
	key := strings.TrimPrefix(b.Book, "doc-")
	if len(key) != 32 {
		w.WriteHeader(404)
		return
	}
	switch b.Action {
	case "pion-resource-save":
		var mime, name, source string
		var pages, bytes int
		if p.db.QueryRow(`SELECT mime,name,pages,bytes,coalesce(resource,'') FROM docs WHERE doc=? AND epoch=?`, key, epoch).Scan(&mime, &name, &pages, &bytes, &source) != nil {
			w.WriteHeader(404)
			return
		}
		if source != "" {
			// Class42 422: only freshly uploaded files are shelfable.
			w.WriteHeader(422)
			return
		}
		var saved int
		p.db.QueryRow(`SELECT count(*) FROM classdocs WHERE class=? AND doc=?`, class, key).Scan(&saved)
		if saved == 0 {
			var count int
			var total int64
			p.db.QueryRow(`SELECT count(*),coalesce(sum(bytes),0) FROM classdocs WHERE class=?`, class).Scan(&count, &total)
			if count >= uploadDocCount || total+int64(bytes) > uploadTotalLimit {
				w.WriteHeader(413)
				return
			}
			if e := p.copyLessonDoc(epoch, key, class, key, int64(bytes)); e != nil {
				w.WriteHeader(503)
				return
			}
		}
		if _, e := p.db.Exec(`INSERT OR REPLACE INTO classdocs(class,doc,name,mime,pages,bytes,owner,created) VALUES(?,?,?,?,?,?,?,?)`, class, key, name, mime, pages, bytes, identity, time.Now().Unix()); e != nil {
			w.WriteHeader(503)
			return
		}
		list()
	case "pion-resource-use":
		var mime, name string
		var pages, bytes int
		if p.db.QueryRow(`SELECT mime,name,pages,bytes FROM classdocs WHERE class=? AND doc=?`, class, key).Scan(&mime, &name, &pages, &bytes) != nil {
			w.WriteHeader(404)
			return
		}
		// A bell that already holds a copy of this resource reuses it.
		var reused string
		if p.db.QueryRow(`SELECT doc FROM docs WHERE epoch=? AND resource=?`, epoch, key).Scan(&reused) == nil {
			json.NewEncoder(w).Encode(response{"ok": true, "doc": reused})
			return
		}
		var count int
		var total int64
		p.db.QueryRow(`SELECT count(*),coalesce(sum(bytes),0) FROM docs WHERE epoch=?`, epoch).Scan(&count, &total)
		if count >= uploadDocCount || total+int64(bytes) > uploadTotalLimit {
			w.WriteHeader(413)
			return
		}
		doc := token(16)
		if e := p.copyResourceDoc(class, key, epoch, doc, int64(bytes)); e != nil {
			w.WriteHeader(503)
			return
		}
		if _, e := p.db.Exec(`INSERT INTO docs(doc,epoch,name,mime,pages,bytes,resource) VALUES(?,?,?,?,?,?,?)`, doc, epoch, name, mime, pages, bytes, key); e != nil {
			w.WriteHeader(503)
			return
		}
		json.NewEncoder(w).Encode(response{"ok": true, "doc": doc})
	case "pion-resource-remove":
		var owner string
		if p.db.QueryRow(`SELECT owner FROM classdocs WHERE class=? AND doc=?`, class, key).Scan(&owner) != nil {
			w.WriteHeader(404)
			return
		}
		if owner != identity && u.Role != "admin" {
			w.WriteHeader(403)
			return
		}
		p.db.Exec(`DELETE FROM classdocs WHERE class=? AND doc=?`, class, key)
		dir := p.resourceDir
		if dir == "" {
			dir = "resources"
		}
		os.Remove(filepath.Join(dir, class, key))
		list()
	default:
		w.WriteHeader(404)
	}
}

func (p *portal) lessonPath(epoch, doc string) string {
	dir := p.lessonDir
	if dir == "" {
		dir = "lessons"
	}
	return filepath.Join(dir, epoch, doc)
}

func (p *portal) resourcePath(class, doc string) string {
	dir := p.resourceDir
	if dir == "" {
		dir = "resources"
	}
	return filepath.Join(dir, class, doc)
}

// copyBounded refuses symlinks, size drift and oversize files — the
// Class42 cl_resource_copy contract — and never leaves a partial target.
func copyBounded(from, to string, bytes int64) error {
	if bytes < 1 || bytes > uploadFileLimit {
		return os.ErrInvalid
	}
	st, e := os.Stat(from)
	if e != nil || !st.Mode().IsRegular() || st.Size() != bytes {
		return os.ErrNotExist
	}
	in, e := os.Open(from)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	written, e := io.Copy(out, io.LimitReader(in, bytes))
	out.Close()
	if e != nil || written != bytes {
		os.Remove(to)
		if e == nil {
			e = io.ErrShortWrite
		}
		return e
	}
	return nil
}

func (p *portal) copyLessonDoc(epoch, from, class, to string, bytes int64) error {
	if e := os.MkdirAll(filepath.Dir(p.resourcePath(class, to)), 0700); e != nil {
		return e
	}
	return copyBounded(p.lessonPath(epoch, from), p.resourcePath(class, to), bytes)
}

func (p *portal) copyResourceDoc(class, from, epoch, to string, bytes int64) error {
	if e := os.MkdirAll(filepath.Dir(p.lessonPath(epoch, to)), 0700); e != nil {
		return e
	}
	return copyBounded(p.resourcePath(class, from), p.lessonPath(epoch, to), bytes)
}

// doc serves lesson-scoped uploads (doc-<32 hex>) over the same ranged
// contract as textbooks, so PDF.js and the image path share one reader.
func (p *portal) doc(w http.ResponseWriter, b lessonInput, epoch string, u *person, gate livecore.DocGate, identity string) {
	fail := func(code int, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(response{"ok": false, "message": msg})
	}
	id := strings.TrimPrefix(b.Book, "doc-")
	if len(id) != 32 {
		fail(404, "سند در این درس موجود نیست یا دسترسی بسته است.")
		return
	}
	var mime string
	var bytes int
	if p.db.QueryRow(`SELECT mime,bytes FROM docs WHERE doc=? AND epoch=?`, id, epoch).Scan(&mime, &bytes) != nil {
		fail(404, "سند در این درس موجود نیست یا دسترسی بسته است.")
		return
	}
	// Class42 content.php: a pupil reads only the document currently on
	// the board ($state['doc']); staff read every upload of the lesson.
	// Vetted library copies (docs.resource) stay with the board
	// presenter (cl_controls_board) — even for staff.
	if u.Role != "teacher" && u.Role != "admin" && gate.PageBook != "doc-"+id {
		fail(404, "سند در این درس موجود نیست یا دسترسی بسته است.")
		return
	}
	var source string
	p.db.QueryRow(`SELECT coalesce(resource,'') FROM docs WHERE doc=? AND epoch=?`, id, epoch).Scan(&source)
	if source != "" && gate.Presenter != identity {
		fail(404, "سند در این درس موجود نیست یا دسترسی بسته است.")
		return
	}
	if b.Action == "pion-docinfo" {
		var name string
		var pages int
		p.db.QueryRow(`SELECT name,pages FROM docs WHERE doc=? AND epoch=?`, id, epoch).Scan(&name, &pages)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response{"ok": true, "mime": mime, "pages": pages, "name": name, "bytes": bytes})
		return
	}
	dir := p.lessonDir
	if dir == "" {
		dir = "lessons"
	}
	f, e := os.Open(filepath.Join(dir, epoch, id))
	if e != nil {
		fail(404, "فایل سند روی سرور موجود نیست.")
		return
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || b.Offset < 0 || b.Offset >= st.Size() || b.Length < 1 || b.Length > 1<<20 || b.Edition != "" && b.Edition != id {
		w.WriteHeader(416)
		return
	}
	n := min(st.Size()-b.Offset, b.Length)
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Book-Size", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("X-Book-Edition", id)
	w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	io.Copy(w, io.NewSectionReader(f, b.Offset, n))
}

// --- catalog CRUD (textbooks.php parity) ---
//
// The manager edits books/index.json through view=books: add/edit/remove
// books, plus PDF upload. The catalog groups by grade — the textbooks.php
// grade:slug era — so the classroom shelf contract (pion-books, ranged
// document reads) is untouched.

// editionIdentity is the grade:slug contract of cl_book_key: every book
// belongs to exactly one grade and carries its شناسه code — the two
// fields the reference form offers instead of publisher and author.
var bookCode = regexp.MustCompile(`^[0-9]{1,10}$`)

func editionIdentity(grade int, code string) string {
	if grade < 1 || grade > 12 {
		return "پایهٔ کتاب را از ۱ تا ۱۲ انتخاب کنید."
	}
	if !bookCode.MatchString(strings.TrimSpace(code)) {
		return "شناسهٔ کتاب لازم است؛ رقم انگلیسی ۱ تا ۱۰ رقم وارد کنید."
	}
	return ""
}

func (p *portal) saveBookList(list []edition) error {
	if list == nil {
		list = []edition{}
	}
	raw, e := json.MarshalIndent(list, "", " ")
	if e != nil {
		return e
	}
	if e := os.MkdirAll("books", 0700); e != nil {
		return e
	}
	if e := os.WriteFile("books/index.json.tmp", raw, 0600); e != nil {
		return e
	}
	return os.Rename("books/index.json.tmp", "books/index.json")
}

// bookReader reports who may download catalog PDFs: local staff ≥ 1 and
// school teachers/admins. The second result distinguishes a missing
// session (401) from a role that may not read (403).
func (p *portal) bookReader(r *http.Request) (allow, anon bool) {
	if c, e := r.Cookie("__Host-baci"); e == nil {
		h := sha256.Sum256([]byte(c.Value))
		var staff int
		if p.db.QueryRow(`SELECT staff FROM users JOIN sessions ON uid=id WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&staff) == nil {
			return staff >= 1, false
		}
	}
	if u := p.requestSchoolSession(r); u != nil {
		return u.Role == "teacher" || u.Role == "admin", false
	}
	return false, true
}

func (p *portal) bookPDFRoute(w http.ResponseWriter, r *http.Request) {
	allow, anon := p.bookReader(r)
	if !allow {
		if anon {
			w.WriteHeader(401)
		} else {
			w.WriteHeader(403)
		}
		return
	}
	id := r.URL.Query().Get("book")
	p.booksMu.RLock()
	v, ok := p.books[id]
	p.booksMu.RUnlock()
	if !ok || v.File == "" || !editionFile.MatchString(v.File) {
		w.WriteHeader(404)
		return
	}
	http.ServeFile(w, r, filepath.Join("books", v.File))
}

// adminBooks handles POST /admin/books for managers: add-book, edit-book,
// remove-book, edit-group, remove-group — with an optional PDF on the
// book forms. The index is written first-to-disk atomically; PDFs are
// content-addressed and leave the disk when no entry references them.
func (p *portal) adminBooks(w http.ResponseWriter, r *http.Request) {
	if e := r.ParseMultipartForm(9 << 20); e != nil && e != http.ErrNotMultipart {
		http.Error(w, "فرم نامعتبر است.", 400)
		return
	}
	if r.PostForm.Get("action") == "fetch-pdf" {
		p.fetchBookPDF(w, r)
		return
	}
	grade, _ := strconv.Atoi(r.PostForm.Get("grade"))
	pages, _ := strconv.Atoi(r.PostForm.Get("pages"))
	if grade < 0 {
		grade = 0
	}
	if pages < 0 {
		pages = 0
	}
	var pdfData []byte
	if file, header, e := r.FormFile("pdf"); e == nil {
		if header.Size > 8<<20 {
			http.Error(w, "فایل PDF باید کمتر از ۸ مگابایت باشد.", 413)
			return
		}
		data, re := io.ReadAll(io.LimitReader(file, 8<<20+1))
		file.Close()
		if re != nil || len(data) > 8<<20 {
			http.Error(w, "فایل PDF باید کمتر از ۸ مگابایت باشد.", 413)
			return
		}
		if len(data) < 5 || string(data[:5]) != "%PDF-" {
			http.Error(w, "فایل انتخاب‌شده PDF نیست.", 400)
			return
		}
		pdfData = data
	}
	// No usable file part (missing field, or a plain urlencoded form):
	// the book is saved without a PDF; upload-pdf demands one below.

	p.booksMu.Lock()
	defer p.booksMu.Unlock()
	before := append([]edition(nil), p.bookList...)
	list := append([]edition(nil), p.bookList...)
	if list == nil {
		list = []edition{}
	}
	find := func(id string) int {
		for i, v := range list {
			if bookKey(v) == id {
				return i
			}
		}
		return -1
	}
	// writePDF stores a new upload content-addressed; identical content
	// reuses the file already on disk.
	writePDF := func() (string, error) {
		if pdfData == nil {
			return "", nil
		}
		return storePDFBytes(pdfData)
	}
	fail := func(msg string, code int) {
		http.Error(w, msg, code)
	}
	switch r.PostForm.Get("action") {
	case "add-book":
		name := strings.TrimSpace(r.PostForm.Get("name"))
		if name == "" || len(name) > 105 {
			fail("نام کتاب لازم است (حداکثر ۱۰۵ نویسه).", 400)
			return
		}
		year := r.PostForm.Get("year")
		if year == "" {
			if s := p.loadSchool(); s != nil {
				year = s.Year
			}
		}
		pdfURL, detail, sha, errMsg := officialLinks(r, year)
		if errMsg != "" {
			fail(errMsg, 400)
			return
		}
		if msg := editionIdentity(grade, r.PostForm.Get("code")); msg != "" {
			fail(msg, 400)
			return
		}
		file, e := writePDF()
		if e != nil {
			fail("ذخیرهٔ فایل PDF انجام نشد.", 500)
			return
		}
		list = append(list, edition{File: file, Year: year, Name: name,
			Code:  strings.TrimSpace(r.PostForm.Get("code")),
			Grade: grade, Pages: pages,
			PDF: pdfURL, Detail: detail, SHA256: sha})
	case "edit-book":
		i := find(r.PostForm.Get("book"))
		if i < 0 {
			fail("کتاب پیدا نشد.", 404)
			return
		}
		name := strings.TrimSpace(r.PostForm.Get("name"))
		if name == "" {
			fail("نام کتاب لازم است.", 400)
			return
		}
		v := list[i]
		if len(name) > 105 {
			fail("نام کتاب لازم است (حداکثر ۱۰۵ نویسه).", 400)
			return
		}
		year := v.Year
		if y := r.PostForm.Get("year"); y != "" {
			year = y
		}
		pdfURL, detail, sha, errMsg := officialLinks(r, year)
		if errMsg != "" {
			fail(errMsg, 400)
			return
		}
		if msg := editionIdentity(grade, r.PostForm.Get("code")); msg != "" {
			fail(msg, 400)
			return
		}
		v.Name = name
		v.Code = strings.TrimSpace(r.PostForm.Get("code"))
		v.Grade = grade
		v.Pages = pages
		v.Year = year
		// A different official link makes the local copy stale — the
		// manager must fetch the new edition before the class can read it.
		if pdfURL != "" && pdfURL != v.PDF {
			v.File = ""
		}
		v.PDF = pdfURL
		v.Detail = detail
		v.SHA256 = sha
		if pdfData != nil {
			file, e := writePDF()
			if e != nil {
				fail("ذخیرهٔ فایل PDF انجام نشد.", 500)
				return
			}
			v.File = file
		}
		list[i] = v
	case "upload-pdf":
		if pdfData == nil {
			fail("فایل PDF انتخاب نشده است.", 400)
			return
		}
		i := find(r.PostForm.Get("book"))
		if i < 0 {
			fail("کتاب پیدا نشد.", 404)
			return
		}
		file, e := writePDF()
		if e != nil {
			fail("ذخیرهٔ فایل PDF انجام نشد.", 500)
			return
		}
		list[i].File = file
	case "remove-book":
		i := find(r.PostForm.Get("book"))
		if i < 0 {
			fail("کتاب پیدا نشد.", 404)
			return
		}
		list = append(list[:i], list[i+1:]...)
	default:
		fail("عملیات نامعتبر است.", 400)
		return
	}
	if e := p.saveBookList(list); e != nil {
		fail("ذخیرهٔ فهرست کتاب انجام نشد.", 500)
		return
	}
	p.bookList = list
	p.books = shelfFromList(list)
	dropUnreferenced(before, list)
	http.Redirect(w, r, "/portal?view=books", 303)
}

// --- official chap.sch.ir provenance (reference textbooks.php) ---
//
// A catalog entry may carry the publisher's direct PDF link and detail
// page plus an optional approved-edition fingerprint; the manager then
// fetches the file once into the local shelf. Validation mirrors
// cl_book_url / cl_book_edition_input / cl_book_download.

const (
	bookPDFLimit     = 64 << 20
	bookFetchTimeout = 28 * time.Second
)

var (
	bookPDFPath    = regexp.MustCompile(`(?i)^/sites/default/files/(?:[A-Za-z0-9._-]+/){0,10}[A-Za-z0-9_.-]{1,140}\.pdf$`)
	bookDetailPath = regexp.MustCompile(`^/books/[1-9][0-9]{0,8}$`)
	bookDotSeg     = regexp.MustCompile(`(?:^|/)\.{1,2}(?:/|$)`)
	bookYearSeg    = regexp.MustCompile(`/(1[34][0-9]{2})-(1[34][0-9]{2})/`)
	sha256Field    = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// bookURL validates an official chap.sch.ir link: exact host without
// port or credentials, no query/fragment, no dot-segments, and the path
// pattern for its kind. Returns the canonical URL or "".
func bookURL(value, kind string) string {
	if value == "" || len(value) > 1200 {
		return ""
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c <= 0x20 || c == 0x7f || c == '\\' {
			return ""
		}
	}
	u, e := url.Parse(value)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" || u.User != nil {
		return ""
	}
	if u.Port() != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "chap.sch.ir" && host != "www.chap.sch.ir" {
		return ""
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	esc := u.EscapedPath()
	if esc == "" {
		return ""
	}
	decoded, e := url.PathUnescape(esc)
	if e != nil || bookDotSeg.MatchString(decoded) {
		return ""
	}
	switch kind {
	case "detail":
		if !bookDetailPath.MatchString(decoded) {
			return ""
		}
	case "pdf":
		if !bookPDFPath.MatchString(decoded) {
			return ""
		}
	default:
		return ""
	}
	return u.Scheme + "://" + host + esc
}

// pdfYearOK refuses a clearly wrong edition when the publisher link
// carries a school year (port of the cl_book_edition_input check).
func pdfYearOK(pdfURL, year string) bool {
	u, e := url.Parse(pdfURL)
	if e != nil {
		return false
	}
	decoded, e := url.PathUnescape(u.EscapedPath())
	if e != nil {
		return false
	}
	m := bookYearSeg.FindStringSubmatch(decoded)
	if m == nil {
		return true
	}
	return m[1]+"-"+m[2] == strings.ReplaceAll(year, "/", "-")
}

// officialLinks validates the chap.sch.ir provenance form fields.
func officialLinks(r *http.Request, year string) (pdf, detail, sha, errMsg string) {
	if raw := strings.TrimSpace(r.PostForm.Get("pdfurl")); raw != "" {
		pdf = bookURL(raw, "pdf")
		if pdf == "" {
			return "", "", "", "لینک PDF باید مستقیم و رسمی chap.sch.ir باشد (بدون پرسوجو یا مسیر نامعتبر)."
		}
		if !pdfYearOK(pdf, year) {
			return "", "", "", "سال داخل لینک PDF با سال انتخاب‌شده هم‌خوانی ندارد."
		}
	}
	if raw := strings.TrimSpace(r.PostForm.Get("detail")); raw != "" {
		detail = bookURL(raw, "detail")
		if detail == "" {
			return "", "", "", "لینک صفحهٔ کتاب معتبر نیست (الگو: chap.sch.ir/books/…)."
		}
	}
	sha = strings.ToLower(strings.TrimSpace(r.PostForm.Get("sha256")))
	if sha != "" && !sha256Field.MatchString(sha) {
		return "", "", "", "اثرانگشت sha256 باید ۶۴ رقم هگزادسیم باشد."
	}
	return pdf, detail, sha, ""
}

// bookPublicIP rejects DNS answers in local/special-use space (port of
// cl_book_public_ip): the publisher host must resolve globally.
func bookPublicIP(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil || !ip4.IsGlobalUnicast() || ip4.IsPrivate() {
		return false
	}
	a, b, c := int(ip4[0]), int(ip4[1]), int(ip4[2])
	if a >= 224 {
		return false
	}
	if a == 100 && b >= 64 && b <= 127 {
		return false
	}
	if a == 192 && b == 0 && c <= 2 {
		return false
	}
	if a == 198 && (b == 18 || b == 19) {
		return false
	}
	if a == 198 && b == 51 && c == 100 {
		return false
	}
	if a == 203 && b == 0 && c == 113 {
		return false
	}
	return true
}

// bookDialer pins every connection to a public IPv4 of the publisher
// host (the CURLOPT_RESOLVE contract). Tests inject portal.bookDial to
// redirect the pinned address to a local server.
func (p *portal) bookDialer() func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if p.bookDial != nil {
			return p.bookDial(network, addr)
		}
		host, port, e := net.SplitHostPort(addr)
		if e != nil {
			return nil, e
		}
		ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
		if e != nil {
			return nil, e
		}
		var last error
		for _, ipa := range ips {
			if !bookPublicIP(ipa.IP) {
				continue
			}
			d := net.Dialer{Timeout: 4 * time.Second}
			c, e := d.DialContext(ctx, network, net.JoinHostPort(ipa.IP.String(), port))
			if e == nil {
				return c, nil
			}
			last = e
		}
		if last == nil {
			last = fmt.Errorf("no public address for %s", host)
		}
		return nil, last
	}
}

func validOfficialPDF(data []byte) bool {
	if len(data) < 128 || len(data) > bookPDFLimit {
		return false
	}
	if len(data) < 8 || string(data[:5]) != "%PDF-" {
		return false
	}
	if data[5] < '1' || data[5] > '2' || data[6] != '.' || data[7] < '0' || data[7] > '9' {
		return false
	}
	tail := data[max(0, len(data)-2048):]
	return strings.HasSuffix(strings.TrimRight(string(tail), " \t\r\n"), "%%EOF")
}

// downloadOfficial streams a bounded, complete PDF — port of
// cl_book_download: official host only, no redirects, identity
// encoding, structure and fingerprint checks.
func (p *portal) downloadOfficial(v edition) ([]byte, string, int) {
	if bookURL(v.PDF, "pdf") != v.PDF {
		return nil, "لینک رسمی ثبت‌شده معتبر نیست.", 400
	}
	tr := &http.Transport{
		DialContext:           p.bookDialer(),
		DisableCompression:    true,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   bookFetchTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, e := http.NewRequest(http.MethodGet, v.PDF, nil)
	if e != nil {
		return nil, "لینک رسمی قابل استفاده نیست.", 400
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, e := client.Do(req)
	if e != nil {
		return nil, "دریافت PDF از پایگاه کتاب انجام نشد (خطای شبکه یا مهلت ۲۸ ثانیه).", 502
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, "نشانی رسمی تغییرمسیر می‌دهد؛ مدیر باید لینک مستقیم جدید ثبت کند.", 502
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "PDF رسمی از پایگاه کتاب کامل دریافت نشد.", 502
	}
	if resp.ContentLength > bookPDFLimit {
		return nil, "حجم PDF رسمی بیش از ۶۴ مگابایت است.", 413
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, bookPDFLimit+1))
	if e != nil {
		return nil, "دریافت PDF ناتمام ماند.", 502
	}
	if len(data) > bookPDFLimit {
		return nil, "حجم PDF رسمی بیش از ۶۴ مگابایت است.", 413
	}
	if !validOfficialPDF(data) {
		return nil, "پاسخ پایگاه یک PDF کامل نیست.", 422
	}
	if v.SHA256 != "" && fmt.Sprintf("%x", sha256.Sum256(data)) != v.SHA256 {
		return nil, "محتوای دریافت‌شده با اثرانگشت نسخهٔ مصوب یکسان نیست.", 422
	}
	return data, "", 0
}

// storePDFBytes writes a content-addressed edition file; identical
// content already on disk is reused.
func storePDFBytes(data []byte) (string, error) {
	name := fmt.Sprintf("edition-%x.pdf", sha256.Sum256(data))
	path := filepath.Join("books", name)
	if e := os.MkdirAll("books", 0700); e != nil {
		return "", e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		if os.IsExist(e) {
			return name, nil
		}
		return "", e
	}
	_, e = f.Write(data)
	f.Close()
	if e != nil {
		os.Remove(path)
		return "", e
	}
	return name, nil
}

// dropUnreferenced removes PDFs that `before` referenced and `list` does
// not — content-addressed files vanish with their last entry.
func dropUnreferenced(before, list []edition) {
	after := map[string]bool{}
	for _, v := range list {
		if v.File != "" {
			after[v.File] = true
		}
	}
	for _, v := range before {
		if v.File != "" && !after[v.File] {
			os.Remove(filepath.Join("books", v.File))
		}
	}
}

// fetchBookPDF downloads the official PDF for one entry and commits it
// content-addressed. The transfer runs outside booksMu so a slow
// publisher never blocks classroom reads.
func (p *portal) fetchBookPDF(w http.ResponseWriter, r *http.Request) {
	id := r.PostForm.Get("book")
	p.booksMu.RLock()
	var v edition
	found := false
	for _, e := range p.bookList {
		if bookKey(e) == id {
			v, found = e, true
			break
		}
	}
	p.booksMu.RUnlock()
	if !found {
		http.Error(w, "کتاب پیدا نشد.", 404)
		return
	}
	if v.PDF == "" {
		http.Error(w, "لینک رسمی chap.sch.ir برای این کتاب ثبت نشده است.", 400)
		return
	}
	data, msg, code := p.downloadOfficial(v)
	if msg != "" {
		http.Error(w, msg, code)
		return
	}
	file, e := storePDFBytes(data)
	if e != nil {
		http.Error(w, "ذخیرهٔ فایل PDF انجام نشد.", 500)
		return
	}
	p.booksMu.Lock()
	defer p.booksMu.Unlock()
	before := append([]edition(nil), p.bookList...)
	list := append([]edition(nil), p.bookList...)
	if list == nil {
		list = []edition{}
	}
	committed := false
	for i := range list {
		if bookKey(list[i]) == id {
			list[i].File = file
			committed = true
			break
		}
	}
	if !committed {
		http.Error(w, "کتاب پیدا نشد.", 404)
		return
	}
	if e := p.saveBookList(list); e != nil {
		http.Error(w, "ذخیرهٔ فهرست کتاب انجام نشد.", 500)
		return
	}
	p.bookList = list
	p.books = shelfFromList(list)
	dropUnreferenced(before, list)
	http.Redirect(w, r, "/portal?view=books", 303)
}
