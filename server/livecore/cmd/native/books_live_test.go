package main

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"baci/livecore"
	"github.com/gorilla/websocket"
)

// The book shelf, selection and ranged PDF reads work end-to-end for a
// teacher who is actually seated in the live room, and every refusal is
// a JSON body the room client can show instead of the opaque
// «فهرست آماده نیست».
func TestPionBooksLiveRoom(t *testing.T) {
	f := newFixture(t, true)
	t.Chdir(t.TempDir())
	ids := f.identities()
	s := f.p.loadSchool()
	var slot row
	for _, v := range s.Slots {
		if v.S("teacher_id") == "7" {
			slot = v
			break
		}
	}
	if slot == nil {
		t.Fatal("fixture teacher has no slot")
	}
	key := s.Version + ":" + slot.S("id")
	if _, e := f.db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES('bell-1',?,'۴/۱ · ریاضی','7',?,?,0)`,
		key, time.Now().Unix(), time.Now().Unix()+3600); e != nil {
		t.Fatal(e)
	}
	f.p.books = shelf{
		"text-34": edition{File: "text-34.pdf", Year: s.Year, Name: "ریاضی سوم", Code: "705", Grade: 3},
	}
	// The dialog's list logic (grade scoping + year filter) in isolation —
	// the fixture's own class name «A» carries no grade and fails closed.
	if items, _ := textbooksForSlot(row{"class_name": "سوم ریاضی"}, f.p.books, s.Year); len(items) != 1 || items[0]["id"] != "text-34" {
		t.Fatalf("shelf items: %#v", items)
	}
	if e := os.MkdirAll("books", 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile("books/text-34.pdf", []byte("%PDF-1.4 textbook"), 0600); e != nil {
		t.Fatal(e)
	}

	// Seat the teacher exactly like the browser: AdmitNative → /live/ws → ticket.
	sv := httptest.NewServer(f.g)
	t.Cleanup(sv.Close)
	ticket, e := f.g.AdmitNative(livecore.Request{Lesson: "pion:bell-1-bell-1", Epoch: "bell-1", User: "teacher-7", SID: "seat-1", Staff: true, Deadline: time.Now().Unix() + 3600, Limit: 10})
	if e != nil {
		t.Fatal(e)
	}
	ws, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(sv.URL, "http")+"/live/ws", http.Header{"Origin": {f.g.Origin}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ws.Close() })
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if e = ws.WriteJSON(map[string]string{"ticket": ticket}); e != nil {
		t.Fatal(e)
	}
	var hello struct{ Snapshot *livecore.Snapshot }
	if e = ws.ReadJSON(&hello); e != nil || hello.Snapshot == nil {
		t.Fatal(e)
	}

	path := "/lesson?slot=" + slot.S("id")
	books := f.do(ids["teacher"], "POST", path, `{"action":"pion-books","epoch":"bell-1"}`, 200)
	if !strings.Contains(books, `"ok":true`) || !strings.Contains(books, `"items"`) {
		t.Fatal(books)
	}
	if got := f.do(ids["teacher"], "POST", path, `{"action":"pion-select","epoch":"bell-1","book":"text-34"}`, 200); !strings.Contains(got, `"ok":true`) {
		t.Fatal(got)
	}
	read := f.do(ids["teacher"], "POST", path, `{"action":"pion-document","epoch":"bell-1","book":"text-34","offset":0,"length":6}`, 200)
	if !strings.HasPrefix(read, "%PDF-1") {
		t.Fatalf("range read: %q", read)
	}

	// Refusals carry JSON messages: a stale epoch, and a session without a
	// seat (the case that used to answer with an empty 403).
	wrong := f.do(ids["teacher"], "POST", path, `{"action":"pion-books","epoch":"stale"}`, 403)
	if !strings.Contains(wrong, `"message"`) {
		t.Fatal(wrong)
	}
	unseated := f.do(ids["manager"], "POST", path, `{"action":"pion-books","epoch":"bell-1"}`, 403)
	if !strings.Contains(unseated, `"message"`) {
		t.Fatal(unseated)
	}
}

// GET /pdf serves the bundled pdf.js runtime out of books/pdf-resources.zip —
// the asset without which no PDF (textbook or presented file) can render.
func TestPDFRuntimeResource(t *testing.T) {
	f := newFixture(t, true)
	t.Chdir(t.TempDir())
	if e := os.MkdirAll("books", 0700); e != nil {
		t.Fatal(e)
	}
	zf, e := os.Create("books/pdf-resources.zip")
	if e != nil {
		t.Fatal(e)
	}
	zw := zip.NewWriter(zf)
	w, e := zw.Create("runtime/pdf.min.mjs")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = w.Write([]byte("//pdf.js runtime stand-in")); e != nil {
		t.Fatal(e)
	}
	if e = zw.Close(); e != nil {
		t.Fatal(e)
	}
	if e = zf.Close(); e != nil {
		t.Fatal(e)
	}

	got := f.do(nil, "GET", "/pdf?name=runtime/pdf.min.mjs", "", 200)
	if !strings.Contains(got, "//pdf.js runtime stand-in") {
		t.Fatal(got)
	}
	f.do(nil, "GET", "/pdf?name=missing.mjs", "", 404)
	f.do(nil, "GET", "/pdf?name=../../install.sh", "", 404)
}

// The release must actually carry the runtime asset: a bundle without
// books/pdf-resources.zip breaks every PDF on the board.
func TestShippedPDFResources(t *testing.T) {
	raw, e := os.ReadFile("../../../../release/native/books/pdf-resources.zip")
	if e != nil {
		t.Fatalf("release asset missing: %v", e)
	}
	if len(raw) < 1<<20 {
		t.Fatalf("release asset too small: %d bytes", len(raw))
	}
	zr, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil {
		t.Fatal(e)
	}
	for _, file := range zr.File {
		if file.Name == "runtime/pdf.min.mjs" {
			return
		}
	}
	t.Fatal("runtime/pdf.min.mjs missing from the shipped asset")
}
