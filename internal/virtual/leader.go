package virtual

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/url"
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
	// again is how long a song that could not be measured waits for the next
	// try (tryAgain).
	again time.Duration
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
		measuring: map[int64]bool{}, failed: map[int64]bool{}, again: 5 * time.Second}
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
	for tries := 1; err != nil; tries++ {
		l.mu.Lock()
		again := l.tryAgain(id, err, &tries)
		l.mu.Unlock()
		if !again {
			break
		}
		select {
		case <-l.ctx.Done():
			return
		case <-time.After(l.again):
		}
		b, err = l.lib.Measure(l.ctx, id)
	}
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

// How often the measuring of a song is tried: one that breaks off for no
// known reason, and one whose owner does not answer.
const (
	triesBroken  = 2
	triesNoReply = 6
)

// tryAgain says whether a song that could not be measured is worth another
// try. A song of another player is, as long as the reason may be the way to
// it: its owner restarting is offline, or refuses connections, for a few
// seconds. Taken for a song that cannot play, an hour's mix was over, and
// began at its start and without a length when it was tapped on again
// (26.12.2026). While the owner is known to be away the tries do not count:
// tick pauses the song meanwhile. Under lock.
func (l *leader) tryAgain(id int64, err error, tries *int) bool {
	k := l.key(id)
	if k.Instance == l.self || !slices.Contains(l.w.Tracks(), id) {
		return false
	}
	var offline source.ErrOffline
	if errors.Is(err, source.ErrUnreliable) || errors.As(err, &offline) || !l.lib.Reachable(k) {
		*tries = 0
		return true
	}
	var req *url.Error
	var conn *net.OpError
	if errors.As(err, &req) || errors.As(err, &conn) {
		return *tries < triesNoReply
	}
	return *tries < triesBroken
}

// tapped takes off a song what kept it from being played or measured: a
// press chose it, so it is tried all the same. Before its stretch is
// planned, which starts the measuring. Under lock.
func (l *leader) tapped(id int64) {
	l.lib.ForgetUnreliable(id)
	delete(l.failed, id)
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
