package audio

import (
	"time"

	"github.com/gopxl/beep/v2"

	"multiplayer/internal/stream"
)

// SampleRate is what the output runs at. Songs at any other rate are
// resampled on the way.
const SampleRate beep.SampleRate = 44100

// resampleQuality 3 is plenty for music and cheap enough for a Pi 3.
const resampleQuality = 3

// Song is one song, open and ready to play. Its playable range is the
// audible part - the silence at either end is not played.
//
// A Song belongs to the Engine once handed to it; everything below runs under
// the engine's lock.
type Song struct {
	ID   int64
	name string
	dec  beep.StreamSeekCloser
	src  *stream.Stream // what dec reads the file from
	rate beep.SampleRate

	start, end int // in the song's own samples
	// Measured says whether end is where the music ends, or only the end of
	// the file because the song has not been analysed yet.
	Measured bool

	out beep.Streamer // the playable range, at SampleRate
	// rs is the resampler of a song played on a lane, whose speed is
	// adjusted to keep it on its plan (lane.go).
	rs *beep.Resampler

	// live is set for a radio station (live.go), which has neither dec nor
	// src: it never ends, and it cannot seek.
	live *live
}

// Live says whether the song is a radio station.
func (s *Song) Live() bool { return s.live != nil }

// Load opens a song for playing. Its file is read as it plays, a stretch
// ahead (see package stream). With known bounds it starts at the music and stops
// where the music stops. Without them it still skips the silence at the
// start, which is quick to find, and plays to the end of the file until
// UpdateEnd says otherwise.
func Load(id int64, name string, open Opener, b *Bounds) (*Song, error) {
	src, err := stream.Open(open)
	if err != nil {
		return nil, err
	}
	s, err := openSong(id, name, src, b)
	if err != nil {
		src.Close()
		return nil, err
	}
	return s, nil
}

func openSong(id int64, name string, src *stream.Stream, b *Bounds) (*Song, error) {
	dec, format, err := decode(name, src)
	if err != nil {
		return nil, err
	}
	src.ReadAhead(format.SampleRate.D(dec.Len()))
	s := &Song{ID: id, name: name, dec: dec, src: src, rate: format.SampleRate, end: dec.Len()}
	if b != nil {
		s.start = s.rate.N(b.Start)
		s.end = min(dec.Len(), s.rate.N(b.End))
		s.Measured = true
	} else if s.start, err = findStart(dec, s.rate); err != nil {
		dec.Close()
		return nil, err
	}
	if s.start >= s.end {
		s.start = 0
	}
	if err := s.seek(s.start); err != nil {
		dec.Close()
		return nil, err
	}
	return s, nil
}

func (s *Song) seek(p int) error {
	if s.live != nil {
		return nil // the radio plays what it plays now
	}
	p = max(0, min(p, s.dec.Len()-1))
	if err := s.dec.Seek(p); err != nil {
		return err
	}
	// A fresh resampler, since the old one still holds samples from before
	// the jump.
	var st beep.Streamer = bounded{s}
	if s.rate != SampleRate {
		st = beep.Resample(resampleQuality, s.rate, SampleRate, st)
	}
	s.out = st
	s.rs = nil
	return nil
}

// fill reads as much as fits, and says how much that was. Less than asked
// means the song is over.
func (s *Song) fill(buf [][2]float64) int {
	if s.live != nil {
		s.live.read(buf)
		return len(buf) // silence where nothing came: the radio never ends
	}
	n, _ := fillBlock(s.out, buf)
	return n
}

// Position is how far the song has played; for the radio, how long it has
// been listened to.
func (s *Song) Position() time.Duration {
	if s.live != nil {
		return s.live.position()
	}
	return s.rate.D(s.dec.Position())
}

// Length is 0 for the radio.
func (s *Song) Length() time.Duration {
	if s.live != nil {
		return 0
	}
	return s.rate.D(s.dec.Len())
}

// End is where playing stops: the end of the music, or of the file.
func (s *Song) End() time.Duration { return s.rate.D(s.end) }

// SeekTo puts a song not yet handed to the engine at a position.
func (s *Song) SeekTo(d time.Duration) error { return s.seek(s.rate.N(d)) }

// Starving says whether the song's source has stopped keeping up with
// playing it (stream.Starving): the player should switch to another song
// while what was read ahead lasts. A station never is: it plays silence
// where nothing came.
func (s *Song) Starving() bool { return s.src != nil && s.src.Starving() }

// failed says whether the song stopped short because its source did not
// deliver.
func (s *Song) failed() bool { return s.src != nil && s.src.Failed() }

// owned is called when the engine takes the song: from now on its reads
// run on the audio goroutine, under the engine's lock, and must not wait
// long (stream.AudioPatience).
func (s *Song) owned() {
	if s != nil && s.src != nil {
		s.src.SetPatience(stream.AudioPatience)
	}
}

// Close closes a song that was never handed to the engine.
func (s *Song) Close() { s.close() }

func (s *Song) close() {
	if s.live != nil {
		s.live.close()
		return
	}
	if s.dec != nil {
		s.dec.Close()
	}
	if s.src != nil {
		s.src.Close()
	}
}

// ahead decodes the next d of the song and hands it back as a song of its
// own, of samples at the output rate: what fades out under the song after
// a jump.
func (s *Song) ahead(d time.Duration) *Song {
	buf := make([][2]float64, SampleRate.N(d))
	n := s.fill(buf)
	return &Song{ID: s.ID, name: s.name, rate: SampleRate, out: &samples{buf[:n]}}
}

// samples plays out a block of samples held in memory.
type samples struct{ buf [][2]float64 }

func (p *samples) Stream(out [][2]float64) (int, bool) {
	if len(p.buf) == 0 {
		return 0, false
	}
	n := copy(out, p.buf)
	p.buf = p.buf[n:]
	return n, true
}

func (p *samples) Err() error { return nil }

// bounded stops a decoder at the song's end rather than the file's.
//
// It also fills every buffer it is asked for, short only at that end: a
// decoder may hand back less than asked where its stream's block ends
// (the WAV decoder does), and beep's Resampler takes any short answer for
// the end of the song. A 22.05 kHz file and every song of a virtual player
// (always resampled) stopped at the first block boundary.
type bounded struct{ s *Song }

func (b bounded) Stream(buf [][2]float64) (int, bool) {
	left := b.s.end - b.s.dec.Position()
	if left <= 0 {
		return 0, false
	}
	if len(buf) > left {
		buf = buf[:left]
	}
	return fillBlock(b.s.dec, buf)
}

func (b bounded) Err() error { return b.s.dec.Err() }
