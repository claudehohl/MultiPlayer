package virtual

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/queue"
	"multiplayer/internal/source"
)

// The leader of a virtual player keeps its Walze and makes its plan: every
// press of a button becomes stretches of songs, each with the time on the
// leader's clock at which it is to be heard (netapi.Seg). It is
// player.Player's counterpart, with the engine's work - crossfades, the
// gapless next song, a spontaneous song and the one it interrupted - done as
// times on a plan instead of samples. The members play the plan
// (member.go); the leader plays none of it itself, unless it is a member as
// well, which it is.
//
// Times are planned a little into the future (lead): a member needs that
// long to hear of a change and load a song, and one whose speaker sounds
// late (its latency) has to start that much earlier still. A member that
// misses the start joins where the others are.

// Lead times.
const (
	leadPause = 250 * time.Millisecond // nothing to load: a fade
	leadLoad  = 800 * time.Millisecond // a song to load, on every member
	leadStart = time.Second            // the first song: also a connection to open
)

// restartAfter is how far into a song the back button goes to its start
// rather than to the song before, as on a player.
const restartAfter = 3 * time.Second

// library is what the leader needs of the player it runs in.
type library interface {
	Resolve(db.Key) (int64, error)
	KeyOf(int64) (db.Key, error)
	Track(int64) (db.Track, error)
	Measure(ctx context.Context, id int64) (audio.Bounds, error)
	// Reachable says whether a song's owner can be read from: this player,
	// or a player online.
	Reachable(db.Key) bool
	// Unreliable says whether a song's source failed lately (a member
	// starved on it), MarkUnreliable marks it (see source.MarkUnreliable).
	Unreliable(id int64) bool
	MarkUnreliable(id int64)
	// ForgetUnreliable takes the mark off: a song of the source was tapped
	// on, and plays.
	ForgetUnreliable(id int64)
	// Removals counts how often songs left the library: their ids may name
	// other songs then (db.Removals).
	Removals() int64
}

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

// heldSong is a song a spontaneous one interrupted, or the one heard when
// another was chosen in its place (prior; row is its row then).
type heldSong struct {
	track int64
	pos   time.Duration
	row   int
}

type leader struct {
	mu    sync.Mutex
	ctx   context.Context
	vp    string
	self  string
	clock string // names this start's clock
	lib   library
	now   func() int64
	log   *slog.Logger
	// latency is the largest of the members' latencies: the plan is made
	// that much further ahead.
	latency func() time.Duration
	// sounding counts the members whose speakers play this virtual player
	// now, this one among them if so.
	sounding func() int
	// starved are the members that said they starve on starvedSeg.
	starved    map[string]bool
	starvedSeg int64
	// changed is called after every change, outside the lock.
	changed func()

	w      *queue.Walze
	rev    int64
	volume float64
	// paused: the song heard stands at pausedAt and is silent.
	paused   bool
	pausedAt time.Duration
	segs     []*seg
	// main is the stretch of the song heard while it sounds, follow the
	// one planned to come after it.
	main, follow *seg
	held         *heldSong
	// prior is the song heard when another was chosen in its place: if
	// the new one's source cannot keep up, the plan goes back to it
	// (fallBack). nil once a song ended by itself.
	prior *heldSong
	// followRow is the row of follow on the Walze: songs of a failing
	// source are passed over, so it is not always the next row.
	followRow int
	test      *seg
	nextID    int64
	chosen    int64
	term      int64

	cache     map[int64]db.Track
	measuring map[int64]bool
	failed    map[int64]bool
	// removals is lib.Removals as of the last look (forgetRemoved).
	removals int64
}

func newLeader(ctx context.Context, vp, self string, lib library, log *slog.Logger) *leader {
	return &leader{ctx: ctx, vp: vp, self: self, clock: newRunID(), lib: lib, now: audio.Now, log: log,
		latency: func() time.Duration { return 0 }, sounding: func() int { return 1 }, changed: func() {},
		w: queue.New(nil, -1, false), volume: 0.8,
		// Ids unique across leaders and starts: a member keeps playing a
		// stretch by its id when the leader changes.
		nextID:    time.Now().UnixMilli() * 1000,
		removals:  lib.Removals(),
		cache:     map[int64]db.Track{},
		measuring: map[int64]bool{}, failed: map[int64]bool{}}
}

// do runs a change under the lock and tells of it.
func (l *leader) do(f func() error) error {
	l.mu.Lock()
	err := f()
	l.rev++
	l.mu.Unlock()
	l.changed()
	return err
}

// at is lead from now, beyond the slowest speaker.
func (l *leader) at(lead time.Duration) int64 { return l.now() + int64(lead+l.latency()) }

// ---- songs ----------------------------------------------------------------------

func (l *leader) track(id int64) (db.Track, bool) {
	if t, ok := l.cache[id]; ok {
		return t, true
	}
	t, err := l.lib.Track(id)
	if err != nil {
		return db.Track{}, false
	}
	l.cache[id] = t
	return t, true
}

// bounds are a song's bounds, nil while they are measured. Under lock.
func (l *leader) bounds(id int64) *db.Bounds {
	if t, ok := l.track(id); ok && t.Bounds != nil {
		return t.Bounds
	}
	if !l.measuring[id] && !l.failed[id] {
		l.measuring[id] = true
		go l.measure(id)
	}
	return nil
}

func (l *leader) measure(id int64) {
	b, err := l.lib.Measure(l.ctx, id)
	l.do(func() error {
		delete(l.measuring, id)
		if err != nil {
			l.log.Warn("cannot measure a song of the virtual player", "track", id, "error", err)
			l.failed[id] = true
			if l.main != nil && l.main.track == id && l.main.End == 0 {
				// It cannot be planned past; whether it plays is unknown.
				// Moving on is what a player does with a song it cannot
				// play.
				l.next(false)
			}
			return nil
		}
		t := l.cache[id]
		t.Bounds = &db.Bounds{Duration: b.Duration, Start: b.Start, End: b.End}
		l.cache[id] = t
		for _, s := range l.segs {
			if s.track == id && s.End == 0 {
				s.Start, s.End, s.Duration = int64(b.Start), int64(b.End), int64(b.Duration)
			}
		}
		l.planFollow()
		return nil
	})
}

// startOf is where a song's music begins.
func (l *leader) startOf(id int64) time.Duration {
	if b := l.bounds(id); b != nil {
		return b.Start
	}
	return 0
}

// forgetRemoved takes the songs that left the library off the Walze, and
// forgets what was remembered by their ids: those go to new songs, and the
// Walze would play one nobody put on it. The song heard plays on. It says
// whether anything was removed from the library. Under lock.
func (l *leader) forgetRemoved() bool {
	n := l.lib.Removals()
	if n == l.removals {
		return false
	}
	l.removals = n
	was := l.cache
	l.cache = map[int64]db.Track{}
	clear(l.failed)
	for i := l.w.Len() - 1; i >= 0; i-- {
		id := l.w.Track(i)
		if t, ok := l.track(id); ok && t.Path == was[id].Path {
			continue
		} else if _, seen := was[id]; ok && !seen {
			continue // never looked at before, so not known to be another
		}
		if !l.w.Remove(i) {
			l.cache[id] = was[id] // heard now, or interrupted
		}
	}
	l.rev++
	l.replan()
	return true
}

func (l *leader) key(id int64) db.Key {
	k, _ := l.lib.KeyOf(id)
	return k
}

// ---- the plan -------------------------------------------------------------------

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
		l.bounds(m.track) // measured, then planned
		return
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
	best := -1
	for i := range l.w.Len() {
		if l.w.Track(i) == pr.track && (best < 0 || abs(i-pr.row) < abs(best-pr.row)) {
			best = i
		}
	}
	return best
}

func abs(n int) int { return max(n, -n) }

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

// ---- buttons ----------------------------------------------------------------------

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
	case on && (p > restartAfter || l.w.SpontActive()):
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
	l.main = l.startSeg(id, l.startOf(id), at, 0)
	l.lib.ForgetUnreliable(id) // tapped on: tried all the same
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
		l.main = l.startSeg(l.w.CurrentTrack(), l.startOf(l.w.CurrentTrack()), at, 0)
		l.lib.ForgetUnreliable(l.w.CurrentTrack()) // tapped on: tried all the same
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
		case "pause":
			l.togglePause()
		case "next":
			l.next(true)
		case "prev":
			l.prev()
		case "seek":
			l.seek(ms)
		case "seekBy":
			l.seekBy(ms)
		case "seekAt":
			l.seekAt(ms, c.At)
		case "playNow":
			id, err := l.lib.Resolve(c.Key)
			if err != nil {
				return err
			}
			return l.playNow(id)
		case "insertNext", "append":
			list, err := ids()
			if err != nil {
				return err
			}
			if c.Op == "append" {
				l.w.Append(list)
			} else {
				l.w.InsertNext(list)
			}
			l.replan()
		case "move":
			if err := rowOK(); err != nil {
				return err
			}
			l.w.Move(c.I, c.To)
			l.replan()
		case "remove":
			if err := rowOK(); err != nil {
				return err
			}
			l.w.Remove(c.I)
			l.replan()
		case "jumpTo":
			if err := rowOK(); err != nil {
				return err
			}
			l.jumpTo(c.I)
		case "clearPlayed":
			l.w.ClearPlayed()
			l.replan()
		case "repeat":
			l.w.SetRepeat(c.On)
			l.replan()
		case "volume":
			l.volume = max(0, min(1, c.V))
		case "test":
			l.setTest(c.On)
		case "starving":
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

// ---- what the others see ------------------------------------------------------

func (l *leader) song(id int64) netapi.Song {
	t, _ := l.track(id)
	s := netapi.Song{Key: l.key(id), Title: t.Title, Artist: t.Artist, Album: t.Album, Filename: t.Filename}
	if s.Title == "" {
		s.Title = t.DisplayTitle()
	}
	if t.Bounds != nil {
		s.Duration = (t.Bounds.End - t.Bounds.Start).Milliseconds()
	}
	return s
}

// State is the virtual player as the members and the steering players see
// it.
func (l *leader) State(name string) netapi.State {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	st := netapi.State{Name: name, Rev: l.rev, Rows: make([]netapi.Row, l.w.Len()), Playing: l.w.Playing(),
		Repeat: l.w.Repeat(), Volume: l.volume}
	for i := range st.Rows {
		st.Rows[i] = netapi.Row{Song: l.song(l.w.Track(i)), Kind: int(l.w.Kind(i))}
	}
	v := &netapi.Virtual{ID: l.vp, Leader: l.self, Clock: l.clock, Now: now, Current: l.w.Current(), Spont: l.w.Spont(),
		Paused: l.paused, PausedAt: int64(l.pausedAt), Chosen: l.chosen, Term: l.term,
		Sounding: l.main != nil || l.test != nil}
	for _, s := range l.segs {
		v.Segs = append(v.Segs, s.Seg)
	}
	if l.main != nil {
		v.Main = l.main.ID
	}
	if l.follow != nil {
		v.Follow = l.follow.ID
	}
	if l.test != nil {
		v.Test = l.test.ID
	}
	if l.held != nil {
		v.Held = &netapi.Held{Key: l.key(l.held.track), Pos: int64(l.held.pos)}
	}
	st.Virtual = v
	if id := l.heard(); id != 0 && (l.main != nil || l.paused) {
		t, _ := l.track(id)
		n := &netapi.Now{Song: l.song(id), Paused: l.paused}
		p := l.pausedAt
		if l.main != nil {
			p = pos(l.main, now)
		}
		n.Position = p.Milliseconds()
		if t.Bounds != nil {
			n.Length = t.Bounds.Duration.Milliseconds()
		}
		st.Now = n
	}
	return st
}

// ---- taking over ----------------------------------------------------------------

// saved is what is kept of a virtual player in the database.
type saved struct {
	Rows    []db.Key     `json:"rows"`
	Current int          `json:"current"`
	Spont   int          `json:"spont"`
	Repeat  bool         `json:"repeat,omitempty"`
	Volume  float64      `json:"volume"`
	Pos     int64        `json:"pos"` // ns, of the song heard
	Held    *netapi.Held `json:"held,omitempty"`
	Chosen  int64        `json:"chosen"`
	Term    int64        `json:"term"`
}

// toSaved is the state as kept.
func toSaved(st netapi.State, now int64) saved {
	v := st.Virtual
	sv := saved{Current: v.Current, Spont: v.Spont, Repeat: st.Repeat, Volume: st.Volume, Held: v.Held,
		Chosen: v.Chosen, Term: v.Term, Pos: v.PausedAt}
	for _, r := range st.Rows {
		sv.Rows = append(sv.Rows, r.Key)
	}
	for _, s := range v.Segs {
		if s.ID == v.Main {
			sv.Pos = max(0, now-s.Origin)
		}
	}
	return sv
}

// restoreWalze puts the rows back, by their keys: songs not in this
// library are left out.
func (l *leader) restoreWalze(rows []db.Key, current, spont int, repeat bool) {
	var ids []int64
	newCur, newSpont := -1, -1
	for i, k := range rows {
		id, err := l.lib.Resolve(k)
		if err != nil {
			if i < current {
				current--
			}
			if i < spont {
				spont--
			}
			continue
		}
		if i == current {
			newCur = len(ids)
		}
		if i == spont {
			newSpont = len(ids)
		}
		ids = append(ids, id)
	}
	if newCur < 0 {
		newCur = min(max(current, 0), len(ids))
		if current < 0 || current >= len(rows) {
			newCur = len(ids)
		}
	}
	l.w = queue.Restore(ids, newCur, newSpont, repeat)
}

// restoreSaved starts from what the database kept: paused where it was.
func (l *leader) restoreSaved(sv saved) {
	l.restoreWalze(sv.Rows, sv.Current, sv.Spont, sv.Repeat)
	l.volume = sv.Volume
	l.chosen, l.term = sv.Chosen, sv.Term+1
	if l.w.Playing() >= 0 {
		l.paused, l.pausedAt = true, time.Duration(sv.Pos)
	}
	if sv.Held != nil && l.w.SpontActive() {
		if id, err := l.lib.Resolve(sv.Held.Key); err == nil {
			l.held = &heldSong{track: id, pos: time.Duration(sv.Held.Pos)}
		}
	}
}

// restoreState takes over from the leader before, whose last state this
// member kept. Its times are on that leader's clock; toLocal turns them
// into this one's. The stretches keep their ids, so the members play on.
func (l *leader) restoreState(st netapi.State, toLocal func(int64) int64) {
	v := st.Virtual
	l.restoreWalze(keysOf(st.Rows), v.Current, v.Spont, st.Repeat)
	l.volume = st.Volume
	l.chosen, l.term = v.Chosen, v.Term+1
	l.paused, l.pausedAt = v.Paused, time.Duration(v.PausedAt)
	if v.Held != nil {
		if id, err := l.lib.Resolve(v.Held.Key); err == nil {
			l.held = &heldSong{track: id, pos: time.Duration(v.Held.Pos)}
		}
	}
	for _, ns := range v.Segs {
		s := &seg{Seg: ns}
		if !s.Click {
			id, err := l.lib.Resolve(s.Key)
			if err != nil {
				continue
			}
			s.track = id
		}
		shift := func(t int64) int64 {
			if t == 0 {
				return 0
			}
			return toLocal(t)
		}
		s.Origin, s.From, s.Until = toLocal(s.Origin), toLocal(s.From), shift(s.Until)
		l.segs = append(l.segs, s)
		l.nextID = max(l.nextID, s.ID)
		switch s.ID {
		case v.Main:
			l.main = s
		case v.Follow:
			l.follow = s
		case v.Test:
			l.test = s
		}
	}
	l.planFollow()
}

func keysOf(rows []netapi.Row) []db.Key {
	out := make([]db.Key, len(rows))
	for i, r := range rows {
		out[i] = r.Key
	}
	return out
}

// run calls tick on time until ctx ends.
func (l *leader) run() {
	for {
		wait := l.tick()
		select {
		case <-l.ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
