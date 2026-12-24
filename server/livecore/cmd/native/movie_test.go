package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// Phase-3 render pre-validation: structurally invalid media must fail
// tracks() before any FFmpeg process starts; a healthy segment passes.
func TestTracksPreValidation(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UnixMilli()
	bad := fmt.Sprintf("track-%013d-%013d-4-41111111.ivf", now+5000, now)
	// Larger than the ≤32-byte header-only guard so it reaches validation.
	if err := os.WriteFile(filepath.Join(dir, bad), []byte("not a container, but long enough to pass the header-size guard"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := tracks(dir); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("expected corrupt-segment error, got %v", err)
	}
	if err := os.Remove(filepath.Join(dir, bad)); err != nil {
		t.Fatal(err)
	}
	good := fmt.Sprintf("track-%013d-%013d-4-51111111.ivf", now+5000, now)
	if err := writeMinimalIVF(filepath.Join(dir, good)); err != nil {
		t.Fatal(err)
	}
	list, first, last, err := tracks(dir)
	if err != nil || len(list) != 1 || first != now || last != now+5000 {
		t.Fatalf("tracks = %v %d %d %v", list, first, last, err)
	}
}

// The post-recordDelay encoder must use the machine's automatic parallelism,
// not the old nice/one-thread invocation. A fake FFmpeg records the real argv
// and creates the output that render() links into the movie directory.
func TestRenderUsesAutomaticFFmpegParallelism(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UnixMilli()
	name := fmt.Sprintf("track-%013d-%013d-4-61111111.ivf", now+5000, now)
	if err := writeMinimalIVF(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	argsPath := filepath.Join(t.TempDir(), "ffmpeg-args")
	callsPath := filepath.Join(t.TempDir(), "ffmpeg-calls")
	niceMarker := filepath.Join(t.TempDir(), "nice-called")
	script := `#!/bin/sh
printf 'called\n' >> "$FFMPEG_CALLS"
printf '%s\n' "$@" > "$FFMPEG_ARGS"
for last do :; done
printf 'fake mp4' > "$last"
`
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	nice := "#!/bin/sh\nprintf called > \"$NICE_MARKER\"\nexit 99\n"
	if err := os.WriteFile(filepath.Join(bin, "nice"), []byte(nice), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FFMPEG_ARGS", argsPath)
	t.Setenv("FFMPEG_CALLS", callsPath)
	t.Setenv("NICE_MARKER", niceMarker)
	if err := render(context.Background(), dir, "school", "subject"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	value := func(flag string) string {
		for i, arg := range args[:len(args)-1] {
			if arg == flag {
				return args[i+1]
			}
		}
		return ""
	}
	if value("-filter_complex_threads") != "0" || value("-threads") != "0" {
		t.Fatalf("FFmpeg threading was not automatic: %v", args)
	}
	if value("-preset") != "superfast" {
		t.Fatalf("fast pre-split encoder preset changed: %v", args)
	}
	calls, err := os.ReadFile(callsPath)
	if err != nil || strings.Count(string(calls), "called\n") != 1 {
		t.Fatalf("healthy FFmpeg calls = %q, err=%v; want exactly one", calls, err)
	}
	if _, err := os.Stat(niceMarker); !os.IsNotExist(err) {
		t.Fatal("render invoked nice")
	}
	if _, err := os.Stat(filepath.Join(dir, "film.mp4")); err != nil {
		t.Fatal(err)
	}
}

func TestRenderRetriesResourceFailureWithBoundedThreads(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UnixMilli()
	name := fmt.Sprintf("track-%013d-%013d-4-62111111.ivf", now+5000, now)
	if err := writeMinimalIVF(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	argsDir := t.TempDir()
	countPath := filepath.Join(t.TempDir(), "count")
	script := `#!/bin/sh
count=0
if [ -f "$FFMPEG_COUNT" ]; then
  count=$(cat "$FFMPEG_COUNT")
fi
count=$((count + 1))
printf '%s\n' "$count" > "$FFMPEG_COUNT"
printf '%s\n' "$@" > "$FFMPEG_ARGS_DIR/args-$count"
for last do :; done
if [ "$count" -eq 1 ]; then
  printf 'partial' > "$last"
  printf '%s\n' \
    '[auto_scale_25 @ 0x1] Failed to configure output pad on auto_scale_25' \
    '[fc#0 @ 0x1] Error reinitializing filters!' \
    'Failed to inject frame into filter network: Resource temporarily unavailable' \
    'Assertion 0 failed at src/fftools/ffmpeg_filter.c:2472' >&2
  exit 1
fi
if [ -e "$last" ]; then
  printf 'partial output was not removed\n' >&2
  exit 90
fi
printf 'fake mp4' > "$last"
`
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FFMPEG_COUNT", countPath)
	t.Setenv("FFMPEG_ARGS_DIR", argsDir)
	if err := render(context.Background(), dir, "school", "subject"); err != nil {
		t.Fatal(err)
	}
	count, err := os.ReadFile(countPath)
	if err != nil || strings.TrimSpace(string(count)) != "2" {
		t.Fatalf("FFmpeg invocations = %q, err=%v; want 2", count, err)
	}
	value := func(args []string, flag string) string {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == flag {
				return args[i+1]
			}
		}
		return ""
	}
	for i, want := range []string{"0", "1"} {
		raw, err := os.ReadFile(filepath.Join(argsDir, fmt.Sprintf("args-%d", i+1)))
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if got := value(args, "-filter_complex_threads"); got != want {
			t.Fatalf("attempt %d filter threads = %q, want %q", i+1, got, want)
		}
		if got := value(args, "-threads"); got != want {
			t.Fatalf("attempt %d encoder threads = %q, want %q", i+1, got, want)
		}
	}
	film, err := os.ReadFile(filepath.Join(dir, "film.mp4"))
	if err != nil || string(film) != "fake mp4" {
		t.Fatalf("fallback film = %q, err=%v", film, err)
	}
}

func TestRunRenderDoesNotRetryUnrelatedFFmpegError(t *testing.T) {
	bin := t.TempDir()
	countPath := filepath.Join(t.TempDir(), "count")
	script := `#!/bin/sh
printf 'called\n' >> "$FFMPEG_COUNT"
printf 'invalid input\n' >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FFMPEG_COUNT", countPath)
	tmp := filepath.Join(t.TempDir(), "film.mp4")
	err := runRender(context.Background(), []string{"-filter_complex_threads", "0", "-threads", "0", tmp}, tmp)
	if err == nil {
		t.Fatal("unrelated FFmpeg error unexpectedly succeeded")
	}
	raw, readErr := os.ReadFile(countPath)
	if readErr != nil || strings.Count(string(raw), "called\n") != 1 {
		t.Fatalf("FFmpeg was retried for an unrelated error: %q, err=%v", raw, readErr)
	}
}

func TestRunRenderRetriesResourceFailureOnlyOnce(t *testing.T) {
	bin := t.TempDir()
	countPath := filepath.Join(t.TempDir(), "count")
	script := `#!/bin/sh
printf 'called\n' >> "$FFMPEG_COUNT"
for last do :; done
printf 'partial' > "$last"
printf '%s\n' \
  '[auto_scale_25 @ 0x1] Failed to configure output pad on auto_scale_25' \
  '[fc#0 @ 0x1] Error reinitializing filters!' \
  'Failed to inject frame into filter network: Resource temporarily unavailable' >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FFMPEG_COUNT", countPath)
	tmp := filepath.Join(t.TempDir(), "film.mp4")
	err := runRender(context.Background(), []string{"-filter_complex_threads", "0", "-threads", "0", tmp}, tmp)
	if err == nil {
		t.Fatal("persistent resource error unexpectedly succeeded")
	}
	raw, readErr := os.ReadFile(countPath)
	if readErr != nil || strings.Count(string(raw), "called\n") != 2 {
		t.Fatalf("FFmpeg calls = %q, err=%v; want exactly two", raw, readErr)
	}
}

func TestRunRenderCancellationDoesNotRetry(t *testing.T) {
	bin := t.TempDir()
	countPath := filepath.Join(t.TempDir(), "count")
	script := `#!/bin/sh
printf 'called\n' >> "$FFMPEG_COUNT"
exec sleep 60
`
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FFMPEG_COUNT", countPath)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmp := filepath.Join(t.TempDir(), "film.mp4")
	done := make(chan error, 1)
	go func() {
		done <- runRender(ctx, []string{tmp}, tmp)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(countPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("FFmpeg did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled render returned success")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("render ignored context cancellation")
	}
	raw, err := os.ReadFile(countPath)
	if err != nil || strings.Count(string(raw), "called\n") != 1 {
		t.Fatalf("cancelled render made %q; want one FFmpeg call", raw)
	}
}

func TestFFmpegResourceFailureSignature(t *testing.T) {
	observed := "[auto_scale_25] Failed to configure output pad\n" +
		"Failed to inject frame into filter network: Resource temporarily unavailable"
	if !isFFmpegResourceFailure(observed) {
		t.Fatal("observed auto_scale resource failure was not recognized")
	}
	for _, stderr := range []string{
		"Failed to inject frame into filter network: Resource temporarily unavailable",
		"[auto_scale_25] Failed to configure output pad: Invalid argument",
	} {
		if isFFmpegResourceFailure(stderr) {
			t.Fatalf("unrelated error matched retry signature: %q", stderr)
		}
	}
}

func writeMinimalIVF(path string) error {
	hdr := make([]byte, 32)
	copy(hdr[0:4], "DKIF")
	binary.LittleEndian.PutUint16(hdr[6:8], 32)
	binary.LittleEndian.PutUint16(hdr[10:12], 640)
	binary.LittleEndian.PutUint16(hdr[12:14], 360)
	fh := make([]byte, 12)
	binary.LittleEndian.PutUint32(fh[0:4], 10)
	binary.LittleEndian.PutUint64(fh[4:12], 90000) // 1s of media @90k
	return os.WriteFile(path, append(append(hdr, fh...), make([]byte, 10)...), 0o600)
}
