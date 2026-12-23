// Native single-school pilot. Run from a private state directory.
package main

import (
	"baci/livecore"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web
var web embed.FS
var pages = template.Must(template.ParseFS(web, "web/*.html"))

const schema = `CREATE TABLE IF NOT EXISTS limits(id INTEGER PRIMARY KEY,seats INTEGER CHECK(seats BETWEEN 4 AND 220)); INSERT OR IGNORE INTO limits VALUES(1,220);
CREATE TABLE IF NOT EXISTS history(id TEXT PRIMARY KEY,started INTEGER,payload TEXT);
CREATE TABLE IF NOT EXISTS guests(code BLOB PRIMARY KEY,epoch TEXT,expires INTEGER,session BLOB UNIQUE,identity TEXT);
CREATE TABLE IF NOT EXISTS guest_links(epoch TEXT PRIMARY KEY,code TEXT NOT NULL,expires INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS guest_sessions(token BLOB PRIMARY KEY,epoch TEXT NOT NULL,identity TEXT NOT NULL,expires INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS films(epoch TEXT PRIMARY KEY,state TEXT NOT NULL,delivery TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS automation(id INTEGER PRIMARY KEY,enabled INTEGER,status TEXT DEFAULT '');
INSERT OR IGNORE INTO automation(id,enabled) VALUES(1,0);
CREATE TABLE IF NOT EXISTS selected(epoch TEXT,book TEXT,PRIMARY KEY(epoch,book));
CREATE TABLE IF NOT EXISTS docs(doc TEXT PRIMARY KEY,epoch TEXT NOT NULL,name TEXT NOT NULL,mime TEXT NOT NULL,pages INTEGER NOT NULL,bytes INTEGER NOT NULL,resource TEXT); CREATE INDEX IF NOT EXISTS docs_epoch ON docs(epoch);
CREATE TABLE IF NOT EXISTS classdocs(class TEXT,doc TEXT,name TEXT,mime TEXT,pages INTEGER,bytes INTEGER,owner TEXT,created INTEGER,PRIMARY KEY(class,doc));
CREATE TABLE IF NOT EXISTS xclasses(id INTEGER PRIMARY KEY,kind TEXT NOT NULL,grade INTEGER NOT NULL DEFAULT 0,name TEXT NOT NULL,xkey TEXT NOT NULL,year TEXT NOT NULL,created_by TEXT NOT NULL,created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_cfg(id INTEGER PRIMARY KEY CHECK(id=1),url TEXT NOT NULL,key TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS roll(epoch TEXT PRIMARY KEY,meta TEXT NOT NULL,sent INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS preferences(id INTEGER PRIMARY KEY,strict INTEGER,minimum INTEGER,features TEXT DEFAULT '{}');
INSERT OR IGNORE INTO preferences(id,strict,minimum,features) VALUES(1,0,5,'{}');

CREATE TABLE IF NOT EXISTS attempts(name BLOB PRIMARY KEY,minute INTEGER,n INTEGER); CREATE TABLE IF NOT EXISTS school_sessions(token BLOB PRIMARY KEY,role TEXT,person TEXT,version TEXT,expires INTEGER);
CREATE TABLE IF NOT EXISTS lessons(epoch TEXT PRIMARY KEY,slot TEXT,title TEXT,teacher TEXT,started INTEGER,deadline INTEGER,closed INTEGER DEFAULT 0,recording INTEGER DEFAULT 0,closed_at INTEGER);
CREATE TABLE IF NOT EXISTS blocked(identity TEXT PRIMARY KEY,at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS report_retry(epoch TEXT PRIMARY KEY,attempts INTEGER NOT NULL DEFAULT 0,next_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS users(id INTEGER PRIMARY KEY,login TEXT UNIQUE NOT NULL,hash BLOB NOT NULL,staff INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sessions(token BLOB PRIMARY KEY,uid INTEGER REFERENCES users(id),expires INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS bells(epoch TEXT PRIMARY KEY,deadline INTEGER NOT NULL,closed INTEGER DEFAULT 0);
CREATE INDEX IF NOT EXISTS lessons_active_slot ON lessons(slot,closed,deadline);
CREATE INDEX IF NOT EXISTS lessons_recording_queue ON lessons(recording,closed,deadline,started);
CREATE INDEX IF NOT EXISTS bells_active ON bells(closed,deadline);
CREATE INDEX IF NOT EXISTS roll_outbox ON roll(sent,epoch);`

type portal struct {
	encoderMu           sync.Mutex
	encoding            string
	stopEncoder         context.CancelFunc
	shipping            sync.Mutex
	books               shelf
	bookList            []edition
	booksMu             sync.RWMutex
	bookDial            func(network, addr string) (net.Conn, error)
	db                  *sql.DB
	g                   *livecore.Gateway
	title               string
	mu                  sync.Mutex
	jobs                chan struct{}
	schoolBridge        bridge
	syncing             sync.Mutex
	schoolMu            sync.RWMutex
	schoolCacheRevision int64
	schoolCache         *school
	schoolCacheValid    bool
	lessonDir           string
	resourceDir         string
	// recovered holds the boot-time crash-recovery summary, surfaced on
	// the monitor pulse so partial reconstructions are never invisible.
	recovered livecore.RecoverSummary
	// joinSubs wakes the pupils' «ورود به کلاس» streams the moment a
	// class opens or closes; joinTick is their recheck period (tests
	// shrink it).
	joinMu   sync.Mutex
	joinSubs map[chan struct{}]struct{}
	joinTick time.Duration
	// progress feeds the process watchdog; it is never used for job ordering.
	progress chan struct{}
}
type actor struct {
	Guest         bool
	CameraAllowed bool
	ID, Title     string
	School        string
	Slot          string
	Staff         bool
	// Veil marks a dashboard-driven entry: the classroom lifts the join
	// transition's veil on its first paint.
	Veil bool
}

func token(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }
func check(e error) {
	if e != nil {
		log.Fatal(e)
	}
}

// readNetworkConfig reads a private, owner-only JSON Network. Omitted fields
// retain the command-line defaults; TURN secrets never enter argv or logs.
func readNetworkConfig(path string, base livecore.Network) (livecore.Network, error) {
	if path == "" {
		return base, nil
	}
	info, err := os.Lstat(path)
	if err != nil || !privateRegularFile(info) || info.Size() > 4096 {
		return base, fmt.Errorf("private network config required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return base, err
	}
	cfg := base
	if err := decodeStrictJSON(raw, &cfg, true); err != nil {
		return base, fmt.Errorf("invalid network config")
	}
	return cfg, nil
}

// splitMode selects the execution mode from the first argument: `baci core`
// (default, identical to the pre-split invocation) or `baci worker`. The
// subcommand is stripped before flag.Parse so every existing flag, unit and
// script keeps working unchanged.
func splitMode(args []string) (string, []string) {
	if len(args) > 1 && (args[1] == "core" || args[1] == "worker") {
		return args[1], append(args[:1:1], args[2:]...)
	}
	return "core", args
}

// filmMigrations add cross-process job ownership to the existing queue. Each
// statement is idempotent-guarded (duplicate column tolerated) so upgrades of
// an existing baci.db and fresh installs converge on the same schema, and a
// rollback to an older binary simply ignores the extra columns.
var filmMigrations = []string{
	`ALTER TABLE films ADD COLUMN owner TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE films ADD COLUMN lease_until INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE films ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE films ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE films ADD COLUMN send_target TEXT NOT NULL DEFAULT ''`,
}

func migrateFilms(db *sql.DB) {
	for _, migration := range filmMigrations {
		if _, e := db.Exec(migration); e != nil && !strings.Contains(strings.ToLower(e.Error()), "duplicate column") {
			log.Fatal(e)
		}
	}
}

func main() {
	mode, args := splitMode(os.Args)
	os.Args = args
	syscall.Umask(0077)
	origin := flag.String("origin", "", "HTTPS origin")
	listen := flag.String("listen", ":8443", "TLS address")
	proxy := flag.Bool("local-proxy", false, "HTTP only behind local HTTPS proxy on 127.0.0.1:7896")
	udp := flag.Uint("udp", 18969, "shared UDP port (0 disables the shared mux)")
	networkConfig := flag.String("network-config", "", "private JSON Network for NAT/TURN; overrides -udp/-ip")
	schoolConfig := flag.String("school-config", defaultSchoolBridgeConfig, "private school bridge URL/key JSON; optional")
	healthSocket := flag.String("health-socket", "", "private Unix health socket (systemd units set a per-process path)")
	watchdogInterval := flag.Duration("watchdog-interval", 10*time.Second, "maximum interval between progress watchdog notifications")
	ip := flag.String("ip", "", "public IPv4 for NAT")
	title := flag.String("title", "کلاس ۴۵", "room name")
	add := flag.String("add", "", "create user and print generated password")
	admin := flag.Bool("admin", false, "create settings administrator")
	staff := flag.Bool("teacher", false, "create teacher")
	school := flag.String("school", "", "sync (JSON configuration via stdin) or status")
	history := flag.Bool("import-history", false, "read completed reports from stdin")
	flag.Parse()
	if *udp > 65535 {
		log.Fatal("UDP port must be between 0 and 65535")
	}
	db, e := sql.Open("sqlite3", "file:baci.db?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000")
	check(e)
	defer db.Close()
	db.SetMaxOpenConns(1)
	if *school != "" {
		check(schoolCommand(db, *school))
		return
	}
	_, e = db.Exec(`CREATE TABLE IF NOT EXISTS preferences(id INTEGER PRIMARY KEY,strict INTEGER,minimum INTEGER,features TEXT DEFAULT '{}')`)
	check(e)
	if _, e = db.Exec(`ALTER TABLE preferences ADD COLUMN features TEXT NOT NULL DEFAULT '{}'`); e != nil && !strings.Contains(strings.ToLower(e.Error()), "duplicate column") {
		log.Fatal(e)
	}
	_, e = db.Exec(schema)
	check(e)
	migrateFilms(db)
	check(ensureSchoolStage(db))
	for _, migration := range []string{`ALTER TABLE lessons ADD COLUMN closed_at INTEGER`} {
		if _, e = db.Exec(migration); e != nil && !strings.Contains(strings.ToLower(e.Error()), "duplicate column") {
			log.Fatal(e)
		}
	}
	_, e = db.Exec(`INSERT OR IGNORE INTO preferences(id,strict,minimum,features) VALUES(1,0,5,'{}')`)
	check(e)
	if *history {
		check(importHistory(db, os.Stdin))
		return
	}
	if *add != "" {
		pass := token(16)
		h, e := bcrypt.GenerateFromPassword([]byte(pass), 11)
		check(e)
		role := 0
		if *staff {
			role = 1
		}
		if *admin {
			role = 2
		}
		_, e = db.Exec(`INSERT INTO users(login,hash,staff) VALUES(?,?,?)`, *add, h, role)
		check(e)
		fmt.Println(pass)
		return
	}
	if mode == "core" {
		u, e := url.Parse(*origin)
		if e != nil || u.Hostname() == "" || *origin != "https://"+u.Host {
			log.Fatal("expected HTTPS origin")
		}
	}
	schoolBridge, e := loadSchoolBridge(*schoolConfig)
	check(e)
	if mode == "worker" {
		// Deferred-job half of the same binary: no HTTPS listener, no Pion,
		// no certificate requirement — a live classroom never depends on it.
		if e := runWorker(workerOptions{db: db, title: *title, origin: *origin, bridge: schoolBridge, healthSocket: *healthSocket, watchdogInterval: *watchdogInterval}); e != nil {
			log.Fatal(e)
		}
		return
	}
	check(os.MkdirAll("journal", 0700))
	g := livecore.NewGateway(*origin, "journal")
	netCfg, e := readNetworkConfig(*networkConfig, livecore.Network{SharedUDP: uint16(*udp), PublicIP: *ip})
	check(e)
	check(g.ConfigureNetwork(netCfg))
	// The server drain has its own deadline. Never let a second, deferred
	// synchronous Stop wait forever on a room actor after that deadline.
	stopFinished := make(chan struct{})
	var stopOnce sync.Once
	stopGateway := func() {
		stopOnce.Do(func() {
			defer close(stopFinished)
			g.Stop()
		})
	}
	defer func() {
		select {
		case <-stopFinished:
		default:
			go stopGateway()
		}
	}()
	check(os.MkdirAll("movies", 0700))
	g.Movies = "movies"
	// Crash recovery before any room opens: valid .part files are finalized
	// under their recovered names, invalid ones parked as .corrupt, live
	// writers untouched. Idempotent — the worker runs the same scan.
	recSum := livecore.RecoverMovies("movies")
	if recSum.Finalized+recSum.Corrupt > 0 {
		log.Printf("recovery: %d finalized, %d corrupt, %d skipped", recSum.Finalized, recSum.Corrupt, recSum.Skipped)
	}
	check(os.MkdirAll("lessons", 0700))
	check(os.MkdirAll("resources", 0700))
	books, bookList := readBooks()
	p := &portal{books: books, bookList: bookList, db: db, g: g, title: *title, jobs: make(chan struct{}, 2), schoolBridge: schoolBridge, lessonDir: "lessons", resourceDir: "resources", recovered: recSum}
	g.QualityConfig = p.qualityConfig
	// Phase-4 adaptive capacity: validated config from preferences (safe
	// default = shadow) and the worker backlog feed. Enforcement changes
	// only through the administrator setting.
	if cfg := p.adaptiveConfig(); cfg != nil {
		if e := g.SetAdaptive(*cfg); e != nil {
			log.Printf("adaptive config rejected, keeping defaults: %v", e)
		}
	}
	srv := http.Server{Addr: *listen, Handler: p.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 240 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	// Worker backlog → controller: one aggregate SELECT every 30 s, never a
	// write; core and worker measurements stay separate (worker cgroup is
	// read by the engine's own telemetry).
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				var working, queued int
				if p.db.QueryRow(`SELECT count(*) FILTER (WHERE state='working'), count(*) FILTER (WHERE state IS NULL) FROM films`).Scan(&working, &queued) == nil {
					g.SetBacklog(int64(working), int64(queued))
				}
			}
		}
	}()
	// Film rendering returns to the core, as it was before the execution-mode
	// split: the core service has no worker CPU, memory, I/O or task quota.
	// Attendance, delivery and cleanup remain in `baci worker`.
	p.progress = make(chan struct{}, 1)
	g.SetSampleHook(p.markProgress)
	go p.filmLoop(ctx)
	sampled := make(chan struct{})
	go func() { defer close(sampled); g.SampleCapacity(ctx.Done()) }()
	defer func() { cancel(); <-sampled }()
	go p.syncLoop(ctx)
	if e := runCoreServer(ctx, &srv, *listen, *proxy, *healthSocket, p.progress, *watchdogInterval, stopGateway); e != nil {
		log.Fatal(e)
	}
}
func (p *portal) routes() http.Handler {
	m := http.NewServeMux()
	for _, path := range []string{"GET /guest", "POST /guest", "GET /guest/room", "POST /guest/room"} {
		m.HandleFunc(path, p.guest)
	}
	m.HandleFunc("GET /pdf", pdfResources)
	m.Handle("GET /live/ws", p.g)
	m.Handle("GET /web/", http.FileServerFS(web))
	m.HandleFunc("POST /login", p.login)
	m.HandleFunc("GET /portal", p.dashboard)
	m.HandleFunc("GET /portal/join-events", p.joinEvents)
	m.HandleFunc("POST /xclass", p.xclass)
	m.HandleFunc("GET /lesson", p.lesson)
	m.HandleFunc("POST /lesson", p.lesson)
	m.HandleFunc("POST /upload", p.upload)
	m.HandleFunc("POST /logout", p.logout)
	m.HandleFunc("POST /admin/send", p.room)
	m.HandleFunc("GET /admin/pulse", p.room)
	m.HandleFunc("POST /admin/close", p.room)
	m.HandleFunc("GET /admin/films", p.room)
	m.HandleFunc("POST /admin/films", p.room)
	m.HandleFunc("POST /admin/options", p.room)
	m.HandleFunc("POST /admin/books", p.room)
	m.HandleFunc("GET /books/pdf", p.bookPDFRoute)
	m.HandleFunc("GET /admin/users", p.room)
	m.HandleFunc("POST /admin/users/toggle", p.room)
	m.HandleFunc("GET /{$}", p.room)
	m.HandleFunc("POST /ticket", p.room)
	m.HandleFunc("GET /admin/settings", p.room)
	m.HandleFunc("POST /admin/settings", p.room)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webAsset := strings.HasPrefix(r.URL.Path, "/web/")
		publicResource := webAsset || r.URL.Path == "/pdf"
		// Errors and all personal/API responses remain private by default.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; media-src 'self' blob:; connect-src 'self' wss://"+r.Host+"; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if "https://"+r.Host != p.g.Origin || r.Method == "POST" && r.Header.Get("Origin") != p.g.Origin {
			w.WriteHeader(403)
			return
		}
		if webAsset {
			// Embedded JS/CSS/fonts are shared by every visitor. Bounded freshness
			// avoids a request for every asset while allowing prompt deployment.
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		bodyLimit := int64(4096)
		if r.URL.Path == "/admin/books" {
			bodyLimit = 9 << 20 // 8 MB PDF + multipart form margin
		}
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		if !publicResource && r.URL.Path != "/logout" {
			r = p.identifySchoolRequest(r)
			if u := p.requestSchoolSession(r); u != nil && (u.Role == "student" || u.Role == "teacher") {
				var blocked int
				if p.db.QueryRow(`SELECT 1 FROM blocked WHERE identity=?`, u.Role+"-"+u.ID).Scan(&blocked) == nil {
					http.Error(w, "دسترسی این حساب توسط مدیر مدرسه غیرفعال شده است.", 403)
					return
				}
			}
		}
		m.ServeHTTP(w, r)
	})
}
func (p *portal) login(w http.ResponseWriter, r *http.Request) {
	select {
	case p.jobs <- struct{}{}:
		defer func() { <-p.jobs }()
	default:
		p.loginPage(w, r, 429, "تعداد درخواست‌ها زیاد است. یک دقیقه دیگر امتحان کنید.")
		return
	}
	var uid int
	var h []byte
	if r.ParseForm() != nil {
		p.loginPage(w, r, 400, "اطلاعات فرم کامل نیست.")
		return
	}
	loginKey := sha256.Sum256([]byte(adminKey(r.PostForm.Get("user"))))
	var count int
	if p.db.QueryRow(`INSERT INTO attempts VALUES(?,unixepoch()/60,1) ON CONFLICT(name) DO UPDATE SET n=CASE WHEN minute=excluded.minute THEN n+1 ELSE 1 END,minute=excluded.minute RETURNING n`, loginKey[:]).Scan(&count) != nil || count > 15 {
		p.loginPage(w, r, 429, "تعداد درخواست‌ها زیاد است. یک دقیقه دیگر امتحان کنید.")
		return
	}
	if role := r.PostForm.Get("role"); role != "" {
		p.schoolLogin(w, r, role)
		return
	}
	// A fresh local administrator must remain able to manage the school bridge
	// after the first signed snapshot is staged. School-role login still requires
	// an explicit role; only a valid local credential bypasses that choice.
	localErr := p.db.QueryRow(`SELECT id,hash FROM users WHERE login=?`, r.PostForm.Get("user")).Scan(&uid, &h)
	localOK := localErr == nil && bcrypt.CompareHashAndPassword(h, []byte(r.PostForm.Get("password"))) == nil
	if !localOK && p.loadSchool() != nil {
		p.loginPage(w, r, 400, "نقش مدرسه را انتخاب کنید.")
		return
	}
	if !localOK {
		p.loginPage(w, r, 401, "نام کاربری یا رمز درست نیست.")
		return
	}
	p.logoutTokens(r)
	t := token(32)
	hash := sha256.Sum256([]byte(t))
	_, err := p.db.Exec(`DELETE FROM sessions WHERE expires<=unixepoch()`)
	if err == nil {
		_, err = p.db.Exec(`INSERT INTO sessions VALUES(?,?,unixepoch()+28800)`, hash[:], uid)
	}
	if err != nil {
		p.loginPage(w, r, 503, "ایجاد نشست انجام نشد.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "__Host-baci", Value: t, Secure: true, HttpOnly: true, Path: "/", SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", 303)
}
func (p *portal) room(w http.ResponseWriter, r *http.Request) {
	c, e := r.Cookie("__Host-baci")
	var uid int
	var name string
	var access int
	a := actor{Title: p.title, School: p.brand()}
	if e == nil {
		h := sha256.Sum256([]byte(c.Value))
		e = p.db.QueryRow(`SELECT id,login,staff FROM users JOIN sessions ON uid=id WHERE token=? AND expires>unixepoch()`, h[:]).Scan(&uid, &name, &access)
	}
	if e != nil && c != nil && strings.HasPrefix(r.URL.Path, "/admin/") {
		u := p.requestSchoolSession(r)
		if u != nil && (u.super() || u.Role == "admin" && r.URL.Path == "/admin/books") {
			access = 2
			e = nil
		} else if u != nil {
			w.WriteHeader(403)
			return
		}
	}
	if e != nil && c != nil && r.Method == "GET" && r.URL.Path == "/" && p.requestSchoolSession(r) != nil {
		http.Redirect(w, r, "/portal", 303)
		return
	}
	if e != nil {
		if r.URL.Path == "/admin/pulse" {
			w.WriteHeader(401)
			return
		}
		if r.Method == "GET" {
			p.loginPage(w, r, 200, "")
		} else {
			w.WriteHeader(401)
		}
		return
	}
	if access == 2 && r.URL.Path == "/" {
		http.Redirect(w, r, "/portal", 303)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/admin/") {
		if access != 2 {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/admin/pulse" {
			p.pulse(w, r)
			return
		}
		if r.URL.Path == "/admin/close" {
			p.closeLesson(w, r)
			return
		}
		if r.URL.Path == "/admin/users" || r.URL.Path == "/admin/users/toggle" {
			p.users(w, r)
			return
		}
		if r.URL.Path == "/admin/films" {
			p.films(w, r)
			return
		}
		if r.URL.Path == "/admin/send" {
			p.sendReport(w, r)
			return
		}
		if r.URL.Path == "/admin/options" {
			p.saveOptions(w, r)
			return
		}
		if r.URL.Path == "/admin/books" {
			p.adminBooks(w, r)
			return
		}
		p.settings(w, r)
		return
	}
	if access != 0 && access != 1 {
		w.WriteHeader(403)
		return
	}
	a.Staff = access == 1
	role := "student"
	if a.Staff {
		role = "teacher"
	}
	a.ID = fmt.Sprintf("%s-%d", role, uid)
	if r.Method == "GET" {
		pages.ExecuteTemplate(w, role+".html", a)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	var b struct {
		Action, Epoch, Slot string
		Class               int
	}
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Class != 1 {
		w.WriteHeader(400)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	result, code := p.admit(a, name, b.Action, b.Epoch, b.Slot)
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(result)
}

type response map[string]any

func (p *portal) admit(a actor, name, action, epoch, slot string) (response, int) {
	if action != "pion-ticket" && (!a.Staff || action != "pion-close" && (action != "pion-open" || slot != "11")) {
		return response{"message": "عملیات مجاز نیست"}, 403
	}
	var q livecore.Request
	err := p.db.QueryRow(`SELECT epoch,deadline FROM bells WHERE closed=0 AND deadline>unixepoch() ORDER BY deadline DESC LIMIT 1`).Scan(&q.Epoch, &q.Deadline)
	if err == sql.ErrNoRows {
		if action != "pion-open" {
			return response{"ok": true, "waiting": true}, 200
		}
		q.Epoch = token(12)
		q.Deadline = time.Now().Add(90 * time.Minute).Unix()
		_, err = p.db.Exec(`INSERT INTO bells(epoch,deadline) VALUES(?,?)`, q.Epoch, q.Deadline)
	}
	if err != nil {
		return nil, 503
	}
	if epoch != "" && epoch != q.Epoch {
		return nil, 410
	}
	q.Lesson = "pion:bell-1-" + q.Epoch
	if action == "pion-close" {
		if epoch == "" {
			return nil, 400
		}
		if err = p.g.EndNative(livecore.Key{Lesson: q.Lesson, Epoch: q.Epoch}); err != nil {
			return nil, 503
		}
		if _, err = p.db.Exec(`UPDATE bells SET closed=1 WHERE epoch=?`, epoch); err != nil {
			return nil, 503
		}
		return response{"ok": true}, 200
	}
	q.Name = name
	q.Staff = a.Staff
	q.User = a.ID
	q.SID = token(16)
	ticket, err := p.g.AdmitNative(q)
	if err != nil {
		return nil, 503
	}
	return response{"ok": true, "ticket": ticket, "epoch": q.Epoch, "endsAt": q.Deadline, "period": "زنگ کلاس", "subject": p.title}, 200
}
