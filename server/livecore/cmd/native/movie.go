package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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
	return list, first, last, nil
}

// Use one low-priority encoder. No client-supplied paths or filter expressions.
func render(ctx context.Context, dir string) error {
	list, start, end, e := tracks(dir)
	if e != nil {
		return e
	}
	duration := float64(end-start) / 1000
	args := []string{"-nostdin", "-v", "error", "-xerror", "-filter_complex_threads", "1"}
	var graph []string
	var sound []string
	var video []int
	for i, t := range list {
		args = append(args, "-threads", "1", "-protocol_whitelist", "file", "-reinit_filter", "0", "-i", t.path)
		if t.kind == 1 || t.kind == 16 {
			graph = append(graph, fmt.Sprintf("[%d:a]aresample=48000,asetpts=N/SR/TB,atrim=duration=%.3f,adelay=%d:all=1[a%d]", i, float64(t.end-t.start)/1000, t.start-start, i))
			sound = append(sound, fmt.Sprintf("[a%d]", i))
		} else {
			video = append(video, i)
		}
	}
	graph = append(graph, fmt.Sprintf("anullsrc=r=48000:cl=mono,atrim=duration=%.3f[silence]", duration), fmt.Sprintf("[silence]%samix=inputs=%d:duration=first:normalize=0,alimiter=limit=0.95[a]", strings.Join(sound, ""), len(sound)+1), fmt.Sprintf("color=c=0x13292c:s=1280x720:r=15:d=%.3f[v0]", duration))
	// Allocate a lane per concurrently visible track, reusing it after reconnects.
	lanes := []int64{}
	pos := map[int]int{}
	for _, i := range video {
		idx := 0
		for idx < len(lanes) && lanes[idx] > list[i].start {
			idx++
		}
		if idx == len(lanes) {
			lanes = append(lanes, 0)
		}
		lanes[idx] = list[i].end
		pos[i] = idx
	}
	cols := max(1, int(math.Ceil(math.Sqrt(float64(len(lanes))))))
	rows := max(1, (len(lanes)+cols-1)/cols)
	w, h := 1280/cols/2*2, 720/rows/2*2
	for j, i := range video {
		t := list[i]
		x, y := pos[i]%cols*w, pos[i]/cols*h
		graph = append(graph, fmt.Sprintf("[%d:v]settb=AVTB,setpts=PTS-STARTPTS+%d,scale=%d:%d:force_original_aspect_ratio=decrease,setsar=1[p%d]", i, (t.start-start)*1000, w, h, j), fmt.Sprintf("[v%d][p%d]overlay=%d+(%d-w)/2:%d+(%d-h)/2:enable='gte(t,%.3f)*lt(t,%.3f)':eof_action=repeat[v%d]", j, j, x, w, y, h, float64(t.start-start)/1000, float64(t.end-start)/1000, j+1))
	}
	scratch, e := os.MkdirTemp(dir, ".encode-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(scratch)
	tmp := filepath.Join(scratch, "film.mp4")
	args = append(args, "-filter_complex", strings.Join(graph, ";"), "-map", fmt.Sprintf("[v%d]", len(video)), "-map", "[a]", "-t", fmt.Sprintf("%.3f", duration), "-threads", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-crf", "25", "-maxrate", "700k", "-bufsize", "1400k", "-c:a", "aac", "-b:a", "80k", "-movflags", "+faststart", tmp)
	cmd := exec.CommandContext(ctx, "nice", append([]string{"-n", "12", "ffmpeg"}, args...)...)
	cmd.Stderr = os.Stderr
	if e = cmd.Run(); e != nil {
		return e
	}
	return os.Link(tmp, filepath.Join(dir, "film.mp4"))
}
func filmPath(id string) string { return filepath.Join("movies", id, "film.mp4") }
func (p *portal) encodeNext(ctx context.Context) {
	var id string
	rows, e := p.db.Query(`SELECT epoch FROM lessons WHERE recording=1 AND (closed=1 OR deadline<=unixepoch()) AND unixepoch()>=coalesce(closed_at,deadline)+(SELECT coalesce(json_extract(features,'$.recordDelay'),180)*60 FROM preferences WHERE id=1) AND NOT EXISTS(SELECT 1 FROM films WHERE films.epoch=lessons.epoch) ORDER BY started`)
	if e != nil {
		return
	}
	for rows.Next() {
		var candidate string
		if rows.Scan(&candidate) != nil || !epochPattern.MatchString(candidate) {
			continue
		}
		if parts, _ := filepath.Glob(filepath.Join("movies", candidate, "*.part")); len(parts) == 0 {
			id = candidate
			break
		}
	}
	rows.Close()
	if id == "" {
		return
	}
	dir := filepath.Dir(filmPath(id))
	p.encoderMu.Lock()
	if _, e := p.db.Exec(`INSERT INTO films(epoch,state) VALUES(?,'working')`, id); e != nil {
		p.encoderMu.Unlock()
		return
	}
	timeout, cancel := context.WithTimeout(ctx, 3*time.Hour)
	defer cancel()
	p.encoding = id
	p.stopEncoder = cancel
	p.encoderMu.Unlock()
	defer func() { p.encoderMu.Lock(); p.encoding = ""; p.stopEncoder = nil; p.encoderMu.Unlock() }()
	state := "ready"
	if _, e := os.Stat(filmPath(id)); e != nil {

		if render(timeout, dir) != nil {
			if ctx.Err() != nil {
				return
			}
			state = "failed"
		}
	}
	p.db.Exec(`UPDATE films SET state=? WHERE epoch=? AND state='working'`, state, id)
}
func (p *portal) filmLoop(ctx context.Context) {
	p.db.Exec(`DELETE FROM films WHERE state='working'`)
	ticker := time.NewTicker(12 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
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
