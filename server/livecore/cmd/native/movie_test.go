package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderMP4(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("FFmpeg required")
	}
	d := t.TempDir()
	for _, v := range [][3]string{{"color=c=red:size=320x240:rate=12", "libvpx", "64-1.ivf"}, {"color=c=green:size=320x240:rate=12", "libvpx", "2-2.ivf"}, {"sine=frequency=440", "libopus", "1-3.ogg"}} {
		out, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", v[0], "-t", "1", "-c", v[1], filepath.Join(d, "track-1700000001000-1700000000000-"+v[2])).CombinedOutput()
		if e != nil {
			t.Fatal(string(out), e)
		}
	}
	if e := render(context.Background(), d); e != nil {
		t.Fatal(e)
	}
	out, e := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", filepath.Join(d, "film.mp4"), "-map", "0:v", "-map", "0:a", "-f", "null", "-").CombinedOutput()
	if e != nil {
		t.Fatal(string(out), e)
	}
	if e = render(context.Background(), d); e == nil {
		t.Fatal("replaced film")
	}
}
func TestBotInventory(t *testing.T) {
	key := strings.Repeat("b", 64)
	k, _ := hkdf.Key(sha256.New, []byte(key), nil, "school-bot-sync-v1", 32)
	block, _ := aes.NewCipher(k)
	a, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	data := a.Seal(nil, nonce, []byte(`{"bale":{"token":"SECRET_TOKEN_EXAMPLE","groups":[{"chat_id":"-123","title":"class"}]}}`), nil)
	b := append(nonce, data[len(data)-16:]...)
	b = append(b, data[:len(data)-16]...)
	groups := decodeGroups(key, base64.StdEncoding.EncodeToString(b))
	if len(groups) != 1 {
		t.Fatal("missing group")
	}
	w := httptest.NewRecorder()
	if e := pages.ExecuteTemplate(w, "films.html", response{"Groups": groups, "Items": []response{{"State": "ready", "ID": "abc"}}}); e != nil || strings.Contains(w.Body.String(), "SECRET_TOKEN") || !strings.Contains(w.Body.String(), "class") {
		t.Fatal("template")
	}
	raw, _ := json.Marshal(groups)
	if strings.Contains(string(raw), "SECRET_TOKEN") {
		t.Fatal("credential leak")
	}
	b[0]++
	if len(decodeGroups(key, base64.StdEncoding.EncodeToString(b))) != 0 {
		t.Fatal("invalid tag accepted")
	}
}

func TestFilmControl(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(schema + `INSERT INTO lessons(epoch,recording) VALUES('abc',1)`); e != nil {
		t.Fatal(e)
	}
	p := portal{db: db}
	if p.changeFilm("abc", "stop", false) || !p.changeFilm("abc", "stop", true) || !p.changeFilm("abc", "retry", false) {
		t.Fatal("stop/retry")
	}
	db.Exec(`INSERT INTO films VALUES('abc','ready','accepted')`)
	if p.changeFilm("abc", "stop", true) || p.changeFilm("abc", "unlock", true) {
		t.Fatal("accepted film should remain immutable")
	}
}
