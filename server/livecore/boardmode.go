package livecore

import "strings"

// A supervisor explicitly starts a board lesson. A viewer's authenticated
// session must have acknowledged the rendered workspace. Neither a ticket
// alone nor a pupil's request can start the supervised clock.
func (s *Session) boardMode(teaching, on bool) error {
	if !strings.HasPrefix(s.room.key.Lesson, "pion:bell-") {
		return ErrDenied
	}
	return s.apply(func(st *state) error {
		if teaching {
			if !s.member.Staff {
				return ErrDenied
			}
			if st.teaching == on {
				return nil
			}
			st.teaching = on
			for _, p := range st.people {
				st.markMedia(p)
			}
			st.emit(Event{Kind: Teaching, Member: s.member, Enabled: on})
		} else if s.watching != on {
			s.watching = on
			st.markMedia(s)
		}
		return nil
	})
}
func (s *Session) undo() error {
	return s.apply(func(st *state) error {
		if !s.member.Staff {
			return ErrDenied
		}
		if n := len(st.board); n > 0 {
			st.board = st.board[:n-1]
			st.strokes--
			st.emit(Event{Kind: Undo, Member: s.member})
		}
		return nil
	})
}
