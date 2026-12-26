package virtual

import (
	"fmt"
	"slices"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/netapi"
)

// seg is a stretch of the plan, with the song's id here.
type seg struct {
	netapi.Seg
	track int64
}

func (s *seg) stop() int64 {
	t := int64(1<<63 - 1)
	if s.Until != 0 {
		t = s.Until + s.FadeOut
	}
	if s.End > 0 {
		t = min(t, s.Origin+s.End)
	}
	return t
}

// startSeg plans a song from pos, heard from at, fading in over fadeIn.
// Under lock.
func (l *leader) startSeg(id int64, pos time.Duration, at int64, fadeIn time.Duration) *seg {
	s := &seg{track: id}
	l.nextID++
	s.ID = l.nextID
	s.Key = l.key(id)
	s.Origin, s.From, s.FadeIn = at-int64(pos), at, int64(fadeIn)
	if b := l.bounds(id); b != nil {
		s.Start, s.End, s.Duration = int64(b.Start), int64(b.End), int64(b.Duration)
	}
	l.segs = append(l.segs, s)
	return s
}

// cut fades a stretch out from at.
func cut(s *seg, at int64, fade time.Duration) {
	if s.Until == 0 || s.Until > at {
		s.Until, s.FadeOut = at, int64(fade)
	}
}

// cutHeard ends what is heard at at, and what was planned after it. Under
// lock.
func (l *leader) cutHeard(at int64, fade time.Duration) {
	if l.main != nil {
		cut(l.main, at, fade)
		l.main = nil
	}
	l.dropFollow(at, fade)
}

func (l *leader) dropFollow(at int64, fade time.Duration) {
	f := l.follow
	if f == nil {
		return
	}
	l.follow = nil
	if f.From >= at {
		l.segs = slices.DeleteFunc(l.segs, func(s *seg) bool { return s == f })
		return
	}
	cut(f, at, fade)
}

// pos is where a stretch's song is at plan time t.
func pos(s *seg, t int64) time.Duration {
	p := time.Duration(t - s.Origin)
	if s.End > 0 {
		p = min(p, time.Duration(s.End))
	}
	return max(0, p)
}

// heard is the song the Walze says is heard, 0 for none.
func (l *leader) heard() int64 {
	if i := l.w.Playing(); i >= 0 {
		return l.w.Track(i)
	}
	return 0
}

// planFollow plans what comes after the song heard, as soon as both its
// end and the next song's start are known: the next song begins on the
// sample the other ends. Under lock.
func (l *leader) planFollow() {
	m := l.main
	if l.follow != nil || m == nil || m.Until != 0 {
		return
	}
	if m.End == 0 {
		b := l.bounds(m.track)
		if b == nil {
			return // planned once measured
		}
		// Known here, but not to the leader this stretch was taken over
		// from: without its end the song would never hand over to the next.
		m.Start, m.End, m.Duration = int64(b.Start), int64(b.End), int64(b.Duration)
	}
	at := max(m.Origin+m.End, l.at(leadLoad))
	if l.w.SpontActive() && l.held != nil {
		l.follow = l.startSeg(l.held.track, l.held.pos, at, audio.FadeResume)
		return
	}
	i := l.nextPlayable()
	if i < 0 {
		return
	}
	id := l.w.Track(i)
	b := l.bounds(id)
	if b == nil && !l.failed[id] {
		return // planned once measured
	}
	start := time.Duration(0)
	if b != nil {
		start = b.Start
	}
	l.follow = l.startSeg(id, start, at, 0)
	l.followRow = i
}

// nextPlayable is the row to follow the current one: the next row, passing
// over songs whose source failed lately; -1 for none. Under lock.
func (l *leader) nextPlayable() int {
	i := l.w.NextIndex()
	for n := 0; i >= 0 && l.lib.Unreliable(l.w.Track(i)); n++ {
		if n >= l.w.Len() {
			return -1
		}
		switch {
		case i+1 < l.w.Len():
			i++
		case l.w.Repeat():
			i = 0
		default:
			i = -1
		}
	}
	return i
}

// advance moves the Walze on as Advance does, passing over songs whose
// source failed lately. Under lock.
func (l *leader) advance() bool {
	i := l.nextPlayable()
	if i < 0 {
		l.w.Finish()
		return false
	}
	l.w.JumpTo(i)
	return true
}

// notePrior keeps the song heard as the one to go back to, before another
// is chosen in its place. Under lock.
func (l *leader) notePrior() {
	l.prior = nil
	if l.main == nil || l.main.Click || l.paused {
		return
	}
	l.prior = &heldSong{track: l.main.track, pos: pos(l.main, l.at(leadLoad)), row: l.w.Playing()}
}

// notePriorIf notes the prior song when a press chose another; a song that
// would not play leaves the one noted before. Always true, to sit in a
// switch's case.
func (l *leader) notePriorIf(chosen bool) bool {
	if chosen {
		l.notePrior()
	}
	return true
}

// priorRow is the row of the song to go back to, -1 for none. Under lock.
func (l *leader) priorRow() int {
	pr := l.prior
	if pr == nil || l.lib.Unreliable(pr.track) {
		return -1
	}
	return l.w.Nearest(pr.track, pr.row)
}

// fallBack leaves the song heard because its source cannot keep up - a
// member starves on it, or its owner is gone: back to the song it
// interrupted, else to the one heard before it was chosen, where it was,
// else pause. Its source is left alone for a while, so its other songs on
// the Walze are passed over. Under lock.
func (l *leader) fallBack(why string) {
	m := l.main
	if m == nil {
		return
	}
	l.lib.MarkUnreliable(m.track)
	at := l.at(leadLoad)
	l.stopTest(at)
	switch r := l.priorRow(); {
	case l.w.SpontActive():
		l.log.Warn("leaving a song whose source cannot keep up: back to the interrupted one", "song", m.Key.Path, "why", why)
		l.resumeHeld(at)
		l.paused = false
	case r >= 0:
		l.log.Warn("leaving a song whose source cannot keep up: back to the one before", "song", m.Key.Path, "why", why,
			"at", l.prior.pos)
		l.w.JumpTo(r)
		l.held = nil
		l.cutHeard(at, audio.FadeSwitch)
		l.main = l.startSeg(l.prior.track, l.prior.pos, at, audio.FadeResume)
		l.paused = false
	default:
		l.log.Warn("leaving a song whose source cannot keep up: pausing", "song", m.Key.Path, "why", why)
		l.pausedAt = pos(m, at+int64(audio.FadePause))
		l.cutHeard(at, audio.FadePause)
		l.paused = true
	}
	l.prior = nil
	l.planFollow()
}

// starving counts a member's report on the stretch heard, and falls back
// once at least half of the members playing starve on it. A source leaving
// (a guest's phone walking out) starves every one of them within seconds.
// One member alone is that member: on 14.12.2026 a PC restarted mid-mix,
// its first read (a seek on the phone that owned the song, over the WLAN)
// took over 0.5 s, and its report paused the party for all six. It goes
// on as it can, silent for the song at worst. Reports without a sender
// (older members) count as one. Under lock.
func (l *leader) starving(c netapi.Command) {
	if l.starvedSeg != c.Seg || l.starved == nil {
		l.starved, l.starvedSeg = map[string]bool{}, c.Seg
	}
	l.starved[c.From] = true
	n, of := len(l.starved), max(1, l.sounding())
	if 2*n < of {
		l.log.Info("a member starves on the song; the others play on", "member", c.From, "starving", n, "of", of)
		return
	}
	l.fallBack(fmt.Sprintf("%d of %d members starve on it", n, of))
}

// replan follows a change to the Walze: what comes next may be another
// song now. One that starts too soon to tell everyone stays. Under lock.
func (l *leader) replan() {
	if f := l.follow; f != nil && f.From > l.at(leadLoad) {
		l.dropFollow(f.From, 0)
	}
	l.planFollow()
}

// tick moves on with time: a song that ended by itself hands over to the
// one planned after it, as the engine's would. It returns when it wants to
// be called again.
func (l *leader) tick() time.Duration {
	l.mu.Lock()
	now := l.now()
	changed := l.forgetRemoved()
	if m := l.main; m != nil && m.Until == 0 && m.End > 0 && now >= m.Origin+m.End {
		changed = true
		l.ended()
	}
	if m := l.main; m != nil && m.Until == 0 && !m.Click && now >= m.From && !l.lib.Reachable(m.Key) {
		// Its owner went away - quit, or a phone out of the WLAN: no member
		// can read the song, and an hour's mix would be an hour of silence.
		// Usually a member starved on it before (see fallBack).
		changed = true
		l.fallBack("its owner is gone")
	}
	// Stretches over a few seconds ago are of no use to anyone.
	n := len(l.segs)
	l.segs = slices.DeleteFunc(l.segs, func(s *seg) bool {
		return s != l.main && s != l.follow && s != l.test && s.stop() < now-int64(3*time.Second)
	})
	changed = changed || n != len(l.segs)
	wait := time.Second
	if m := l.main; m != nil && m.Until == 0 && m.End > 0 {
		wait = min(wait, time.Duration(m.Origin+m.End-now))
	}
	l.mu.Unlock()
	if changed {
		l.changed()
	}
	return max(wait, 10*time.Millisecond)
}

// ended: the song heard is over. Under lock.
func (l *leader) ended() {
	m := l.main
	l.main = nil
	// Played to its end: nothing to go back to now.
	l.prior = nil
	if f := l.follow; f != nil {
		l.follow = nil
		if l.w.SpontActive() {
			l.w.EndSpont()
			l.held = nil
		} else if r := l.followRow; r < l.w.Len() && l.w.Track(r) == f.track {
			l.w.JumpTo(r)
		} else {
			l.w.Advance()
		}
		l.main = f
		if f.track != l.heard() && l.heard() != 0 {
			// The Walze changed under the song already planned.
			at := l.at(leadLoad)
			l.cutHeard(at, audio.FadeSwitch)
			l.main = l.startSeg(l.heard(), l.startOf(l.heard()), at, 0)
		}
		l.planFollow()
		return
	}
	// Nothing was planned after it: the Walze is at its end, or the next
	// song is still being measured.
	at := max(m.Origin+m.End, l.at(leadLoad))
	switch {
	case l.w.SpontActive() && l.held != nil:
		l.w.EndSpont()
		l.main = l.startSeg(l.held.track, l.held.pos, at, audio.FadeResume)
		l.held = nil
	case l.advance():
		l.main = l.startSeg(l.w.CurrentTrack(), l.startOf(l.w.CurrentTrack()), at, 0)
	}
	l.planFollow()
}
