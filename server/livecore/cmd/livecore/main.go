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
	flag.Parse()
	u, e := url.Parse(*origin)
	if e != nil || u.Scheme != "https" || u.Host == "" || *origin != "https://"+u.Host {
		log.Fatal("invalid origin")
	}
	g := livecore.NewGateway(*origin, *dir)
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
	go serve(control, http.HandlerFunc(g.Control))
	go serve(public, g)
	<-ctx.Done()
	control.Close()
	public.Close()
	g.Stop()
}
