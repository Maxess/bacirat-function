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
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The timeline is cut at every track edge: each slice carries only the
// video tracks that span it completely — audio never occupies a pane, and
// the stretch between two pictures holds nothing at all.
func TestSamePicture(t *testing.T) {
	mk := func(path string, a, b int64) filmSlice {
		return filmSlice{a: a, b: b, tracks: []segment{{path: path, start: 0, end: 2000, kind: 64}}, orig: []int{0}}
	}
	// The same board across an audio edge is one picture: the slices
	// merge and the renderer draws a single colour source and overlay.
	if !samePicture(mk("board.ivf", 0, 1000), mk("board.ivf", 1000, 2000)) {
		t.Fatal("identical picture must merge")
	}
	// A different source is a different picture even in the same seat.
	if samePicture(mk("board.ivf", 0, 1000), mk("other.ivf", 1000, 2000)) {
		t.Fatal("different source must not merge")
	}
	// Board alone versus screen+board: the layout itself changed.
	screen := filmSlice{a: 1000, b: 2000, orig: []int{0, 1}, tracks: []segment{
		{path: "screen.ivf", start: 1000, end: 2000, kind: 4},
		{path: "board.ivf", start: 0, end: 2000, kind: 64},
	}}
	if samePicture(mk("board.ivf", 0, 1000), screen) {
		t.Fatal("different layout must not merge")
	}
}

func TestFilmSplits(t *testing.T) {
	list := []segment{
		{path: "board", start: 0, end: 1000, kind: 64},
		{path: "cam", start: 0, end: 1000, kind: 2},
		{path: "late", start: 2000, end: 3000, kind: 2},
		{path: "mic", start: 0, end: 1000, kind: 1},
	}
	slices := filmSplits(list, 0, 3000)
	if len(slices) != 3 {
		t.Fatalf("slices = %d, want 3", len(slices))
	}
	if slices[0].a != 0 || slices[0].b != 1000 || len(slices[0].tracks) != 2 || slices[0].orig[1] != 1 {
		t.Fatalf("first slice = %+v", slices[0])
	}
	if len(slices[1].tracks) != 0 {
		t.Fatalf("the gap must hold no picture: %+v", slices[1])
	}
	if len(slices[2].tracks) != 1 || slices[2].tracks[0].path != "late" || slices[2].orig[0] != 2 {
		t.Fatalf("late slice = %+v", slices[2])
	}
}

// Staggered pictures re-flow the frame like the live stage: halves while
// both run, an empty frame inside the gap, the late camera alone filling
// the stage after — and the fixed header on every one of those frames.
func TestRenderReflow(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("FFmpeg required")
	}
	d := t.TempDir()
	for _, v := range [][3]string{
		{"color=c=red:size=320x240:rate=12", "libvpx", "1700000001000-1700000000000-64-1.ivf"},
		{"color=c=green:size=320x240:rate=12", "libvpx", "1700000001000-1700000000000-2-2.ivf"},
		{"color=c=blue:size=320x240:rate=12", "libvpx", "1700000003000-1700000002000-2-2.ivf"},
		{"sine=frequency=440", "libopus", "1700000001000-1700000000000-1-3.ogg"},
	} {
		out, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", v[0], "-t", "1", "-c", v[1],
			filepath.Join(d, "track-"+v[2])).CombinedOutput()
		if e != nil {
			t.Fatal(string(out), e)
		}
	}
	if e := render(context.Background(), d, "دبیرستان نمونه", "ریاضی"); e != nil {
		t.Fatal(e)
	}
	film := filepath.Join(d, "film.mp4")
	probe := func(sec string, x, y int) [3]int {
		t.Helper()
		out, err := exec.Command("ffmpeg", "-v", "error", "-i", film, "-ss", sec,
			"-vf", fmt.Sprintf("crop=2:2:%d:%d", x, y), "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-").CombinedOutput()
		if err != nil || len(out) < 3 {
			t.Fatalf("probe t=%s (%d,%d): %v %s", sec, x, y, err, out)
		}
		return [3]int{int(out[0]), int(out[1]), int(out[2])}
	}
	near := func(c [3]int, r, g, b int) bool {
		d := func(a, b int) int {
			if a > b {
				return a - b
			}
			return b - a
		}
		return d(c[0], r) <= 5 && d(c[1], g) <= 5 && d(c[2], b) <= 5
	}
	isBG := func(c [3]int) bool { return near(c, 0x10, 0x1b, 0x30) }
	// Slice one: board + camera as halves, stage frame and videos present.
	if isBG(probe("0.1", 24, 300)) {
		t.Fatal("both pictures: the stage frame is missing")
	}
	if isBG(probe("0.1", 950, 300)) {
		t.Fatal("both pictures: the board video is missing")
	}
	// The gap: no pane may remain — neither video nor frame — while the
	// fixed header stays on.
	if !isBG(probe("1.5", 640, 360)) {
		t.Fatal("gap: a picture appeared where nothing was recorded")
	}
	if !isBG(probe("1.5", 24, 300)) {
		t.Fatal("gap: the empty pane's frame must disappear")
	}
	if isBG(probe("1.5", 60, 25)) {
		t.Fatal("gap: the fixed header must stay in every state")
	}
	// The late camera alone: it takes the whole stage, large.
	if isBG(probe("2.5", 24, 300)) {
		t.Fatal("alone: the stage frame is missing")
	}
	if isBG(probe("2.5", 640, 360)) {
		t.Fatal("alone: the camera must fill the stage")
	}
}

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

	// The segment chrome carries the pane framing and titles — each as a
	// drawtext over its scratch text file. The fixed strip must never be
	// baked into a slice: it is composited separately, over every frame.
	scratch := t.TempDir()
	tx := filmTexts{
		scratch: scratch, fontRegular: "/fonts/regular.ttf", fontBold: "/fonts/bold.ttf",
		school: "دبیرستان نمونه", subject: "ریاضی",
	}
	chrome := strings.Join(filmChrome(l3, tx), ",")
	for _, want := range []string{
		"drawbox=x=24:y=68:w=610:h=630",
		"drawtext=",
		"textfile=" + filepath.Join(scratch, "pane-دوربین دبیر.txt"),
	} {
		if !strings.Contains(chrome, want) {
			t.Fatalf("chrome misses %q in %s", want, chrome)
		}
	}
	if strings.Contains(chrome, "credit.txt") || strings.Contains(chrome, "header.txt") {
		t.Fatalf("the fixed header leaked into a slice's chrome: %s", chrome)
	}
	// The fixed strip: header rule, credit pill and the school line —
	// composited over every frame, in every state of the film.
	head := strings.Join(filmHeader(tx), ",")
	for _, want := range []string{
		"drawbox=x=24:y=55:w=1232:h=1",
		"textfile=" + filepath.Join(scratch, "credit.txt"),
		"textfile=" + filepath.Join(scratch, "header.txt"),
		"boxborderw=8",
		"w-72-text_w",
	} {
		if !strings.Contains(head, want) {
			t.Fatalf("header strip misses %q in %s", want, head)
		}
	}
	if wording, err := os.ReadFile(filepath.Join(scratch, "header.txt")); err != nil || string(wording) != "دبیرستان نمونه · کلاس مجازی · ریاضی" {
		t.Fatalf("header wording = %q, err=%v", wording, err)
	}
	if wording, err := os.ReadFile(filepath.Join(scratch, "credit.txt")); err != nil || string(wording) != "طراحی و توسعه : سید مهدی بیات" {
		t.Fatalf("credit wording = %q, err=%v", wording, err)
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


func TestFilmEncoderCommandLowPriority(t *testing.T) {
	look := func(name string) (string, error) {
		switch name {
		case "nice":
			return "/usr/bin/nice", nil
		case "ionice":
			return "/usr/bin/ionice", nil
		default:
			return "", exec.ErrNotFound
		}
	}
	cmd := filmEncoderCommand(context.Background(), []string{"-threads:v", "1"}, look)
	want := "/usr/bin/nice -n 12 /usr/bin/ionice -c 3 ffmpeg -threads:v 1"
	if got := strings.Join(cmd.Args, " "); got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
	look = func(name string) (string, error) {
		if name == "nice" {
			return "/usr/bin/nice", nil
		}
		return "", exec.ErrNotFound
	}
	cmd = filmEncoderCommand(context.Background(), []string{"-version"}, look)
	if got := strings.Join(cmd.Args, " "); got != "/usr/bin/nice -n 12 ffmpeg -version" {
		t.Fatalf("nice-only fallback = %q", got)
	}
}


func TestFilmQueueWaitsForOpenLessons(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(schema +
		`INSERT INTO lessons(epoch,recording,closed,deadline,started,closed_at)
		 VALUES('aaaaaaaaaaaaaaaaaaaaaaaa',1,1,1,1,1);
		 INSERT INTO lessons(epoch,recording,closed,deadline,started,closed_at)
		 VALUES('bbbbbbbbbbbbbbbbbbbbbbbb',0,0,9999999999,2,NULL);`); err != nil {
		t.Fatal(err)
	}
	p := portal{db: db}
	p.encodeNext(context.Background())
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM films`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("film encoding started while an open lesson remains: %d jobs", n)
	}
}
