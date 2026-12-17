package main

import (
	"baci/livecore"
	"context"
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime/pprof"
	"strconv"
	"syscall"
	"time"
)

func main() {
	origin := flag.String("origin", "", "exact HTTPS portal origin")
	socket := flag.String("socket", "/run/baci-live/control.sock", "private admission socket")
	dir := flag.String("journal", "", "optional private event journal directory")
	port := flag.Uint("port", 7896, "loopback port")
	media := flag.String("media-credentials", "", "optional private JSON for isolated media rooms only")
	network := flag.String("pion-config", "", "private JSON with Network and optional Capture")
	profile := flag.String("cpu-profile", "", "offline diagnostic profile (new private file; stop gracefully)")
	flag.Parse()
	if *profile != "" {
		f, err := os.OpenFile(*profile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			log.Fatal(err)
		}
		defer pprof.StopCPUProfile()
	}
	u, e := url.Parse(*origin)
	if e != nil || u.Scheme != "https" || u.Host == "" || *origin != "https://"+u.Host {
		log.Fatal("invalid origin")
	}
	g := livecore.NewGateway(*origin, *dir)
	if *network == "" {
		if e := g.ConfigureNetwork(livecore.Network{}); e != nil {
			log.Fatal(e)
		}
	}
	if *network != "" {
		info, e := os.Lstat(*network)
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
			log.Fatal("private Pion config required")
		}
		var cfg struct {
			Network livecore.Network
			Capture *livecore.Capture
			Movies  string
		}
		raw, e := os.ReadFile(*network)
		if e != nil || json.Unmarshal(raw, &cfg) != nil || g.ConfigureNetwork(cfg.Network) != nil {
			log.Fatal("invalid network")
		}
		if cfg.Movies != "" {
			d, e := os.Lstat(cfg.Movies)
			if cfg.Capture != nil || e != nil || !d.IsDir() || d.Mode().Perm()&0077 != 0 {
				log.Fatal("invalid private movie directory")
			}
			g.Movies = cfg.Movies
		}
		if c := cfg.Capture; c != nil {
			d, e := os.Lstat(c.Directory)
			if e != nil || !d.IsDir() || d.Mode().Perm()&0077 != 0 || c.Room.Epoch == "" || c.Room.Lesson == "" {
				log.Fatal("invalid capture scope")
			}
			g.Capture = c
		}
	}
	if *media != "" {
		info, err := os.Lstat(*media)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
			log.Fatal("private regular credentials file required")
		}
		raw, err := os.ReadFile(*media)
		var cfg struct {
			APIKey, APISecret string
			ScreenAudio       bool
		}
		if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg.APIKey == "" || cfg.APISecret == "" {
			log.Fatal("invalid media config")
		}
		g.SFU = livecore.NewLiveKit(cfg.APIKey, cfg.APISecret)
		g.ScreenAudio = cfg.ScreenAudio
	}
	syscall.Umask(0077)
	control, e := net.Listen("unix", *socket)
	if e != nil {
		log.Fatal(e)
	}
	defer control.Close()
	if e = os.Chmod(*socket, 0660); e != nil {
		log.Fatal(e)
	}
	public, e := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.FormatUint(uint64(*port), 10)))
	if e != nil {
		log.Fatal(e)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	serve := func(l net.Listener, h http.Handler) {
		s := &http.Server{Handler: h, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 8 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8192}
		if err := s.Serve(l); err != nil && ctx.Err() == nil {
			log.Print(err)
			cancel()
		}
	}
	stopSampling := make(chan struct{})
	sampleDone := make(chan struct{})
	go func() { defer close(sampleDone); g.SampleCapacity(stopSampling) }()
	go serve(control, http.HandlerFunc(g.Control))
	go serve(public, g)
	<-ctx.Done()
	control.Close()
	public.Close()
	close(stopSampling)
	<-sampleDone
	g.Stop()
}
