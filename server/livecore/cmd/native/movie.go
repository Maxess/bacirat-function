package main

import (
	"baci/livecore"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var epochPattern = regexp.MustCompile(`^[a-f0-9]{24}$`)
var trackPattern = regexp.MustCompile(`^track-([0-9]{13})-([0-9]{13})-(1|2|4|16|64)-[0-9]+\.(ogg|ivf)$`)

type segment struct {
	path       string
	start, end int64
	kind       int
}

func tracks(dir string) ([]segment, int64, int64, error) {
	files, e := os.ReadDir(dir)
	if e != nil {
		return nil, 0, 0, e
	}
	var list []segment
	var first, last int64
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".part") {
			return nil, 0, 0, errors.New("busy")
		}
		m := trackPattern.FindStringSubmatch(f.Name())
		if m == nil {
			continue
		}
		st, err := f.Info()
		if err != nil || !st.Mode().IsRegular() {
			return nil, 0, 0, errors.New("invalid track")
		}
		end, _ := strconv.ParseInt(m[1], 10, 64)
		start, _ := strconv.ParseInt(m[2], 10, 64)
		kind, _ := strconv.Atoi(m[3])
		if end < start || (m[4] == "ogg") != (kind == 1 || kind == 16) {
			return nil, 0, 0, errors.New("invalid clock")
		}
		if end == start || m[4] == "ivf" && st.Size() <= 32 {
			continue
		}
		if first == 0 || start < first {
			first = start
		}
		last = max(last, end)
		list = append(list, segment{filepath.Join(dir, f.Name()), start, end, kind})
	}
	if len(list) == 0 || len(list) > 48 || last-first > 10800000 {
		return nil, 0, 0, errors.New("unsupported timeline")
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].start < list[j].start })
	// Render pre-validation: no FFmpeg process may start on a structurally
	// invalid segment, and any segment the manifest recorded with a hash
	// must still match byte-for-byte. Failures reach films.last_error
	// through the existing encodeNext path — the film is never silently
	// composed of corrupt or unrelated parts.
	if e := validateTracks(dir, list); e != nil {
		return nil, 0, 0, e
	}
	return list, first, last, nil
}

// validateTracks is the render gate: container structure for every input,
// size match for every hashed close event in the session manifest.
func validateTracks(dir string, list []segment) error {
	manifest := livecore.ManifestCloseBytes(dir)
	for _, s := range list {
		if e := livecore.ValidateSegment(s.path, strings.HasSuffix(s.path, ".ogg")); e != nil {
			return fmt.Errorf("corrupt segment %s: %w", filepath.Base(s.path), e)
		}
		if want, ok := manifest[filepath.Base(s.path)]; ok {
			st, err := os.Stat(s.path)
			if err != nil || st.Size() != want {
				return fmt.Errorf("segment changed after close: %s", filepath.Base(s.path))
			}
		}
	}
	return nil
}

// The archival frame mirrors the previous Chromium recorder
// (server/recorder/frame.js): a header rule and logo mark, a presentation
// stage for the shared screen/board, and a fixed bottom gallery for the
// webcams. Every publisher keeps one lane, so the framing never jumps when
// someone reconnects. Geometry is the old format's, at 1280x720.
const (
	filmW, filmH      = 1280, 720
	filmMargin        = 24
	filmGap           = 12
	filmTop           = 68
	filmFooter        = 22
	filmGalleryH      = 166
	filmGalleryLabelW = 154
)

type filmRect struct{ x, y, w, h int }

type filmPane struct {
	in    int // ffmpeg input index
	cell  filmRect
	matte filmRect // region the video is fitted into
	title bool     // stage chrome carries the title rule above the matte
	label string   // pane title text drawn above the matte
}

type filmLayout struct {
	stage   []filmPane // shared screens and boards — or the webcams when no content
	gallery []filmPane // bottom webcam strip, only beside stage content
}

// planFilm classifies the recorded tracks into the old format's regions,
// following frame.js's presentation rules: a board or shared screen alone
// fills the stage, the two sit as halves (screen left, board right), the
// teacher-like camera joins the board as halves or fills the stage alone,
// and every remaining webcam keeps a fixed seat in the bottom gallery.
// Without role metadata the archive reads "teacher-like" as the camera
// covering nearly the whole lesson — student cams come and go.
func planFilm(list []segment) filmLayout {
	var screenIdx, boardIdx, camIdx []int
	var first, last int64
	for i, t := range list {
		if i == 0 || t.start < first {
			first = t.start
		}
		last = max(last, t.end)
		switch t.kind {
		case 4: // Screen
			screenIdx = append(screenIdx, i)
		case 64: // ArchiveBoard
			boardIdx = append(boardIdx, i)
		case 2: // Camera
			camIdx = append(camIdx, i)
		}
	}
	var l filmLayout
	if len(screenIdx) == 0 && len(boardIdx) == 0 && len(camIdx) == 0 {
		return l
	}
	primaryCam := -1
	if span := last - first; span > 0 {
		bestCov := int64(-1)
		for _, i := range camIdx {
			cov := min(list[i].end, last) - max(list[i].start, first)
			if cov*10 >= span*7 && cov > bestCov {
				bestCov, primaryCam = cov, i
			}
		}
	}
	stageSet := map[int]bool{}
	switch {
	case len(screenIdx) == 0 && len(boardIdx) == 0:
		// Cameras only: the teacher-like one goes large, the rest to the
		// gallery; with no candidate every camera grids on the stage.
		if primaryCam >= 0 {
			stageSet[primaryCam] = true
		} else {
			for _, i := range camIdx {
				stageSet[i] = true
			}
		}
	case len(screenIdx) == 0 && primaryCam >= 0:
		// Camera + board, no shared screen: halves, camera left.
		stageSet[primaryCam] = true
		fallthrough
	default:
		for _, i := range screenIdx {
			stageSet[i] = true
		}
		for _, i := range boardIdx {
			stageSet[i] = true
		}
	}
	var stageIdx, galleryIdx []int
	for i := range list {
		if stageSet[i] {
			stageIdx = append(stageIdx, i)
		}
	}
	for _, i := range camIdx {
		if !stageSet[i] {
			galleryIdx = append(galleryIdx, i)
		}
	}
	stage := filmRect{filmMargin, filmTop, filmW - 2*filmMargin, filmH - filmFooter - filmTop}
	if len(galleryIdx) > 0 {
		stage.h = filmH - filmFooter - filmGalleryH - filmGap - filmTop
	}
	if len(stageIdx) > 0 {
		laneOf, n := filmLanes(stageIdx, list)
		cells := stageCells(stage, n)
		title := true
		if len(screenIdx) == 0 && len(boardIdx) == 0 && primaryCam < 0 {
			// The camera grid keeps tile chrome, like the gallery.
			cells, title = cameraCells(stage, n), false
		}
		l.stage = filmPanes(stageIdx, laneOf, stageLaneOrder(stageIdx, laneOf, n, list), cells, title, list)
	}
	if len(galleryIdx) > 0 {
		gal := filmRect{filmMargin + 12, filmH - filmFooter - filmGalleryH + 12, filmW - 2*filmMargin - 178, filmGalleryH - 24}
		laneOf, n := filmLanes(galleryIdx, list)
		l.gallery = filmPanes(galleryIdx, laneOf, laneSeq(n), cameraCells(gal, n), false, list)
	}
	return l
}

// paneLabel is the old frame's title for each source kind.
func paneLabel(kind int) string {
	switch kind {
	case 4:
		return "صفحهٔ مشترک"
	case 2:
		return "دوربین دبیر"
	default:
		return "تختهٔ کلاس"
	}
}

// filmSlice is one stretch of the lesson between track edges, with the
// video tracks that span it completely (orig holds their input indexes).
type filmSlice struct {
	a, b   int64
	tracks []segment
	orig   []int
}

// filmSplits cuts [start,end] at every track edge. The renderer plans one
// layout per slice: a picture that starts or ends re-flows the frame the
// way the live stage does, a slice with no video draws no pane at all, and
// the fixed header stays composited over every slice.
func filmSplits(list []segment, start, end int64) []filmSlice {
	edges := []int64{start, end}
	for _, t := range list {
		edges = append(edges, t.start, t.end)
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i] < edges[j] })
	var out []filmSlice
	for i := 0; i+1 < len(edges); i++ {
		if edges[i] == edges[i+1] {
			continue
		}
		s := filmSlice{a: edges[i], b: edges[i+1]}
		for j, t := range list {
			if t.start <= s.a && t.end >= s.b && t.kind != 1 && t.kind != 16 {
				s.tracks = append(s.tracks, t)
				s.orig = append(s.orig, j)
			}
		}
		out = append(out, s)
	}
	return out
}

// filmLanes gives each track the first lane whose previous occupant ended
// before it starts — the renderer's original reconnect-reuse rule, now per
// region so the stage and the gallery size themselves independently.
func filmLanes(idxs []int, list []segment) (map[int]int, int) {
	laneOf := map[int]int{}
	var ends []int64
	for _, i := range idxs {
		lane := 0
		for lane < len(ends) && ends[lane] > list[i].start {
			lane++
		}
		if lane == len(ends) {
			ends = append(ends, 0)
		}
		ends[lane] = list[i].end
		laneOf[i] = lane
	}
	return laneOf, len(ends)
}

func laneSeq(n int) []int {
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	return order
}

// stageLaneOrder places lanes like the old format's halves: shared screens
// leftmost, then the teacher-like camera, then boards; start order breaks
// ties inside each group.
func stageLaneOrder(idxs []int, laneOf map[int]int, n int, list []segment) []int {
	prio := map[int]int{4: 0, 2: 1, 64: 2}
	lanePrio := map[int]int{}
	for _, i := range idxs {
		p, ok := lanePrio[laneOf[i]]
		if !ok || prio[list[i].kind] < p {
			lanePrio[laneOf[i]] = prio[list[i].kind]
		}
	}
	order := laneSeq(n)
	sort.SliceStable(order, func(a, b int) bool {
		la, lb := order[a], order[b]
		if lanePrio[la] != lanePrio[lb] {
			return lanePrio[la] < lanePrio[lb]
		}
		return la < lb
	})
	return order
}

// filmPanes places every track of every lane into that lane's cell; tracks
// sharing a lane share the cell but keep their own enable window.
func filmPanes(idxs []int, laneOf map[int]int, order []int, cells []filmRect, title bool, list []segment) []filmPane {
	var out []filmPane
	for pos, lane := range order {
		if pos >= len(cells) {
			break
		}
		for _, i := range idxs {
			if laneOf[i] != lane {
				continue
			}
			cell := cells[pos]
			matte := cell
			label := ""
			if title {
				matte = filmRect{cell.x + 10, cell.y + 46, max(1, cell.w-20), max(1, cell.h-56)}
				label = paneLabel(list[i].kind)
			}
			out = append(out, filmPane{in: i, cell: cell, matte: matte, title: title, label: label})
		}
	}
	return out
}

// stageCells: one pane fills the stage, two split it into halves (primary
// left, board right — the old companion rule), more fall to a square grid.
func stageCells(area filmRect, n int) []filmRect {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []filmRect{area}
	}
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	rows := (n + cols - 1) / cols
	cw := (area.w - filmGap*(cols-1)) / cols
	ch := (area.h - filmGap*(rows-1)) / rows
	cells := make([]filmRect, 0, n)
	for r := 0; r < rows && len(cells) < n; r++ {
		for c := 0; c < cols && len(cells) < n; c++ {
			cells = append(cells, filmRect{area.x + c*(cw+filmGap), area.y + r*(ch+filmGap), cw, ch})
		}
	}
	return cells
}

// cameraCells is the old cameraGrid: 16:9 tiles that fit the area with the
// fewest rows, centered per row and ordered right-to-left like the room.
func cameraCells(area filmRect, n int) []filmRect {
	if n <= 0 {
		return nil
	}
	spacing := 10
	if n > 12 {
		spacing = 5
	}
	cols, rows, th := 1, n, 0
	for c := 1; c <= n; c++ {
		r := (n + c - 1) / c
		hF := float64(area.h-spacing*(r-1)) / float64(r)
		wF := float64(area.w-spacing*(c-1)) / float64(c) * 9 / 16
		if h := int(math.Min(hF, wF)); h > th {
			th, cols, rows = h, c, r
		}
	}
	if th < 1 {
		th = 1
	}
	tw := th * 16 / 9
	startY := area.y + (area.h-rows*th-(rows-1)*spacing)/2
	cells := make([]filmRect, 0, n)
	for i := 0; i < n; i++ {
		row := i / cols
		count := min(cols, n-row*cols)
		rowW := count*tw + (count-1)*spacing
		x := area.x + (area.w+rowW)/2 - tw - (i%cols)*(tw+spacing)
		cells = append(cells, filmRect{x, startY + row*(th+spacing), tw, th})
	}
	return cells
}

func filmBox(r filmRect, color string, fill bool) string {
	if fill {
		return fmt.Sprintf("drawbox=x=%d:y=%d:w=%d:h=%d:color=%s:t=fill", r.x, r.y, r.w, r.h, color)
	}
	return fmt.Sprintf("drawbox=x=%d:y=%d:w=%d:h=%d:color=%s:t=2", r.x, r.y, r.w, r.h, color)
}

// filmTexts carries the old frame's wording into drawtext: fonts and a
// scratch directory for text files (empty = chrome without wording).
type filmTexts struct {
	scratch     string
	fontRegular string
	fontBold    string
	school      string
	subject     string
}

// filmChrome draws the old format's static chrome: header rule, logo mark
// and wording (credit pill, school · brand · subject), stage panes with
// title, rule and matte, the gallery shell with its «وب‌کم‌ها» labels, and
// one fixed tile per lane (empty lanes keep their seat).
// filmWrite parks a drawtext string in a scratch file so no quoting ever
// reaches the filter graph; the same content reuses the same file.
func filmWrite(tx filmTexts, name, content string) string {
	if tx.scratch == "" || content == "" {
		return ""
	}
	path := filepath.Join(tx.scratch, name+".txt")
	if os.WriteFile(path, []byte(content), 0o600) != nil {
		return ""
	}
	return path
}

func filmDraw(font, file, x string, y, size int, color string, extra ...string) string {
	if font == "" || file == "" {
		return ""
	}
	args := []string{fmt.Sprintf("fontfile=%s", font), fmt.Sprintf("textfile=%s", file),
		fmt.Sprintf("x=%s", x), fmt.Sprintf("y=%d", y), fmt.Sprintf("fontsize=%d", size),
		fmt.Sprintf("fontcolor=%s", color)}
	args = append(args, extra...)
	return "drawtext=" + strings.Join(args, ":")
}

// filmHeader is the fixed top strip — rule, logo mark, the school line and
// the credit. The renderer lays it over every frame of the film, in every
// state, so the fixed texts never disappear.
func filmHeader(tx filmTexts) []string {
	boxes := []string{
		filmBox(filmRect{filmMargin, 55, filmW - 2*filmMargin, 1}, "0x304460", true),
		filmBox(filmRect{filmW - filmMargin - 34, 12, 34, 34}, "0x1d4a53", true),
		filmBox(filmRect{filmW - filmMargin - 26, 20, 18, 12}, "0x7defd9", true),
		filmBox(filmRect{filmW - filmMargin - 22, 24, 10, 1}, "0x1d4a53", true),
		filmBox(filmRect{filmW - filmMargin - 22, 27, 6, 1}, "0x1d4a53", true),
	}
	if s := filmDraw(tx.fontRegular, filmWrite(tx, "credit", "طراحی و توسعه : سید مهدی بیات"), "24", 13, 16, "0xbfe4ff",
		"box=1", "boxcolor=0x1f3450", "boxborderw=8"); s != "" {
		boxes = append(boxes, s)
	}
	head := []string{}
	for _, part := range []string{tx.school, "کلاس مجازی", tx.subject} {
		if part != "" {
			head = append(head, part)
		}
	}
	if s := filmDraw(tx.fontBold, filmWrite(tx, "header", strings.Join(head, " · ")), "w-72-text_w", 18, 22, "0xf2f7ff"); s != "" {
		boxes = append(boxes, s)
	}
	return boxes
}

// filmChrome draws one segment's stage and gallery framing: pane boxes,
// title rules and the bottom strip. It never touches the fixed header —
// that lives in filmHeader and is composited last.
func filmChrome(l filmLayout, tx filmTexts) []string {
	boxes := []string{}
	if len(l.gallery) > 0 {
		gal := filmRect{filmMargin, filmH - filmFooter - filmGalleryH, filmW - 2*filmMargin, filmGalleryH}
		boxes = append(boxes, filmBox(gal, "0x141f35", true), filmBox(gal, "0x2d4060", false),
			filmBox(filmRect{filmW - filmMargin - filmGalleryLabelW, gal.y + 14, 1, filmGalleryH - 28}, "0x2d4060", true))
	}
	seen := map[filmRect]bool{}
	for _, p := range l.stage {
		if !p.title || seen[p.cell] {
			continue
		}
		seen[p.cell] = true
		boxes = append(boxes,
			filmBox(p.cell, "0x17243a", true),
			filmBox(p.cell, "0x2d4060", false),
			filmBox(filmRect{p.cell.x + 12, p.cell.y + 37, max(1, p.cell.w-24), 1}, "0x2b3c58", true),
			filmBox(p.matte, "0x0b1527", true))
	}
	for _, p := range append(append([]filmPane{}, l.stage...), l.gallery...) {
		if p.title || seen[p.cell] {
			continue
		}
		seen[p.cell] = true
		boxes = append(boxes, filmBox(p.cell, "0x0b1527", true), filmBox(p.cell, "0x314563", false))
	}
	// Wording: everything frame.js wrote in text, as drawtext over the
	// chrome. Each string lives in a scratch file so no quoting reaches
	// the filter graph, and text_w right-aligns RTL like the canvas did.
	seen = map[filmRect]bool{}
	for _, p := range l.stage {
		if !p.title || p.label == "" || seen[p.cell] {
			continue
		}
		seen[p.cell] = true
		boxes = append(boxes, filmBox(filmRect{p.cell.x + p.cell.w - 20, p.cell.y + 16, 7, 7}, "0x66e1ca", true))
		if s := filmDraw(tx.fontBold, filmWrite(tx, "pane-"+p.label, p.label),
			fmt.Sprintf("%d-text_w", p.cell.x+p.cell.w-32), p.cell.y+10, 17, "0xe6efff"); s != "" {
			boxes = append(boxes, s)
		}
	}
	if len(l.gallery) > 0 {
		galleryY := filmH - filmFooter - filmGalleryH
		boxes = append(boxes, filmBox(filmRect{filmW - filmMargin - 27, galleryY + 27, 7, 7}, "0xa99cf8", true))
		if s := filmDraw(tx.fontBold, filmWrite(tx, "gallery-title", "وب‌کم‌ها"), "w-62-text_w", galleryY+22, 17, "0xe6efff"); s != "" {
			boxes = append(boxes, s)
		}
		if s := filmDraw(tx.fontRegular, filmWrite(tx, "gallery-sub", "نمای کلاس"), "w-48-text_w", galleryY+51, 14, "0xa5b7d1"); s != "" {
			boxes = append(boxes, s)
		}
	}
	return boxes
}

// filmFonts unpacks the embedded Persian fonts next to the encode so
// drawtext can shape the old frame's wording.
func filmFonts(scratch string) (string, string) {
	var out [2]string
	for i, name := range []string{"web/Shabnam-FD.ttf", "web/Shabnam-Bold-FD.ttf"} {
		data, err := web.ReadFile(name)
		if err != nil {
			return "", ""
		}
		dst := filepath.Join(scratch, filepath.Base(name))
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return "", ""
		}
		out[i] = dst
	}
	return out[0], out[1]
}

// runFFmpeg keeps FFmpeg's diagnostics visible while retaining them for the
// resource-retry decision below.
func runFFmpeg(ctx context.Context, args []string) (string, error) {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.Stderr = io.MultiWriter(&stderr, os.Stderr)
	err := cmd.Run()
	return stderr.String(), err
}

// isFFmpegResourceFailure recognizes the filtergraph setup failure seen on
// resource-constrained VPS units. Other FFmpeg errors must not trigger a
// second encode: corrupt media and invalid arguments need different handling.
func isFFmpegResourceFailure(stderr string) bool {
	if !strings.Contains(stderr, "Resource temporarily unavailable") ||
		!strings.Contains(stderr, "auto_scale") {
		return false
	}
	return strings.Contains(stderr, "Failed to configure output pad") ||
		strings.Contains(stderr, "Error reinitializing filters!") ||
		strings.Contains(stderr, "Failed to inject frame into filter network")
}

// boundedFFmpegArgs preserves the command shape while making the fallback
// safe for a small systemd task/pids limit. The normal path keeps automatic
// parallelism; only this explicit fallback selects one thread.
func boundedFFmpegArgs(args []string) []string {
	out := append([]string(nil), args...)
	for i := 0; i+1 < len(out); i++ {
		if out[i] == "-filter_complex_threads" || out[i] == "-threads" {
			out[i+1] = "1"
		}
	}
	return out
}

// runRender retries only the specific auto_scale/EAGAIN failure. A failed
// attempt can leave a partial output, so remove it before the single bounded
// retry. Cancellation always wins over a retry.
func runRender(ctx context.Context, args []string, tmp string) error {
	stderr, err := runFFmpeg(ctx, args)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil || !isFFmpegResourceFailure(stderr) {
		return err
	}
	log.Printf("ffmpeg filtergraph resource failure; retrying with bounded threads")
	if e := os.Remove(tmp); e != nil && !os.IsNotExist(e) {
		return e
	}
	_, err = runFFmpeg(ctx, boundedFFmpegArgs(args))
	return err
}

// Render only validated local tracks. Normal renders use automatic
// parallelism; runRender has a narrow bounded-thread fallback.
func render(ctx context.Context, dir, school, subject string) error {
	list, start, end, e := tracks(dir)
	if e != nil {
		return e
	}
	scratch, e := os.MkdirTemp(dir, ".encode-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(scratch)
	tmp := filepath.Join(scratch, "film.mp4")
	regular, bold := filmFonts(scratch)
	duration := float64(end-start) / 1000
	// Encoding runs long after the bell (recordDelay), on purpose. Zero keeps
	// FFmpeg's automatic parallelism for the filter graph and libx264. If the
	// filtergraph hits the specific resource EAGAIN failure, runRender retries
	// once with bounded threads instead of losing the film.
	args := []string{"-nostdin", "-v", "error", "-xerror", "-filter_complex_threads", "0"}
	var graph []string
	var sound []string
	for i, t := range list {
		args = append(args, "-protocol_whitelist", "file", "-reinit_filter", "0", "-i", t.path)
		if t.kind == 1 || t.kind == 16 {
			graph = append(graph, fmt.Sprintf("[%d:a]aresample=48000,asetpts=N/SR/TB,atrim=duration=%.3f,adelay=%d:all=1[a%d]", i, float64(t.end-t.start)/1000, t.start-start, i))
			sound = append(sound, fmt.Sprintf("[a%d]", i))
		}
	}
	graph = append(graph, fmt.Sprintf("anullsrc=r=48000:cl=mono,atrim=duration=%.3f[silence]", duration), fmt.Sprintf("[silence]%samix=inputs=%d:duration=first:normalize=0,alimiter=limit=0.95[a]", strings.Join(sound, ""), len(sound)+1))
	// The picture re-flows with time: every track edge cuts the lesson into
	// a slice, each slice lays out only the tracks that span it, and its
	// chrome plus fitted videos are overlaid with that slice's window. A
	// slice with no video draws no pane — the pictures that remain grow to
	// fill the frame — and the fixed header strip is composited last, over
	// every frame of every state. The re-flow stays cheap: each slice's
	// chrome layer lives only for the slice itself (a slice-length colour
	// source shifted into place, so drawbox/drawtext run once over the
	// window instead of once per slice over the whole film), and every
	// pane is trimmed to its slice before scaling, so a track spanning
	// several slices is scaled once per second of its own footage rather
	// than once per slice of the film.
	tx := filmTexts{scratch: scratch, fontRegular: regular, fontBold: bold, school: school, subject: subject}
	graph = append(graph, fmt.Sprintf("color=c=0x101b30:s=%dx%d:r=15:d=%.3f,format=yuv420p[bg]", filmW, filmH, duration))
	// A track edge that does not change the picture (audio beginning
	// or ending, a camera swapping into an identical seat) needs no
	// slice of its own: neighbours with the same layout and the same
	// video files merge, so the graph carries fewer colour sources,
	// overlay nodes and trim chains for the very same film.
	slices := filmSplits(list, start, end)
	merged := make([]filmSlice, 0, len(slices))
	for _, sl := range slices {
		if len(sl.tracks) == 0 {
			continue
		}
		if len(merged) > 0 && samePicture(merged[len(merged)-1], sl) {
			merged[len(merged)-1].b = sl.b
			continue
		}
		merged = append(merged, sl)
	}
	scene := "bg"
	for si, sl := range merged {
		layout := planFilm(sl.tracks)
		ss := float64(sl.a-start) / 1000
		se := float64(sl.b-start) / 1000
		win := fmt.Sprintf("enable='gte(t,%.3f)*lt(t,%.3f)'", ss, se)
		if chrome := filmChrome(layout, tx); len(chrome) > 0 {
			graph = append(graph,
				fmt.Sprintf("color=c=0x101b30:s=%dx%d:r=15:d=%.3f,%s,format=yuv420p,settb=AVTB,setpts=PTS+%d[ch%d]", filmW, filmH, float64(sl.b-sl.a)/1000, strings.Join(chrome, ","), (sl.a-start)*1000, si),
				fmt.Sprintf("[%s][ch%d]overlay=0:0:eof_action=pass[cs%d]", scene, si, si))
			scene = fmt.Sprintf("cs%d", si)
		}
		panes := append(append([]filmPane{}, layout.stage...), layout.gallery...)
		for j, p := range panes {
			t := sl.tracks[p.in]
			lab := fmt.Sprintf("v%d_%d", si, j)
			graph = append(graph,
				fmt.Sprintf("[%d:v]settb=AVTB,setpts=PTS-STARTPTS+%d,trim=start=%.3f:end=%.3f,scale=%d:%d:force_original_aspect_ratio=decrease:flags=bilinear,setsar=1,format=yuv420p[%s]", sl.orig[p.in], (t.start-start)*1000, ss, se, p.matte.w, p.matte.h, lab),
				fmt.Sprintf("[%s][%s]overlay=%d+(%d-w)/2:%d+(%d-h)/2:%s:eof_action=repeat[vs%d]", scene, lab, p.matte.x, p.matte.w, p.matte.y, p.matte.h, win, si))
			scene = fmt.Sprintf("vs%d", si)
		}
	}
	graph = append(graph,
		fmt.Sprintf("color=c=0x101b30:s=%dx%d:r=15:d=%.3f,%s,format=yuv420p[hd]", filmW, filmTop, duration, strings.Join(filmHeader(tx), ",")),
		fmt.Sprintf("[%s][hd]overlay=0:0[out]", scene))
	scene = "out"
	args = append(args, "-filter_complex", strings.Join(graph, ";"), "-map", "["+scene+"]", "-map", "[a]", "-t", fmt.Sprintf("%.3f", duration), "-threads", "0", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "superfast", "-crf", "25", "-maxrate", "700k", "-bufsize", "1400k", "-c:a", "aac", "-b:a", "80k", "-movflags", "+faststart", tmp)
	if e = runRender(ctx, args, tmp); e != nil {
		return e
	}
	return os.Link(tmp, filepath.Join(dir, "film.mp4"))
}

// samePicture reports whether two slices render the same frame: an
// identical layout fed by the very same video files. Each source stays
// inside the merged window thanks to trim, so the seam is invisible.
func samePicture(a, b filmSlice) bool {
	la, lb := planFilm(a.tracks), planFilm(b.tracks)
	if !reflect.DeepEqual(la, lb) {
		return false
	}
	same := func(pa, pb []filmPane) bool {
		if len(pa) != len(pb) {
			return false
		}
		for i := range pa {
			if a.tracks[pa[i].in].path != b.tracks[pb[i].in].path {
				return false
			}
		}
		return true
	}
	return same(la.stage, lb.stage) && same(la.gallery, lb.gallery)
}
func filmPath(id string) string { return filepath.Join("movies", id, "film.mp4") }
func (p *portal) encodeNext(ctx context.Context) {
	// Pending = no films row yet, OR a working row whose lease expired
	// below the attempt bound (crashed worker). Collect first, then claim:
	// the single-connection pool must not be held open across Exec calls.
	var candidates []string
	rows, e := p.db.Query(`SELECT l.epoch FROM lessons l LEFT JOIN films f ON f.epoch=l.epoch
		WHERE l.recording=1 AND (l.closed=1 OR l.deadline<=unixepoch())
		AND unixepoch()>=coalesce(l.closed_at,l.deadline)+(SELECT coalesce(json_extract(features,'$.recordDelay'),180)*60 FROM preferences WHERE id=1)
		AND (f.epoch IS NULL OR (f.state='working' AND f.lease_until<=unixepoch() AND f.attempts<3))
		ORDER BY l.started`)
	if e != nil {
		return
	}
	for rows.Next() {
		var candidate string
		if rows.Scan(&candidate) == nil && epochPattern.MatchString(candidate) {
			candidates = append(candidates, candidate)
		}
	}
	rows.Close()
	id := ""
	for _, candidate := range candidates {
		if parts, _ := filepath.Glob(filepath.Join("movies", candidate, "*.part")); len(parts) > 0 {
			continue // capture still writing this epoch
		}
		if p.claimFilm(candidate) {
			id = candidate
			break
		}
	}
	if id == "" {
		return
	}
	dir := filepath.Dir(filmPath(id))
	p.encoderMu.Lock()
	timeout, cancel := context.WithTimeout(ctx, 3*time.Hour)
	defer cancel()
	p.encoding = id
	p.stopEncoder = cancel
	p.encoderMu.Unlock()
	defer func() { p.encoderMu.Lock(); p.encoding = ""; p.stopEncoder = nil; p.encoderMu.Unlock() }()
	// Heartbeat: extends the lease every 5 s and cancels the render as soon
	// as the claim is lost (admin stop, another claimant's reclaim, or process
	// shutdown — shutdown leaves state='working' for reclaim).
	finishWatch := p.stopRenderWatch(ctx, id, cancel)
	defer finishWatch()
	state := "ready"
	var failure string
	var renderErr error
	if _, e := os.Stat(filmPath(id)); e != nil {
		var title string
		p.db.QueryRow(`SELECT title FROM lessons WHERE epoch=?`, id).Scan(&title)
		_, subject, _ := strings.Cut(title, " · ")
		if subject == "" {
			subject = title
		}
		renderErr = render(timeout, dir, p.brand(), subject)
	}
	// Stop renewal before publishing the outcome. A cancellation caused by
	// admin stop or lease loss is not a successful render; leave the claim
	// for its owner guard/reclaim path instead of clobbering it with ready.
	finishWatch()
	if ctx.Err() != nil || timeout.Err() == context.Canceled {
		return
	}
	if renderErr != nil {
		state = "failed"
		failure = renderErr.Error()
	}
	// The owner guard means a stopped or reclaimed job never gets clobbered
	// by this render's outcome. A ready result additionally needs a live
	// lease, so a late ffmpeg success cannot confirm an expired claim.
	query := `UPDATE films SET state=?, last_error=? WHERE epoch=? AND state='working' AND owner=?`
	if state == "ready" {
		query += ` AND lease_until>unixepoch()`
	}
	p.db.Exec(query, state, failure, id, workerID)
}
func (p *portal) filmLoop(ctx context.Context) {
	// No global DELETE of working rows any more: cross-process leases make
	// crashed renders reclaimable without disturbing a live worker. Make the
	// first pass immediately so a restart or an already-eligible recordDelay
	// does not add a full polling interval before FFmpeg can start.
	p.encodeNext(ctx)
	ticker := time.NewTicker(12 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.markProgress()
			p.encodeNext(ctx)
		}
	}
}
func (p *portal) films(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("epoch")
	if id != "" {
		if !epochPattern.MatchString(id) {
			w.WriteHeader(400)
			return
		}
		var status string
		if p.db.QueryRow(`SELECT state FROM films WHERE epoch=?`, id).Scan(&status) != nil || status != "ready" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeFile(w, r, filmPath(id))
		return
	}
	if r.Method == "POST" {
		id = r.PostFormValue("epoch")
		if !epochPattern.MatchString(id) {
			w.WriteHeader(400)
			return
		}
		action := r.PostFormValue("action")
		if action == "send" {
			p.deliver(w, r, id)
			return
		}
		if !p.changeFilm(id, action, r.PostFormValue("confirm") == "yes") {
			http.Error(w, "وضعیت فیلم تغییر کرده است. صفحهٔ فیلم‌ها را تازه کنید.", 409)
			return
		}
		http.Redirect(w, r, "/admin/films", 303)
		return
	}
	groups := p.groups()
	var items []response
	rows, e := p.db.Query(`SELECT epoch,title,started,coalesce(state,'waiting'),coalesce(delivery,'') FROM lessons LEFT JOIN films USING(epoch) WHERE recording=1 ORDER BY started DESC LIMIT 100`)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var epoch, title, state, delivery string
		var at int64
		if rows.Scan(&epoch, &title, &at, &state, &delivery) != nil {
			continue
		}
		items = append(items, response{"ID": epoch, "Title": title, "Date": time.Unix(at, 0).In(tehran).Format("2006/01/02 15:04"), "State": state, "Delivery": delivery, "Review": strings.HasPrefix(delivery, "نیازمند بررسی"), "Delivered": strings.HasPrefix(delivery, "ارسال تأیید شد")})
	}
	pages.ExecuteTemplate(w, "films.html", response{"EnabledAdmin": true, "Items": items, "Groups": groups, "School": p.brand(), "Brand": p.brand()})
}

// Changes are conditional on the current job state. Unlocking a missing receipt
// requires a second, separate action to actually send anything.
func (p *portal) changeFilm(id, action string, confirmed bool) bool {
	p.encoderMu.Lock()
	defer p.encoderMu.Unlock()
	var result sql.Result
	var err error
	switch {
	case action == "retry" && p.encoding != id:
		result, err = p.db.Exec(`DELETE FROM films WHERE epoch=? AND state IN ('failed','stopped')`, id)
	case action == "stop" && confirmed:
		result, err = p.db.Exec(`INSERT INTO films(epoch,state) SELECT epoch,'stopped' FROM lessons WHERE epoch=? AND recording=1 ON CONFLICT(epoch) DO UPDATE SET state='stopped' WHERE state='working'`, id)
	case action == "unlock" && confirmed && p.shipping.TryLock():
		defer p.shipping.Unlock()
		result, err = p.db.Exec(`UPDATE films SET delivery='' WHERE epoch=? AND state='ready' AND delivery LIKE 'نیازمند بررسی%'`, id)
	default:
		return false
	}
	if err != nil {
		return false
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return false
	}
	if action == "stop" && p.encoding == id && p.stopEncoder != nil {
		p.stopEncoder()
	}
	return true
}
