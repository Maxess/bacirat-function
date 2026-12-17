package livecore

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Advisory only. Never journal these browser estimates or use them for rights.
type linkSample struct {
	at            time.Time
	rtt, loss     int
	receive, send *int
	missing       bool
}
type diagnostic struct {
	Name                  string
	Staff                 bool
	RTT, Loss             int
	NoLossData            bool
	ReceiveLoss, SendLoss *int
}
type roomHealth struct {
	Online, Mics, Cameras, Screens, Samples, Poor, MaxRTT, MaxLoss                     int
	Warning, LossSamples, LossSum, Connections, VoiceBundles, VideoBundles, Publishers int
	Details                                                                            []diagnostic `json:",omitempty"`
}

// Unix control socket only. Copy references under the core lock, then read
// counters on each room actor without serializing the roster or whiteboard.
func (g *Gateway) health(w http.ResponseWriter, req *http.Request) {
	details := req.URL.Query().Get("details") == "1"
	g.core.mu.Lock()
	var rooms []*Room
	for name, r := range g.core.rooms {
		if strings.HasPrefix(name, "pion:bell-") {
			rooms = append(rooms, r)
		}
	}
	g.core.mu.Unlock()
	result := map[string]roomHealth{}
	for _, r := range rooms {
		if req.Context().Err() != nil {
			return
		}
		h := roomHealth{}
		err := r.do(func(st *state) error {
			for _, s := range st.people {
				h.Online++
				if s.member.Sources&(Mic|Camera|Screen|ScreenSound) != 0 {
					h.Publishers++
				}
				for _, l := range s.links {
					if !l.connected || l.stopped.Load() {
						continue
					}
					h.Connections++
					if len(l.extra) > 0 {
						h.VoiceBundles++
					}
					if l.camera != nil && l.source == Camera|Screen {
						h.VideoBundles++
					}
				}
				if s.member.Sources&Mic != 0 {
					h.Mics++
				}
				if s.member.Sources&Camera != 0 {
					h.Cameras++
				}
				if s.member.Sources&Screen != 0 {
					h.Screens++
				}
				if q := s.quality.Load(); q != nil && time.Since(q.at) < 30*time.Second {
					h.Samples++
					if !q.missing {
						h.LossSamples++
						h.LossSum += q.loss
					}
					if details {
						h.Details = append(h.Details, diagnostic{s.member.Name, s.member.Staff, q.rtt, q.loss, q.missing, q.receive, q.send})
					}
					h.MaxRTT = max(h.MaxRTT, q.rtt)
					h.MaxLoss = max(h.MaxLoss, q.loss)
					if q.rtt > 450 || q.loss > 70 {
						h.Poor++
					} else if q.loss >= 25 || q.rtt >= 250 {
						h.Warning++
					}
				}
			}
			return nil
		})
		if err == nil {
			result[r.key.Epoch] = h
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// A renewal is only a hint. Only actual screen subscribers can request it;
// coalesce all viewers, without recording their identity or broadcasting events.
func (s *Session) requestScreenLayer() error {
	return s.apply(func(st *state) error {
		now := time.Now()
		for _, l := range s.links {
			if !l.connected || l.upstream == nil || (l.source != Screen && l.source != ScreenLow) {
				continue
			}
			for _, p := range st.people {
				if now.Sub(p.lastDemand) < 8*time.Second || p.member.Sources&Screen == 0 {
					continue
				}
				for _, pub := range p.links {
					if pub == l.upstream {
						select {
						case p.screenDemand <- struct{}{}:
							p.lastDemand = now
						default:
						}
						break
					}
				}
			}
		}
		return nil
	})
}
