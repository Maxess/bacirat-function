package livecore

import (
	"fmt"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4/pkg/media/ivfwriter"
	"github.com/pion/webrtc/v4/pkg/media/oggwriter"
	"log"
	"os"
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
		f, err := os.CreateTemp(c.Directory, fmt.Sprintf("%d-%d-*.%s", time.Now().UnixMilli(), l.source, ext))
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
		defer w.Close()
		for p := range q {
			if w.WriteRTP(p) != nil {
				log.Print("capture write failed")
				return
			}
		}
	}()
	return q
}
