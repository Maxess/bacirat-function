package main

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// keepSweep enforces the purge that follows Class42's CL_TEACHER_BOARD_KEEP:
// 20 minutes after a bell finishes (close or deadline), its uploaded class
// files and per-lesson scratch rows go away. Report data — lessons, roll,
// history, films — is never touched; only the live-room leftovers, which the
// keep window exists to serve, are removed.
func (p *portal) keepSweep(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.markProgress()
			p.purgeFinished()
		}
	}
}

func (p *portal) purgeFinished() {
	rows, err := p.db.Query(`SELECT epoch FROM lessons WHERE (closed=1 OR deadline<=unixepoch()) AND coalesce(closed_at, deadline) < unixepoch()-1200`)
	if err != nil {
		return
	}
	var epochs []string
	for rows.Next() {
		var epoch string
		if rows.Scan(&epoch) == nil {
			epochs = append(epochs, epoch)
		}
	}
	rows.Close()
	for _, epoch := range epochs {
		os.RemoveAll(filepath.Join(p.lessonDir, epoch))
		p.db.Exec(`DELETE FROM docs WHERE epoch=?`, epoch)
		p.db.Exec(`DELETE FROM selected WHERE epoch=?`, epoch)
		p.db.Exec(`DELETE FROM guest_links WHERE epoch=?`, epoch)
		p.db.Exec(`DELETE FROM guest_sessions WHERE epoch=?`, epoch)
	}
}
