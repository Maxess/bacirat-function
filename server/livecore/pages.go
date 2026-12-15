package livecore

import "regexp"

// Opaque portal document reference only, never a path or URL.
type Page struct {
	Book   string
	Number int
}

var bookName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)

func (p Page) valid() bool {
	return p == (Page{}) || bookName.MatchString(p.Book) && p.Number >= 1 && p.Number <= 4096
}
func (st *state) switchPage(p Page) error {
	if !p.valid() {
		return ErrInvalid
	}
	if st.pages == nil {
		st.pages = map[Page][]Stroke{}
	}
	if len(st.board) > 0 {
		st.pages[st.page] = st.board
	} else {
		delete(st.pages, st.page)
	}
	st.page = p
	st.board = st.pages[p]
	delete(st.pages, p)
	return nil
}
func (s *Session) Show(p Page) error {
	return s.apply(func(st *state) error {
		if !s.member.Staff {
			return ErrDenied
		}
		if st.page == p {
			return nil
		}
		if err := st.switchPage(p); err != nil {
			return err
		}
		st.emit(Event{Kind: PageChanged, Page: &p, Member: s.member})
		return nil
	})
}

// X and Y are fractions of the available pan range in thousandths.
type View struct{ Zoom, X, Y int }

func (v View) valid() bool {
	return v.Zoom >= 100 && v.Zoom <= 400 && v.X >= 0 && v.X <= 1000 && v.Y >= 0 && v.Y <= 1000
}
func (s *Session) SetView(p Page, v View) error {
	return s.apply(func(st *state) error {
		if !s.member.Staff {
			return ErrDenied
		}
		if p != st.page || !v.valid() {
			return ErrInvalid
		}
		if st.view != v {
			st.view = v
			st.emit(Event{Kind: ViewChanged, View: &v, Member: s.member})
		}
		return nil
	})
}
