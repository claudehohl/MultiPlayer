package virtual

import (
	"errors"
	"fmt"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/netapi"
	"multiplayer/internal/queue"
	"multiplayer/internal/source"
)

// stopTest ends the test click. Under lock.
func (l *leader) stopTest(at int64) {
	if l.test != nil {
		cut(l.test, at, audio.FadePause)
		l.test = nil
	}
}

func (l *leader) togglePause() {
	switch {
	case l.main != nil:
		at := l.at(leadPause)
		l.pausedAt = pos(l.main, at+int64(audio.FadePause))
		l.cutHeard(at, audio.FadePause)
		l.paused = true
	case l.paused && l.heard() != 0:
		at := l.at(leadLoad)
		l.stopTest(at)
		l.tapped(l.heard()) // it may be paused because its owner went (fallBack)
		l.main = l.startSeg(l.heard(), l.pausedAt, at, audio.FadePause)
		l.paused = false
		l.planFollow()
		l.chosen++
	default:
		if !l.w.HasCurrent() {
			if l.w.Len() == 0 {
				return
			}
			l.w.JumpTo(0)
		}
		at := l.at(leadStart)
		l.stopTest(at)
		l.cutHeard(at, audio.FadeSwitch)
		l.tapped(l.w.CurrentTrack())
		l.main = l.startSeg(l.w.CurrentTrack(), l.startOf(l.w.CurrentTrack()), at, 0)
		l.paused = false
		l.planFollow()
		l.chosen++
	}
}

// resumeHeld ends a spontaneous song and brings back the one it
// interrupted, at at. Under lock.
func (l *leader) resumeHeld(at int64) {
	l.w.EndSpont()
	l.cutHeard(at, audio.FadeSwitch)
	if l.held != nil {
		l.main = l.startSeg(l.held.track, l.held.pos, at, audio.FadeResume)
		l.held = nil
	} else if l.w.HasCurrent() {
		l.main = l.startSeg(l.w.CurrentTrack(), l.startOf(l.w.CurrentTrack()), at, 0)
	}
}

// next is the next button; chosen says a press did it, not a song that
// would not play.
func (l *leader) next(chosen bool) {
	at := l.at(leadLoad)
	l.stopTest(at)
	switch {
	case l.w.SpontActive():
		l.resumeHeld(at)
	case l.notePriorIf(chosen) && l.advance():
		l.cutHeard(at, audio.FadeSwitch)
		l.main = l.startSeg(l.w.CurrentTrack(), l.startOf(l.w.CurrentTrack()), at, 0)
	default:
		l.cutHeard(at, audio.FadeSwitch)
	}
	l.paused = false
	l.planFollow()
	if chosen {
		l.chosen++
	}
}

// restart plays the song heard from its start.
func (l *leader) restart(at int64) {
	id := l.heard()
	l.cutHeard(at, audio.FadeSeek)
	l.main = l.startSeg(id, l.startOf(id), at, audio.FadeSeek)
	l.paused = false
}

func (l *leader) prev() {
	at := l.at(leadLoad)
	l.stopTest(at)
	on := l.main != nil || l.paused
	p := l.pausedAt
	if l.main != nil {
		p = pos(l.main, l.now()) - time.Duration(l.main.Start)
	}
	switch {
	case on && (p > queue.RestartAfter || l.w.SpontActive()):
		l.restart(at)
	default:
		l.notePrior()
		before := l.w.Current()
		l.w.Back()
		switch {
		case l.w.Current() == before && on:
			l.restart(at)
		case l.w.HasCurrent():
			l.held = nil
			l.cutHeard(at, audio.FadeSwitch)
			l.main = l.startSeg(l.w.CurrentTrack(), l.startOf(l.w.CurrentTrack()), at, 0)
			l.paused = false
		}
	}
	l.planFollow()
	l.chosen++
}

func (l *leader) seek(d time.Duration) {
	l.chosen++
	if l.paused {
		l.pausedAt = max(0, d)
		return
	}
	if l.main == nil {
		return
	}
	at := l.at(leadLoad)
	id := l.main.track
	l.cutHeard(at, audio.FadeSeek)
	l.main = l.startSeg(id, max(0, d), at, audio.FadeSeek)
	l.planFollow()
}

// seekAt is a seek from the member that spun the song on its own (the next
// button held, audio/spin.go): at plan time when its song was at pos, and
// it plays on from there at its own speed. The new stretch is put where
// that member's song will be when it starts, so the member hears no jump
// and the others jump to it.
func (l *leader) seekAt(pos time.Duration, when int64) {
	if l.paused || l.main == nil {
		l.seek(pos)
		return
	}
	l.chosen++
	at := l.at(leadLoad)
	id := l.main.track
	l.cutHeard(at, audio.FadeSeek)
	l.main = l.startSeg(id, max(0, pos+time.Duration(at-when)), at, audio.FadeSeek)
	l.planFollow()
}

func (l *leader) seekBy(d time.Duration) {
	p := l.pausedAt
	if l.main != nil {
		p = pos(l.main, l.now())
	} else if !l.paused {
		return
	}
	l.seek(p + d)
}

// errStation is a radio station put on a virtual player: every member
// would hear it at its own delay.
var errStation = errors.New("a radio station cannot play on a virtual player: the speakers would not sound together")

func (l *leader) playable(id int64) error {
	t, ok := l.track(id)
	if !ok {
		return errors.New("this song is not in the library here")
	}
	if source.IsStream(t.Path) {
		return errStation
	}
	return nil
}

func (l *leader) playNow(id int64) error {
	if err := l.playable(id); err != nil {
		return err
	}
	at := l.at(leadLoad)
	l.stopTest(at)
	wasMain := l.main
	if l.w.StartSpont(id) && l.held == nil {
		// The first interruption keeps the song, to come back to where it
		// went quiet.
		h := &heldSong{track: l.w.CurrentTrack(), pos: l.pausedAt}
		if wasMain != nil {
			h.pos = pos(wasMain, at+int64(audio.FadeSwitch))
		}
		l.held = h
	}
	l.cutHeard(at, audio.FadeSwitch)
	l.tapped(id)
	l.main = l.startSeg(id, l.startOf(id), at, 0)
	l.paused = false
	l.planFollow()
	l.chosen++
	return nil
}

func (l *leader) jumpTo(i int) {
	if i < 0 || i >= l.w.Len() || i == l.w.Spont() {
		return
	}
	at := l.at(leadLoad)
	switch {
	case i == l.w.Current() && l.w.SpontActive():
		l.stopTest(at)
		l.resumeHeld(at)
		l.paused = false
	case i == l.w.Current() && l.paused:
		l.togglePause()
		return // chosen there
	case i == l.w.Current() && l.main != nil:
	default:
		l.stopTest(at)
		l.notePrior()
		l.w.JumpTo(i)
		l.held = nil
		l.cutHeard(at, audio.FadeSwitch)
		l.tapped(l.w.CurrentTrack())
		l.main = l.startSeg(l.w.CurrentTrack(), l.startOf(l.w.CurrentTrack()), at, 0)
		l.paused = false
	}
	l.planFollow()
	l.chosen++
}

// setTest switches the test click on or off. The music pauses for it.
func (l *leader) setTest(on bool) {
	at := l.at(leadPause)
	if !on {
		l.stopTest(at)
		return
	}
	if l.test != nil {
		return
	}
	if l.main != nil {
		l.togglePause()
	}
	s := &seg{}
	l.nextID++
	s.ID, s.Click, s.Origin, s.From = l.nextID, true, at, at
	l.segs = append(l.segs, s)
	l.test = s
	l.chosen++
}

// Do carries out a command.
func (l *leader) Do(c netapi.Command) error {
	ids := func() ([]int64, error) {
		var out []int64
		var last error
		for _, k := range c.Keys {
			id, err := l.lib.Resolve(k)
			if err == nil {
				err = l.playable(id)
			}
			if err != nil {
				last = err
				continue
			}
			out = append(out, id)
		}
		if len(out) == 0 {
			if last == nil {
				last = errors.New("no songs")
			}
			return nil, last
		}
		return out, nil
	}
	ms := time.Duration(c.Ms) * time.Millisecond
	return l.do(func() error {
		rowOK := func() error {
			if l.rev != c.Rev || c.I < 0 || c.I >= l.w.Len() {
				return errStale
			}
			return nil
		}
		switch c.Op {
		case netapi.OpPause:
			l.togglePause()
		case netapi.OpNext:
			l.next(true)
		case netapi.OpPrev:
			l.prev()
		case netapi.OpSeek:
			l.seek(ms)
		case netapi.OpSeekBy:
			l.seekBy(ms)
		case netapi.OpSeekAt:
			l.seekAt(ms, c.At)
		case netapi.OpPlayNow:
			id, err := l.lib.Resolve(c.Key)
			if err != nil {
				return err
			}
			return l.playNow(id)
		case netapi.OpInsertNext, netapi.OpAppend:
			list, err := ids()
			if err != nil {
				return err
			}
			if c.Op == netapi.OpAppend {
				l.w.Append(list)
			} else {
				l.w.InsertNext(list)
			}
			l.replan()
		case netapi.OpMove:
			if err := rowOK(); err != nil {
				return err
			}
			l.w.Move(c.I, c.To)
			l.replan()
		case netapi.OpRemove:
			if err := rowOK(); err != nil {
				return err
			}
			l.w.Remove(c.I)
			l.replan()
		case netapi.OpJumpTo:
			if err := rowOK(); err != nil {
				return err
			}
			l.jumpTo(c.I)
		case netapi.OpClearPlayed:
			l.w.ClearPlayed()
			l.replan()
		case netapi.OpRepeat:
			l.w.SetRepeat(c.On)
			l.replan()
		case netapi.OpVolume:
			l.volume = max(0, min(1, c.V))
		case netapi.OpTest:
			l.setTest(c.On)
		case netapi.OpStarving:
			// A member cannot read the song heard fast enough. Others may
			// have said so already, and the plan moved on: only the
			// stretch heard counts.
			if m := l.main; m != nil && m.ID == c.Seg && m.Until == 0 {
				l.starving(c)
			}
		default:
			return fmt.Errorf("unknown command %q", c.Op)
		}
		return nil
	})
}

// errStale is a row number read before the Walze changed.
var errStale = errors.New("the Walze changed meanwhile")
