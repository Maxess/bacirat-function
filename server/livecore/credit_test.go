package livecore

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCredit(t *testing.T) {
	frame := func(at int64) Frame {
		return Frame{at, map[string]string{"teacher-1": "T"}, map[string]string{"student-1": "P"}}
	}
	for _, tc := range []struct {
		name            string
		edit            func(*Evidence)
		active, seconds int64
		reject          bool
	}{
		{"normal", func(*Evidence) {}, 3, 3, false},
		{"rejoin", func(e *Evidence) { e.After.Pupils["student-1"] = "new" }, 3, 0, false},
		{"staff rejoin", func(e *Evidence) { e.After.Staff["teacher-1"] = "new" }, 0, 0, false},
		{"outage", func(e *Evidence) { e.Before.Staff = nil }, 0, 0, false},
		{"ttl", func(e *Evidence) { e.After.At = 112 }, 0, 0, false},
		{"duplicate", func(e *Evidence) { e.After.At = 100 }, 0, 0, true},
		{"collision", func(e *Evidence) { e.After.Pupils["student-1"] = "T" }, 0, 0, true},
		{"expired", func(e *Evidence) { e.Deadline = 103 }, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := Evidence{"epoch", 90, 200, frame(100), frame(103)}
			tc.edit(&e)
			c, err := e.Reduce()
			if (err != nil) != tc.reject || c.Active != tc.active || c.Seconds["student-1"] != tc.seconds {
				t.Fatalf("%+v %v", c, err)
			}
		})
	}
}
func TestCreditPrivate(t *testing.T) {
	g := NewGateway("https://test.invalid", "")
	for _, public := range []bool{true, false} {
		r := httptest.NewRequest("POST", "/credit", strings.NewReader(`{"Epoch":"x","Start":1,"Deadline":20,"Before":{"At":1},"After":{"At":2}}`))
		w := httptest.NewRecorder()
		if public {
			g.ServeHTTP(w, r)
			if w.Code != 404 {
				t.Fatal(w.Code)
			}
		} else {
			g.Control(w, r)
			if w.Code != 200 {
				t.Fatal(w.Code)
			}
		}
	}
}
