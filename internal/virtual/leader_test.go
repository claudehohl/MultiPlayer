package virtual

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/source"
)

// fakeLib is a library of songs 1 to 9: each 3 minutes long, its music
// from 1 s to 2:50.
type fakeLib struct {
	gone       map[int64]bool // songs whose owner is offline
	unmeasured map[int64]bool
	measured   chan int64
	station    int64
	// src names the source of a song (a phone), bad the sources marked as
	// failing; songs without a source are never marked.
	src map[int64]string
	bad map[string]bool
	// removed are songs taken out of the library, renamed those whose id
	// went to another one; removals counts.
	removed, renamed map[int64]bool
	removals         int64
	// noMeasure is why a song cannot be measured now, nil when it can.
	noMeasure func(id int64) error
}

func (f *fakeLib) Removals() int64 { return f.removals }

func (f *fakeLib) Unreliable(id int64) bool { s := f.src[id]; return s != "" && f.bad[s] }

func (f *fakeLib) MarkUnreliable(id int64) {
	if s := f.src[id]; s != "" {
		if f.bad == nil {
			f.bad = map[string]bool{}
		}
		f.bad[s] = true
	}
}

func (f *fakeLib) ForgetUnreliable(id int64) { delete(f.bad, f.src[id]) }

func (f *fakeLib) Resolve(k db.Key) (int64, error) {
	id, err := strconv.ParseInt(k.Path, 10, 64)
	if err != nil || id < 1 || id > 9 {
		return 0, errors.New("not here")
	}
	return id, nil
}

func (f *fakeLib) KeyOf(id int64) (db.Key, error) {
	return db.Key{Instance: "lib", Path: strconv.FormatInt(id, 10)}, nil
}

var testBounds = db.Bounds{Duration: 3 * time.Minute, Start: time.Second, End: 170 * time.Second}

func (f *fakeLib) Track(id int64) (db.Track, error) {
	if f.removed[id] {
		return db.Track{}, errors.New("not here")
	}
	t := db.Track{ID: id, Title: "song " + strconv.FormatInt(id, 10), Filename: "x.mp3", Path: "x.mp3"}
	if f.renamed[id] {
		t.Path, t.Title = "new.mp3", "another song"
	}
	if id == f.station {
		t.Path = "http://radio.example/stream"
	}
	if !f.unmeasured[id] {
		b := testBounds
		t.Bounds = &b
	}
	return t, nil
}

func (f *fakeLib) Reachable(k db.Key) bool {
	id, _ := strconv.ParseInt(k.Path, 10, 64)
	return !f.gone[id]
}

func (f *fakeLib) Measure(_ context.Context, id int64) (audio.Bounds, error) {
	if f.noMeasure != nil {
		if err := f.noMeasure(id); err != nil {
			return audio.Bounds{}, err
		}
	}
	return audio.Bounds{Duration: testBounds.Duration, Start: testBounds.Start, End: testBounds.End}, nil
}

type leaderRig struct {
	*leader
	t   *testing.T
	now int64
}

func newLeaderRig(t *testing.T, ids ...int64) *leaderRig {
	r := &leaderRig{t: t, now: int64(time.Hour)}
	r.leader = newLeader(context.Background(), "vp", "me", &fakeLib{}, slog.Default())
	r.leader.now = func() int64 { return r.now }
	r.do(func() error { r.w.Append(ids); return nil })
	return r
}

func key(id int64) db.Key { return db.Key{Instance: "lib", Path: strconv.FormatInt(id, 10)} }

func (r *leaderRig) cmd(c netapi.Command) {
	r.t.Helper()
	if err := r.Do(c); err != nil {
		r.t.Fatalf("%s: %v", c.Op, err)
	}
}

// advance moves the clock on and lets the leader follow.
func (r *leaderRig) advance(d time.Duration) {
	r.now += int64(d)
	r.tick()
}

func TestLeaderPlaysAndPlansTheNext(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.cmd(netapi.Command{Op: "pause"}) // play
	m := r.main
	if m == nil || m.track != 1 {
		t.Fatalf("main %+v, want song 1", m)
	}
	if want := r.now + int64(leadStart); m.From != want || m.Origin != want-int64(time.Second) {
		t.Errorf("song 1 from %d origin %d, want from %d with its music at once", m.From, m.Origin, want)
	}
	f := r.follow
	if f == nil || f.track != 2 || f.From != m.Origin+m.End || f.FadeIn != 0 {
		t.Fatalf("follow %+v, want song 2 on the sample song 1 ends", f)
	}
	if r.chosen != 1 {
		t.Errorf("chosen %d after play, want 1", r.chosen)
	}
	// Song 1 plays out: song 2 is heard, nothing planned after it.
	r.advance(171 * time.Second)
	if r.main != f || r.w.Current() != 1 || r.follow != nil {
		t.Errorf("after song 1: main %+v current %d follow %+v", r.main, r.w.Current(), r.follow)
	}
	r.advance(170 * time.Second)
	if r.main != nil || r.w.HasCurrent() {
		t.Error("the Walze ran out, but something is still heard")
	}
}

func TestLeaderPausesAndResumes(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.cmd(netapi.Command{Op: "pause"})
	m := r.main
	r.advance(10 * time.Second)
	r.cmd(netapi.Command{Op: "pause"})
	at := r.now + int64(leadPause)
	if m.Until != at || m.FadeOut != int64(audio.FadePause) {
		t.Errorf("paused stretch until %d fade %d, want %d %d", m.Until, m.FadeOut, at, audio.FadePause)
	}
	if want := time.Duration(at + int64(audio.FadePause) - m.Origin); r.pausedAt != want {
		t.Errorf("paused at %v, want %v", r.pausedAt, want)
	}
	if r.follow != nil || len(r.segs) != 1 {
		t.Errorf("the song after it is still planned: %d stretches", len(r.segs))
	}
	if r.chosen != 1 {
		t.Error("pause chose the virtual player")
	}
	r.advance(time.Minute)
	r.cmd(netapi.Command{Op: "pause"})
	n := r.main
	if n == nil || time.Duration(n.From-n.Origin) != r.pausedAt || n.FadeIn != int64(audio.FadePause) {
		t.Errorf("resumed %+v, want from %v fading in", n, r.pausedAt)
	}
	if r.chosen != 2 || r.follow == nil {
		t.Errorf("chosen %d, follow %+v", r.chosen, r.follow)
	}
}

func TestLeaderSpontaneousSong(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(20 * time.Second)
	old := r.main
	r.cmd(netapi.Command{Op: "playNow", Key: key(5)})
	at := r.now + int64(leadLoad)
	if old.Until != at || old.FadeOut != int64(audio.FadeSwitch) {
		t.Errorf("interrupted song until %d fade %d", old.Until, old.FadeOut)
	}
	if r.held == nil || r.held.track != 1 || r.held.pos != pos(old, at+int64(audio.FadeSwitch)) {
		t.Fatalf("held %+v", r.held)
	}
	if r.main.track != 5 || !r.w.SpontActive() {
		t.Fatalf("main %+v spont %v", r.main, r.w.SpontActive())
	}
	f := r.follow
	if f == nil || f.track != 1 || time.Duration(f.From-f.Origin) != r.held.pos || f.FadeIn != int64(audio.FadeResume) {
		t.Fatalf("after the spontaneous song %+v, want song 1 back where it went quiet", f)
	}
	r.advance(171 * time.Second)
	if r.main != f || r.w.SpontActive() || r.held != nil || r.follow == nil || r.follow.track != 2 {
		t.Errorf("after the spontaneous song: main %+v spont %v follow %+v", r.main, r.w.SpontActive(), r.follow)
	}
}

func TestLeaderSeekReplans(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(5 * time.Second)
	r.cmd(netapi.Command{Op: "seek", Ms: 60000})
	m := r.main
	if time.Duration(m.From-m.Origin) != time.Minute || m.FadeIn != int64(audio.FadeSeek) {
		t.Errorf("after seeking %+v", m)
	}
	if f := r.follow; f == nil || f.From != m.Origin+m.End {
		t.Errorf("the next song is not planned to the new end: %+v", f)
	}
	if r.chosen != 2 {
		t.Errorf("seeking does not choose: %d", r.chosen)
	}
}

func TestLeaderSeekAtMeetsTheSpunSong(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(5 * time.Second)
	// A member spun the song: at plan time `when` it was at 1:00, and it
	// plays on from there at its own speed.
	when := r.now - int64(200*time.Millisecond)
	r.cmd(netapi.Command{Op: "seekAt", Ms: 60000, At: when})
	m := r.main
	if m.Origin != when-int64(time.Minute) {
		t.Errorf("the new stretch has its song at 1:00 at %d, want %d", m.Origin+int64(time.Minute), when)
	}
	if m.From <= r.now || m.FadeIn != int64(audio.FadeSeek) {
		t.Errorf("after seekAt %+v", m)
	}
	if r.chosen != 2 {
		t.Errorf("seekAt chooses like a seek: %d", r.chosen)
	}
}

func TestLeaderEditsReplan(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.cmd(netapi.Command{Op: "pause"})
	r.cmd(netapi.Command{Op: "insertNext", Keys: []db.Key{key(7)}})
	if r.follow == nil || r.follow.track != 7 {
		t.Errorf("follow %+v, want the song put next", r.follow)
	}
	if r.chosen != 1 {
		t.Error("an edit chose the virtual player")
	}
	if err := r.Do(netapi.Command{Op: "move", Rev: r.rev - 1, I: 0, To: 1}); !errors.Is(err, errStale) {
		t.Errorf("an old revision was taken: %v", err)
	}
}

func TestLeaderRefusesStations(t *testing.T) {
	r := newLeaderRig(t, 1)
	r.lib.(*fakeLib).station = 4
	if err := r.Do(netapi.Command{Op: "append", Keys: []db.Key{key(4)}}); !errors.Is(err, errStation) {
		t.Errorf("a station went on the Walze: %v", err)
	}
	if err := r.Do(netapi.Command{Op: "playNow", Key: key(4)}); !errors.Is(err, errStation) {
		t.Errorf("a station played: %v", err)
	}
}

func TestLeaderWaitsForBounds(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.lib = &fakeLib{unmeasured: map[int64]bool{2: true}}
	r.cmd(netapi.Command{Op: "pause"})
	// Song 2 is measured in the background; then it is planned.
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		f := r.follow
		r.mu.Unlock()
		if f != nil {
			if f.track != 2 || f.Start == 0 {
				t.Errorf("follow %+v", f)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("song 2 was never planned")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitFor waits for what a goroutine of the leader does, looking under its
// lock.
func (r *leaderRig) waitFor(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		done := ok()
		r.mu.Unlock()
		if done {
			return
		}
	}
	r.t.Fatalf("timed out: %s", what)
}

// The party plays a song of a player that restarts (26.12.2026). The leader,
// a phone, never measured it. It pauses when the owner goes, and going on
// must work at once: the measuring failed then, the leader took the song for
// one that cannot play, and an hour's mix was over. Tapped on again it began
// at its start, without a length.
func TestLeaderGoesOnAfterTheOwnerRestarted(t *testing.T) {
	r := newLeaderRig(t, 5)
	var down atomic.Bool
	lib := &fakeLib{unmeasured: map[int64]bool{5: true}, src: map[int64]string{5: "pc"}}
	lib.noMeasure = func(id int64) error {
		if down.Load() {
			return &url.Error{Op: "Head", URL: "http://pc/api/file", Err: errors.New("connection refused")}
		}
		return nil
	}
	r.lib, r.again = lib, time.Millisecond
	down.Store(true)
	r.do(func() error {
		r.w.JumpTo(0)
		r.paused, r.pausedAt = true, 27*time.Minute
		lib.MarkUnreliable(5)
		return nil
	})
	r.cmd(netapi.Command{Op: "pause"}) // go on
	time.Sleep(3 * time.Millisecond)   // a try or two fail
	r.mu.Lock()
	m := r.main
	if m == nil || m.track != 5 || time.Duration(m.From-m.Origin) != 27*time.Minute {
		t.Errorf("main %+v, want song 5 going on at 27 min", m)
	}
	if lib.Unreliable(5) {
		t.Error("the mark stayed on the owner, and would keep the song from being measured")
	}
	r.mu.Unlock()
	down.Store(false)
	r.waitFor("the song is measured after all", func() bool { return r.main != nil && r.main.End != 0 })
}

// A song that cannot be decoded is still passed over, on whomever's player.
func TestLeaderPassesOverABrokenSong(t *testing.T) {
	r := newLeaderRig(t, 5, 1)
	r.lib = &fakeLib{unmeasured: map[int64]bool{5: true}, noMeasure: func(int64) error { return errors.New("not a song") }}
	r.again = time.Millisecond
	r.cmd(netapi.Command{Op: "pause"})
	r.waitFor("song 1 plays instead", func() bool { return r.main != nil && r.main.track == 1 })
}

// A new leader keeps the length the one before had measured: its own library
// may not know it.
func TestLeaderTakesTheLengthOver(t *testing.T) {
	r := newLeaderRig(t, 5)
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(30 * time.Second)
	n := newLeaderRig(t)
	n.lib = &fakeLib{unmeasured: map[int64]bool{5: true}, noMeasure: func(int64) error { return errors.New("not now") }}
	n.now = r.now
	n.restoreState(r.State("party"), func(t int64) int64 { return t })
	n.cmd(netapi.Command{Op: "seek", Ms: 60000})
	if m := n.main; m == nil || m.End != int64(testBounds.End) {
		t.Errorf("main %+v, want its end known", m)
	}
	if now := n.State("party").Now; now == nil || now.Length != testBounds.Duration.Milliseconds() {
		t.Errorf("now %+v, want its length", now)
	}
}

// The leader before had not measured the song yet, the library here knows it:
// the stretch taken over gets its end, and the next song follows.
func TestLeaderKnowsTheEndTheOneBeforeDidNot(t *testing.T) {
	r := newLeaderRig(t, 5, 1)
	r.lib = &fakeLib{unmeasured: map[int64]bool{5: true}, noMeasure: func(int64) error { return source.ErrUnreliable }}
	r.cmd(netapi.Command{Op: "pause"})
	n := newLeaderRig(t)
	n.now = r.now
	n.restoreState(r.State("party"), func(t int64) int64 { return t })
	if m := n.main; m == nil || m.End != int64(testBounds.End) {
		t.Fatalf("main %+v, want its end from the library here", m)
	}
	if f := n.follow; f == nil || f.track != 1 || f.From != n.main.Origin+n.main.End {
		t.Errorf("follow %+v, want song 1 where song 5 ends", f)
	}
}

func TestLeaderTakesOver(t *testing.T) {
	r := newLeaderRig(t, 1, 2, 3)
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(30 * time.Second)
	st := r.State("party")
	// The next leader's clock is 5 s behind this one's.
	n := newLeaderRig(t)
	n.restoreState(st, func(t int64) int64 { return t - int64(5*time.Second) })
	if n.main == nil || n.main.ID != r.main.ID || n.main.Origin != r.main.Origin-int64(5*time.Second) {
		t.Fatalf("main %+v, want %+v 5 s earlier", n.main, r.main)
	}
	if n.follow == nil || n.follow.ID != r.follow.ID || n.w.Current() != 0 || n.w.Len() != 3 || n.term != 1 {
		t.Errorf("follow %+v, current %d of %d, term %d", n.follow, n.w.Current(), n.w.Len(), n.term)
	}
	// And from the database: paused where it was.
	d := newLeaderRig(t)
	d.restoreSaved(toSaved(st, r.now))
	if !d.paused || d.pausedAt != pos(r.main, r.now) || d.w.Current() != 0 {
		t.Errorf("restored paused %v at %v, want %v", d.paused, d.pausedAt, pos(r.main, r.now))
	}
}

func TestLeaderTestClick(t *testing.T) {
	r := newLeaderRig(t, 1)
	r.cmd(netapi.Command{Op: "pause"})
	r.cmd(netapi.Command{Op: "test", On: true})
	if r.test == nil || !r.test.Click || !r.paused || r.main != nil {
		t.Fatalf("test %+v paused %v", r.test, r.paused)
	}
	if !r.State("x").Virtual.Sounding {
		t.Error("the click is not sounding")
	}
	c := r.test
	r.cmd(netapi.Command{Op: "test", On: false})
	if r.test != nil || c.Until == 0 {
		t.Error("the click did not stop")
	}
}

// A guest's songs 2 and 3 are on a phone. Song 2 is chosen while song 1
// plays; the phone leaves: song 1 comes back where it was, fading in, and
// song 3, from the same phone, is passed over.
func TestLeaderGoesBackWhenOwnerIsGone(t *testing.T) {
	r := newLeaderRig(t, 1, 2, 3)
	lib := r.lib.(*fakeLib)
	lib.src = map[int64]string{2: "phone", 3: "phone"}
	r.cmd(netapi.Command{Op: "pause"}) // play
	r.advance(20 * time.Second)
	one := r.main
	r.cmd(netapi.Command{Op: "jumpTo", Rev: r.rev, I: 1})
	back := pos(one, r.now+int64(leadLoad))
	r.advance(5 * time.Second)
	lib.gone = map[int64]bool{2: true, 3: true}
	r.advance(time.Second)
	m := r.main
	if m == nil || m.track != 1 || r.w.Current() != 0 {
		t.Fatalf("main %+v current %d, want song 1 back", m, r.w.Current())
	}
	if time.Duration(m.From-m.Origin) != back || m.FadeIn != int64(audio.FadeResume) {
		t.Errorf("song 1 back at %v fading %v, want %v fading %v", time.Duration(m.From-m.Origin),
			time.Duration(m.FadeIn), back, audio.FadeResume)
	}
	if r.follow != nil {
		t.Errorf("follow %+v, want nothing: songs 2 and 3 are on the phone", r.follow)
	}
	if r.chosen != 2 {
		t.Errorf("chosen %d, want 2: going back is no choice", r.chosen)
	}
}

// A member starving on a spontaneous song brings back the one it
// interrupted; a report about a stretch no longer heard changes nothing.
func TestLeaderStarvingSpontaneousSong(t *testing.T) {
	r := newLeaderRig(t, 1, 2)
	r.lib.(*fakeLib).src = map[int64]string{5: "phone"}
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(20 * time.Second)
	r.cmd(netapi.Command{Op: "playNow", Key: key(5)})
	held := r.held.pos
	r.advance(10 * time.Second)
	spont := r.main
	r.cmd(netapi.Command{Op: "starving", Seg: spont.ID})
	m := r.main
	if m == nil || m.track != 1 || r.w.SpontActive() || time.Duration(m.From-m.Origin) != held {
		t.Fatalf("main %+v spont %v, want song 1 back at %v", m, r.w.SpontActive(), held)
	}
	if spont.Until == 0 {
		t.Error("the starving song was not cut")
	}
	r.cmd(netapi.Command{Op: "starving", Seg: spont.ID})
	if r.main != m {
		t.Error("an old report moved the plan")
	}
	// The phone's song is passed over from now on.
	r.cmd(netapi.Command{Op: "insertNext", Keys: []db.Key{key(5)}})
	if f := r.follow; f == nil || f.track != 2 {
		t.Errorf("follow %+v, want song 2, not the phone's", f)
	}
}

// With nothing heard before it, the song starving pauses where it is.
func TestLeaderStarvingPauses(t *testing.T) {
	r := newLeaderRig(t, 5, 1)
	r.lib.(*fakeLib).src = map[int64]string{5: "phone"}
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(30 * time.Second)
	m := r.main
	r.cmd(netapi.Command{Op: "starving", Seg: m.ID})
	if !r.paused || r.main != nil || m.Until == 0 || r.w.Current() != 0 {
		t.Errorf("paused %v main %+v current %d, want song 5 paused", r.paused, r.main, r.w.Current())
	}
}

// A song of a source marked as failing is passed over by the Walze, but
// tapped on it plays, and the mark is gone.
func TestLeaderTappedSongTriesAMarkedSource(t *testing.T) {
	r := newLeaderRig(t, 1, 5, 6)
	lib := r.lib.(*fakeLib)
	lib.src = map[int64]string{5: "phone", 6: "phone"}
	lib.MarkUnreliable(5)
	r.cmd(netapi.Command{Op: "pause"}) // play
	if f := r.follow; f != nil {
		t.Fatalf("follow %+v, want nothing: songs 5 and 6 are on the marked phone", f)
	}
	r.cmd(netapi.Command{Op: "jumpTo", Rev: r.rev, I: 2})
	if m := r.main; m == nil || m.track != 6 {
		t.Fatalf("main %+v, want song 6, tapped on", m)
	}
	if lib.Unreliable(5) {
		t.Error("the mark stayed on the phone")
	}
	lib.MarkUnreliable(5)
	r.cmd(netapi.Command{Op: "playNow", Key: key(5)})
	if m := r.main; m == nil || m.track != 5 || lib.Unreliable(5) {
		t.Errorf("main %+v, marked %v; want song 5 played now, unmarked", m, lib.Unreliable(5))
	}
}

// One member starving alone (a PC joining mid-song, its first read slow)
// does not stop the others; half of those playing do.
func TestLeaderOneStarvingMemberPlaysOn(t *testing.T) {
	r := newLeaderRig(t, 5, 1)
	r.lib.(*fakeLib).src = map[int64]string{5: "phone"}
	r.sounding = func() int { return 5 }
	r.cmd(netapi.Command{Op: "pause"})
	r.advance(30 * time.Second)
	m := r.main
	r.cmd(netapi.Command{Op: "starving", Seg: m.ID, From: "blue"})
	r.cmd(netapi.Command{Op: "starving", Seg: m.ID, From: "blue"})
	if r.paused || r.main != m {
		t.Fatalf("paused %v main %+v: one member of five stopped the song", r.paused, r.main)
	}
	r.cmd(netapi.Command{Op: "starving", Seg: m.ID, From: "rgb"})
	if r.paused {
		t.Fatal("two of five paused")
	}
	r.cmd(netapi.Command{Op: "starving", Seg: m.ID, From: "purple"})
	if !r.paused {
		t.Errorf("three of five starve, main %+v; want paused", r.main)
	}
}

// Songs removed from the library leave the Walze, also when their ids have
// gone to other songs already; the song heard plays on under its own title.
func TestLeaderForgetsRemovedSongs(t *testing.T) {
	r := newLeaderRig(t, 1, 2, 3, 4)
	r.cmd(netapi.Command{Op: "pause"}) // play
	r.State("x")                       // every song was looked at
	lib := r.lib.(*fakeLib)
	lib.removed = map[int64]bool{1: true, 2: true}
	lib.renamed = map[int64]bool{3: true}
	lib.removals++
	r.advance(time.Second)
	st := r.State("x")
	if len(st.Rows) != 2 || st.Rows[0].Title != "song 1" || st.Rows[1].Title != "song 4" {
		t.Fatalf("rows %+v, want the song heard and song 4", st.Rows)
	}
	if r.follow == nil || r.follow.track != 4 {
		t.Errorf("follow %+v, want song 4", r.follow)
	}
}
