package player

import (
	"context"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/source"
)

// Wave is the waveform of a song (audio.Wave), for the Playing tab's bar. It
// is made the first time somebody wants it and then kept in the database.
//
// Another player's song is analysed by that player and only the result
// comes over the network: every player at home shows the same song, and
// each reading the whole file would send it over the WLAN once more.
//
// It may take a minute; a cancelled ctx ends it. nil without an error is a
// song that has none: a station.
func (p *Player) Wave(ctx context.Context, id int64) ([]byte, error) {
	t, err := p.track(id)
	if err != nil {
		return nil, err
	}
	if source.IsStream(t.Path) {
		return nil, nil
	}
	if points := p.KnownWave(id); points != nil {
		return points, nil
	}
	owner := ""
	if id > 0 {
		src, err := p.db.Source(t.SourceID)
		if err != nil {
			return nil, err
		}
		owner, _ = db.PeerOf(src.URL)
	}
	var points []byte
	if owner != "" {
		points, err = source.PeerWave(ctx, owner, t.Path)
		if err == nil {
			p.keepWave(t, points)
		}
	} else {
		points, err = p.makeWave(ctx, t)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		p.log.Info("no waveform", "track", id, "error", err)
		return nil, err
	}
	return points, nil
}

// KnownWave is the waveform in the database, nil if there is none. Unlike
// Wave it is quick.
func (p *Player) KnownWave(id int64) []byte {
	if id < 0 {
		return nil // an opened file: not in the database
	}
	points, err := p.db.Wave(id)
	if err != nil {
		p.log.Warn("cannot read a waveform", "track", id, "error", err)
	}
	return points
}

// makeWave analyses a song of this player's own, one at a time: the panel, a
// phone steering it and the song to follow may all ask at once, and a Pi 3
// has no cores to spare for that.
func (p *Player) makeWave(ctx context.Context, t db.Track) ([]byte, error) {
	select {
	case p.waving <- struct{}{}:
		defer func() { <-p.waving }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Whoever had the turn before may have made this very one.
	if points := p.KnownWave(t.ID); points != nil {
		return points, nil
	}
	open, err := p.fileOpener(t)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	points, err := audio.Wave(ctx, t.Filename, open)
	if err == nil {
		p.log.Debug("waveform made", "track", t.ID, "took", time.Since(started))
		if t.ID > 0 {
			p.keepWave(t, points) // before the next one's turn, which looks for it
		}
	}
	return points, err
}

func (p *Player) keepWave(t db.Track, points []byte) {
	p.writing.Lock()
	defer p.writing.Unlock()
	if p.closed {
		return
	}
	if err := p.db.SetWave(t, points); err != nil {
		p.log.Warn("cannot store a waveform", "track", t.ID, "error", err)
	}
}
