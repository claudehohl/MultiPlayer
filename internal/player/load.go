package player

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/source"
)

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
		if p.setNext(ctx, id, gen, s, err) {
			// Its waveform too, while there is time: made once the song
			// plays, the Playing tab would show the plain bar until then.
			p.Wave(ctx, id)
		}
	}()
}

// setNext hands the song preloaded to the engine, and says whether it did.
func (p *Player) setNext(ctx context.Context, id int64, gen int, s *audio.Song, err error) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if gen != p.nextGen || ctx.Err() != nil {
		if err == nil {
			s.Close() // no longer the song to follow
		}
		return false
	}
	if err != nil {
		// Not fatal: when the time comes, the song is tried once more,
		// and skipped if it still fails.
		p.log.Warn("cannot preload next song", "track", id, "error", err)
		p.nextID = 0
		return false
	}
	p.eng.SetNext(s)
	return true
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

// trackLocked is track for a caller holding the lock.
func (p *Player) trackLocked(id int64) (db.Track, error) {
	if t, ok := p.cache[id]; ok {
		return t, nil
	}
	return p.db.Track(id)
}
