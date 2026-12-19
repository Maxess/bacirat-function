package livecore

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConfirmedMedia(t *testing.T) {
	for _, mode := range []string{"ok", "replacement", "unknown", "stale"} {
		t.Run(mode, func(t *testing.T) {
			r := host(t)
			teacher, _ := join(t, r, "teacher", "T", true)
			pupil, _ := join(t, r, "pupil", "P", false)
			var writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var a struct {
					Room, Identity string
					Permission     *permission
				}
				if json.NewDecoder(req.Body).Decode(&a) != nil || a.Room != "local" || !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
					t.Error("bad RPC")
				}
				p := peer{Identity: a.Identity, State: "ACTIVE", SID: "P"}
				if a.Identity == "teacher" {
					p.SID = "T"
				} else if mode == "stale" {
					p.SID = "old"
				}
				if a.Permission != nil {
					n := writes.Add(1)
					p.Permission = *a.Permission
					if mode != "ok" {
						p.SID = "new"
					}
					if n == 2 && (p.Permission.Publish || p.Permission.Data) {
						t.Error("not reset")
					}
					if mode == "unknown" {
						w.WriteHeader(503)
						return
					}
				}
				json.NewEncoder(w).Encode(p)
			}))
			defer srv.Close()
			l := NewLiveKit("test", "secret")
			l.client.Transport = redirectTest{srv.Listener.Addr().String()}
			m := MediaController{Room: r, Transport: "local", SFU: l, ScreenAudio: true}
			if m.Grant(pupil, "pupil", "P", Mic) != ErrDenied {
				t.Fatal("pupil granted")
			}
			err := m.Grant(teacher, "pupil", "P", Mic|Screen|Write)
			switch mode {
			case "ok":
				if err != nil || writes.Load() != 1 {
					t.Fatal(err)
				}
			case "unknown":
				if !errors.Is(err, ErrMediaUnconfirmed) {
					t.Fatal(err)
				}
			case "stale":
				if err != ErrDenied || writes.Load() != 0 {
					t.Fatal(err)
				}
			default:
				if err != ErrDenied || writes.Load() != 2 {
					t.Fatal(err)
				}
			}
			if (pupil.Draw([]Point{{1, 2}}) == nil) != (mode == "ok") {
				t.Fatal("local permission inconsistent")
			}
		})
	}
}

type redirectTest struct{ host string }

func (r redirectTest) RoundTrip(req *http.Request) (*http.Response, error) {
	req.URL.Host = r.host
	return http.DefaultTransport.RoundTrip(req)
}
