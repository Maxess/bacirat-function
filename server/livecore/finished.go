package livecore

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

// finishedBoard replays a room journal read-only and rebuilds the board as it
// stood when the bell ended (Class42 CL_TEACHER_BOARD_KEEP: a disconnected
// teacher reopens the class and still sees what was written). Every event is
// applied exactly like state.load, minus membership, chat and grants — Ended
// stops the replay: strokes after it cannot exist and the journal must never
// reopen the room from here. An absent journal (no JournalDir, fixtures)
// answers an empty snapshot so the keep window still admits the viewer.
func finishedBoard(path string) (Snapshot, error) {
	snap := Snapshot{}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return snap, nil
		}
		return Snapshot{}, err
	}
	defer f.Close()
	var (
		pages map[Page][]Stroke
		page  Page
		board []Stroke
		seq   uint64
	)
	reader := bufio.NewReaderSize(f, 32768)
	for {
		line, err := reader.ReadSlice('\n')
		if len(line) > 0 {
			var e Event
			if json.Unmarshal(line, &e) != nil || e.Seq != seq+1 {
				return Snapshot{}, errors.New("invalid journal sequence")
			}
			seq = e.Seq
			switch e.Kind {
			case Drawn:
				if len(board) >= MaxStrokes || len(e.Points) > MaxPoints {
					return Snapshot{}, ErrFull
				}
				board = append(board, Stroke{e.Ink, e.Member.User, e.Points})
			case Undo:
				if len(board) == 0 {
					return Snapshot{}, ErrInvalid
				}
				board = board[:len(board)-1]
			case Cleared:
				board = nil
			case ViewChanged:
				if e.View == nil || !e.View.valid() {
					return Snapshot{}, ErrInvalid
				}
				snap.View = *e.View
			case PageChanged:
				if e.Page == nil || !e.Page.valid() {
					return Snapshot{}, ErrInvalid
				}
				// pages.go switchPage, against the replayed locals.
				if pages == nil {
					pages = map[Page][]Stroke{}
				}
				if len(board) > 0 {
					pages[page] = board
				} else {
					delete(pages, page)
				}
				page = *e.Page
				board = pages[page]
				delete(pages, page)
			case Ended:
				// The bell is over: return the board it ended on.
				snap.Seq, snap.Page, snap.Board = seq, page, board
				for p, lines := range pages {
					snap.Pages = append(snap.Pages, PageInk{Page: p, Board: lines})
				}
				return snap, nil
			default:
				// Joined/Left/Granted/Posted/… — membership, chat and grants
				// are never restored from disk (mirrors state.load).
			}
		}
		if err != nil {
			if err != io.EOF {
				return Snapshot{}, err
			}
			// A journal without Ended (crash or a room still live): the
			// strokes read so far are the current board.
			break
		}
	}
	snap.Seq, snap.Page, snap.Board = seq, page, board
	for p, lines := range pages {
		snap.Pages = append(snap.Pages, PageInk{Page: p, Board: lines})
	}
	return snap, nil
}

// FinishedSnapshot serves the read-only board of a bell that is over, for the
// Class42 keep window after close (portal side decides the window). The room
// itself never reopens: this is journal data only.
func (g *Gateway) FinishedSnapshot(k Key) (Snapshot, error) {
	if !valid(k.Lesson) || !valid(k.Epoch) {
		return Snapshot{}, ErrInvalid
	}
	if g.core.JournalDir == "" {
		return Snapshot{}, nil
	}
	return finishedBoard(journalPath(g.core.JournalDir, k))
}
