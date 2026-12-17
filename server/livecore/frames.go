package livecore

import (
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
)

// Isolate the recorder from reordered RTP, padding and retransmissions. Never
// feed fragments of a damaged reference frame into the IVF writer.
type frameGate struct {
	ordered         bool // ingress has already waited for retransmissions
	pending         map[uint16]*rtp.Packet
	next            uint16
	started, synced bool
	frame           []*rtp.Packet
	request         func()
}

func (g *frameGate) push(p *rtp.Packet, w sink) error {
	if g.pending == nil {
		g.pending = make(map[uint16]*rtp.Packet)
		g.next = p.SequenceNumber
	}
	if int16(p.SequenceNumber-g.next) < 0 {
		return nil
	}
	g.pending[p.SequenceNumber] = p
	return g.drain(w, false)
}
func (g *frameGate) drain(w sink, flush bool) error {
	for len(g.pending) > 0 {
		p := g.pending[g.next]
		if p == nil {
			if !g.ordered && !flush && len(g.pending) < 32 {
				return nil
			}
			var gap uint16 = 65535
			for n := range g.pending {
				if n-g.next < gap {
					gap = n - g.next
				}
			}
			g.next += gap
			g.reset()
			continue
		}
		delete(g.pending, g.next)
		g.next++
		if len(p.Payload) == 0 {
			continue
		}
		var v codecs.VP8Packet
		data, err := v.Unmarshal(p.Payload)
		if err != nil || len(data) == 0 {
			g.reset()
			continue
		}
		if v.S == 1 && v.PID == 0 {
			if len(g.frame) > 0 {
				g.reset()
			}
			if !g.synced && data[0]&1 != 0 {
				g.request()
				continue
			}
			g.started = true
		}
		if !g.started {
			continue
		}
		if len(g.frame) >= 512 || (len(g.frame) > 0 && p.Timestamp != g.frame[0].Timestamp) {
			g.reset()
			continue
		}
		g.frame = append(g.frame, p)
		if p.Marker {
			for _, part := range g.frame {
				if err := w.WriteRTP(part); err != nil {
					return err
				}
			}
			clear(g.frame)
			g.frame = g.frame[:0]
			g.started = false
			g.synced = true
		}
	}
	return nil
}
func (g *frameGate) reset() { g.started = false; g.synced = false; g.frame = nil; g.request() }
