package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Class42 signs the exact JSON bytes with the ASCII key, not the decoded hex.
const schoolCallTimeout = 45 * time.Second

type bridge struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

func sign(key, body string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(body))
	return hex.EncodeToString(m.Sum(nil))
}
func (b bridge) fetch(ctx context.Context, tr http.RoundTripper) (string, error) {
	return b.exchange(ctx, tr, "snapshot", map[string]int{"groupSync": 1})
}
func (b bridge) validate() error {
	u, e := url.Parse(b.URL)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(b.Key) != 64 {
		return errors.New("invalid bridge configuration")
	}
	return nil
}

// bridge returns the effective school bridge: a handoff saved from the
// settings page wins over the boot-time file/CREDENTIALS value, so the
// connection can be configured or replaced without restarting the service.
// The lookup is a single primary-key read on paths that already do far more
// work (login, sync, report send), so it stays uncached on purpose.
func (p *portal) bridge() bridge {
	var url, key string
	if p.db.QueryRow(`SELECT url,key FROM bridge_cfg WHERE id=1`).Scan(&url, &key) == nil {
		cfg := bridge{URL: url, Key: key}
		if cfg.validate() == nil {
			return cfg
		}
	}
	return p.schoolBridge
}

// saveBridge validates the settings form handoff (stricter than the file
// path: the plugin hands over exactly64 hex characters) and stores it for
// immediate use. The key never enters a log, an argument or the response.
func (p *portal) saveBridge(w http.ResponseWriter, r *http.Request) {
	cfg := bridge{
		URL: strings.TrimSpace(r.PostFormValue("url")),
		Key: strings.ToLower(strings.TrimSpace(r.PostFormValue("key"))),
	}
	if e := cfg.validate(); e != nil || !isHexKey(cfg.Key) {
		http.Error(w, "نشانی HTTPS پل مدرسه و کلید مشترک ۶۴نویسهٔ hexadecimal معتبر نیست.", 400)
		return
	}
	if _, e := p.db.Exec(`INSERT OR REPLACE INTO bridge_cfg(id,url,key) VALUES(1,?,?)`, cfg.URL, cfg.Key); e != nil {
		w.WriteHeader(503)
		return
	}
	http.Redirect(w, r, "/admin/settings", 303)
}

func isHexKey(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (b bridge) exchange(ctx context.Context, tr http.RoundTripper, action string, data any) (string, error) {
	if e := b.validate(); e != nil {
		return "", e
	}
	nonce := token(24)
	body, _ := json.Marshal(map[string]any{"action": action, "at": time.Now().Unix(), "nonce": nonce, "data": data})
	req, e := http.NewRequestWithContext(ctx, "POST", b.URL, bytes.NewReader(body))
	if e != nil {
		return "", errors.New("invalid bridge request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Baci", sign(b.Key, string(body)))
	client := http.Client{Timeout: schoolCallTimeout, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return "", errors.New("school HTTPS connection failed")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("school HTTP %d", res.StatusCode)
	}
	const limit = 64 << 20
	raw, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	var reply struct{ Body, Mac string }
	if e != nil || len(raw) > limit || json.Unmarshal(raw, &reply) != nil || !hmac.Equal([]byte(reply.Mac), []byte(sign(b.Key, nonce+reply.Body))) {
		return "", errors.New("invalid school response or signature")
	}
	return reply.Body, nil
}

type summary struct {
	Received        int64
	Rows            map[string]int
	BookBuckets     int
	EncryptedGroups bool
}

func inspect(raw string) (summary, error) {
	var data map[string]json.RawMessage
	var s summary
	if rejectDuplicateJSONKeys([]byte(raw)) != nil || json.Unmarshal([]byte(raw), &data) != nil {
		return s, errors.New("invalid snapshot")
	}
	s.Rows = map[string]int{}
	for _, table := range []string{"academic_years", "settings", "classes", "class_schedules", "students", "teachers", "admins", "subjects"} {
		var rows []map[string]json.RawMessage
		if json.Unmarshal(data[table], &rows) != nil || rows == nil || len(rows) == 0 && (table == "classes" || table == "admins") {
			return s, fmt.Errorf("invalid table %s", table)
		}
		for _, row := range rows {
			if row == nil {
				return s, fmt.Errorf("invalid row in %s", table)
			}
			if table == "teachers" || table == "students" || table == "admins" {
				var login, hash string
				if json.Unmarshal(row["login_name"], &login) != nil || json.Unmarshal(row["login_hash"], &hash) != nil || login == "" || hash == "" {
					return s, fmt.Errorf("invalid account in %s", table)
				}
			}
		}
		s.Rows[table] = len(rows)
	}
	var books map[string]json.RawMessage
	if json.Unmarshal(data["books"], &books) != nil || books == nil {
		return s, errors.New("invalid book catalog")
	}
	s.BookBuckets = len(books)
	var bells any
	if json.Unmarshal(data["bells"], &bells) != nil {
		return s, errors.New("missing bells")
	}
	switch bells.(type) {
	case []any, map[string]any:
	default:
		return s, errors.New("invalid bells")
	}
	var box string
	s.EncryptedGroups = json.Unmarshal(data["groupBox"], &box) == nil && box != ""
	return s, nil
}

// Keep staged school identities separate from single-room trial accounts.
func ensureSchoolStage(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS school_stage(singleton INTEGER PRIMARY KEY CHECK(singleton=1),received INTEGER NOT NULL,payload TEXT NOT NULL,revision INTEGER NOT NULL DEFAULT 0)`)
	if err != nil {
		return err
	}
	_, err = db.Exec(`ALTER TABLE school_stage ADD COLUMN revision INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	return nil
}

func stage(db *sql.DB, raw string) (summary, error) {
	s, e := inspect(raw)
	if e != nil {
		return s, e
	}
	if e = ensureSchoolStage(db); e != nil {
		return s, e
	}
	s.Received = time.Now().Unix()
	_, e = db.Exec(`INSERT INTO school_stage(singleton,received,payload,revision) VALUES(1,?,?,1) ON CONFLICT(singleton) DO UPDATE SET received=excluded.received,payload=excluded.payload,revision=CASE WHEN school_stage.payload=excluded.payload THEN school_stage.revision ELSE school_stage.revision+1 END`, s.Received, raw)
	return s, e
}
func schoolCommand(db *sql.DB, op string) error {
	var s summary
	var e error
	var raw string
	switch op {
	case "sync", "bootstrap":
		var cfg bridge
		input, readErr := io.ReadAll(io.LimitReader(os.Stdin, 8193))
		if readErr != nil || len(input) > 8192 || decodeStrictJSON(input, &cfg, true) != nil {
			return errors.New("expected bridge configuration on stdin")
		}
		raw, e = cfg.fetch(context.Background(), &http.Transport{})
		if e == nil {
			if op == "bootstrap" {
				if e = validateSchool(raw); e != nil {
					return e
				}
			}
			s, e = stage(db, raw)
		}
	case "status":
		var at int64
		e = db.QueryRow(`SELECT received,payload FROM school_stage WHERE singleton=1`).Scan(&at, &raw)
		if e == nil {
			s, e = inspect(raw)
			s.Received = at
		}
	default:
		return errors.New("expected sync or status")
	}
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(s)
}

func (p *portal) settings(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		switch r.PostFormValue("action") {
		case "bridge":
			p.saveBridge(w, r)
			return
		case "bridge-clear":
			// Back to the boot-time handoff, or to trial mode when none exists.
			if _, e := p.db.Exec(`DELETE FROM bridge_cfg WHERE id=1`); e != nil {
				w.WriteHeader(503)
				return
			}
			http.Redirect(w, r, "/admin/settings", 303)
			return
		}
	}
	effective := p.bridge()
	enabled := effective.URL != "" && len(effective.Key) == 64
	if r.Method == "POST" {
		if !enabled || r.PostFormValue("action") != "sync" {
			http.Error(w, "اتصال مدرسه تنظیم نشده است", 400)
			return
		}
		if !p.syncing.TryLock() {
			http.Error(w, "همگام‌سازی در حال انجام است", 409)
			return
		}
		defer p.syncing.Unlock()
		err := p.refresh(r.Context())
		if errors.Is(err, errActive) {
			http.Error(w, "ابتدا کلاس‌های فعال را پایان دهید", 409)
			return
		}
		if err != nil {
			http.Error(w, "دریافت اطلاعات مدرسه ناموفق بود. اطلاعات قبلی حفظ شد. دوباره تلاش کنید.", 502)
			return
		}
		http.Redirect(w, r, "/admin/settings", 303)
		return
	}
	var at int64
	var raw string
	var s summary
	stamp := "هنوز انجام نشده"
	err := p.db.QueryRow(`SELECT received,payload FROM school_stage WHERE singleton=1`).Scan(&at, &raw)
	if err == nil {
		s, err = inspect(raw)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		stamp = time.Unix(at, 0).In(time.FixedZone("Tehran", 12600)).Format("2006/01/02 15:04")
	}
	pages.ExecuteTemplate(w, "settings.html", response{"Enabled": enabled, "EnabledAdmin": true, "BridgeURL": effective.URL, "Options": p.options(), "Stamp": stamp, "Stats": s, "School": p.brand(), "Brand": p.brand()})
}

var errActive = errors.New("active lessons")

func (p *portal) refresh(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	b := p.bridge()
	callCtx, cancelCall := context.WithTimeout(ctx, schoolCallTimeout)
	var raw string
	var err error
	p.runWithProgress(callCtx, func() {
		raw, err = b.fetch(callCtx, http.DefaultTransport)
	})
	cancelCall()
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var busy int
	if p.db.QueryRow(`SELECT count(*) FROM lessons WHERE closed=0 AND deadline>unixepoch()`).Scan(&busy) != nil || busy > 0 {
		return errActive
	}
	if err = validateSchool(raw); err != nil {
		return err
	}
	_, err = stage(p.db, raw)
	if err == nil {
		p.markProgress()
	}
	return err
}
func (p *portal) syncLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var next time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if !p.options().Auto || now.Before(next) || !p.syncing.TryLock() {
				continue
			}
			var last int64
			p.db.QueryRow(`SELECT received FROM school_stage WHERE singleton=1`).Scan(&last)
			if now.Unix()-last < 1800 {
				p.syncing.Unlock()
				continue
			}
			err := p.refresh(ctx)
			p.syncing.Unlock()
			msg := "دریافت موفق"
			if err != nil {
				msg = "ارتباط ناموفق؛ تلاش دوباره پس از پنج دقیقه"
				next = now.Add(5 * time.Minute)
				if errors.Is(err, errActive) {
					msg = "در انتظار پایان زنگ"
				}
			}
			p.db.Exec(`UPDATE automation SET status=? WHERE id=1`, msg)
		}
	}
}

// Refuse a cutover or refresh that would leave the school without a manager.
func validateSchool(raw string) error {
	s := parseSchool(raw)
	if s == nil {
		return errors.New("school: no unambiguous active academic year")
	}
	for _, admin := range s.Admins {
		if s.account("admin", "id", admin.S("id")).super() {
			return nil
		}
	}
	return errors.New("school: no active super administrator")
}
