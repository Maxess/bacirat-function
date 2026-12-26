package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"baci/livecore"
	"github.com/gorilla/websocket"
)

// Staff upload a board document into a live bell; everyone fetches it back
// through the ranged document path, and seats (not just sessions) gate writes.
func TestBoardUpload(t *testing.T) {
	f := newFixture(t, true)
	// Files land in a throwaway working directory, after the fixture has
	// read its snapshot from testdata.
	t.Chdir(t.TempDir())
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
	if _, e := f.db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES('up1',?,'۴/۱ · ریاضی','7',?,?,0)`, key, time.Now().Unix(), time.Now().Unix()+3600); e != nil {
		t.Fatal(e)
	}

	// Seat the teacher in the room exactly like the browser would.
	sv := httptest.NewServer(f.g)
	t.Cleanup(sv.Close)
	ticket, e := f.g.AdmitNative(livecore.Request{Lesson: "pion:bell-1-up1", Epoch: "up1", User: "teacher-7", SID: "seat-1", Staff: true, Deadline: time.Now().Unix() + 3600, Limit: 10})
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

	ids := f.identities()
	upload := func(cookie *http.Cookie, name string, data []byte, pages string) *httptest.ResponseRecorder {
		body := &bytes.Buffer{}
		mw := multipart.NewWriter(body)
		mw.WriteField("epoch", "up1")
		mw.WriteField("pages", pages)
		part, e := mw.CreateFormFile("file", name)
		if e != nil {
			t.Fatal(e)
		}
		part.Write(data)
		mw.Close()
		req := httptest.NewRequest("POST", f.g.Origin+"/upload", body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", f.g.Origin)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.p.routes().ServeHTTP(w, req)
		return w
	}

	pdf := []byte("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF")
	w := upload(ids["teacher"], "sheet.pdf", pdf, "1")
	if w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var made struct {
		OK   bool   `json:"ok"`
		Doc  string `json:"doc"`
		Name string `json:"name"`
	}
	if json.Unmarshal(w.Body.Bytes(), &made) != nil || !made.OK || len(made.Doc) != 32 || made.Name != "sheet.pdf" {
		t.Fatal(w.Body.String())
	}
	book := "doc-" + made.Doc

	// Everyone with a slot page can read the document metadata and bytes.
	info := f.do(ids["teacher"], "POST", "/lesson?slot="+slot.S("id"), `{"action":"pion-docinfo","epoch":"up1","book":"`+book+`"}`, 200)
	if !strings.Contains(info, `"application/pdf"`) || !strings.Contains(info, `"pages":1`) {
		t.Fatal(info)
	}
	list := f.do(ids["teacher"], "POST", "/lesson?slot="+slot.S("id"), `{"action":"pion-docs","epoch":"up1"}`, 200)
	if !strings.Contains(list, made.Doc) || !strings.Contains(list, "sheet.pdf") {
		t.Fatal(list)
	}
	rangeBody := f.do(ids["teacher"], "POST", "/lesson?slot="+slot.S("id"), `{"action":"pion-document","epoch":"up1","book":"`+book+`","offset":0,"length":9}`, 200)
	if !strings.HasPrefix(rangeBody, "%PDF-1.4") {
		t.Fatalf("range read: %q", rangeBody)
	}

	// Class42 cl_check_live: even staff without a seat never read the
	// live lesson's documents — a slot page is not a seat.
	f.do(ids["manager"], "POST", "/lesson?slot="+slot.S("id"), `{"action":"pion-docinfo","epoch":"up1","book":"`+book+`"}`, 403)
	f.do(ids["manager"], "POST", "/lesson?slot="+slot.S("id"), `{"action":"pion-document","epoch":"up1","book":"`+book+`","offset":0,"length":9}`, 403)

	// A session without a seat, an unknown file type and the budget all refuse.
	if got := upload(ids["student"], "other.pdf", pdf, "1"); got.Code != 403 {
		t.Fatalf("unseated upload: %d", got.Code)
	}
	if got := upload(ids["teacher"], "notes.txt", []byte("plain text"), "1"); got.Code != 415 {
		t.Fatalf("type: %d", got.Code)
	}
	for i := 0; i < 11; i++ {
		if _, e = f.db.Exec(`INSERT INTO docs(doc,epoch,name,mime,pages,bytes) VALUES(?,?,?,'application/pdf',1,10)`, strings.Repeat("a", 31)+string(rune('b'+i)), "up1", "x", 10); e != nil {
			t.Fatal(e)
		}
	}
	if got := upload(ids["teacher"], "full.pdf", pdf, "1"); got.Code != 413 {
		t.Fatalf("budget: %d", got.Code)
	}
}
