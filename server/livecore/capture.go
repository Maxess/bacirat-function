package livecore

import (
	"fmt"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4/pkg/media/ivfwriter"
	"github.com/pion/webrtc/v4/pkg/media/oggwriter"
	"log"
	"os"
	"strings"
	"time"
)

// One bounded, nonblocking queue per publisher. Only explicitly opted-in rooms.
type Capture struct {
	Room      Key
	Directory string
}
type sink interface {
	WriteRTP(*rtp.Packet) error
	Close() error
}

func (c *Capture) start(k Key, l *link) chan *rtp.Packet {
	if c == nil || c.Room != k || l.source == CameraLow {
		return nil
	}
	start := time.Now().UnixMilli()
	q := make(chan *rtp.Packet, 128)
	go func() {
		defer func() {
			for range q {
			}
		}()
		ext := "ivf"
		if l.audio() {
			ext = "ogg"
		}
		f, err := os.CreateTemp(c.Directory, fmt.Sprintf("%d-%d-*.%s.part", start, l.source, ext))
		if err != nil {
			log.Print("capture open failed")
			return
		}
		defer f.Close()
		var w sink
		if l.audio() {
			w, err = oggwriter.NewWith(f, 48000, 2)
		} else {
			w, err = ivfwriter.NewWith(f)
		}
		if err != nil {
			log.Print("capture init failed")
			return
		}

		for p := range q {
			if w.WriteRTP(p) != nil {
				w.Close()
				log.Print("capture write failed")
				return
			}
		}
		if w.Close() != nil || os.Rename(f.Name(), strings.TrimSuffix(f.Name(), ".part")) != nil {
			log.Print("capture finalization failed")
		}
	}()
	return q
}
