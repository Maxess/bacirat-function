package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Class42 class-files: staff shelve an upload into the class library and
// bring it back into later bells; only the owner or an admin may remove it.
func TestClassResources(t *testing.T) {
	f := newFixture(t, true)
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
	now := time.Now().Unix()
	for _, epoch := range []string{"up1", "up2"} {
		if _, e := f.db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES(?,?,'۴/۱ · ریاضی','7',?,?,0)`, epoch, key, now, now+3600); e != nil {
			t.Fatal(e)
		}
	}
	pdf := []byte("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF")
	doc := strings.Repeat("ab", 16)
	if e := os.MkdirAll(filepath.Join("lessons", "up1"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join("lessons", "up1", doc), pdf, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := f.db.Exec(`INSERT INTO docs(doc,epoch,name,mime,pages,bytes) VALUES(?, 'up1','برگه.pdf','application/pdf',2,?)`, doc, len(pdf)); e != nil {
		t.Fatal(e)
	}
	class := schoolClassKey(slot.S("class_name"))
	ids := f.identities()
	call := func(who *http.Cookie, action, epoch, book string, want int) string {
		t.Helper()
		return f.do(who, "POST", "/lesson?slot="+slot.S("id"), `{"action":"`+action+`","epoch":"`+epoch+`","book":"`+book+`"}`, want)
	}

	// The panel is staff-only and the library lists the saved entry.
	call(ids["student"], "pion-resources", "up1", "", 403)
	saved := call(ids["manager"], "pion-resource-save", "up1", "doc-"+doc, 200)
	if !strings.Contains(saved, doc) || !strings.Contains(saved, `"remove":true`) {
		t.Fatal(saved)
	}
	if _, e := os.Stat(filepath.Join("resources", class, doc)); e != nil {
		t.Fatal(e)
	}
	// Idempotent re-save keeps a single row.
	call(ids["manager"], "pion-resource-save", "up1", "doc-"+doc, 200)

	// Only the owner (an admin here) or an admin may remove.
	call(ids["teacher"], "pion-resource-remove", "up1", "doc-"+doc, 403)

	// The class library keeps at most twelve files.
	second := strings.Repeat("cd", 16)
	if e := os.WriteFile(filepath.Join("lessons", "up1", second), pdf, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := f.db.Exec(`INSERT INTO docs(doc,epoch,name,mime,pages,bytes) VALUES(?,'up1','دوم.pdf','application/pdf',1,?)`, second, len(pdf)); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 11; i++ {
		if _, e := f.db.Exec(`INSERT INTO classdocs(class,doc,name,mime,pages,bytes,owner,created) VALUES(?,?,?,'application/pdf',1,10,'admin-2',?)`, class, strings.Repeat("e", 31)+string(rune('f'+i)), "x", now); e != nil {
			t.Fatal(e)
		}
	}
	call(ids["manager"], "pion-resource-save", "up1", "doc-"+second, 413)

	// A later bell owns the slot alone — close this one first, exactly like
	// sequential real lessons — then copies the resource in.
	if _, e := f.db.Exec(`UPDATE lessons SET closed=1 WHERE epoch='up1'`); e != nil {
		t.Fatal(e)
	}
	used := call(ids["teacher"], "pion-resource-use", "up2", "doc-"+doc, 200)
	var copied struct {
		OK  bool   `json:"ok"`
		Doc string `json:"doc"`
	}
	if json.Unmarshal([]byte(used), &copied) != nil || !copied.OK || len(copied.Doc) != 32 {
		t.Fatal(used)
	}
	newDoc := copied.Doc
	if _, e := os.Stat(filepath.Join("lessons", "up2", newDoc)); e != nil {
		t.Fatal(e)
	}
	var source string
	if e := f.db.QueryRow(`SELECT coalesce(resource,'') FROM docs WHERE doc=?`, newDoc).Scan(&source); e != nil || source != doc {
		t.Fatal(e, source)
	}
	again := call(ids["teacher"], "pion-resource-use", "up2", "doc-"+doc, 200)
	if !strings.Contains(again, newDoc) {
		t.Fatal(again)
	}
	// Resource copies are not shelfable, only fresh uploads (Class42 422).
	call(ids["teacher"], "pion-resource-save", "up2", "doc-"+newDoc, 422)

	// The owner removes the entry and its private file; the action is
	// class-scoped, so any open bell of that class can issue it.
	gone := call(ids["manager"], "pion-resource-remove", "up2", "doc-"+doc, 200)
	if strings.Contains(gone, doc) {
		t.Fatal(gone)
	}
	if _, e := os.Stat(filepath.Join("resources", class, doc)); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
