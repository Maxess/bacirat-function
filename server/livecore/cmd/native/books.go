package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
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
