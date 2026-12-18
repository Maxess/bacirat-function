package main

import (
	"baci/livecore"
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRolesAndEpoch(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	g := livecore.NewGateway("https://school.test", "")
	defer g.Stop()
	if err := g.ConfigureNetwork(livecore.Network{}); err != nil {
		t.Fatal(err)
	}
	p := portal{db: db, g: g}
	s := actor{ID: "student-1"}
	teacher := actor{ID: "teacher-2", Staff: true}
	if _, code := p.admit(s, "s", "pion-open", "", "11"); code != 403 {
		t.Fatal(code)
	}
	if data, _ := p.admit(s, "s", "pion-ticket", "", ""); data["waiting"] != true {
		t.Fatal(data)
	}
	data, code := p.admit(teacher, "t", "pion-open", "", "11")
	if code != 200 {
		t.Fatal(code)
	}
	epoch := data["epoch"].(string)
	if _, code = p.admit(s, "s", "pion-close", epoch, ""); code != 403 {
		t.Fatal(code)
	}
	if _, code = p.admit(teacher, "t", "pion-close", epoch, ""); code != 200 {
		t.Fatal(code)
	}
	if data, _ := p.admit(s, "s", "pion-ticket", epoch, ""); data["ticket"] != nil {
		t.Fatal(data)
	}
	for _, tc := range []struct {
		origin string
		code   int
	}{{"https://other.test", 403}, {g.Origin, 401}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", g.Origin+"/ticket", strings.NewReader(`{"staff":true}`))
		r.Header.Set("Origin", tc.origin)
		p.routes().ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code)
		}
	}
}
