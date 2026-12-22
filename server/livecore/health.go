package livecore

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Advisory only. Never journal these browser estimates or use them for rights.
type mediaRates struct{ Audio, Video, Frames, SendKbps, ReceiveKbps, Retries, Flows, Stalls int }

func (m *mediaRates) add(v mediaRates) {
	m.Audio += v.Audio
	m.Video += v.Video
	m.Frames += v.Frames
	m.SendKbps += v.SendKbps
	m.ReceiveKbps += v.ReceiveKbps
	m.Retries += v.Retries
	m.Flows += v.Flows
	m.Stalls += v.Stalls
}

type linkSample struct {
	media         *mediaRates
	speaking      *bool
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
type audience struct {
	Name   string
	Source Rights
	Count  int
}

// egressDetail attributes server-side fanout pressure to one publisher
// source: how many subscriber queues exist, how deep they are, and how many
// packets were shed (whole video frames or audio tail-drops).
type egressDetail struct {
	Name     string
	Source   Rights
	Bindings int
	Queued   int
	Drops    uint64
	Forced   uint64
	Slow     int
}
type roomHealth struct {
	Subscriptions int
	Audience      []audience `json:",omitempty"`
	mediaRates
	MediaReports                                                                       int
	Missing                                                                            []diagnostic `json:",omitempty"`
	Recording                                                                          bool
	Speaking, VoiceReports                                                             int
	Online, Mics, Cameras, Screens, Samples, Poor, MaxRTT, MaxLoss                     int
	Warning, LossSamples, LossSum, Connections, VoiceBundles, VideoBundles, Publishers int
	InDrops, EgressDrops, EgressForced, VoiceDrops, SlowRx                             int
	Details                                                                            []diagnostic   `json:",omitempty"`
	Egress                                                                             []egressDetail `json:",omitempty"`
	// Phase-3 recording health: per-session capture queue depth/age/write
	// latency and shed counts, plus the voice queue drain-age policy
	// (histogram buckets → P50/95/99, stale = skipped over voiceMaxAge).
	CaptureTracks, CaptureDepth, CaptureAgeMs, CaptureWriteMs int
	CaptureAudioDrops, CaptureVideoDrops, CaptureForced       int
	VoiceAgeMs, VoiceStale                                    int
	VoiceAgeBuckets                                           [8]int
	// Phase-4 always-on egress totals (the detail rows above stay behind
	// details=1; the controller needs these on every 5 s sample).
	EgressQueued, EgressBindings, EgressMuted int
}

// Unix control socket only. Copy references under the core lock, then read
// counters on each room actor without serializing the roster or whiteboard.
func (g *Gateway) health(w http.ResponseWriter, req *http.Request) {
	details := req.URL.Query().Get("details") == "1"
	result, _ := g.snapshotHealth(req.Context(), details)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	if req.URL.Query().Get("capacity") == "1" {
		json.NewEncoder(w).Encode(map[string]any{"live": result, "series": g.load.snapshot(), "models": g.load.models(float64(time.Now().UnixMilli()) / 1000)})
		return
	}
	json.NewEncoder(w).Encode(result)
}
func (g *Gateway) snapshotHealth(ctx context.Context, details bool) (map[string]roomHealth, bool) {
	result := map[string]roomHealth{}
	// Roster construction can include disk I/O. Do not let a contended core
	// mutex bypass the caller's cancellation deadline.
	if !g.core.mu.TryLock() {
		return result, false
	}
	var rooms []*Room
	for name, r := range g.core.rooms {
		if strings.HasPrefix(name, "pion:bell-") {
			rooms = append(rooms, r)
		}
	}
	g.core.mu.Unlock()
	for _, r := range rooms {
		if ctx.Err() != nil {
			return result, false
		}
		h := roomHealth{}
		err := r.doContext(ctx, func(st *state) error {
			h.Recording = st.movie != nil
			// Capture durability/queue health for every live segment.
			if st.movie != nil {
				tracks, depth, age, write, ad, vd, fd := st.movie.captureStats()
				h.CaptureTracks = tracks
				h.CaptureDepth, h.CaptureAgeMs, h.CaptureWriteMs = int(depth), int(age), int(write)
				h.CaptureAudioDrops, h.CaptureVideoDrops, h.CaptureForced = int(ad), int(vd), int(fd)
			}
			counts := map[*link]int{}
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
					// Server-side fanout pressure (publisher's own links only;
					// subscribers share the same track object by reference).
					if l.upstream == nil && l.listen == nil {
						if n := l.inDrops.Load(); n > 0 {
							h.InDrops += int(n)
						}
						if et, ok := l.track.(*egressTrack); ok {
							st := et.stats()
							h.EgressDrops += int(st.Drops)
							h.EgressForced += int(st.Forced)
							h.SlowRx += st.Slow
							h.EgressQueued += st.Queued
							h.EgressBindings += st.Bindings
							h.EgressMuted += int(st.Muted)
							if details {
								h.Egress = append(h.Egress, egressDetail{
									Name: s.member.Name, Source: l.source,
									Bindings: st.Bindings, Queued: st.Queued,
									Drops: st.Drops, Forced: st.Forced, Slow: st.Slow,
								})
							}
						}
					}
					if vt, ok := l.track.(*voiceTrack); ok && l.listen != nil {
						h.VoiceDrops += int(vt.drops.Load())
						h.VoiceStale += int(vt.stale.Load())
						if m := int(vt.ageMax.Load() / 1000); m > h.VoiceAgeMs {
							h.VoiceAgeMs = m
						}
						for i := range vt.ageHist {
							h.VoiceAgeBuckets[i] += int(vt.ageHist[i].Load())
						}
					}
					add := func(src *link) {
						if src != nil && !src.stopped.Load() {
							h.Subscriptions++
							if details {
								counts[src]++
							}
						}
					}
					add(l.upstream)
					if l.camera != nil && !l.cameraPaused.Load() {
						add(l.camera)
					}
					if l.listen != nil {
						voice := func(sub *link) {
							if src := sub.listen.owner.Load(); src != nil && src.peer != s {
								add(src)
							}
						}
						voice(l)
						for _, sub := range l.extra {
							voice(sub)
						}
					}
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
					if q.media != nil && time.Since(q.at) < 16*time.Second {
						h.MediaReports++
						h.add(*q.media)
					}
					if q.speaking != nil && time.Since(q.at) < 15*time.Second && s.member.Sources&Mic != 0 {
						h.VoiceReports++
						if *q.speaking {
							h.Speaking++
						}
					}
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
				} else if details {
					h.Missing = append(h.Missing, diagnostic{Name: s.member.Name, Staff: s.member.Staff})
				}
			}
			if details {
				for _, s := range st.people {
					for _, l := range s.links {
						if l.connected && l.upstream == nil && l.listen == nil && !l.stopped.Load() && l.source != ArchiveBoard {
							h.Audience = append(h.Audience, audience{s.member.Name, l.source, counts[l]})
						}
					}
				}
			}
			return nil
		})
		if err == nil {
			result[r.key.Epoch] = h
		}
	}
	return result, len(result) == len(rooms)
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
