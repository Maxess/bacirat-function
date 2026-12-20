package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"baci/livecore"
)

var resource = regexp.MustCompile(`^(runtime/pdf(\.worker)?\.min\.mjs|(cmaps|standard_fonts|wasm|iccs)/[a-zA-Z0-9_.-]+\.(bcmap|pfb|ttf|wasm|icc|js))$`)
var editionFile = regexp.MustCompile(`^edition-[0-9a-f]{64}\.pdf$`)

type edition struct {
	File, Year, Name, Code, Label string
	Grade                         int
}
type shelf map[string]edition

func readBooks() shelf {
	b := shelf{}
	var items []edition
	raw, e := os.ReadFile("books/index.json")
	if e != nil || json.Unmarshal(raw, &items) != nil {
		return b
	}
	for _, v := range items {
		if !editionFile.MatchString(v.File) {
			continue
		}
		b[fmt.Sprintf("text-%x", sha256.Sum256([]byte(v.File)))] = v
	}
	return b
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
	var epoch string
	if b.Epoch == "" || p.db.QueryRow(`SELECT epoch FROM lessons WHERE slot=? AND closed=0 AND deadline>unixepoch()`, u.School.Version+":"+slot.S("id")).Scan(&epoch) != nil || epoch != b.Epoch {
		w.WriteHeader(403)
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
				w.WriteHeader(403)
				return
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	out := json.NewEncoder(w)
	if b.Action == "pion-books" {
		items := []response{}
		linked := ""
		for id, v := range p.books {
			if v.Year != u.School.Year {
				continue
			}
			items = append(items, response{"id": id, "name": v.Name, "grade": v.Grade, "label": v.Label, "code": v.Code})
			if norm(v.Name) == norm(slot.S("subject_name")) {
				linked = id
			}
		}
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
	v, ok := p.books[b.Book]
	if !ok || v.Year != u.School.Year {
		w.WriteHeader(404)
		return
	}
	if b.Action == "pion-select" {
		if _, e := p.db.Exec(`INSERT OR IGNORE INTO selected VALUES(?,?)`, epoch, b.Book); e != nil {
			w.WriteHeader(503)
			return
		}
		out.Encode(response{"ok": true, "book": b.Book})
		return
	}
	var allowed int
	if p.db.QueryRow(`SELECT 1 FROM selected WHERE epoch=? AND book=?`, epoch, b.Book).Scan(&allowed) != nil {
		w.WriteHeader(403)
		return
	}
	f, e := os.Open("books/" + v.File)
	if e != nil {
		w.WriteHeader(404)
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
	id := strings.TrimPrefix(b.Book, "doc-")
	if len(id) != 32 {
		w.WriteHeader(404)
		return
	}
	var mime string
	var bytes int
	if p.db.QueryRow(`SELECT mime,bytes FROM docs WHERE doc=? AND epoch=?`, id, epoch).Scan(&mime, &bytes) != nil {
		w.WriteHeader(404)
		return
	}
	// Class42 content.php: a pupil reads only the document currently on
	// the board ($state['doc']); staff read every upload of the lesson.
	// Vetted library copies (docs.resource) stay with the board
	// presenter (cl_controls_board) — even for staff.
	if u.Role != "teacher" && u.Role != "admin" && gate.PageBook != "doc-"+id {
		w.WriteHeader(404)
		return
	}
	var source string
	p.db.QueryRow(`SELECT coalesce(resource,'') FROM docs WHERE doc=? AND epoch=?`, id, epoch).Scan(&source)
	if source != "" && gate.Presenter != identity {
		w.WriteHeader(404)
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
		w.WriteHeader(404)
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
