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
	"os"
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
	if e := render(context.Background(), d, "", ""); e != nil {
		t.Fatal(e)
	}
	out, e := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", filepath.Join(d, "film.mp4"), "-map", "0:v", "-map", "0:a", "-f", "null", "-").CombinedOutput()
	if e != nil {
		t.Fatal(string(out), e)
	}
	if e = render(context.Background(), d, "", ""); e == nil {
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

// The recording frame must follow the previous format (frame.js): the
// presentation rules (board/screen alone large, screen+board halves with
// the screen left, the teacher-like camera beside the board or large
// alone), the fixed bottom gallery for the other webcams, the wording
// (credit, school · brand · subject, pane titles, gallery labels), and a
// lane per publisher so reconnects never move the framing.
func TestFilmLayout(t *testing.T) {
	seg := func(kind int, start, end int64) segment { return segment{start: start, end: end, kind: kind} }

	// Board alone: it fills the stage, nothing else is drawn.
	l := planFilm([]segment{seg(64, 0, 1000)})
	if len(l.stage) != 1 || len(l.gallery) != 0 {
		t.Fatalf("board-only layout: stage=%d gallery=%d", len(l.stage), len(l.gallery))
	}
	if got := l.stage[0].cell; got != (filmRect{24, 68, 1232, 630}) {
		t.Fatalf("board cell = %+v", got)
	}
	if l.stage[0].label != "تختهٔ کلاس" {
		t.Fatalf("board label = %q", l.stage[0].label)
	}

	// Shared screen + board: halves, screen left, board right.
	l2 := planFilm([]segment{seg(64, 0, 1000), seg(4, 100, 900)})
	if len(l2.stage) != 2 || len(l2.gallery) != 0 {
		t.Fatalf("screen+board layout: stage=%d gallery=%d", len(l2.stage), len(l2.gallery))
	}
	if l2.stage[0].in != 1 || l2.stage[0].label != "صفحهٔ مشترک" {
		t.Fatalf("screen must sit left with its title, got in=%d label=%q", l2.stage[0].in, l2.stage[0].label)
	}
	if got := l2.stage[0].cell; got != (filmRect{24, 68, 610, 630}) {
		t.Fatalf("left half = %+v", got)
	}
	if got := l2.stage[1].cell; got != (filmRect{646, 68, 610, 630}) {
		t.Fatalf("right half = %+v", got)
	}

	// Teacher-like camera (spans the lesson) + board: halves, camera left.
	l3 := planFilm([]segment{seg(64, 0, 1000), seg(2, 0, 1000)})
	if len(l3.stage) != 2 || len(l3.gallery) != 0 {
		t.Fatalf("camera+board layout: stage=%d gallery=%d", len(l3.stage), len(l3.gallery))
	}
	if l3.stage[0].in != 1 || l3.stage[0].label != "دوربین دبیر" {
		t.Fatalf("camera must sit left with its title, got in=%d label=%q", l3.stage[0].in, l3.stage[0].label)
	}

	// A late student camera keeps its gallery seat beside the halves.
	l4 := planFilm([]segment{seg(64, 0, 1000), seg(2, 0, 1000), seg(2, 400, 700)})
	if len(l4.stage) != 2 || len(l4.gallery) != 1 {
		t.Fatalf("halves+gallery layout: stage=%d gallery=%d", len(l4.stage), len(l4.gallery))
	}
	if got := l4.stage[0].cell; got.h != 452 {
		t.Fatalf("stage must leave the gallery gap, cell = %+v", got)
	}
	g := l4.gallery[0].cell
	if g.w != 252 || g.h != 142 || g.x < 36 || g.x+g.w > 36+1054 || g.y < 544 || g.y+g.h > 686 {
		t.Fatalf("webcam tile outside the old gallery box: %+v", g)
	}

	// Cameras only: the spanning one goes large, the rest to the gallery.
	l5 := planFilm([]segment{seg(2, 0, 1000), seg(2, 100, 300), seg(2, 500, 700)})
	if len(l5.stage) != 1 || len(l5.gallery) != 2 || l5.stage[0].label != "دوربین دبیر" {
		t.Fatalf("teacher-cam layout: stage=%d gallery=%d label=%q", len(l5.stage), len(l5.gallery), l5.stage[0].label)
	}
	if got := l5.stage[0].cell; got != (filmRect{24, 68, 1232, 452}) {
		t.Fatalf("large camera cell = %+v", got)
	}

	// No camera spans the lesson: every camera grids on the stage.
	l6 := planFilm([]segment{seg(2, 0, 300), seg(2, 400, 700), seg(2, 800, 1000)})
	if len(l6.stage) != 3 || len(l6.gallery) != 0 {
		t.Fatalf("camera grid layout: stage=%d gallery=%d", len(l6.stage), len(l6.gallery))
	}
	for _, p := range l6.stage {
		if p.title || p.cell.x < 24 || p.cell.x+p.cell.w > 1256 || p.cell.y < 68 || p.cell.y+p.cell.h > 698 {
			t.Fatalf("grid tile outside the stage: %+v", p.cell)
		}
	}

	// A reconnecting publisher reuses its lane: the framing stays put.
	l7 := planFilm([]segment{seg(2, 0, 300), seg(2, 400, 1000)})
	if len(l7.stage) != 2 || l7.stage[0].cell != l7.stage[1].cell {
		t.Fatalf("reconnect must reuse the cell: %+v", l7.stage)
	}

	// The chrome carries the old wording: credit pill, header line and
	// pane titles — each as a drawtext over its scratch text file.
	scratch := t.TempDir()
	chrome := strings.Join(filmChrome(l3, filmTexts{
		scratch: scratch, fontRegular: "/fonts/regular.ttf", fontBold: "/fonts/bold.ttf",
		school: "دبیرستان نمونه", subject: "ریاضی",
	}), ",")
	for _, want := range []string{
		"drawbox=x=24:y=55:w=1232:h=1",
		"drawbox=x=24:y=68:w=610:h=630",
		"drawtext=",
		"textfile=" + filepath.Join(scratch, "credit.txt"),
		"textfile=" + filepath.Join(scratch, "header.txt"),
		"textfile=" + filepath.Join(scratch, "pane-دوربین دبیر.txt"),
		"boxborderw=8",
		"w-72-text_w",
	} {
		if !strings.Contains(chrome, want) {
			t.Fatalf("chrome misses %q in %s", want, chrome)
		}
	}
	if head, err := os.ReadFile(filepath.Join(scratch, "header.txt")); err != nil || string(head) != "دبیرستان نمونه · کلاس مجازی · ریاضی" {
		t.Fatalf("header wording = %q, err=%v", head, err)
	}
	// Gallery wording only appears with a gallery.
	lg := strings.Join(filmChrome(l4, filmTexts{scratch: t.TempDir(), fontBold: "/fonts/bold.ttf", fontRegular: "/fonts/regular.ttf"}), ",")
	for _, want := range []string{
		"drawbox=x=24:y=532:w=1232:h=166",
		"drawbox=x=1102:y=546:w=1:h=138",
		"gallery-title.txt",
		"gallery-sub.txt",
	} {
		if !strings.Contains(lg, want) {
			t.Fatalf("gallery chrome misses %q", want)
		}
	}
}
