package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type destination struct {
	Label                  string
	chat, provider, prefix string
}

var botToken = regexp.MustCompile(`^[a-zA-Z0-9_:-]{12,180}$`)
var receiptID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,96}$`)

func (p *portal) groups() map[string]destination {
	var box string
	if p.db.QueryRow(`SELECT json_extract(payload,'$.groupBox') FROM school_stage WHERE singleton=1`).Scan(&box) != nil {
		return nil
	}
	return decodeGroups(p.bridge().Key, box)
}
func decodeGroups(key, box string) map[string]destination {
	raw, e := base64.StdEncoding.DecodeString(box)
	if e != nil || len(raw) < 29 || len(key) != 64 {
		return nil
	}
	k, e := hkdf.Key(sha256.New, []byte(key), nil, "school-bot-sync-v1", 32)
	if e != nil {
		return nil
	}
	block, _ := aes.NewCipher(k)
	a, _ := cipher.NewGCM(block)
	data, e := a.Open(nil, raw[:12], append(raw[28:len(raw):len(raw)], raw[12:28]...), nil)
	if e != nil {
		return nil
	}
	var bots map[string]struct {
		Token  string
		Groups []row
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&bots) != nil {
		return nil
	}
	out := map[string]destination{}
	for provider, b := range bots {
		base := map[string]string{"bale": "https://tapi.bale.ai/bot", "telegram": "https://api.telegram.org/bot", "rubika": "https://botapi.rubika.ir/v3/"}[provider]
		if base == "" || !botToken.MatchString(b.Token) {
			continue
		}
		for _, v := range b.Groups {
			chat := v.S("chat_id")
			if !receiptID.MatchString(chat) {
				continue
			}
			label := provider + " · " + v.S("title") + " · " + chat
			out[sign(key, label+":"+b.Token)] = destination{label, chat, provider, base + b.Token + "/"}
		}
	}
	return out
}

const (
	deliveryHTTPTimeout  = 150 * time.Second
	deliveryProbeTimeout = 30 * time.Second
	deliverySplitTimeout = 30 * time.Minute
)

// botPostContext is the cancellable form used by the worker. The client
// timeout remains a final bound even when the parent context is Background.
func botPostContext(ctx context.Context, endpoint, content string, buf *bytes.Buffer) row {
	if ctx == nil {
		ctx = context.Background()
	}
	c := http.Client{Timeout: deliveryHTTPTimeout, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, buf)
	if e != nil {
		return nil
	}
	req.Header.Set("Content-Type", content)
	res, e := c.Do(req)
	if e != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil
	}
	var v row
	d := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil
	}
	return v
}

func botPost(endpoint, content string, buf *bytes.Buffer) row {
	return botPostContext(context.Background(), endpoint, content, buf)
}

func botJSONContext(ctx context.Context, endpoint string, v row) row {
	b, _ := json.Marshal(v)
	return botPostContext(ctx, endpoint, "application/json", bytes.NewBuffer(b))
}

func botJSON(endpoint string, v row) row {
	return botJSONContext(context.Background(), endpoint, v)
}
func object(v any) row { m, _ := v.(map[string]any); return row(m) }
func uploadContext(ctx context.Context, endpoint, field string, f *os.File, params map[string]string) row {
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	for k, v := range params {
		if m.WriteField(k, v) != nil {
			return nil
		}
	}
	part, e := m.CreateFormFile(field, "class.mp4")
	if e != nil {
		return nil
	}
	if _, e = io.Copy(part, io.LimitReader(f, 45000000)); e != nil || m.Close() != nil {
		return nil
	}
	return botPostContext(ctx, endpoint, m.FormDataContentType(), &buf)
}

func upload(endpoint, field string, f *os.File, params map[string]string) row {
	return uploadContext(context.Background(), endpoint, field, f, params)
}

func (d destination) sendContext(ctx context.Context, f *os.File, caption string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if d.provider == "rubika" {
		res := botJSONContext(ctx, d.prefix+"requestSendFile", row{"type": "Video"})
		link := object(res["data"]).S("upload_url")
		u, e := url.Parse(link)
		if res.S("status") != "OK" || e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !(strings.HasSuffix(u.Hostname(), ".rubika.ir") || strings.HasSuffix(u.Hostname(), ".iranlms.ir")) {
			return false
		}
		up := uploadContext(ctx, link, "file", f, nil)
		info := object(up["data"])
		if info == nil {
			info = up
		}
		fid := info.S("file_id")
		if fid == "" {
			fid = info.S("fileId")
		}
		if !receiptID.MatchString(fid) {
			return false
		}
		ans := botJSONContext(ctx, d.prefix+"sendFile", row{"chat_id": d.chat, "file_id": fid, "text": caption})
		info = object(ans["data"])
		return ans.S("status") == "OK" && receiptID.MatchString(info.S("message_id")) && (info.S("chat_id") == "" || info.S("chat_id") == d.chat)
	}
	res := uploadContext(ctx, d.prefix+"sendVideo", "video", f, map[string]string{"chat_id": d.chat, "caption": caption})
	info := object(res["result"])
	return res["ok"] == true && receiptID.MatchString(info.S("message_id")) && object(info["chat"]).S("id") == d.chat
}

func (d destination) send(f *os.File, caption string) bool {
	return d.sendContext(context.Background(), f, caption)
}

// botSendLimit is the bots' 50 MB file ceiling with headroom for the
// multipart envelope; anything larger travels in numbered parts below it.
const botSendLimit = 45000000

// mediaDuration reads the container's own duration — a probe, nothing is
// decoded. The probe has its own deadline as well as the caller's
// cancellation, so a broken ffmpeg cannot hold a delivery lease forever.
func mediaDurationContext(ctx context.Context, path string) (float64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, deliveryProbeTimeout)
	defer cancel()
	out, _ := exec.CommandContext(probeCtx, "ffmpeg", "-hide_banner", "-i", path).CombinedOutput()
	if err := probeCtx.Err(); err != nil {
		return 0, err
	}
	m := ffmpegDuration.FindSubmatch(out)
	if m == nil {
		return 0, errors.New("no duration")
	}
	secs, _ := strconv.ParseFloat(string(m[1]), 64)
	mins, _ := strconv.ParseFloat(string(m[2]), 64)
	frac, _ := strconv.ParseFloat(string(m[3]), 64)
	return secs*3600 + mins*60 + frac, nil
}

func mediaDuration(path string) (float64, error) {
	return mediaDurationContext(context.Background(), path)
}

var ffmpegDuration = regexp.MustCompile(`Duration: (\d+):(\d{2}):(\d{2}(?:\.\d+)?)`)

// splitFilmContext cuts the film into parts of at most limit bytes with a
// stream copy — no re-encode. Both ffmpeg and the caller's context bound the
// operation; cancellation removes partial parts instead of sending them.
func splitFilmContext(ctx context.Context, src string, limit int64) ([]string, func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	dur, e := mediaDurationContext(ctx, src)
	if e != nil {
		return nil, nil, e
	}
	st, e := os.Stat(src)
	if e != nil || st.Size() <= 0 {
		return nil, nil, errors.New("film")
	}
	seg := dur * float64(limit) * 0.92 / float64(st.Size())
	if seg < 15 {
		seg = 15
	}
	dir, e := os.MkdirTemp("", "baci-parts-")
	if e != nil {
		return nil, nil, e
	}
	cleanup := func() { os.RemoveAll(dir) }
	splitCtx, cancel := context.WithTimeout(ctx, deliverySplitTimeout)
	defer cancel()
	out := filepath.Join(dir, "part%02d.mp4")
	cmd := exec.CommandContext(splitCtx, "ffmpeg", "-nostdin", "-v", "error", "-y", "-i", src,
		"-c", "copy", "-f", "segment", "-segment_time", strconv.FormatFloat(seg, 'f', 1, 64),
		"-reset_timestamps", "1", "-segment_start_number", "1", out)
	if b, e := cmd.CombinedOutput(); e != nil {
		cleanup()
		if err := splitCtx.Err(); err != nil {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("split: %v: %s", e, b)
	}
	if err := splitCtx.Err(); err != nil {
		cleanup()
		return nil, nil, err
	}
	parts, _ := filepath.Glob(filepath.Join(dir, "part*.mp4"))
	if len(parts) == 0 {
		cleanup()
		return nil, nil, errors.New("split produced nothing")
	}
	for _, part := range parts {
		if st, e := os.Stat(part); e != nil || st.Size() <= 0 || st.Size() > limit {
			cleanup()
			return nil, nil, errors.New("part over the limit")
		}
	}
	return parts, cleanup, nil
}

func splitFilm(src string, limit int64) ([]string, func(), error) {
	return splitFilmContext(context.Background(), src, limit)
}

// sendFilmContext ships the film as one message. Past the bots' ceiling it
// is cut into numbered parts and every part must land before delivery may
// be confirmed. Cancellation is checked between parts so a late response
// cannot turn a cancelled/lease-lost send into a confirmed delivery.
func (d destination) sendFilmContext(ctx context.Context, path, caption string, size int64) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false
	}
	if size <= botSendLimit {
		f, e := os.Open(path)
		if e != nil {
			return false
		}
		defer f.Close()
		ok := d.sendContext(ctx, f, caption)
		return ok && ctx.Err() == nil
	}
	parts, cleanup, e := splitFilmContext(ctx, path, botSendLimit)
	if e != nil {
		return false
	}
	defer cleanup()
	for i, part := range parts {
		if ctx.Err() != nil {
			return false
		}
		f, e := os.Open(part)
		if e != nil {
			return false
		}
		text := caption
		if len(parts) > 1 {
			text = fmt.Sprintf("%s — بخش %d از %d", caption, i+1, len(parts))
		}
		ok := d.sendContext(ctx, f, text)
		f.Close()
		if !ok || ctx.Err() != nil {
			return false
		}
	}
	return ctx.Err() == nil
}

func (d destination) sendFilm(path, caption string, size int64) bool {
	return d.sendFilmContext(context.Background(), path, caption, size)
}

// deliver is the core-side enqueue only: it validates the request and
// commits the fence (” → 'در ارسال') atomically, then hands the actual
// outbound POST to the worker process. The redirect and every status code
// stay identical to the synchronous handler; the upload itself no longer
// occupies an HTTPS handler (and can no longer collide with WriteTimeout).
func (p *portal) deliver(w http.ResponseWriter, r *http.Request, id string) {
	target := r.PostFormValue("target")
	if _, ok := p.groups()[target]; !ok || r.PostFormValue("confirm") != "send" || r.PostFormValue("action") != "send" {
		w.WriteHeader(400)
		return
	}
	st, e := os.Stat(filmPath(id))
	if e != nil || st.Size() <= 0 {
		w.WriteHeader(404)
		return
	}
	var title string
	if p.db.QueryRow(`SELECT title FROM lessons WHERE epoch=?`, id).Scan(&title) != nil {
		w.WriteHeader(404)
		return
	}
	// Commit the fence before any outbound POST; the worker only claims
	// rows in the 'در ارسال' state, so a double click or a second admin
	// gets 409 and the send happens exactly once.
	res, e := p.db.Exec(`UPDATE films SET delivery='در ارسال', send_target=?, owner='', lease_until=0 WHERE epoch=? AND state='ready' AND delivery=''`, target, id)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		w.WriteHeader(409)
		return
	}
	http.Redirect(w, r, "/admin/films", 303)
}

// deliveryLoop runs in the worker only. Fresh fences (lease_until=0) are
// claimed with a 15-minute lease and sent one at a time; an expired lease
// means the previous send's outcome is ambiguous — it is never replayed
// (the bridge and the bots must not receive duplicates), it is handed to
// the administrator as 'نیازمند بررسی', exactly like a failed send.
func (p *portal) deliveryLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.markProgress()
		}
		p.deliverySweep(ctx)
	}
}

func (p *portal) deliverySweep(ctx context.Context) {
	// Expired claims → human review, never a replay.
	if rows, e := p.db.Query(`SELECT epoch, delivery FROM films WHERE state='ready' AND delivery='در ارسال' AND lease_until>0 AND lease_until<=unixepoch()`); e == nil {
		type stuck struct{ id, dlv string }
		var list []stuck
		for rows.Next() {
			var s stuck
			if rows.Scan(&s.id, &s.dlv) == nil {
				list = append(list, s)
			}
		}
		rows.Close()
		for _, s := range list {
			p.db.Exec(`UPDATE films SET delivery=?, send_target='', lease_until=0, owner='' WHERE epoch=? AND state='ready' AND delivery='در ارسال' AND lease_until<=unixepoch()`,
				"نیازمند بررسی · "+p.targetLabel(s.id), s.id)
		}
	}
	// Fresh fences → claim and send.
	if rows, e := p.db.Query(`SELECT epoch, send_target FROM films WHERE state='ready' AND delivery='در ارسال' AND lease_until=0 ORDER BY epoch LIMIT 4`); e == nil {
		type job struct{ id, target string }
		var list []job
		for rows.Next() {
			var j job
			if rows.Scan(&j.id, &j.target) == nil {
				list = append(list, j)
			}
		}
		rows.Close()
		for _, j := range list {
			if ctx.Err() != nil {
				return
			}
			if p.claimDelivery(j.id) {
				p.sendClaimed(ctx, j.id, j.target)
			}
		}
	}
}

// claimDelivery atomically takes a fresh fence; only one worker wins the
// 15-minute lease, and a second click or second instance gets zero rows.
func (p *portal) claimDelivery(id string) bool {
	res, e := p.db.Exec(`UPDATE films SET owner=?, lease_until=unixepoch()+900 WHERE epoch=? AND state='ready' AND delivery='در ارسال' AND lease_until=0`, workerID, id)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		p.markProgress()
		return true
	}
	return false
}

// targetLabel resolves the human-readable group label for diagnostics; an
// unknown target degrades to its stored fence key rather than failing.
func (p *portal) targetLabel(id string) string {
	var target string
	p.db.QueryRow(`SELECT send_target FROM films WHERE epoch=?`, id).Scan(&target)
	if d, ok := p.groups()[target]; ok {
		return d.Label
	}
	return target
}

// finishDelivery clears a fence only while this worker still owns it. The
// confirmation variant additionally requires a live lease, preventing a late
// response from confirming a job after its lease has expired.
func (p *portal) finishDelivery(id, status string, confirmed bool) bool {
	query := `UPDATE films SET delivery=?, send_target='', lease_until=0, owner='' WHERE epoch=? AND state='ready' AND delivery='در ارسال' AND owner=?`
	if confirmed {
		query += ` AND lease_until>unixepoch()`
	}
	res, e := p.db.Exec(query, status, id, workerID)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// sendClaimed mirrors the old synchronous delivery body under the worker's
// single-flight lock. The delivery watcher renews the fence and emits the
// watchdog heartbeat only after each successful renewal. Cancellation stops
// the actual HTTP/ffmpeg work; an ambiguous claim is left for review and is
// never replayed automatically.
func (p *portal) sendClaimed(ctx context.Context, id, target string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !p.shipping.TryLock() {
		return // one outbound send at a time in this process
	}
	defer p.shipping.Unlock()
	d, ok := p.groups()[target]
	if !ok {
		p.finishDelivery(id, "نیازمند بررسی · "+target, false)
		return
	}
	st, e := os.Stat(filmPath(id))
	if e != nil || st.Size() <= 0 {
		p.finishDelivery(id, "نیازمند بررسی · "+d.Label, false)
		return
	}
	var title string
	if p.db.QueryRow(`SELECT title FROM lessons WHERE epoch=?`, id).Scan(&title) != nil {
		p.finishDelivery(id, "نیازمند بررسی · "+d.Label, false)
		return
	}
	opCtx, cancel := context.WithCancel(ctx)
	finishWatch := p.stopDeliveryWatch(opCtx, id, cancel)
	defer finishWatch()
	sent := d.sendFilmContext(opCtx, filmPath(id), fmt.Sprintf("فیلم کلاس %s", title), st.Size())
	// Stop renewal/heartbeat before deciding the outcome. A late watcher must
	// not race with the final state update or emit progress after shutdown.
	finishWatch()
	if sent && opCtx.Err() == nil && ctx.Err() == nil {
		if p.finishDelivery(id, "ارسال تأیید شد · "+d.Label, true) {
			// Only a confirmed successful send may delete anything: the film and
			// the session's live-room leftovers leave the disk; the report row
			// and the delivery receipt stay.
			p.purgeDelivered(id)
			return
		}
	}
	// A partial send is ambiguous. If shutdown won the race, leave the claim
	// intact for the next worker's expiry review; otherwise park it for the
	// administrator. The owner guard prevents touching another worker's job.
	if ctx.Err() == nil {
		p.finishDelivery(id, "نیازمند بررسی · "+d.Label, false)
	}
}

// purgeDelivered mirrors keepSweep's file set plus the film itself. Called
// only from the confirmed-delivery path — a failed or ambiguous send never
// removes evidence.
func (p *portal) purgeDelivered(id string) {
	os.RemoveAll(filepath.Join("movies", id))
	os.RemoveAll(filepath.Join(p.lessonDir, id))
	p.db.Exec(`DELETE FROM docs WHERE epoch=?`, id)
	p.db.Exec(`DELETE FROM selected WHERE epoch=?`, id)
	p.db.Exec(`DELETE FROM guest_links WHERE epoch=?`, id)
	p.db.Exec(`DELETE FROM guest_sessions WHERE epoch=?`, id)
}
