package livecore

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// Both frames come from the local trusted roster adapter, never WebSocket.
// A pure reduction lets the portal commit the new cursor and credits together.
type Frame struct {
	At            int64
	Staff, Pupils map[string]string
}
type Evidence struct {
	Epoch           string
	Start, Deadline int64
	Before, After   Frame
}
type Credit struct {
	At                 int64
	Active             int64
	Seconds, FirstSeen map[string]int64
}

func (f Frame) valid() bool {
	if len(f.Staff)+len(f.Pupils) > MaxPeople {
		return false
	}
	seen := map[string]bool{}
	for _, group := range []map[string]string{f.Staff, f.Pupils} {
		for id, sid := range group {
			if !valid(id) || !valid(sid) || seen[sid] {
				return false
			}
			seen[sid] = true
		}
	}
	for id := range f.Pupils {
		if !strings.HasPrefix(id, "student-") {
			return false
		}
		if _, ok := f.Staff[id]; ok {
			return false
		}
	}
	for id := range f.Staff {
		if strings.HasPrefix(id, "student-") || strings.HasPrefix(id, "guest-") {
			return false
		}
	}
	return true
}
func (e Evidence) Reduce() (Credit, error) {
	a, b := e.Before, e.After
	if !valid(e.Epoch) || e.Start <= 0 || a.At < 0 || b.At <= a.At || b.At < e.Start || b.At >= e.Deadline || !a.valid() || !b.valid() {
		return Credit{}, ErrInvalid
	}
	c := Credit{b.At, 0, map[string]int64{}, map[string]int64{}}
	if len(b.Staff) == 0 {
		return c, nil
	}
	for id := range b.Pupils {
		c.FirstSeen[id] = b.At
	}
	if a.At < e.Start || b.At-a.At > 11 {
		return c, nil
	}
	for id, sid := range b.Staff {
		if a.Staff[id] == sid {
			c.Active = b.At - a.At
			break
		}
	}
	if c.Active > 0 {
		for id, sid := range b.Pupils {
			if a.Pupils[id] == sid {
				c.Seconds[id] = c.Active
			}
		}
	}
	return c, nil
}
func creditHandler(w http.ResponseWriter, r *http.Request) {
	var evidence Evidence
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if d.Decode(&evidence) != nil || d.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "bad evidence", 400)
		return
	}
	c, err := evidence.Reduce()
	if err != nil {
		http.Error(w, "invalid observation", 422)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(c)
}
