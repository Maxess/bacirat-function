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

// One picture must stay on at all times — before the film starts and while
// it runs — and a film that would open on an empty frame restores every
// source instead.
func TestRecordingKeepsOnePicture(t *testing.T) {
	key := Key{"pion:bell-1-0123456789abcdef01234567", "0123456789abcdef01234567"}
	r, err := New(key, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	teacher, _ := join(t, r, "teacher-1", "t", true)
	student, _ := join(t, r, "student-1", "s", false)
	_ = student.apply(func(st *state) error {
		st.people["student-1"].member.Sources = Camera
		return nil
	})
	cmd := command{User: "student-1", SID: "s", Rights: Camera}
	// The student's camera is the only published picture: nobody may take
	// it out — not even before the film starts.
	if teacher.selectRecording(cmd) != ErrDenied {
		t.Fatal("the last picture must not be removable before recording")
	}
	// A second camera appears: now the student's may go.
	_ = teacher.apply(func(st *state) error {
		st.people["teacher-1"].member.Sources = Camera
		return nil
	})
	if teacher.selectRecording(cmd) != nil {
		t.Fatal("with two pictures one may be toggled")
	}
	// A film that opens with everything excluded restores the sources.
	_ = teacher.apply(func(st *state) error {
		for _, p := range st.people {
			p.member.Excluded = Camera | Screen | ArchiveBoard
			st.exclusions[p.member.User] = p.member.Excluded
		}
		st.beginRecording(&Capture{Room: key, Directory: t.TempDir()})
		return nil
	})
	_ = teacher.apply(func(st *state) error {
		if !st.otherView("", 0) {
			t.Fatal("the film opened on an empty frame")
		}
		for _, p := range st.people {
			if p.member.Excluded&(Camera|Screen|ArchiveBoard) != 0 {
				t.Fatalf("%s kept an exclusion: %b", p.member.User, p.member.Excluded)
			}
		}
		return nil
	})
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
