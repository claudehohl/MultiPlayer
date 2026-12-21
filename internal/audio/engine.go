package audio

import (
	"math"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
)

// Fade lengths.
const (
	FadeSwitch = 500 * time.Millisecond // the old song, while the new one already plays
	FadeResume = 4 * time.Second        // bringing back an interrupted song
	FadePause  = 150 * time.Millisecond // pause and play, just enough not to click
	FadeSeek   = 100 * time.Millisecond // a jump within a song, crossfaded
)

// volumeGlide is how long the volume takes to follow the slider. Without it,
// a finger dragging the slider would be heard as crackle.
const volumeGlide = 30 * time.Millisecond

// Mode says what happens to the song that is playing when another starts.
type Mode int

const (
	// Replace fades it out, and any interrupted song with it.
	Replace Mode = iota
	// Interrupt fades it out and holds it where it went quiet. It comes back,
	// fading in, once the new song is over.
	Interrupt
)

// EventKind is a change the engine made on its own, because a song ended.
type EventKind int

func (k EventKind) String() string {
	return [...]string{"advanced", "resumed", "ended", "starved"}[k]
}

const (
	// Advanced: the song ended and the preloaded next one took over, with
	// no gap.
	Advanced EventKind = iota
	// Resumed: an interrupting song ended and the interrupted one is back.
	Resumed
	// Ended: the song ended and nothing was there to follow it.
	Ended
	// Starved: the song stopped short because its source did not deliver
	// (a phone leaving the WLAN). Nothing follows by itself - the player
	// decides where to go back to; an interrupted or next song stays.
	Starved
)

type Event struct {
	Kind  EventKind
	Ended int64 // the song that finished
	Now   int64 // the song playing now, 0 after Ended
}

// Status is a snapshot of what is playing.
type Status struct {
	Current     int64 // 0 when nothing is
	Interrupted int64
	Next        int64
	Position    time.Duration
	Length      time.Duration
	Paused      bool

	// Live is set when the current song is a radio station. Position is then
	// how long it has been listened to, Length is 0, and the rest says how
	// the station is received.
	Live         bool
	Buffered     time.Duration // decoded ahead
	BufferTarget time.Duration // what is kept ahead when all is well
	Buffering    bool          // waiting for enough to play, silent meanwhile
	StreamTitle  string        // what the station says it plays, "" when it does not
	StreamErr    string        // why the station cannot be reached, "" while it can
}

// Engine is the one streamer the speaker plays. It never runs dry: without a
// song it plays silence, so the output stays open and a song can start at any
// sample.
//
// Several songs can sound at once. A new song starts at full volume the
// moment it is handed over, and the one it replaces fades out underneath it -
// a crossfade, so a tap is answered at once.
//
// Everything that has to be gapless happens inside Stream, on the audio
// goroutine: a song running out is replaced by the preloaded next one in the
// same buffer. Anything slower - reading, decoding, the database - happens
// outside and hands its result in.
type Engine struct {
	mu  sync.Mutex
	cur *voice
	// interrupted is the song a spontaneous one took over from. It fades out
	// like any replaced song, then stands still where it went quiet until it
	// is brought back.
	interrupted *voice
	// outgoing are songs fading out for good.
	outgoing []*voice
	// resumePaused is set when the interrupted song was paused: after the
	// spontaneous song it comes back paused, rather than fading in.
	resumePaused bool
	next         *Song
	paused       bool
	events       chan Event

	vol, volNow float64
	scratch     [][2]float64

	// spin is the speed asked for while the next button is held, 0 for
	// none; spinNow the speed heard, gliding towards it (spin.go).
	spin, spinNow float64

	// The lane: songs played to a plan shared with other players (lane.go).
	clock       sampleClock
	outLatency  int64 // ns from handing a sample out to hearing it
	lane        *laneState
	laneOut     []*voice // stretches of the lane fading out
	laneBuf     [][2]float64
	laneGainOut float64 // the lane's volume, kept for what fades out after it
	// laneStarved are stretches whose song stopped short because its
	// source failed, until LaneStarving hands them on.
	laneStarved []int64
}

// voice is a song with its volume.
type voice struct {
	song   *Song
	gain   float64 // 0..1, the fade's progress
	target float64
	step   float64 // per sample
}

// fadeTo starts a fade. d is the time a full fade takes; one that starts
// halfway takes half of it.
func (v *voice) fadeTo(target float64, d time.Duration) {
	v.target = target
	n := SampleRate.N(d)
	if n < 1 {
		v.gain, v.step = target, 1
		return
	}
	v.step = 1 / float64(n)
}

// silent says the voice has faded out completely.
func (v *voice) silent() bool { return v.gain == 0 && v.target == 0 }

// untilSilent is how many samples a fade out still needs. Reading any more
// would move a held song on while nobody can hear it.
func (v *voice) untilSilent() int {
	if v.target != 0 || v.step <= 0 {
		return math.MaxInt
	}
	return int(math.Ceil(v.gain / v.step))
}

// apply the fade to samples just read. Squaring the linear ramp makes it
// sound even: a linear amplitude ramp seems to drop off at the end.
func (v *voice) apply(buf [][2]float64) {
	for i := range buf {
		if v.gain < v.target {
			v.gain = min(v.target, v.gain+v.step)
		} else if v.gain > v.target {
			v.gain = max(v.target, v.gain-v.step)
		}
		if v.gain == 1 {
			continue
		}
		a := v.gain * v.gain
		buf[i][0] *= a
		buf[i][1] *= a
	}
}

func NewEngine() *Engine {
	return &Engine{events: make(chan Event, 64), vol: 1, volNow: 1, spinNow: 1}
}

// Events delivers what the engine did on its own.
func (e *Engine) Events() <-chan Event { return e.events }

func (e *Engine) emit(ev Event) {
	select {
	case e.events <- ev:
	default: // nobody listening; the status still tells the truth
	}
}

// chunk is how much of the current song is decoded between looks at its end:
// small enough that the next song follows within the same buffer.
const chunk = 256

// Stream implements beep.Streamer.
func (e *Engine) Stream(out [][2]float64) (int, bool) {
	now := Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	heard := e.clock.tick(now, len(out), e.outLatency)
	e.fillCurrent(out)

	for i := 0; i < len(e.outgoing); {
		v := e.outgoing[i]
		if ended := e.mix(v, out); ended || v.silent() {
			v.song.close()
			e.outgoing = append(e.outgoing[:i], e.outgoing[i+1:]...)
			continue
		}
		i++
	}
	if v := e.interrupted; v != nil && !v.silent() {
		if e.mix(v, out) {
			// It ran out while fading. There is nothing left to come back to;
			// the player moves on once the spontaneous song is over.
			v.song.close()
			e.interrupted = nil
		}
	}
	e.applyVolume(out)
	e.streamLane(out, heard)
	return len(out), true
}

func (e *Engine) Err() error { return nil }

// fillCurrent writes the current song into out, moving on to what follows it
// wherever it ends.
func (e *Engine) fillCurrent(out [][2]float64) {
	i := 0
	for i < len(out) {
		c := e.cur
		if c == nil || c.silent() {
			clear(out[i:])
			return
		}
		want := min(chunk, len(out)-i)
		if e.lane == nil && c.song.live == nil && e.spinning() {
			// Held next button: spin.go. Once the speed is back at 1 the
			// resampler stays, at ratio 1.
			c.song.spinOn()
			c.song.setSpeed(e.spinTick(want))
		}
		n := c.song.fill(out[i : i+want])
		c.apply(out[i : i+n])
		i += n
		if n < want {
			e.finished()
		}
	}
}

// mix adds a fading song to out. It reports whether the song ran out.
func (e *Engine) mix(v *voice, out [][2]float64) (ended bool) {
	want := min(len(out), v.untilSilent())
	if cap(e.scratch) < want {
		e.scratch = make([][2]float64, want)
	}
	buf := e.scratch[:want]
	n := v.song.fill(buf)
	v.apply(buf[:n])
	for i := range buf[:n] {
		out[i][0] += buf[i][0]
		out[i][1] += buf[i][1]
	}
	return n < want
}

func (e *Engine) applyVolume(out [][2]float64) {
	step := 1 / float64(SampleRate.N(volumeGlide))
	for i := range out {
		if e.volNow < e.vol {
			e.volNow = min(e.vol, e.volNow+step)
		} else if e.volNow > e.vol {
			e.volNow = max(e.vol, e.volNow-step)
		}
		if e.volNow == 1 {
			continue
		}
		a := e.volNow * e.volNow
		out[i][0] *= a
		out[i][1] *= a
	}
}

// finished handles a song that ran out by itself.
func (e *Engine) finished() {
	old := e.cur
	old.song.close()
	e.cur = nil
	switch {
	case old.song.failed():
		e.emit(Event{Kind: Starved, Ended: old.song.ID})
	case e.interrupted != nil:
		e.cur, e.interrupted = e.interrupted, nil
		e.bringBack()
		e.emit(Event{Kind: Resumed, Ended: old.song.ID, Now: e.cur.song.ID})
	case e.next != nil:
		e.cur = &voice{song: e.next, gain: 1, target: 1}
		e.next = nil
		e.emit(Event{Kind: Advanced, Ended: old.song.ID, Now: e.cur.song.ID})
	default:
		e.emit(Event{Kind: Ended, Ended: old.song.ID})
	}
}

// fadeAway lets a song fade out for good. One that is silent already - paused,
// or held - is simply dropped.
func (e *Engine) fadeAway(v *voice) {
	if v == nil {
		return
	}
	if v.silent() {
		v.song.close()
		return
	}
	v.fadeTo(0, FadeSwitch)
	e.outgoing = append(e.outgoing, v)
}

// Play starts a song at once. What was playing fades out underneath it.
func (e *Engine) Play(s *Song, mode Mode) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case mode == Interrupt && e.interrupted == nil:
		// The first interruption keeps the song, to come back to.
		e.interrupted = e.cur
		e.resumePaused = e.paused && e.cur != nil
		if e.interrupted != nil {
			e.interrupted.fadeTo(0, FadeSwitch)
		}
	case mode == Interrupt:
		// Interrupting the interruption: the first one is still what comes
		// back afterwards.
		e.fadeAway(e.cur)
	default:
		e.fadeAway(e.cur)
		e.fadeAway(e.interrupted)
		e.interrupted, e.resumePaused = nil, false
	}
	s.owned()
	e.cur = &voice{song: s, gain: 1, target: 1}
	e.paused = false
}

// Return plays a song that was heard before, fading in over
// FadeResume like a song coming back after a spontaneous one: how the
// player goes back when the song it switched to cannot be read on. The
// caller puts it where it was (Song.SeekTo) before: a jump reads, which
// must not happen under the lock. What plays now fades out underneath, and
// so does any interrupted song.
func (e *Engine) Return(s *Song) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fadeAway(e.cur)
	e.fadeAway(e.interrupted)
	e.interrupted, e.resumePaused = nil, false
	s.owned()
	e.cur = &voice{song: s}
	e.cur.fadeTo(1, FadeResume)
	e.paused = false
}

// Resume ends an interrupting song early and brings back the one it
// interrupted.
func (e *Engine) Resume() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fadeAway(e.cur)
	e.cur = nil
	if e.interrupted != nil {
		e.cur, e.interrupted = e.interrupted, nil
		e.bringBack()
		return
	}
	e.paused = false
}

// bringBack continues the song that was interrupted, now e.cur: from wherever
// its fade out got to, which is silence unless the spontaneous song was very
// short. One that was paused before stays paused, where it stood. Under lock.
func (e *Engine) bringBack() {
	if e.resumePaused {
		e.resumePaused = false
		e.cur.fadeTo(0, FadePause)
		e.paused = true
		return
	}
	e.cur.fadeTo(1, FadeResume)
	e.paused = false
}

// Stop fades out and ends everything.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fadeAway(e.cur)
	e.fadeAway(e.interrupted)
	e.cur, e.interrupted, e.resumePaused = nil, nil, false
	if e.next != nil {
		e.next.close()
		e.next = nil
	}
	e.paused = false
}

// Cue makes a song current without playing it: paused, at a position. It is
// how the song that was playing before a restart comes back.
func (e *Engine) Cue(s *Song, at time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, v := range append(e.outgoing, e.cur, e.interrupted) {
		if v != nil {
			v.song.close()
		}
	}
	e.outgoing, e.interrupted, e.resumePaused = nil, nil, false
	if at > 0 {
		s.seek(s.rate.N(at))
	}
	s.owned()
	e.cur = &voice{song: s}
	e.paused = true
}

// TakeNext hands back the preloaded next song if it is the one asked for, so
// the next button can play it without loading it again.
func (e *Engine) TakeNext(id int64) *Song {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.next == nil || e.next.ID != id {
		return nil
	}
	s := e.next
	e.next = nil
	return s
}

// Restart goes back to where the current song's music begins.
func (e *Engine) Restart() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur != nil && e.cur.song.live == nil {
		e.cur.song.seek(e.cur.song.start)
	}
}

// SetPaused pauses or continues the current song.
func (e *Engine) SetPaused(paused bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil {
		return
	}
	e.paused = paused
	if paused {
		e.cur.fadeTo(0, FadePause)
	} else {
		e.cur.fadeTo(1, FadePause)
	}
}

// Unpause continues a paused song, fading in over d, and says whether there
// was one: how the player's own song comes back after a virtual player had
// the speakers.
func (e *Engine) Unpause(d time.Duration) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil || !e.paused {
		return false
	}
	e.paused = false
	e.cur.fadeTo(1, d)
	return true
}

// FadeAll fades out everything that can be heard, as pause does, and says
// whether anything could. It is how the player goes quiet before it quits.
func (e *Engine) FadeAll() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	audible := false
	for _, v := range append([]*voice{e.cur, e.interrupted}, e.outgoing...) {
		if v != nil && !v.silent() {
			audible = true
			v.fadeTo(0, FadePause)
		}
	}
	e.paused = e.cur != nil
	if e.lane != nil {
		audible = true
		e.dropLane(FadePause)
	}
	return audible
}

// SetVolume sets the output volume, 0 to 1. It is heard with the next buffer
// the sound card asks for.
func (e *Engine) SetVolume(v float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vol = max(0, min(1, v))
}

func (e *Engine) Volume() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.vol
}

// Seek moves within the current song. The playable range still applies: a
// jump into the cut-off silence at the end ends the song.
func (e *Engine) Seek(d time.Duration) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil || e.cur.song.live != nil {
		return nil // the radio cannot jump
	}
	s := e.cur.song
	if e.cur.gain < 1 || e.cur.target < 1 {
		// Paused, or fading: nobody hears the jump.
		return s.seek(s.rate.N(d))
	}
	// A jump in the wave clicks, and a decoder starting anew - an MP3 one
	// most of all - has a few rough milliseconds of its own. So what would
	// have played next is decoded ahead and fades out, while the song fades
	// in at its new place: a crossfade within the song.
	old := &voice{song: s.ahead(FadeSeek), gain: 1, target: 1}
	if err := s.seek(s.rate.N(d)); err != nil {
		old.song.close()
		return err
	}
	old.fadeTo(0, FadeSeek)
	e.outgoing = append(e.outgoing, old)
	e.cur.gain = 0
	e.cur.fadeTo(1, FadeSeek)
	return nil
}

// SetNext hands over the song to follow the current one. nil withdraws it.
func (e *Engine) SetNext(s *Song) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.next != nil && e.next != s {
		e.next.close()
	}
	s.owned()
	e.next = s
}

// UpdateEnd moves a song's end to where its music ends, once measured. The
// song may be playing already - that is the case it exists for.
func (e *Engine) UpdateEnd(id int64, end time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range []*Song{songOf(e.cur), songOf(e.interrupted), e.next} {
		if s != nil && s.ID == id && s.live == nil {
			s.end = min(s.dec.Len(), s.rate.N(end))
			s.Measured = true
		}
	}
}

// Starving lists the songs heard or held whose source has stopped keeping
// up (Song.Starving): the current one, and the interrupted one while it
// can be heard. Asked every second or so by the player.
func (e *Engine) Starving() []int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []int64
	// Spun, a song is read ten times as fast as it is played, and what was
	// read ahead runs down: that is the spinning, not a failing source.
	if e.cur != nil && e.cur.song.Starving() && !e.spinning() {
		out = append(out, e.cur.song.ID)
	}
	if v := e.interrupted; v != nil && !v.silent() && v.song.Starving() {
		out = append(out, v.song.ID)
	}
	return out
}

func songOf(v *voice) *Song {
	if v == nil {
		return nil
	}
	return v.song
}

func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	var st Status
	if e.cur != nil {
		st.Current = e.cur.song.ID
		if l := e.cur.song.live; l != nil {
			l.status(&st)
		} else {
			st.Position = e.cur.song.Position()
			st.Length = e.cur.song.Length()
		}
	}
	if e.interrupted != nil {
		st.Interrupted = e.interrupted.song.ID
	}
	if e.next != nil {
		st.Next = e.next.ID
	}
	st.Paused = e.paused
	return st
}

var _ beep.Streamer = (*Engine)(nil)
