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
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/queue"
	"multiplayer/internal/scan"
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

type priorSong struct {
	row   int
	track int64
	pos   time.Duration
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

// OpenFile plays a file from outside the library at once, like a song double
// tapped in it: what plays comes back afterwards, what was paused comes back
// paused, and with nothing current nothing follows it.
func (p *Player) OpenFile(path string) {
	t := openedTrack(path)
	// The song that was current before a restart must be back first, or
	// it would find this one playing and give up its place.
	<-p.restored
	defer p.chose()
	p.do(func() {
		id := p.addOpened(t)
		p.log.Info("playing an opened file", "path", path)
		if !p.w.HasCurrent() {
			p.lone = id
		}
		mode := audio.Replace
		if p.w.StartSpont(id) {
			mode = audio.Interrupt
		}
		p.start(id, mode)
		p.saveSoon()
	})
	if p.OnOpen != nil {
		p.OnOpen()
	}
}

// AppendFiles puts files from outside the library - dropped on the window -
// at the end of the Walze. A folder brings the songs in it and below it, in
// the order of their paths. Like an opened file, they are not kept over a
// restart. It reports how many songs it added.
func (p *Player) AppendFiles(paths []string) int {
	var files []string
	for _, path := range paths {
		files = append(files, playableUnder(path)...)
	}
	if len(files) == 0 {
		return 0
	}
	// Reading the tags of a whole album off a slow disk takes a moment, so
	// several files are read at once - a few, not all: a big folder would
	// otherwise open thousands of files together. Each lands in its own
	// slot, so the order stays.
	tracks := make([]db.Track, len(files))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, f := range files {
		slots <- struct{}{}
		wg.Go(func() {
			tracks[i] = openedTrack(f)
			<-slots
		})
	}
	wg.Wait()
	<-p.restored
	p.do(func() {
		ids := make([]int64, len(tracks))
		for i, t := range tracks {
			ids[i] = p.addOpened(t)
		}
		p.log.Info("appending dropped files", "songs", len(ids))
		p.lone = 0 // there is something to follow it now
		p.w.Append(ids)
		p.afterEdit()
	})
	return len(files)
}

// playableUnder lists the playable files at path: the file itself, or every
// one in a folder and its subfolders, sorted.
func playableUnder(path string) []string {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if !fi.IsDir() {
		if audio.Supported(path) {
			return []string{path}
		}
		return nil
	}
	var out []string
	filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") && audio.Supported(p) {
			out = append(out, p)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// openedTrack describes a file from outside the library, by its tags where
// it has them.
func openedTrack(path string) db.Track {
	t := db.Track{Path: path, Filename: filepath.Base(path)}
	if f, err := os.Open(path); err == nil {
		scan.ReadTags(f, &t)
		f.Close()
	}
	return t
}

// addOpened gives a file from outside the library its id - a negative one,
// never stored. Under lock.
func (p *Player) addOpened(t db.Track) int64 {
	p.lastOpened--
	t.ID = p.lastOpened
	p.opened[t.ID] = t.Path
	p.cache[t.ID] = t
	return t.ID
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

// ---- loading -----------------------------------------------------------------

// remember caches a song that is not on the Walze yet. Under lock.
func (p *Player) remember(id int64) {
	if _, ok := p.cache[id]; ok {
		return
	}
	if t, err := p.db.Track(id); err == nil {
		p.cache[id] = t
	}
}

// start plays a song as soon as it is open. The song playing until then
// keeps playing while the new one loads - a few milliseconds from a local
// disk - and fades out under it once it starts. Under lock.
func (p *Player) start(id int64, mode audio.Mode) {
	p.log.Debug("starting song", "track", id, "interrupt", mode == audio.Interrupt)
	p.playGen++
	gen := p.playGen
	anyway := p.tapped == id
	p.tapped = 0
	stop(&p.endStop)

	if mode == audio.Replace {
		if s := p.eng.TakeNext(id); s != nil {
			p.nextID = 0
			p.eng.Play(s, mode)
			p.afterStart(s, nil)
			return
		}
	}
	go func() {
		s, open, err := p.load(context.Background(), id, false, anyway)
		p.mu.Lock()
		switch {
		case gen != p.playGen:
			// Something else was asked for meanwhile. The song is closed: its
			// stream would keep the file, a share's connection and what it
			// read ahead for good.
			if err == nil {
				s.Close()
			}
		case err != nil:
			p.failed(id, mode, err)
		default:
			p.fails = 0
			p.eng.Play(s, mode)
			p.afterStart(s, open)
		}
		p.mu.Unlock()
		p.notify()
	}()
}

// afterStart measures a song's end if nobody has yet, and preloads the song
// after it. Under lock.
func (p *Player) afterStart(s *audio.Song, open audio.Opener) {
	if !s.Measured && open != nil {
		stop(&p.endStop)
		ctx, cancel := context.WithCancel(context.Background())
		p.endStop = cancel
		go p.measureEnd(ctx, s.ID, open)
	}
	p.preloadNext()
	p.saveSoon()
}

// failed deals with a song that could not be loaded: a file gone missing, a
// share that is off. Standing still would leave the kitchen silent, so the
// player carries on with what comes next. Under lock.
//
// Once every song on the Walze has failed in a row - the share is off, most
// likely - it stops instead of going round forever.
func (p *Player) failed(id int64, mode audio.Mode, err error) {
	p.log.Warn("cannot play song", "track", id, "error", err)
	p.fails++
	switch {
	case mode == audio.Interrupt:
		// The engine never got the song, so what was playing still is.
		// Only the Walze has to forget it.
		i := p.w.Spont()
		p.w.EndSpont()
		p.w.Remove(i)
	case p.fails < p.w.Len() && p.w.Advance():
		p.start(p.w.CurrentTrack(), audio.Replace)
	default:
		p.fails = 0
		p.eng.Stop()
	}
}

func (p *Player) cue(id int64, at time.Duration) {
	s, open, err := p.load(context.Background(), id, false, false)
	if err != nil {
		p.log.Warn("cannot restore the current song", "error", err)
		return
	}
	p.mu.Lock()
	if p.w.CurrentTrack() == id && p.eng.Status().Current == 0 {
		p.eng.Cue(s, at)
		p.afterStart(s, open)
	} else {
		s.Close() // another song was chosen while this one loaded
	}
	p.mu.Unlock()
	p.notify()
}

// preloadNext loads the song that follows the current one, measures its
// silence and hands it to the engine, which then switches to it without a
// gap. Under lock.
func (p *Player) preloadNext() {
	i := p.w.NextIndex()
	var id int64
	if i >= 0 && p.w.CurrentTrack() != p.lone {
		id = p.w.Track(i)
	}
	if t, ok := p.cache[id]; ok && source.IsStream(t.Path) {
		// A station is not opened ahead: it would hold a connection for
		// nothing, and it connects quickly enough when its turn comes.
		id = 0
	}
	if id == p.nextID {
		return
	}
	p.nextGen++
	gen := p.nextGen
	p.nextID = id
	p.eng.SetNext(nil)
	stop(&p.nextStop)
	if id == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.nextStop = cancel
	go func() {
		s, _, err := p.load(ctx, id, true, false)
		p.mu.Lock()
		defer p.mu.Unlock()
		if gen != p.nextGen || ctx.Err() != nil {
			if err == nil {
				s.Close() // no longer the song to follow
			}
			return
		}
		if err != nil {
			// Not fatal: when the time comes, the song is tried once more,
			// and skipped if it still fails.
			p.log.Warn("cannot preload next song", "track", id, "error", err)
			p.nextID = 0
			return
		}
		p.eng.SetNext(s)
	}()
}

// forgetNext says that no song is preloaded or being preloaded any more: the
// engine took it, or the song before it ended first. A load still running
// must not hand its song over later: when that song was the last one on the
// Walze, and playing by then, it was left in the engine as the song to
// follow itself, and began a second time. Under lock.
func (p *Player) forgetNext() {
	p.nextGen++
	p.nextID = 0
	stop(&p.nextStop)
}

// load opens a song, which then reads its file as it plays. With measure set, a song that has never been
// measured is measured first - for the song after the current one, where
// there is time for that.
//
// With anyway set, a source marked as failing is tried all the same: the
// song was tapped on.
func (p *Player) load(ctx context.Context, id int64, measure, anyway bool) (*audio.Song, audio.Opener, error) {
	t, err := p.track(id)
	if err != nil {
		return nil, nil, err
	}
	if source.IsStream(t.Path) {
		// A radio station: nothing to open or measure yet, it connects
		// when it is first played.
		return audio.LoadLive(id, t.Title, t.Path), nil, nil
	}
	open, err := p.opener(t)
	if anyway && errors.Is(err, source.ErrUnreliable) {
		if open, err = p.fileOpener(t); err == nil {
			source.ForgetUnreliable(p.sourceKey(t))
		}
	}
	if err != nil {
		return nil, nil, err
	}
	var b *audio.Bounds
	if t.Bounds != nil {
		b = &audio.Bounds{Duration: t.Bounds.Duration, Start: t.Bounds.Start, End: t.Bounds.End}
	} else if measure {
		m, err := p.measure(ctx, id, t.Filename, open)
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err == nil {
			b = &m
		}
	}
	s, err := audio.Load(id, t.Filename, open, b)
	return s, open, err
}

func (p *Player) measure(ctx context.Context, id int64, name string, open audio.Opener) (audio.Bounds, error) {
	started := time.Now()
	b, err := audio.AnalyzeContext(ctx, name, open)
	if ctx.Err() != nil {
		p.log.Debug("song measurement given up", "track", id)
		return b, ctx.Err()
	}
	if err != nil {
		p.log.Warn("cannot measure song", "track", id, "error", err)
		return b, err
	}
	p.log.Debug("song measured", "track", id, "start", b.Start, "end", b.End, "length", b.Duration, "took", time.Since(started))
	if id < 0 {
		return b, nil // an opened file: not in the database
	}
	p.writing.Lock()
	defer p.writing.Unlock()
	if p.closed {
		return b, nil
	}
	if err := p.db.SetBounds(id, db.Bounds{Duration: b.Duration, Start: b.Start, End: b.End}); err != nil {
		p.log.Warn("cannot store song bounds", "track", id, "error", err)
	}
	return b, nil
}

// measureEnd finds where the music of a song already playing ends, and tells
// the engine while there is still time to stop there.
func (p *Player) measureEnd(ctx context.Context, id int64, open audio.Opener) {
	name := ""
	if t, err := p.track(id); err == nil {
		name = t.Filename
	}
	b, err := p.measure(ctx, id, name, open)
	if err != nil {
		return
	}
	p.eng.UpdateEnd(id, b.End)
}

// stop cancels an analysis, if one runs, and forgets it.
func stop(cancel *context.CancelFunc) {
	if *cancel != nil {
		(*cancel)()
		*cancel = nil
	}
}

// track looks a song up: an opened file in memory, anything else in the
// database.
func (p *Player) track(id int64) (db.Track, error) {
	if id < 0 {
		p.mu.Lock()
		defer p.mu.Unlock()
		if t, ok := p.cache[id]; ok {
			return t, nil
		}
		return db.Track{}, os.ErrNotExist
	}
	return p.db.Track(id)
}

// opener is how a song's file is read: straight from its source, a stretch
// ahead of playing (see audio.Opener). A file opened from outside the library
// is read from where it lies.
func (p *Player) opener(t db.Track) (audio.Opener, error) {
	if key := p.sourceKey(t); key != "" && source.Unreliable(key) {
		return nil, source.ErrUnreliable
	}
	return p.fileOpener(t)
}

// fileOpener is opener without asking whether the source is marked.
func (p *Player) fileOpener(t db.Track) (audio.Opener, error) {
	if t.ID < 0 {
		return func() (io.ReadSeekCloser, error) { return os.Open(t.Path) }, nil
	}
	fs, err := p.fsFor(t.SourceID)
	if err != nil {
		return nil, err
	}
	return func() (io.ReadSeekCloser, error) { return fs.Open(t.Path) }, nil
}

// OpenSong opens a song's file from its source, for another player that
// plays it (package netapi). It shares the player's connections to shares.
//
// A source marked as failing here (source.MarkUnreliable) is served all the
// same: the mark says this player should not play from it for a while,
// not that nobody may. As a virtual player's leader, the owner marked its
// own share when a member starved, and then refused that song to every
// member - and to every other player - for 2 minutes (14.12.2026). Whoever
// asks decides for itself whether the song can keep up.
func (p *Player) OpenSong(t db.Track) (io.ReadSeekCloser, error) {
	open, err := p.fileOpener(t)
	if err != nil {
		return nil, err
	}
	return open()
}

func (p *Player) fsFor(id int64) (source.FS, error) {
	p.fsMu.Lock()
	defer p.fsMu.Unlock()
	if fs, ok := p.fs[id]; ok {
		return fs, nil
	}
	src, err := p.db.Source(id)
	if err != nil {
		return nil, errors.New("the song's source is gone")
	}
	loc, err := source.Parse(src.URL)
	if err != nil {
		return nil, err
	}
	fs, err := source.Open(loc, source.Credentials{User: src.User, Password: src.Password})
	if err != nil {
		return nil, err
	}
	p.fs[id] = fs
	return fs, nil
}

// SourceRemoved forgets a source's connection and its songs.
func (p *Player) SourceRemoved(id int64) {
	p.fsMu.Lock()
	if fs, ok := p.fs[id]; ok {
		fs.Close()
		delete(p.fs, id)
	}
	p.fsMu.Unlock()
	p.Reload()
}

// Reload drops songs from the Walze that are no longer in the library - a
// rescan or a removed source took them.
func (p *Player) Reload() {
	p.do(func() {
		got, err := p.db.Tracks(p.w.Tracks())
		if err != nil {
			return
		}
		for i := p.w.Len() - 1; i >= 0; i-- {
			if _, ok := got[p.w.Track(i)]; !ok {
				p.w.Remove(i)
			}
		}
		// Only what is still on the Walze stays remembered, and the files
		// opened from outside. The ids of songs that left the library go to
		// new ones, which would be shown with the old one's title.
		on := map[int64]bool{}
		for _, id := range p.w.Tracks() {
			on[id] = true
		}
		maps.DeleteFunc(p.cache, func(id int64, _ db.Track) bool { return id > 0 && !on[id] })
		for id, t := range got {
			p.cache[id] = t
		}
		p.afterEdit()
	})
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

// ---- keeping it ------------------------------------------------------------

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

// ---- a source that cannot keep up ----------------------------------------------

// A song is read from its source as it plays, 30 s ahead. When the source
// slows down or goes away - a guest's phone leaving the house, the usual
// case - that stretch shrinks, and the stream says so long before it runs
// out (stream.Starving). The player then goes back to the song that played
// before this one was chosen, where it was, or pauses if none did, and
// leaves the source alone for a while (source.MarkUnreliable): its other
// songs on the Walze are skipped, as songs that cannot be read are.
// Without this, the engine waited for the missing blocks on the audio
// goroutine, the output stuttered, and the song finally ended in the middle.

// starveCheck is how often the songs heard are asked whether their source
// keeps up.
const starveCheck = time.Second

func (p *Player) watchStarving(ctx context.Context) {
	t := time.NewTicker(starveCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, id := range p.eng.Starving() {
			p.do(func() { p.fallBack(id, false) })
		}
	}
}

// notePrior keeps the song heard now as the one to go back to, before
// another is chosen in its place. Under lock.
func (p *Player) notePrior() {
	p.prior = nil
	st := p.eng.Status()
	i := p.w.Playing()
	if st.Current == 0 || st.Paused || i < 0 || p.w.Track(i) != st.Current {
		return
	}
	pr := &priorSong{row: i, track: st.Current, pos: st.Position}
	if st.Live {
		pr.pos = 0
	}
	p.prior = pr
}

// priorRow is the row of the song to go back to, -1 for none: the Walze
// may have changed since, and a song of a source that failed too is no
// way back. Under lock.
func (p *Player) priorRow() int {
	pr := p.prior
	if pr == nil {
		return -1
	}
	if t, err := p.trackLocked(pr.track); err == nil {
		if key := p.sourceKey(t); key != "" && source.Unreliable(key) {
			return -1
		}
	}
	best := -1
	for i := range p.w.Len() {
		if p.w.Track(i) == pr.track && (best < 0 || abs(i-pr.row) < abs(best-pr.row)) {
			best = i
		}
	}
	return best
}

func abs(n int) int { return max(n, -n) }

// fallBack leaves a song whose source cannot keep up. starved says it has
// stopped already (audio.Starved), with nothing in the engine in its place.
// Under lock.
func (p *Player) fallBack(id int64, starved bool) {
	t, err := p.trackLocked(id)
	key := ""
	if err == nil {
		key = p.sourceKey(t)
	}
	i := p.w.Playing()
	heard := i >= 0 && p.w.Track(i) == id
	if key == "" {
		// A local file does not starve; one that stopped short anyway (a
		// disk failing) ends like any song that is over.
		if starved && heard {
			p.prior = nil
			p.forgetNext()
			if p.w.Advance() {
				p.start(p.w.CurrentTrack(), audio.Replace)
			}
			p.saveSoon()
		}
		return
	}
	source.MarkUnreliable(key)
	if !heard {
		return // an interrupted song fading, or one the Walze left already
	}
	defer p.saveSoon()
	switch r := p.priorRow(); {
	case p.w.SpontActive():
		p.log.Warn("the song's source cannot keep up; back to the interrupted song", "track", id, "source", key)
		p.w.EndSpont()
		p.eng.Resume()
	case r >= 0:
		p.log.Warn("the song's source cannot keep up; back to the song before", "track", id, "source", key,
			"back", p.prior.track, "at", p.prior.pos)
		p.w.JumpTo(r)
		p.returnTo(p.prior.track, p.prior.pos)
	case starved:
		// Nothing is loaded any more; play tries the song again, and skips
		// it while its source is marked.
		p.log.Warn("the song's source failed; nothing to go back to", "track", id, "source", key)
		p.forgetNext()
	default:
		p.log.Warn("the song's source cannot keep up; pausing", "track", id, "source", key)
		p.eng.SetPaused(true)
	}
	p.prior = nil
}

// returnTo plays a song again from at, fading in, as fallBack goes back to
// it. Under lock; the song loads outside it, while the one being left plays
// on from what it has.
func (p *Player) returnTo(id int64, at time.Duration) {
	p.playGen++
	gen := p.playGen
	stop(&p.endStop)
	go func() {
		s, open, err := p.load(context.Background(), id, false, false)
		if err == nil && at > 0 {
			if err = s.SeekTo(at); err != nil {
				s.Close()
			}
		}
		p.mu.Lock()
		switch {
		case gen != p.playGen:
			if err == nil {
				s.Close()
			}
		case err != nil:
			p.failed(id, audio.Replace, err)
		default:
			p.fails = 0
			p.eng.Return(s)
			p.afterStart(s, open)
		}
		p.mu.Unlock()
		p.notify()
	}()
}

// sourceKey names a song's source for source.MarkUnreliable: another
// player by its instance id, a share by its source id, "" for what cannot
// starve (a local file, a station, a file opened from outside).
func (p *Player) sourceKey(t db.Track) string {
	if t.ID < 0 {
		return ""
	}
	src, err := p.db.Source(t.SourceID)
	if err != nil {
		return ""
	}
	if inst, ok := db.PeerOf(src.URL); ok {
		return "peer:" + inst
	}
	if source.IsStream(src.URL) {
		return ""
	}
	if loc, err := source.Parse(src.URL); err != nil || loc.Scheme != "smb" {
		return ""
	}
	return "src:" + strconv.FormatInt(t.SourceID, 10)
}

// MarkUnreliable marks the source of a song as failing (fallBack does it
// for the player's own songs; a virtual player's leader for its plan).
func (p *Player) MarkUnreliable(id int64) {
	if t, err := p.track(id); err == nil {
		source.MarkUnreliable(p.sourceKey(t))
	}
}

// ForgetUnreliable takes the mark off a song's source: it was tapped on.
func (p *Player) ForgetUnreliable(id int64) {
	if t, err := p.track(id); err == nil {
		source.ForgetUnreliable(p.sourceKey(t))
	}
}

// Unreliable says whether a song's source is marked as failing.
func (p *Player) Unreliable(id int64) bool {
	t, err := p.track(id)
	if err != nil {
		return false
	}
	key := p.sourceKey(t)
	return key != "" && source.Unreliable(key)
}

// trackLocked is track for a caller holding the lock.
func (p *Player) trackLocked(id int64) (db.Track, error) {
	if t, ok := p.cache[id]; ok {
		return t, nil
	}
	return p.db.Track(id)
}
