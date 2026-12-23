package player

import (
	"context"
	"strconv"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/source"
)

type priorSong struct {
	row   int
	track int64
	pos   time.Duration
}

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
