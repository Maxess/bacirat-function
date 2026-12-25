package livecore

import (
	"bufio"
	"fmt"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4/pkg/media/ivfwriter"
	"github.com/pion/webrtc/v4/pkg/media/oggwriter"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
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

func (c *Capture) start(k Key, l *link, composite bool) chan arrival {
	return c.segment(k, l, composite, nil)
}
func (c *Capture) segment(k Key, l *link, composite bool, end *int64) chan arrival {
	if c == nil || c.Room != k || l.source == CameraLow || l.source == ScreenLow || (composite && !l.audio() && l.source != ArchiveBoard) {
		return nil
	}
	start := time.Now().UnixMilli()
	source := l.source
	if composite && source == ArchiveBoard {
		source = 128
	}
	q := make(chan arrival, 256)
	go func() {
		defer func() {
			for range q {
			}
		}()
		ext := "ivf"
		if l.audio() {
			ext = "ogg"
		}
		f, err := os.CreateTemp(c.Directory, fmt.Sprintf("%d-%d-*.%s.part", start, source, ext))
		if err != nil {
			log.Print("capture open failed")
			return
		}
		defer f.Close()
		var w sink
		if l.audio() {
			w, err = oggwriter.NewWith(&audioBuffer{bufio.NewWriterSize(f, 4096), f}, 48000, 2)
		} else {
			w, err = ivfwriter.NewWith(f, ivfwriter.WithFrameRate(1, 90000), ivfwriter.WithDirectPTS())
		}
		if err != nil {
			log.Print("capture init failed")
			return
		}

		// Reserve room for the journal/DB. A partial file prevents delivery.
		nextCheck := time.Now()
		gate := frameGate{request: l.keyframe, ordered: true}
		clock := &captureClock{sink: w, audio: l.audio()}
		var shift time.Duration
		var synced bool
		var frameTS uint32
		var firstPart time.Time
		for x := range q {
			p := x.p
			clock.at = x.at
			if end != nil {
				if !l.audio() {
					if firstPart.IsZero() || frameTS != p.Timestamp {
						firstPart = x.at
						frameTS = p.Timestamp
					}
					clock.at = firstPart
				}
				if !synced && !clock.start.IsZero() {
					if aligned, ok := l.mediaTime(clock.initial, clock.start); ok {
						shift = aligned.Sub(clock.start)
						synced = true
					}
				}
				if synced {
					if aligned, ok := l.mediaTime(p.Timestamp, clock.at); ok {
						clock.at = aligned.Add(-shift)
					}
				}
			}
			if time.Now().After(nextCheck) {
				if !captureSpace(c.Directory) {
					w.Close()
					log.Print("capture stopped: storage reserve")
					return
				}
				nextCheck = time.Now().Add(5 * time.Second)
			}
			if l.audio() {
				err = clock.WriteRTP(p)
			} else {
				err = gate.push(p, clock)
			}
			if err != nil {
				w.Close()
				log.Print("capture write failed")
				return
			}
		}
		if !l.audio() && gate.drain(clock, true) != nil {
			w.Close()
			return
		}
		if clock.start.IsZero() {
			w.Close()
			os.Remove(f.Name()) // no decodable media, only a container header
			return
		}
		at := clock.start.UnixMilli()
		if end != nil {
			// Never move a selected segment outside its authorized interval.
			if !synced {
				if aligned, ok := l.mediaTime(clock.initial, clock.start); ok {
					shift = aligned.Sub(clock.start)
				}
			}
			at = max(start, min(*end, clock.start.Add(shift).UnixMilli()))
		}
		name := strings.Replace(filepath.Base(f.Name()), fmt.Sprint(start), fmt.Sprint(at), 1)
		if end != nil {
			// Numeric boundaries only. Never embed a name or SID in file paths.
			name = fmt.Sprintf("track-%d-%s", *end, name)
		}
		if w.Close() != nil || os.Rename(f.Name(), filepath.Join(c.Directory, strings.TrimSuffix(name, ".part"))) != nil {
			log.Print("capture finalization failed")
		}
	}()
	return q
}

// Only the trusted portal can opt a staff admission into a scheduled recording.
// No filesystem path or provider credential crosses the public socket.
func (g *Gateway) recording(req Request) (*Capture, error) {
	if g.Movies == "" || g.Capture != nil || !req.Staff || !movieRoom.MatchString(req.Lesson) || !strings.HasSuffix(req.Lesson, "-"+req.Epoch) || len(req.Epoch) != 24 {
		return nil, ErrDenied
	}
	dir := filepath.Join(g.Movies, req.Epoch)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, ErrDenied
	}
	return &Capture{Room: Key{req.Lesson, req.Epoch}, Directory: dir}, nil
}

var movieRoom = regexp.MustCompile(`^pion:bell-[1-9][0-9]*-[a-f0-9]{24}$`)

func captureSpace(dir string) bool {
	var st syscall.Statfs_t
	return syscall.Statfs(dir, &st) == nil && uint64(st.Bavail)*uint64(st.Bsize) > 512<<20
}

// OggWriter.NewWith closes the stream. Coalesce small Opus writes but
// never publish a completed segment if the last buffered write failed.
type audioBuffer struct {
	*bufio.Writer
	file *os.File
}

func (b *audioBuffer) Close() error {
	if err := b.Flush(); err != nil {
		return err
	}
	return b.file.Close()
}
