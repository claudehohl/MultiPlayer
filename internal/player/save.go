package player

import (
	"context"
	"strconv"
	"time"
)

// saveSoon writes the Walze a second after the last change, so dragging
// twenty songs over costs one write. Under lock.
func (p *Player) saveSoon() {
	if p.save != nil {
		p.save.Stop()
	}
	p.save = time.AfterFunc(time.Second, p.Save)
}

// Close ends the player's writing to the database, before the database is
// closed: nothing saves after it. A save already running is waited for.
//
// Quitting saves, then fades the music out for a few seconds (audio.Quiet)
// and closes the database. The fade's pause asked for a save a second
// later (saveSoon), and keepPosition saves every 5 s: either came after
// the close, "cannot save the Walze: sql: database is closed" (seen on the
// living-room Pi, 14.12.2026). Nothing was lost - the save before the fade
// had it all - but a save racing the close could have been.
func (p *Player) Close() {
	p.writing.Lock()
	defer p.writing.Unlock()
	p.closed = true
	p.mu.Lock()
	if p.save != nil {
		p.save.Stop()
	}
	p.mu.Unlock()
}

// Save writes the Walze and where it is now.
func (p *Player) Save() {
	p.writing.Lock()
	defer p.writing.Unlock()
	if p.closed {
		return
	}
	p.mu.Lock()
	all := p.w.Tracks()
	cur := p.w.Current()
	repeat := p.w.Repeat()
	spont := p.w.SpontActive()
	p.mu.Unlock()

	// Opened files are not kept: after a restart the song they interrupted
	// is current again. One that was current itself leaves none.
	ids := make([]int64, 0, len(all))
	curOpened := cur < len(all) && all[cur] < 0
	for i, id := range all {
		if id < 0 {
			if i < cur {
				cur--
			}
			continue
		}
		ids = append(ids, id)
	}
	if curOpened {
		cur = len(ids)
	}

	if err := p.db.SaveWalze(ids); err != nil {
		p.log.Warn("cannot save the Walze", "error", err)
		return
	}
	p.db.SetSetting("current", strconv.Itoa(cur))
	r := "0"
	if repeat {
		r = "1"
	}
	p.db.SetSetting("repeat", r)
	p.db.SetSetting("volume", strconv.FormatFloat(p.eng.Volume(), 'f', 3, 64))
	// The position is the current song's. While a spontaneous song plays,
	// the interrupted one keeps the position it was saved with last.
	// The radio has no position: after a restart it plays live.
	if st := p.eng.Status(); !spont && st.Current > 0 {
		pos := st.Position
		if st.Live {
			pos = 0
		}
		p.db.SetSetting("position_ms", strconv.FormatInt(pos.Milliseconds(), 10))
	}
}

func (p *Player) keepPosition(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if st := p.eng.Status(); st.Current != 0 && !st.Paused {
				p.Save()
			}
		}
	}
}
