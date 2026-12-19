package livecore

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type finalReport struct {
	Recovered              bool `json:",omitempty"`
	Room                   Key
	Started, Ended, Active int64
	Seconds, First         map[string]int64
}

func journalPath(dir string, k Key) string {
	raw, _ := json.Marshal(k)
	return filepath.Join(dir, fmt.Sprintf("%x.jsonl", sha256.Sum256(raw)))
}
func (a *Attendance) summary(k Key, end time.Time) finalReport {
	v := finalReport{Room: k, Ended: end.Unix(), Active: int64(a.duration / time.Second), Seconds: map[string]int64{}, First: a.first, Started: a.started}
	for user, n := range a.Elapsed {
		if strings.HasPrefix(user, "student-") {
			v.Seconds[user] = int64(n / time.Second)
		}
	}
	if v.First == nil {
		v.First = map[string]int64{}
	}
	return v
}

// Publish only after the end marker is durable. No report is ever served
// to a browser. The original journal remains the recovery source.
func (st *state) publishReport() {
	if st.log == nil || st.writeFailed || !strings.HasPrefix(st.r.key.Lesson, "pion:bell-") {
		return
	}
	if !st.flushJournal() || st.log.file.Sync() != nil {
		return
	}
	path := st.log.file.Name() + ".report"
	f, err := os.CreateTemp(filepath.Dir(path), ".summary-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(st.attendance.summary(st.r.key, st.now))
	if err == nil {
		err = f.Sync()
	}
	if f.Close() == nil && err == nil {
		_ = os.Rename(f.Name(), path)
	}
}
func (g *Gateway) report(k Key) (finalReport, error) { return g.readReport(k, 0) }
func (g *Gateway) readReport(k Key, deadline int64) (finalReport, error) {
	var out finalReport
	if g.core.JournalDir == "" || !strings.HasPrefix(k.Lesson, "pion:bell-") || !valid(k.Lesson) || !valid(k.Epoch) {
		return out, ErrInvalid
	}
	path := journalPath(g.core.JournalDir, k)
	if raw, err := os.ReadFile(path + ".report"); err == nil && json.Unmarshal(raw, &out) == nil && out.Room == k {
		return out, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return finalReport{}, err
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		return finalReport{}, ErrDenied
	}
	st := state{r: &Room{key: k}}
	reader := bufio.NewReaderSize(f, 32768)
	var last time.Time
	for {
		line, err := reader.ReadSlice('\n')
		if err == io.EOF {
			break
		} // never count a partial write after a crash
		if err != nil {
			return finalReport{}, err
		}
		var e Event
		if json.Unmarshal(line, &e) != nil || e.Seq != st.seq+1 || e.Kind < Joined || e.Kind > GroupGranted || e.At.IsZero() || e.At.Before(last) {
			return finalReport{}, ErrInvalid
		}
		last = e.At
		st.seq = e.Seq
		st.observe(e)
		if e.Kind == Ended {
			return st.attendance.summary(k, e.At), nil
		}
	}
	// No end marker: only the private portal may supply the expired cutoff.
	// Never extrapolate a connection across an unobserved crash interval.
	if deadline <= 0 || time.Now().Unix() < deadline || last.IsZero() || last.Unix() > deadline {
		return finalReport{}, ErrClosed
	}
	st.observe(Event{Kind: Restarted, At: last})
	v := st.attendance.summary(k, last)
	v.Recovered = true
	return v, nil
}
