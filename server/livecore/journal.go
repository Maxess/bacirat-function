package livecore

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

// The directory is a private, single-host service directory, never a web root.
// Each generation is isolated. Only accepted room events go to disk, no tokens.
type journal struct {
	file   *os.File
	writer *json.Encoder
	buffer *bufio.Writer
}

func (j *journal) flush() error {
	if j == nil || j.buffer == nil {
		return nil
	}
	return j.buffer.Flush()
}
func (j *journal) close() {
	if j != nil {
		_ = j.flush()
		_ = j.file.Sync()
		_ = j.file.Close()
	}
}
func (st *state) load(dir string) error {
	if dir == "" {
		return nil
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("journal directory must be private")
	}
	path := journalPath(dir, st.r.key)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return err
	}
	buffer := bufio.NewWriterSize(f, 32768)
	st.log = &journal{file: f, writer: json.NewEncoder(buffer), buffer: buffer}
	reader := bufio.NewReaderSize(f, 32768)
	var size int64
	for {
		line, err := reader.ReadSlice('\n')
		if err == io.EOF {
			if len(line) > 0 {
				return f.Truncate(size)
			}
			return nil
		}
		if err != nil {
			return err
		}
		var e Event
		if json.Unmarshal(line, &e) != nil || e.Seq != st.seq+1 {
			return fmt.Errorf("invalid journal sequence")
		}
		size += int64(len(line))
		st.seq = e.Seq
		st.observe(e)
		switch e.Kind {
		case Posted:
			st.appendChat(Message{e.Member.User, e.Text})
		case Drawn:
			if st.strokes >= MaxStrokes || len(e.Points) > MaxPoints {
				return ErrFull
			}
			st.strokes++
			st.board = append(st.board, Stroke{e.Ink, e.Member.User, e.Points})
		case Teaching: // must be re-enabled after restart
		case Undo:
			if len(st.board) == 0 {
				return ErrInvalid
			}
			st.board = st.board[:len(st.board)-1]
			st.strokes--
		case ViewChanged:
			if e.View == nil || !e.View.valid() {
				return ErrInvalid
			}
			st.view = *e.View
		case PageChanged:
			if e.Page == nil || st.switchPage(*e.Page) != nil {
				return ErrInvalid
			}
		case Cleared:
			st.strokes -= len(st.board)
			st.board = nil
		case Ended:
			return ErrClosed
		case SourcesChanged:
			// Restore exclusions, never the publisher or its credentials.
			if st.exclusions == nil {
				st.exclusions = make(map[string]Rights)
			}
			st.exclusions[e.Member.User] = e.Member.Excluded & (Camera | Screen | ArchiveBoard)
		case QualityLevels: // The class's per-source picks are room state, like the view.
			if err := validateLevels(e.Levels); err != nil {
				return err
			}
			st.levels = e.Levels
			st.profiles = e.Profiles
		case PhaseChanged: // The teacher-outage timeline is room state too.
			if e.Phase != "" && e.Phase != phaseWaiting {
				return ErrInvalid
			}
			st.phase = e.Phase
			if e.Phase == phaseWaiting {
				st.outageSince = e.At
			} else {
				st.outageSince = time.Time{}
			}
		case GroupGranted, RecordingStarted, Joined, Left, Granted, Restarted, MediaUp, MediaDown: // Never restore membership or grants from disk.
		default:
			return ErrInvalid
		}
	}
}

// flushJournal writes all events accepted by the current room actor to the
// file at the operation boundary. Buffering coalesces writes without
// acknowledging a command before its journal bytes reach the file.
func (st *state) flushJournal() bool {
	if st.log == nil {
		return true
	}
	if st.writeFailed {
		return false
	}
	if st.log.flush() != nil {
		st.writeFailed = true
		return false
	}
	return true
}

func (st *state) failJournal() {
	st.writeFailed = true
	st.ended = true
	for _, s := range st.people {
		st.remove(s, ErrClosed)
	}
}

func (st *state) appendChat(m Message) {
	if len(st.chat) == MaxChat {
		st.chat = st.chat[1:]
	}
	st.chat = append(st.chat, m)
}

// Only intervals bracketed by a live connection and a supervisor count. This
// projection is for diagnostics, not an attendance certificate from the SFU.
type Attendance struct {
	first    map[string]int64
	started  int64
	duration time.Duration
	Elapsed  map[string]time.Duration
	active   map[string]bool
	since    map[string]time.Duration
	last     time.Time
	staff    int
}

func (a *Attendance) Observe(e Event) {
	if a.active == nil {
		a.active = map[string]bool{}
		a.since = map[string]time.Duration{}
		a.Elapsed = map[string]time.Duration{}
		a.first = map[string]int64{}
	}
	// One supervised clock. Individual totals settle only when a pupil leaves.
	if e.At.After(a.last) {
		if e.Kind != Restarted && a.staff > 0 {
			a.duration += e.At.Sub(a.last)
		}
		a.last = e.At
	}
	switch e.Kind {
	case Joined:
		if _, exists := a.active[e.Member.User]; exists {
			return
		}
		a.active[e.Member.User] = e.Member.Staff
		if !e.Member.Staff {
			a.since[e.Member.User] = a.duration
		}
		if e.Member.Staff {
			if a.staff == 0 {
				if a.started == 0 {
					a.started = e.At.Unix()
				}
				for id := range a.active {
					if strings.HasPrefix(id, "student-") && a.first[id] == 0 {
						a.first[id] = e.At.Unix()
					}
				}
			}
			a.staff++
		} else if a.staff > 0 && strings.HasPrefix(e.Member.User, "student-") && a.first[e.Member.User] == 0 {
			a.first[e.Member.User] = e.At.Unix()
		}
	case Left:
		if a.active[e.Member.User] {
			a.staff--
		}
		a.settle(e.Member.User)
		delete(a.active, e.Member.User)
	case Ended, Restarted:
		for id := range a.since {
			a.settle(id)
		}
		clear(a.active)
		a.staff = 0
	}
}

// New scheduled rooms count membership, not microphone or board activity.
// The event marker preserves media-based accounting for old journal replay.
func (st *state) observe(e Event) {
	if e.Kind == Joined && e.SessionClock {
		st.sessionClock = true
	}
	if !st.sessionClock && strings.HasPrefix(st.r.key.Lesson, "pion:") {
		switch e.Kind {
		case Joined:
			return
		case MediaUp:
			e.Kind = Joined
		case MediaDown:
			e.Kind = Left
		}
	}
	st.attendance.Observe(e)
}

func (a *Attendance) settle(id string) {
	if since, ok := a.since[id]; ok {
		if a.duration > since {
			a.Elapsed[id] += a.duration - since
		}
		delete(a.since, id)
	}
}

// Durations at the snapshot boundary; clients advance only the supervised clock.
type Presence struct {
	Millis int64
	Online bool
}

func (a *Attendance) presence(id string, now time.Time) Presence {
	d := a.Elapsed[id]
	since, ok := a.since[id]
	if ok {
		d += a.duration - since
		if a.staff > 0 && now.After(a.last) {
			d += now.Sub(a.last)
		}
	}
	return Presence{d.Milliseconds(), ok}
}
