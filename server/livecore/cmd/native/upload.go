package main

import (
	"crypto/sha256"
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"baci/livecore"
)

// Class42 cl_upload: a present participant drops a PDF or image onto the
// board. Files are private to one lesson, budgeted like the PHP original
// (16 MB each, 48 MB and 12 files per lesson) and served through the same
// ranged document path as textbooks.
const (
	uploadFileLimit  = 16 << 20
	uploadTotalLimit = 48 << 20
	uploadDocCount   = 12
)

func (p *portal) upload(w http.ResponseWriter, r *http.Request) {
	// A school session carries role-ID into the room; local admissions seat
	// the id-less local user, so an empty identity is legitimate there.
	identity := ""
	if u := p.requestSchoolSession(r); u != nil {
		identity = u.Role + "-" + u.ID
	} else {
		c, e := r.Cookie("__Host-baci")
		var uid int
		if e == nil {
			h := sha256.Sum256([]byte(c.Value))
			e = p.db.QueryRow(`SELECT id FROM users JOIN sessions ON uid=id WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&uid)
		}
		if e != nil {
			w.WriteHeader(401)
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, uploadFileLimit+(1<<20))
	if r.ParseMultipartForm(4<<20) != nil {
		w.WriteHeader(413)
		return
	}
	epoch := r.FormValue("epoch")
	if epoch == "" || p.db.QueryRow(`SELECT epoch FROM lessons WHERE epoch=? AND closed=0 AND deadline>unixepoch()`, epoch).Scan(&epoch) != nil {
		w.WriteHeader(403)
		return
	}
	if !p.g.Admitted(livecore.Key{Lesson: "pion:bell-1-" + epoch, Epoch: epoch}, identity) {
		w.WriteHeader(403)
		return
	}
	file, header, e := r.FormFile("file")
	if e != nil || header.Size < 1 || header.Size > uploadFileLimit {
		w.WriteHeader(413)
		return
	}
	defer file.Close()
	head := make([]byte, 512)
	n, _ := file.Read(head)
	mime := http.DetectContentType(head[:n])
	switch mime {
	case "application/pdf", "image/png", "image/jpeg", "image/webp":
	default:
		w.WriteHeader(415)
		return
	}
	pages := 1
	if mime == "application/pdf" {
		pages, e = strconv.Atoi(r.FormValue("pages"))
		if e != nil || pages < 1 || pages > 4096 {
			w.WriteHeader(400)
			return
		}
	} else if mime == "image/png" || mime == "image/jpeg" {
		if _, e = file.Seek(0, 0); e != nil {
			w.WriteHeader(500)
			return
		}
		cfg, _, e := image.DecodeConfig(file)
		if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > 24_000_000 {
			w.WriteHeader(400)
			return
		}
	}
	if _, e = file.Seek(0, 0); e != nil {
		w.WriteHeader(500)
		return
	}
	var count int
	var total int64
	p.db.QueryRow(`SELECT count(*),coalesce(sum(bytes),0) FROM docs WHERE epoch=?`, epoch).Scan(&count, &total)
	if count >= uploadDocCount || total+header.Size > uploadTotalLimit {
		w.WriteHeader(413)
		return
	}
	dir := p.lessonDir
	if dir == "" {
		dir = "lessons"
	}
	dir = filepath.Join(dir, epoch)
	if os.MkdirAll(dir, 0700) != nil {
		w.WriteHeader(503)
		return
	}
	doc := token(16)
	dst, e := os.OpenFile(filepath.Join(dir, doc), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	written, e := io.Copy(dst, io.LimitReader(file, uploadFileLimit+1))
	dst.Close()
	if e != nil || written < 1 || written > uploadFileLimit {
		os.Remove(filepath.Join(dir, doc))
		w.WriteHeader(413)
		return
	}
	name := safeLabel(header.Filename)
	if _, e = p.db.Exec(`INSERT INTO docs(doc,epoch,name,mime,pages,bytes) VALUES(?,?,?,?,?,?)`, doc, epoch, name, mime, pages, written); e != nil {
		os.Remove(filepath.Join(dir, doc))
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{"ok": true, "doc": doc, "name": name, "mime": mime, "pages": pages, "bytes": written})
}

// safeLabel keeps the operator-chosen filename readable but inert: base name
// only, no control characters, bounded like Class42's cl_safe_label.
func safeLabel(raw string) string {
	name := filepath.Base(strings.ReplaceAll(raw, `\`, "/"))
	var b strings.Builder
	for _, r := range name {
		if r < 32 || r == 127 {
			continue
		}
		b.WriteRune(r)
		if utf8.RuneCountInString(b.String()) >= 110 {
			break
		}
	}
	if strings.TrimSpace(b.String()) == "" || b.String() == "." {
		return "فایل تخته"
	}
	return b.String()
}
