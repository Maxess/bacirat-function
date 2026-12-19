package main

import (
	"baci/livecore"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSchoolBridge(t *testing.T) {
	key := strings.Repeat("a", 64)
	const snap = `{"admins":[{"login_name":"local","login_hash":"opaque"}],"classes":[{}],"students":[],"teachers":[],"class_schedules":[],"academic_years":[],"settings":[],"subjects":[],"books":{"textbook-map":[]},"bells":[]}`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var q struct {
			Nonce, Action string
			Data          map[string]int
		}
		if json.Unmarshal(body, &q) != nil || len(q.Nonce) != 48 || q.Action != "snapshot" || q.Data["groupSync"] != 1 || r.Header.Get("X-Baci") != sign(key, string(body)) {
			t.Error("unexpected request")
		}
		if r.URL.Path == "/replay" {
			q.Nonce = "old"
		}
		json.NewEncoder(w).Encode(map[string]string{"body": snap, "mac": sign(key, q.Nonce+snap)})
	}))
	defer srv.Close()
	b := bridge{srv.URL, key}
	raw, e := b.fetch(context.Background(), srv.Client().Transport)
	if e != nil {
		t.Fatal(e)
	}
	b.URL += "/replay"
	if _, e = b.fetch(context.Background(), srv.Client().Transport); e == nil {
		t.Fatal("accepted replay")
	}
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = stage(db, raw); e != nil {
		t.Fatal(e)
	}
	if _, e = stage(db, `{}`); e == nil {
		t.Fatal("accepted invalid data")
	}
	var got string
	if e = db.QueryRow(`SELECT payload FROM school_stage`).Scan(&got); e != nil || got != snap {
		t.Fatal("lost good snapshot")
	}
}

func TestSettingsAccess(t *testing.T) {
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
	p := portal{db: db, g: g}
	h := p.routes()
	for i, role := range []int{0, 1, 2} {
		v := token(16)
		sum := sha256.Sum256([]byte(v))
		_, e = db.Exec(`INSERT INTO users VALUES(?,?,?,?)`, i, v, "x", role)
		if e != nil {
			t.Fatal(e)
		}
		_, e = db.Exec(`INSERT INTO sessions VALUES(?,?,unixepoch()+60)`, sum[:], i)
		if e != nil {
			t.Fatal(e)
		}
		for _, method := range []string{"GET", "POST"} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(method, g.Origin+"/admin/settings", nil)
			r.AddCookie(&http.Cookie{Name: "__Host-baci", Value: v})
			r.Header.Set("Origin", g.Origin)
			h.ServeHTTP(w, r)
			want := 403
			if role == 2 {
				want = 200
				if method == "POST" {
					want = 400
				}
			}
			if w.Code != want {
				t.Fatal(role, method, w.Code)
			}
		}
	}
}
