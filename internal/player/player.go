// Package player runs the Abspielwalze: it decides what plays, opens songs
// ahead of time and keeps the Walze in the database.
//
// The audio engine only knows songs that are open and ready; the Walze only
// knows track ids. The player sits between them. Everything slow - reading a
// file, measuring its silence - runs on its own goroutine, and the result is
// only used if nothing newer was asked for in the meantime.
package player

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/queue"
	"multiplayer/internal/source"
)

// restartAfter is how far into a song the back button goes to its start
// rather than to the song before.
const restartAfter = 3 * time.Second

// defaultVolume leaves room upwards on the first start.
const defaultVolume = 0.8

type Player struct {
	db  *db.DB
	eng *audio.Engine
	log *slog.Logger

	// OnOpen is called when a file from outside the library starts playing.
	OnOpen func()

	// spinMu guards spinOff, which ends spinning if no Spin renews it
	// (Spin).
	spinMu  sync.Mutex
	spinOff *time.Timer

	// onChosen is called after a press that chooses the player's own
	// Walze to be heard (OnChosen).
	onChosen atomic.Pointer[func()]

	// listeners are called after anything the interface shows has changed
	// (Listen).
	lmu       sync.Mutex
	listeners []func()

	mu sync.Mutex
	// rev counts the changes made under the lock. A row number on the Walze
	// is only good for the rev it was read at: another player steering this
	// one sends the rev with a row it moves, and is turned away if the
	// Walze changed meanwhile (package netapi).
	rev   int64
	w     *queue.Walze
	cache map[int64]db.Track
	// playGen and nextGen number the latest request to load the song to play
	// and the one to follow it. A load that finishes finds out from them
	// whether it is still wanted.
	playGen, nextGen int
	// endStop and nextStop cancel the silence analysis of the song playing
	// and of the one preloaded. Skipping quickly through a long Walze used
	// to leave a full decode running for every song passed, all cores busy
	// and the sound stuttering; now only the current and the next song are
	// ever analysed.
	endStop, nextStop context.CancelFunc
	nextID            int64 // the song being preloaded or preloaded, 0 for none
	fails             int   // songs that failed to load in a row
	save              *time.Timer
	// writing is held by every write to the database that may come late
	// (Save, a measured song's bounds); closed says Close has run and the
	// database is about to go. See Close.
	writing sync.Mutex
	closed  bool

	// opened are songs opened from outside the library ("Open with" on the
	// desktop), by their ids. Those are negative and live only in memory:
	// such a file is in no source, so it is not in the database either.
	opened     map[int64]string
	lastOpened int64
	// lone is an opened song that plays with nothing to come back to. When
	// it ends the Walze stops, whatever repeat says: nothing played before
	// it, so nothing is to play after it.
	lone int64
	// restored is closed once the song that was current before a restart is
	// back in the engine.
	restored chan struct{}

	fsMu sync.Mutex
	fs   map[int64]source.FS

	// prior is the song that was heard when another one was chosen in its
	// place, and where: if the new one's source cannot keep up (a guest's
	// phone leaving the house), the player goes back to it (fallBack). nil
	// when nothing played then, or once a song ended by itself.
	prior *priorSong
	// tapped is the song PlayNow or JumpTo starts: it is loaded even from a
	// source marked as failing (load's anyway). start takes it.
	tapped int64
}

// New restores the Walze from the database. The song that was current is
// loaded and waits, paused, where it was left.
func New(ctx context.Context, d *db.DB, eng *audio.Engine, log *slog.Logger) *Player {
	p := &Player{db: d, eng: eng, log: log, cache: map[int64]db.Track{}, fs: map[int64]source.FS{},
		opened: map[int64]string{}, restored: make(chan struct{})}

	ids, err := d.Walze()
	if err != nil {
		log.Warn("cannot restore the Walze", "error", err)
	}
	cur, _ := strconv.Atoi(d.Setting("current", "-1"))
	pos, _ := strconv.Atoi(d.Setting("position_ms", "0"))
	p.w = queue.New(ids, cur, d.Setting("repeat", "0") == "1")
	p.fill()
	if v, err := strconv.ParseFloat(d.Setting("volume", ""), 64); err == nil {
		eng.SetVolume(v)
	} else {
		eng.SetVolume(defaultVolume)
	}

	if p.w.HasCurrent() {
		go func() {
			p.cue(p.w.CurrentTrack(), time.Duration(pos)*time.Millisecond)
			close(p.restored)
		}()
	} else {
		close(p.restored)
	}
	go p.events(ctx)
	go p.keepPosition(ctx)
	go p.watchStarving(ctx)
	return p
}

// Listen calls f after anything the interface shows has changed: the
// Walze, the song, pause, the volume. It is called from any goroutine and
// without the player's lock held, so it must not block.
func (p *Player) Listen(f func()) {
	p.lmu.Lock()
	p.listeners = append(p.listeners, f)
	p.lmu.Unlock()
}

func (p *Player) notify() {
	p.lmu.Lock()
	ls := p.listeners
	p.lmu.Unlock()
	for _, f := range ls {
		f()
	}
}

// OnChosen calls f, from a goroutine of its own, after every press that
// chooses this player's own Walze to be heard: play, a song tapped, a jump,
// next, previous, seeking. Package virtual: the speakers play what was
// chosen last, the own Walze or a virtual player (docs/architecture.md).
func (p *Player) OnChosen(f func()) { p.onChosen.Store(&f) }

func (p *Player) chose() {
	if f := p.onChosen.Load(); f != nil {
		go (*f)()
	}
}

// do runs a change under the lock, then tells the interface.
func (p *Player) do(f func()) {
	p.mu.Lock()
	p.rev++
	f()
	p.mu.Unlock()
	p.notify()
}

// fill looks up the songs on the Walze that are not cached yet. Under lock.
func (p *Player) fill() {
	var missing []int64
	for _, id := range p.w.Tracks() {
		if _, ok := p.cache[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return
	}
	got, err := p.db.Tracks(missing)
	if err != nil {
		p.log.Warn("cannot look up songs", "error", err)
		return
	}
	for id, t := range got {
		p.cache[id] = t
	}
}

// ---- what the interface reads ------------------------------------------------

type Row struct {
	Track db.Track
	Kind  queue.Kind
}

type View struct {
	Rows    []Row
	Playing int // index of the song heard, -1 for none
	Repeat  bool
	Rev     int64 // see Player.rev
}

func (p *Player) View() View {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := View{Rows: make([]Row, p.w.Len()), Playing: p.w.Playing(), Repeat: p.w.Repeat(), Rev: p.rev}
	for i := range v.Rows {
		id := p.w.Track(i)
		t, ok := p.cache[id]
		if !ok {
			t = db.Track{ID: id, Filename: "?"}
		}
		v.Rows[i] = Row{Track: t, Kind: p.w.Kind(i)}
	}
	return v
}

// NowPlaying is the song the Playing tab shows, with the engine's position.
// ok is false when nothing is playing or cued.
func (p *Player) NowPlaying() (db.Track, audio.Status, bool) {
	st := p.eng.Status()
	if st.Current == 0 {
		return db.Track{}, st, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remember(st.Current)
	t, ok := p.cache[st.Current]
	if st.Live {
		// A station's song is the station: its name is the title. What it
		// plays now is in st.StreamTitle, for the Playing tab to show.
		t.Album = ""
	}
	return t, st, ok
}

// ---- what the interface asks for ---------------------------------------------

// PlayNow plays a song from the library at once. If a song is current it is
// interrupted, and comes back once this one is over.
func (p *Player) PlayNow(id int64) {
	defer p.chose()
	p.do(func() {
		p.remember(id)
		mode := audio.Replace
		if p.w.StartSpont(id) {
			mode = audio.Interrupt
		} else {
			p.prior = nil // nothing was current, so nothing was heard
		}
		p.tapped = id
		p.start(id, mode)
		p.saveSoon()
	})
}

// JumpTo plays the song at a row of the Walze.
func (p *Player) JumpTo(i int) {
	defer p.chose()
	p.do(func() {
		if i < 0 || i >= p.w.Len() {
			return
		}
		switch {
		case i == p.w.Spont():
			return
		case i == p.w.Current() && p.w.SpontActive():
			// Back to the song that was interrupted, as if the spontaneous
			// one had ended.
			p.w.EndSpont()
			p.eng.Resume()
		case i == p.w.Current() && p.eng.Status().Current != 0:
			p.eng.SetPaused(false)
		default:
			p.notePrior()
			p.w.JumpTo(i)
			p.tapped = p.w.CurrentTrack()
			p.start(p.w.CurrentTrack(), audio.Replace)
		}
		p.saveSoon()
	})
}

// TogglePause is the play/pause button.
func (p *Player) TogglePause() {
	plays := false
	defer func() {
		if plays {
			p.chose()
		}
	}()
	p.do(func() {
		st := p.eng.Status()
		if st.Current != 0 {
			p.eng.SetPaused(!st.Paused)
			plays = st.Paused
			return
		}
		plays = true
		p.prior = nil
		// Nothing loaded: the Walze ran out, or never started.
		if !p.w.HasCurrent() {
			if p.w.Len() == 0 {
				return
			}
			p.w.JumpTo(0)
		}
		p.start(p.w.CurrentTrack(), audio.Replace)
		p.saveSoon()
	})
}

// Next ends the song. A spontaneous song hands back to the one it
// interrupted.
func (p *Player) Next() {
	defer p.chose()
	p.do(func() {
		if p.w.SpontActive() {
			p.w.EndSpont()
			p.eng.Resume()
		} else if p.notePrior(); p.w.Advance() {
			p.start(p.w.CurrentTrack(), audio.Replace)
		} else {
			p.eng.Stop()
		}
		p.saveSoon()
	})
}

// Prev goes to the start of the song, or to the song before when already
// there.
func (p *Player) Prev() {
	defer p.chose()
	p.do(func() {
		st := p.eng.Status()
		if st.Live {
			// The radio has no start to go back to: the song before it, if
			// there is one.
			if p.w.SpontActive() {
				return
			}
			before := p.w.Current()
			if p.w.Back(); p.w.Current() == before {
				return
			}
			p.start(p.w.CurrentTrack(), audio.Replace)
			p.saveSoon()
			return
		}
		if st.Current != 0 && (st.Position > restartAfter || p.w.SpontActive()) {
			p.eng.Restart()
			return
		}
		p.notePrior()
		before := p.w.Current()
		p.w.Back()
		if p.w.Current() == before && st.Current != 0 {
			p.eng.Restart()
			return
		}
		if p.w.HasCurrent() {
			p.start(p.w.CurrentTrack(), audio.Replace)
		}
		p.saveSoon()
	})
}

// spinExpiry is how long a speed asked for by Spin lasts without being
// asked for again. The button holding it renews it every 300 ms; a phone
// steering this player that loses the network mid-spin must not leave it
// at 10x for good.
const spinExpiry = time.Second

// Spin plays the song faster while the next button is held: speed 1 to
// audio.SpinMax, 0 to let go (audio/spin.go). On a virtual player's lane
// only this player spins; LaneSpot then says where to tell the leader.
// Not a press that chooses: nothing changes on the Walze.
func (p *Player) Spin(speed float64) {
	p.eng.SetSpin(speed)
	p.spinMu.Lock()
	if p.spinOff != nil {
		p.spinOff.Stop()
		p.spinOff = nil
	}
	if speed > 0 {
		p.spinOff = time.AfterFunc(spinExpiry, func() {
			p.log.Info("spinning not renewed, back to normal speed")
			p.eng.SetSpin(0)
			p.notify()
		})
	}
	p.spinMu.Unlock()
	p.notify() // the position runs ahead: whoever shows it should look
}

// Spinning says whether the song still plays faster than its own speed.
func (p *Player) Spinning() bool { return p.eng.Spinning() }

// LaneSpot says where the song spun on a virtual player's lane is: its
// position pos at the leader's plan time at.
func (p *Player) LaneSpot() (pos time.Duration, at int64, ok bool) {
	return p.eng.LaneSpot()
}

// Seek jumps within the song playing.
func (p *Player) Seek(d time.Duration) {
	defer p.chose()
	if err := p.eng.Seek(d); err != nil {
		p.log.Warn("seek failed", "error", err)
	}
	p.notify()
}

// SeekBy jumps forwards or backwards from where the song is. Past the end
// the song simply ends and the next one follows, as if it had played out.
func (p *Player) SeekBy(d time.Duration) {
	st := p.eng.Status()
	if st.Current == 0 {
		return
	}
	p.Seek(max(0, st.Position+d))
}

// InsertNext puts songs directly after the current one.
func (p *Player) InsertNext(ids []int64) {
	p.do(func() {
		p.lone = 0
		p.w.InsertNext(ids)
		p.fill()
		p.afterEdit()
	})
}

// Append puts songs at the end of the Walze.
func (p *Player) Append(ids []int64) {
	p.do(func() {
		p.lone = 0
		p.w.Append(ids)
		p.fill()
		p.afterEdit()
	})
}

func (p *Player) Move(from, to int) {
	p.do(func() {
		p.w.Move(from, to)
		p.afterEdit()
	})
}

// Remove takes a row off the Walze. The song playing stays.
func (p *Player) Remove(i int) bool {
	var ok bool
	p.do(func() {
		if ok = p.w.Remove(i); ok {
			p.afterEdit()
		}
	})
	return ok
}

// SetVolume changes the volume at once; it is written to the database a
// second after the finger stops moving.
func (p *Player) SetVolume(v float64) {
	if v == p.eng.Volume() {
		return
	}
	p.eng.SetVolume(v)
	p.mu.Lock()
	p.saveSoon()
	p.mu.Unlock()
	// Another player steering this one shows the volume too.
	p.notify()
}

func (p *Player) Volume() float64 { return p.eng.Volume() }

// ClearPlayed takes the played songs off the Walze.
func (p *Player) ClearPlayed() {
	p.do(func() {
		if p.w.ClearPlayed() > 0 {
			p.afterEdit()
		}
	})
}

func (p *Player) SetRepeat(on bool) {
	p.do(func() {
		p.w.SetRepeat(on)
		p.afterEdit()
	})
}

// afterEdit follows any change to the order: what comes next may be
// different now. Under lock.
func (p *Player) afterEdit() {
	p.preloadNext()
	p.saveSoon()
}

// ---- a virtual player's speakers ---------------------------------------------

// Hold fades the player's own song out as pause does, when a virtual player
// takes the speakers, and says whether it was playing.
func (p *Player) Hold() bool {
	st := p.eng.Status()
	if st.Current == 0 || st.Paused {
		return false
	}
	p.eng.SetPaused(true)
	p.notify()
	return true
}

// Release brings back the song Hold faded out, fading in like a song coming
// back after a spontaneous one.
func (p *Player) Release() {
	if p.eng.Unpause(audio.FadeResume) {
		p.notify()
	}
}

// LoadSong opens a song for a virtual player's plan: the Walze is not
// touched, and the song is the caller's.
func (p *Player) LoadSong(id int64, b *audio.Bounds) (*audio.Song, error) {
	t, err := p.track(id)
	if err != nil {
		return nil, err
	}
	if source.IsStream(t.Path) {
		return nil, errors.New("a radio station cannot play on a virtual player")
	}
	// The leader decides what plays and passes over sources marked as
	// failing; a song it planned anyway was tapped on. A member's own mark
	// (it may own the source and lead) does not overrule that.
	open, err := p.fileOpener(t)
	if err != nil {
		return nil, err
	}
	return audio.Load(id, t.Filename, open, b)
}

// Measure finds where a song's music begins and ends, and keeps it.
func (p *Player) Measure(ctx context.Context, id int64) (audio.Bounds, error) {
	t, err := p.track(id)
	if err != nil {
		return audio.Bounds{}, err
	}
	open, err := p.opener(t)
	if err != nil {
		return audio.Bounds{}, err
	}
	return p.measure(ctx, id, t.Filename, open)
}

// ---- what the engine did -----------------------------------------------------

func (p *Player) events(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-p.eng.Events():
			p.do(func() { p.handle(ev) })
		}
	}
}

// handle keeps the Walze in step with a song change the engine made by
// itself. Under lock.
func (p *Player) handle(ev audio.Event) {
	p.log.Debug("song changed by itself", "kind", ev.Kind, "ended", ev.Ended, "now", ev.Now)
	playing := p.w.Playing()
	if playing < 0 || p.w.Track(playing) != ev.Ended {
		return // the Walze moved on already; this is about an older song
	}
	if ev.Ended == p.lone && ev.Kind != audio.Resumed {
		p.lone = 0
		p.w.Finish()
		p.eng.Stop()
		p.forgetNext()
		p.saveSoon()
		return
	}
	switch ev.Kind {
	case audio.Starved:
		p.fallBack(ev.Ended, true)
		return
	case audio.Resumed:
		p.w.EndSpont()
	case audio.Advanced:
		// Played to its end: there is nothing to go back to now.
		p.prior = nil
		p.forgetNext()
		p.w.Advance()
		if p.w.CurrentTrack() != ev.Now {
			p.start(p.w.CurrentTrack(), audio.Replace)
			return
		}
		p.preloadNext()
	case audio.Ended:
		// Nothing was ready to follow: the Walze is at its end, the next song
		// was still loading, or a spontaneous song found its interrupted one
		// already over.
		p.prior = nil
		p.forgetNext()
		if p.w.Advance() {
			p.start(p.w.CurrentTrack(), audio.Replace)
		}
	}
	p.saveSoon()
}
