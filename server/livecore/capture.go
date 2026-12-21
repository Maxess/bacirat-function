package livecore

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4/pkg/media/ivfwriter"
	"github.com/pion/webrtc/v4/pkg/media/oggwriter"
)

// One bounded, nonblocking queue per publisher. Only explicitly opted-in rooms.
type Capture struct {
	Room      Key
	Directory string

	mu     sync.Mutex
	queues []*captureQueue // live registry for health snapshots
}
type sink interface {
	WriteRTP(*rtp.Packet) error
	Close() error
}

func (c *Capture) register(q *captureQueue) {
	if c == nil || q == nil {
		return
	}
	c.mu.Lock()
	c.queues = append(c.queues, q)
	c.mu.Unlock()
}

// captureStats aggregates every queue of this session for room health.
func (c *Capture) captureStats() (tracks int, depthMax, ageMaxMs, writeMaxMs int64, audioDrops, videoDrops, forced uint64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	qs := make([]*captureQueue, len(c.queues))
	copy(qs, c.queues)
	c.mu.Unlock()
	for _, q := range qs {
		d, age, write, ad, vd, fd := q.stats()
		tracks++
		depthMax = max(depthMax, int64(d))
		ageMaxMs = max(ageMaxMs, age)
		writeMaxMs = max(writeMaxMs, write)
		audioDrops += ad
		videoDrops += vd
		forced += fd
	}
	return
}

func (c *Capture) start(k Key, l *link, composite bool) *captureQueue {
	return c.segment(k, l, composite, nil)
}
func (c *Capture) segment(k Key, l *link, composite bool, end *int64) *captureQueue {
	if c == nil || c.Room != k || l.source == CameraLow || l.source == ScreenLow || (composite && !l.audio() && l.source != ArchiveBoard) {
		return nil
	}
	start := time.Now().UnixMilli()
	source := l.source
	if composite && source == ArchiveBoard {
		source = 128
	}
	kind := 4
	if l.audio() {
		kind = 2
	}
	if composite && l.source == ArchiveBoard {
		kind = 16
	}
	q := newCaptureQueue(l.audio())
	c.register(q)
	go func() {
		defer func() {
			for range q.ch {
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
		base := strings.TrimSuffix(filepath.Base(f.Name()), ".part")
		var w sink
		var ab *audioBuffer
		if l.audio() {
			ab = &audioBuffer{bufio.NewWriterSize(f, 4096), f}
			w, err = oggwriter.NewWith(ab, 48000, 2)
		} else {
			w, err = ivfwriter.NewWith(f, ivfwriter.WithFrameRate(1, 90000), ivfwriter.WithDirectPTS())
		}
		if err != nil {
			log.Print("capture init failed")
			return
		}
		// Creation metadata: recovery reads this to re-derive the final name
		// (the temp file carries no `at`/end). Written once, never rewritten.
		_ = appendManifest(c.Directory, manifestEvent{
			T: "open", File: base, Kind: kind, Ssrc: l.ssrc.Load(),
			Source: int(source), Selected: end != nil, OpenAt: start, Pid: os.Getpid(),
		}, false)

		// Reserve room for the journal/DB. A partial file prevents delivery.
		nextCheck := time.Now()
		nextSync := time.Now().Add(30 * time.Second)
		var lastEpoch uint64
		var lastOverflow time.Time
		gate := frameGate{request: l.keyframe, ordered: true}
		clock := &captureClock{sink: w, audio: l.audio(), q: q}
		var shift time.Duration
		var synced bool
		var frameTS uint32
		var firstPart time.Time
		for x := range q.ch {
			p := x.p
			clock.at = x.at
			q.noteAge(x.at, time.Now())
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
					_ = appendManifest(c.Directory, manifestEvent{T: "writefail", File: base, Reason: "storage reserve"}, true)
					return
				}
				nextCheck = time.Now().Add(5 * time.Second)
			}
			// Periodic durability checkpoint — every 30s, never per packet:
			// flush buffered bytes to the file and the file to the disk, so a
			// crash after recovery loses at most one window of media.
			if time.Now().After(nextSync) {
				ts0 := time.Now()
				if ab != nil {
					_ = ab.Flush()
				}
				_ = f.Sync()
				q.noteSync(time.Since(ts0))
				nextSync = time.Now().Add(30 * time.Second)
			}
			// Shedding events ride the next packet (cumulative counters).
			if e := q.overflowEpoch.Load(); e != lastEpoch && time.Since(lastOverflow) > time.Second {
				_, _, _, ad, vd, fd := q.stats()
				_ = appendManifest(c.Directory, manifestEvent{
					T: "overflow", File: base, AudioDrops: int64(ad), VideoDrops: int64(vd), ForcedDrops: int64(fd),
				}, false)
				lastEpoch, lastOverflow = e, time.Now()
			}
			wt0 := time.Now()
			if l.audio() {
				err = clock.WriteRTP(p)
			} else {
				err = gate.push(p, clock)
			}
			q.noteWrite(time.Since(wt0))
			if err != nil {
				w.Close()
				log.Print("capture write failed")
				_ = appendManifest(c.Directory, manifestEvent{T: "writefail", File: base, Reason: err.Error()}, true)
				return
			}
		}
		// Durable finalization: flush → fsync → close → validate → sha256 →
		// atomic rename → directory fsync → close event. Only the close event
		// (with hash + drop/latency counters) marks the segment complete; a
		// crash anywhere before it leaves the .part for recovery to resolve.
		finStart := time.Now()
		if !l.audio() {
			if err := gate.drain(clock, true); err != nil {
				w.Close()
				_ = appendManifest(c.Directory, manifestEvent{T: "writefail", File: base, Reason: err.Error()}, true)
				return
			}
		} else if ab != nil {
			_ = ab.Flush()
		}
		if clock.start.IsZero() {
			w.Close()
			os.Remove(f.Name()) // no decodable media, only a container header
			_ = appendManifest(c.Directory, manifestEvent{T: "empty", File: base}, true)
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
		final := filepath.Join(c.Directory, strings.TrimSuffix(name, ".part"))
		sync0 := time.Now()
		_ = f.Sync() // bytes on disk before we ever rename or hash
		q.noteSync(time.Since(sync0))
		if w.Close() != nil {
			log.Print("capture finalization failed")
			_ = appendManifest(c.Directory, manifestEvent{T: "writefail", File: base, Reason: "close failed"}, true)
			return
		}
		// Verify what we are about to publish: container structure + sha256
		// in one pass. Invalid bytes are parked as .corrupt — never deleted.
		size, sha, verr := hashAndVerify(f.Name(), l.audio())
		if verr != nil {
			corrupt := filepath.Join(c.Directory, base+".corrupt")
			_ = os.Rename(f.Name(), corrupt)
			_ = appendManifest(c.Directory, manifestEvent{
				T: "close", File: base, Final: corrupt, Degraded: true, Reason: verr.Error(), Selected: end != nil,
			}, true)
			log.Print("capture validation failed: ", verr)
			return
		}
		if err := os.Rename(f.Name(), final); err != nil {
			log.Print("capture finalization failed")
			_ = appendManifest(c.Directory, manifestEvent{T: "writefail", File: base, Reason: "rename: " + err.Error()}, true)
			return
		}
		syncDir(c.Directory) // persist the rename itself
		_, _, _, ad, vd, fd := q.stats()
		_ = appendManifest(c.Directory, manifestEvent{
			T: "close", File: base, Final: filepath.Base(final), Bytes: size, Sha256: sha,
			Pkts: int64(q.writes.Load()), DurMs: finStart.Sub(clock.start).Milliseconds(),
			Selected: end != nil, AudioDrops: int64(ad), VideoDrops: int64(vd), ForcedDrops: int64(fd),
			AgeMaxUs: q.ageMaxUs.Load(), WriteMaxUs: q.writeMaxUs.Load(), SyncMaxUs: q.syncMaxUs.Load(),
			Reanchors: int64(q.reanchors.Load()), Disconts: int64(q.driftApplies.Load()),
			FinalizeMs: time.Since(finStart).Milliseconds(), OpenAt: start,
		}, true)
	}()
	return q
}

// ValidateSegment checks a completed segment's container structure without
// decoding it — the render gate in cmd/native before any FFmpeg work.
func ValidateSegment(path string, audio bool) error {
	_, _, err := hashAndVerify(path, audio)
	return err
}

// hashAndVerify reads the segment once: structural validation (container
// magic, ≥1 frame/page, sane sizes) plus sha256 of the exact bytes. Used at
// finalization and by crash recovery — never decodes media.
func hashAndVerify(path string, audio bool) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, "", err
	}
	if _, _, err := walkContainer(f, size, audio); err != nil {
		return size, "", err
	}
	return size, hex.EncodeToString(h.Sum(nil)), nil
}

// walkContainer validates container structure without decoding payloads and
// returns the last timestamp (IVF: frame pts @90k, OGG: granule @48k) plus
// the record count — duration and sanity checks both fall out of this walk.
func walkContainer(f *os.File, size int64, audio bool) (lastTS uint64, count int, err error) {
	hdr := make([]byte, 32)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return 0, 0, fmt.Errorf("header: %w", err)
	}
	if !audio {
		if string(hdr[0:4]) != "DKIF" || binary.LittleEndian.Uint16(hdr[4:6]) != 0 ||
			binary.LittleEndian.Uint16(hdr[6:8]) != 32 ||
			binary.LittleEndian.Uint16(hdr[10:12]) == 0 || binary.LittleEndian.Uint16(hdr[12:14]) == 0 {
			return 0, 0, fmt.Errorf("invalid ivf header")
		}
		fh := make([]byte, 12)
		off := int64(32)
		for off < size {
			if _, err := io.ReadFull(f, fh); err != nil {
				return 0, count, fmt.Errorf("frame %d: %w", count, err)
			}
			n := int64(binary.LittleEndian.Uint32(fh[0:4]))
			if n <= 0 || off+12+n > size {
				return 0, count, fmt.Errorf("frame %d: bad size %d", count, n)
			}
			if _, err := f.Seek(n, io.SeekCurrent); err != nil {
				return 0, count, err
			}
			lastTS = binary.LittleEndian.Uint64(fh[4:12])
			off += 12 + n
			count++
		}
		if count == 0 {
			return 0, 0, fmt.Errorf("no ivf frames")
		}
		return lastTS, count, nil
	}
	// OggS: walk pages from the start, require one page and a nonzero
	// final granule.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, 0, err
	}
	page := make([]byte, 27)
	off := int64(0)
	for off < size {
		if _, err := io.ReadFull(f, page); err != nil {
			return 0, count, fmt.Errorf("page %d: %w", count, err)
		}
		if string(page[0:4]) != "OggS" || page[4] != 0 {
			return 0, count, fmt.Errorf("page %d: bad capture", count)
		}
		segs := int(page[26])
		table := make([]byte, segs)
		if _, err := io.ReadFull(f, table); err != nil {
			return 0, count, fmt.Errorf("page %d: segtable: %w", count, err)
		}
		body := 0
		for _, s := range table {
			body += int(s)
		}
		if _, err := f.Seek(int64(body), io.SeekCurrent); err != nil {
			return 0, count, err
		}
		lastTS = binary.LittleEndian.Uint64(page[6:14])
		off += 27 + int64(segs) + int64(body)
		count++
	}
	if count == 0 || lastTS == 0 {
		return 0, 0, fmt.Errorf("no ogg pages")
	}
	return lastTS, count, nil
}

// syncDir fsyncs a directory so a rename survives a power loss.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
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
