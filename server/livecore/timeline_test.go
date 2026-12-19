package livecore

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/pion/rtp"
)

func TestTimelineAccess(t *testing.T) {
	key := Key{"pion:bell-1-0123456789abcdef01234567", "0123456789abcdef01234567"}
	r, err := New(key, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	teacher, _ := join(t, r, "teacher-1", "t", true)
	second, _ := join(t, r, "teacher-2", "b", true)
	pupil, _ := join(t, r, "student-1", "s", false)
	cmd := command{User: "student-1", SID: "s", Rights: Camera}
	if pupil.selectRecording(cmd) != ErrDenied || second.selectRecording(cmd) != nil {
		t.Fatal("control")
	}
	cmd.Rights = Mic
	if teacher.selectRecording(cmd) != ErrDenied {
		t.Fatal("cannot remove a voice with a video toggle")
	}
	_, v := join(t, r, "student-1", "replacement", false)
	for _, m := range v.People {
		if m.User == "student-1" && m.Excluded != Camera {
			t.Fatal("lost exclusion")
		}
	}
	cmd.Rights = Camera
	cmd.Enabled = true
	if teacher.selectRecording(cmd) != ErrDenied {
		t.Fatal("stale session")
	}
	cmd.SID = "replacement"
	if teacher.selectRecording(cmd) != nil {
		t.Fatal("restore")
	}
}

func TestTimelineCapturesExistingStudentAudio(t *testing.T) {
	dir := t.TempDir()
	st := state{movie: &Capture{Room: Key{"lesson", "epoch"}, Directory: dir}}
	p := &Session{links: map[string]*link{"mic": {source: Mic, connected: true}, "share": {source: ScreenSound, connected: true}, "downstream": {source: Mic, connected: true, listen: &audioLane{}}}}
	st.recordMember(p)
	for id, l := range p.links {
		if (l.recorder.queue == nil) != (id == "downstream") {
			t.Fatal(id)
		}
		l.recorder.write(&rtp.Packet{Payload: []byte{0xf8, 0xff, 0xfe}})
		time.Sleep(20 * time.Millisecond)
		l.recording(nil)
	}
	for i := 0; i < 100; i++ {
		files, _ := filepath.Glob(dir + "/track-*.ogg")
		if len(files) == 2 {
			return
		}
		time.Sleep(time.Millisecond * 10)
	}
	t.Fatal("missing audio")
}
