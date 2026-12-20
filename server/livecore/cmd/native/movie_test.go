package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderMP4(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("FFmpeg required")
	}
	d := t.TempDir()
	for _, v := range [][3]string{{"color=c=red:size=320x240:rate=12", "libvpx", "64-1.ivf"}, {"color=c=green:size=320x240:rate=12", "libvpx", "2-2.ivf"}, {"sine=frequency=440", "libopus", "1-3.ogg"}} {
		out, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", v[0], "-t", "1", "-c", v[1], filepath.Join(d, "track-1700000001000-1700000000000-"+v[2])).CombinedOutput()
		if e != nil {
			t.Fatal(string(out), e)
		}
	}
	if e := render(context.Background(), d); e != nil {
		t.Fatal(e)
	}
	out, e := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", filepath.Join(d, "film.mp4"), "-map", "0:v", "-map", "0:a", "-f", "null", "-").CombinedOutput()
	if e != nil {
		t.Fatal(string(out), e)
	}
	if e = render(context.Background(), d); e == nil {
		t.Fatal("replaced film")
	}
}
func TestBotInventory(t *testing.T) {
	key := strings.Repeat("b", 64)
	k, _ := hkdf.Key(sha256.New, []byte(key), nil, "school-bot-sync-v1", 32)
	block, _ := aes.NewCipher(k)
	a, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	data := a.Seal(nil, nonce, []byte(`{"bale":{"token":"SECRET_TOKEN_EXAMPLE","groups":[{"chat_id":"-123","title":"class"}]}}`), nil)
	b := append(nonce, data[len(data)-16:]...)
	b = append(b, data[:len(data)-16]...)
	groups := decodeGroups(key, base64.StdEncoding.EncodeToString(b))
	if len(groups) != 1 {
		t.Fatal("missing group")
	}
	w := httptest.NewRecorder()
	if e := pages.ExecuteTemplate(w, "films.html", response{"Groups": groups, "Items": []response{{"State": "ready", "ID": "abc"}}}); e != nil || strings.Contains(w.Body.String(), "SECRET_TOKEN") || !strings.Contains(w.Body.String(), "class") {
		t.Fatal("template")
	}
	raw, _ := json.Marshal(groups)
	if strings.Contains(string(raw), "SECRET_TOKEN") {
		t.Fatal("credential leak")
	}
	b[0]++
	if len(decodeGroups(key, base64.StdEncoding.EncodeToString(b))) != 0 {
		t.Fatal("invalid tag accepted")
	}
}

func TestFilmControl(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(schema + `INSERT INTO lessons(epoch,recording) VALUES('abc',1)`); e != nil {
		t.Fatal(e)
	}
	p := portal{db: db}
	if p.changeFilm("abc", "stop", false) || !p.changeFilm("abc", "stop", true) || !p.changeFilm("abc", "retry", false) {
		t.Fatal("stop/retry")
	}
	db.Exec(`INSERT INTO films VALUES('abc','ready','accepted')`)
	if p.changeFilm("abc", "stop", true) || p.changeFilm("abc", "unlock", true) {
		t.Fatal("accepted film should remain immutable")
	}
}

// The recording frame must follow the previous format (frame.js): header
// rule, stage for the shared screen/board, fixed bottom gallery for the
// webcams, and a lane per publisher so reconnects never move the framing.
func TestFilmLayout(t *testing.T) {
	seg := func(kind int, start, end int64) segment { return segment{start: start, end: end, kind: kind} }

	// One board and one webcam: the board fills the stage, the webcam takes
	// a fixed 16:9 seat in the bottom gallery.
	l := planFilm([]segment{seg(64, 0, 1000), seg(2, 0, 1000)})
	if len(l.stage) != 1 || len(l.gallery) != 1 {
		t.Fatalf("board+camera layout: stage=%d gallery=%d", len(l.stage), len(l.gallery))
	}
	if got := l.stage[0].cell; got != (filmRect{24, 68, 1232, 452}) {
		t.Fatalf("stage cell = %+v", got)
	}
	g := l.gallery[0].cell
	if g.w != 252 || g.h != 142 || g.x < 36 || g.x+g.w > 36+1054 || g.y < 544 || g.y+g.h > 686 {
		t.Fatalf("webcam tile outside the old gallery box: %+v", g)
	}

	// Shared screen and board: halves, screen lane on the left.
	l2 := planFilm([]segment{seg(64, 0, 1000), seg(4, 100, 900)})
	if len(l2.stage) != 2 {
		t.Fatalf("screen+board stage = %d", len(l2.stage))
	}
	if l2.stage[0].in != 1 {
		t.Fatalf("screen must sit in the left half, got input %d", l2.stage[0].in)
	}
	if got := l2.stage[0].cell; got != (filmRect{24, 68, 610, 630}) {
		t.Fatalf("left half = %+v", got)
	}
	if got := l2.stage[1].cell; got != (filmRect{646, 68, 610, 630}) {
		t.Fatalf("right half = %+v", got)
	}

	// Webcams alone: they become the stage, no gallery shell.
	l3 := planFilm([]segment{seg(2, 0, 1000), seg(2, 0, 1000), seg(2, 0, 1000)})
	if len(l3.stage) != 3 || len(l3.gallery) != 0 {
		t.Fatalf("webcam-only layout: stage=%d gallery=%d", len(l3.stage), len(l3.gallery))
	}

	// A reconnecting publisher reuses its lane: the framing stays put.
	l4 := planFilm([]segment{seg(2, 0, 1000), seg(2, 1200, 2000)})
	if len(l4.stage) != 2 || l4.stage[0].cell != l4.stage[1].cell {
		t.Fatalf("reconnect must reuse the cell: %+v", l4.stage)
	}

	// The chrome carries the header rule, the gallery shell and its divider.
	chrome := strings.Join(filmChrome(l), ",")
	for _, want := range []string{
		"drawbox=x=24:y=55:w=1232:h=1",
		"drawbox=x=24:y=532:w=1232:h=166",
		"drawbox=x=1102:y=546:w=1:h=138",
		"drawbox=x=24:y=68:w=1232:h=452",
	} {
		if !strings.Contains(chrome, want) {
			t.Fatalf("chrome misses %q in %s", want, chrome)
		}
	}
}
