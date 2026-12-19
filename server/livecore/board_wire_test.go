package livecore

import (
	"encoding/json"
	"testing"
)

func TestBoardWire(t *testing.T) {
	r := host(t)
	teacher, _ := join(t, r, "teacher", "T", true)
	pupil, _ := join(t, r, "student", "P", false)
	teacher.compactBoard.Store(true)
	pupil.compactBoard.Store(true)
	line := []Point{{0, 65535}, {256, 127}}
	c := command{Points: line, Ink: 3}
	if err := pupil.preview(c); err != nil {
		t.Fatal(err)
	}
	if err := teacher.preview(c); err != nil {
		t.Fatal(err)
	}
	if err := teacher.Draw(line); err != nil {
		t.Fatal(err)
	}
	for i, seq := range []uint64{0, 3} {
		select {
		case e := <-pupil.Events():
			var msg struct {
				Event struct {
					Seq    uint64
					Kind   Kind
					XY     string
					Member Member
				}
			}
			if err := json.Unmarshal(e.boardFrame, &msg); err != nil {
				t.Fatal(err)
			}
			if msg.Event.Seq != seq || msg.Event.Member.User != "teacher" || msg.Event.XY != "AAD//wEAAH8=" || (i == 1 && msg.Event.Kind != Drawn) {
				t.Fatal(string(e.boardFrame))
			}
		default:
			t.Fatal("missing stroke")
		}
	}
	_, snap := join(t, r, "late", "L", false)
	if len(snap.Board) != 1 || snap.Board[0].Points[1] != line[1] {
		t.Fatal(snap.Board)
	}
}

func BenchmarkBoardFanout(b *testing.B) {
	e := Event{Seq: 91, Kind: Drawn, Member: Member{User: "student-123", SID: "session"}, Points: make([]Point, 48)}
	for i := range e.Points {
		e.Points[i] = Point{uint16(i * 1100), uint16(i * i * 3)}
	}
	for _, name := range []string{"legacy", "compact"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			var frame []byte
			for i := 0; i < b.N; i++ {
				if name == "compact" {
					frame = encodeBoard(e)
				}
				for j := 0; j < 33; j++ {
					if name == "legacy" {
						out := e
						out.Points = append([]Point(nil), e.Points...)
						frame, _ = json.Marshal(struct{ Event Event }{out})
					}
				}
			}
			b.ReportMetric(float64(len(frame)*33), "bytes/draw")
		})
	}
}
