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
	Offset, Length               int64
}

func (p *portal) book(w http.ResponseWriter, b lessonInput, u *person, slot row) {
	var epoch string
	if b.Epoch == "" || p.db.QueryRow(`SELECT epoch FROM lessons WHERE slot=? AND closed=0 AND deadline>unixepoch()`, u.School.Version+":"+slot.S("id")).Scan(&epoch) != nil || epoch != b.Epoch {
		w.WriteHeader(403)
		return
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
	if b.Action == "pion-docinfo" || strings.HasPrefix(b.Book, "doc-") {
		p.doc(w, b, epoch)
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

// doc serves lesson-scoped uploads (doc-<32 hex>) over the same ranged
// contract as textbooks, so PDF.js and the image path share one reader.
func (p *portal) doc(w http.ResponseWriter, b lessonInput, epoch string) {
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
