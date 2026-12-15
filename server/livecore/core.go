package livecore

import (
	"sync"
	"time"
)

// Core is the process-wide owner. Only the trusted timetable adapter opens rooms.
// A second generation cannot displace a live lesson by racing a join.
type Core struct {
	JournalDir string
	mu         sync.Mutex
	rooms      map[string]*Room
	stopped    bool
	workers    sync.WaitGroup
}

func (c *Core) Open(k Key, deadline time.Time) (*Room, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return nil, ErrClosed
	}
	if c.rooms == nil {
		c.rooms = make(map[string]*Room)
	}
	if old := c.rooms[k.Lesson]; old != nil {
		select {
		case <-old.Done():
		default:
			if old.key == k && old.deadline.Equal(deadline) {
				return old, nil
			}
			return nil, ErrDenied
		}
	}
	r, err := newRoom(k, deadline, c.JournalDir)
	if err != nil {
		return nil, err
	}
	c.rooms[k.Lesson] = r
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		<-r.Done()
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.rooms[k.Lesson] == r {
			delete(c.rooms, k.Lesson)
		}
	}()
	return r, nil
}
func (c *Core) Join(a Admission) (*Session, Snapshot, error) {
	return c.join(a, false)
}
func (c *Core) join(a Admission, reconnect bool) (*Session, Snapshot, error) {
	c.mu.Lock()
	r := c.rooms[a.Room.Lesson]
	closed := c.stopped
	c.mu.Unlock()
	if closed || r == nil {
		return nil, Snapshot{}, ErrClosed
	}
	return r.join(a, reconnect)
}
func (c *Core) Stop() {
	c.mu.Lock()
	c.stopped = true
	rooms := make([]*Room, 0, len(c.rooms))
	for _, r := range c.rooms {
		rooms = append(rooms, r)
	}
	c.mu.Unlock()
	for _, r := range rooms {
		r.Stop()
	}
	c.workers.Wait()
}
