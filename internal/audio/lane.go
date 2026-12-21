package audio

import (
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"
)

// A lane plays songs to a plan rather than "now": each stretch of a song is
// given the time at which it is to be heard, on a clock shared with other
// players (package virtual). Several players given the same plan sound
// together, whatever moment their buttons were pressed or their songs
// arrived. The engine's own songs - the player's Walze - play on beside it,
// with their own volume; the player keeps them paused while a lane plays.
//
// The plan's times are turned into samples here, on the audio goroutine:
// the engine knows when the samples it hands out will be heard (sampleClock),
// and the lane maps that local time onto the plan's clock. A song that runs
// a little ahead or behind - the sound card's crystal is not the system
// clock's, nor the other players' - is sped up or slowed down by at most
// maxCorrection, which nobody hears; one that is far off jumps, crossfaded.

// LaneSeg is a stretch of one song on the plan.
type LaneSeg struct {
	ID int64
	// Origin is the plan time at which the song's position 0 would be
	// heard: the song's position at plan time t is t - Origin.
	Origin int64
	// From is when it starts to sound, fading in over FadeIn.
	From   int64
	FadeIn time.Duration
	// Until is when it starts to fade out, over FadeOut; 0 plays it to the
	// end.
	Until   int64
	FadeOut time.Duration
	// End is where the song stops, the end of its music; 0 is the end of
	// the file.
	End time.Duration
	// Song is the song, once loaded. It belongs to the engine from then on.
	Song *Song
}

// stop is the plan time at which the stretch is silent for good, or
// math.MaxInt64 when that is the end of a file not measured yet.
func (s *LaneSeg) stop() int64 {
	t := int64(math.MaxInt64)
	if s.Until != 0 {
		t = s.Until + int64(s.FadeOut)
	}
	if s.End > 0 {
		t = min(t, s.Origin+int64(s.End))
	}
	return t
}

// gainAt is the stretch's fade at plan time t, 0 to 1.
func (s *LaneSeg) gainAt(t float64) float64 {
	g := 1.0
	if s.FadeIn > 0 && t < float64(s.From)+float64(s.FadeIn) {
		g = (t - float64(s.From)) / float64(s.FadeIn)
	}
	if s.Until != 0 && t >= float64(s.Until) {
		if s.FadeOut <= 0 {
			return 0
		}
		g = min(g, 1-(t-float64(s.Until))/float64(s.FadeOut))
	}
	return max(0, min(1, g))
}

// Lane is a plan for the engine to play.
type Lane struct {
	// ID tells one plan from another: a new ID is another plan, the
	// songs of the old one fade out.
	ID   string
	Segs []LaneSeg
	// Gain is the lane's volume, 0 to 1.
	Gain float64
	// ToPlan maps the local clock (Now) onto the plan's.
	ToPlan func(local int64) int64
	// Latency is how late the speakers sound after the sound card: a
	// Bluetooth box. The lane plays that much earlier.
	Latency time.Duration
}

// Limits of the correction.
const (
	// maxCorrection is how much faster or slower a song may play to catch
	// up: 0.2 %, a third of the smallest step a trained ear hears in pitch.
	maxCorrection = 0.002
	// correctOver is the time a small error is meant to be gone in.
	correctOver = 5.0 // seconds
	// jumpOver is the error beyond which the song jumps instead: it would
	// take too long to catch up.
	jumpOver = 30 * time.Millisecond
	// lateJoin is how late after its start a stretch may begin without a
	// fade: a player that joins in the middle fades in, so it does not
	// start with a click.
	lateJoin = 50 * time.Millisecond
)

// laneVoice is a stretch of the plan being played.
type laneVoice struct {
	seg     LaneSeg
	song    *Song
	started bool
	// pos is the song's position of the next sample, in seconds, counted
	// by the samples handed out. The decoder's own position is ahead by
	// what the resampler holds.
	pos   float64
	speed float64
	// join fades in a voice that started late.
	join, joinStep float64
	// err is the last error measured, in seconds: ahead is positive.
	err float64
	// missed is set while the song should sound but has not arrived.
	missed bool
}

type laneState struct {
	id      string
	voices  []*laneVoice
	gain    float64
	gainNow float64
	// enter fades the whole lane in when it takes over the speakers.
	enter, enterStep float64
	toPlan           func(int64) int64
	latency          int64

	// free is the stretch this player spins on its own (spin.go): it plays
	// at the spin's speed, then at its own, deaf to the plan, until the
	// plan cuts it (freeCut) or freeUntil (Now) passes; 0 while spinning.
	// freeSegUntil is its Until when it went free. spotPos (s) and
	// spotAt (plan time) say where its song was last: LaneSpot.
	free         *laneVoice
	freeUntil    int64
	freeSegUntil int64
	spotPos      float64
	spotAt       int64
}

// ---- the sample clock ---------------------------------------------------------

// epoch starts the local clock.
var epoch = time.Now()

var clockFn atomic.Pointer[func() int64]

// Now is the local clock, in nanoseconds: monotonic, unlike the time of
// day, which the system may set. SetClock replaces it - for trying the
// synchronisation on one machine, where every player would otherwise share
// one clock.
func Now() int64 {
	if f := clockFn.Load(); f != nil {
		return (*f)()
	}
	return int64(time.Since(epoch))
}

// SetClock makes f the local clock.
func SetClock(f func() int64) { clockFn.Store(&f) }

// RealNow is the local clock as it really runs, whatever SetClock made of it.
func RealNow() int64 { return int64(time.Since(epoch)) }

// nsPerSample at the output rate.
var nsPerSample = float64(time.Second) / float64(SampleRate)

// sampleClock says when the samples handed out will be heard. The sound
// card asks for a buffer when it has room for one, so the moment it asks,
// minus the samples handed out before, is - give or take when exactly it
// asked - the moment sample 0 was heard, less the output's latency. Kept as
// a running average, that follows the sound card's real speed too.
type sampleClock struct {
	n   int64   // samples handed out so far
	off float64 // local time of sample 0, before latency
	ok  bool
}

// smoothing is how much one buffer moves the average: with a buffer every
// 50-75 ms, an estimate settles over a few seconds.
const smoothing = 0.02

// tick is called with each buffer asked for, and says when its first sample
// will be heard.
func (c *sampleClock) tick(now int64, count int, latency int64) int64 {
	raw := float64(now) - float64(c.n)*nsPerSample
	if !c.ok {
		c.off, c.ok = raw, true
	} else {
		c.off += (raw - c.off) * smoothing
	}
	at := c.off + float64(c.n)*nsPerSample + float64(latency)
	c.n += int64(count)
	return int64(at)
}

// ---- the engine's side --------------------------------------------------------

// SetOutputLatency says how long the output takes from handing out a sample
// to sounding it.
func (e *Engine) SetOutputLatency(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.outLatency = int64(d)
}

// SetLane hands over a plan, or a new version of it. Stretches already
// playing go on where they are; new songs belong to the engine from now on.
// A plan with another ID takes over from the one before, which fades out
// as for pause, and fades in over enter.
func (e *Engine) SetLane(l Lane, enter time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lane != nil && e.lane.id != l.ID {
		e.dropLane(FadePause)
	}
	if e.lane == nil {
		e.lane = &laneState{id: l.ID, gainNow: l.Gain, enter: 1}
		if n := SampleRate.N(enter); n > 0 {
			e.lane.enter, e.lane.enterStep = 0, 1/float64(n)
		}
	}
	ln := e.lane
	ln.gain = max(0, min(1, l.Gain))
	ln.toPlan = l.ToPlan
	ln.latency = int64(l.Latency)
	keep := make([]*laneVoice, 0, len(l.Segs))
	for _, s := range l.Segs {
		i := slices.IndexFunc(ln.voices, func(v *laneVoice) bool { return v.seg.ID == s.ID })
		var v *laneVoice
		if i >= 0 {
			v = ln.voices[i]
			ln.voices = slices.Delete(ln.voices, i, i+1)
		} else {
			v = &laneVoice{speed: 1, join: 1}
		}
		if s.Song != nil {
			if v.song == nil {
				s.Song.owned()
				v.song = s.Song
			} else if v.song != s.Song {
				s.Song.close()
			}
		}
		s.Song = nil
		v.seg = s
		keep = append(keep, v)
	}
	// What the plan dropped fades out, if it is heard.
	for _, v := range ln.voices {
		if v == ln.free {
			ln.free = nil
		}
		e.fadeLaneVoice(v, FadePause)
	}
	slices.SortFunc(keep, func(a, b *laneVoice) int { return int(min(1, max(-1, a.seg.From-b.seg.From))) })
	ln.voices = keep
}

// ClearLane ends the plan: what it plays fades out over fade.
func (e *Engine) ClearLane(fade time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dropLane(fade)
}

// LaneID is the plan playing, "" for none.
func (e *Engine) LaneID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lane == nil {
		return ""
	}
	return e.lane.id
}

// LaneError is how far the stretch heard now is off its plan, positive when
// ahead. ok is false when none is heard.
func (e *Engine) LaneError() (d time.Duration, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lane == nil {
		return 0, false
	}
	for _, v := range e.lane.voices {
		if v.started && v.song != nil {
			return time.Duration(v.err * float64(time.Second)), true
		}
	}
	return 0, false
}

// LaneMissing lists the stretches that should be heard now but have no
// song: still loading, or not to be had here.
func (e *Engine) LaneMissing() []int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lane == nil {
		return nil
	}
	var out []int64
	for _, v := range e.lane.voices {
		if v.missed {
			out = append(out, v.seg.ID)
		}
	}
	return out
}

// LaneStarving lists the stretches whose song's source has stopped keeping
// up (Song.Starving), and those that stopped short for it since the last
// call: a member tells its leader, who plans another song for everyone.
func (e *Engine) LaneStarving() []int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.laneStarved
	e.laneStarved = nil
	if e.lane == nil {
		return out
	}
	for _, v := range e.lane.voices {
		// The free stretch reads ahead of its plan, ten times as fast while
		// spun: its stream running down is the spinning (spin.go).
		if v.started && v.song != nil && v != e.lane.free && v.song.Starving() && !slices.Contains(out, v.seg.ID) {
			out = append(out, v.seg.ID)
		}
	}
	return out
}

// noteStarved keeps a stretch for LaneStarving if its song stopped because
// the source failed. Under lock.
func (e *Engine) noteStarved(v *laneVoice) {
	if v.song.failed() && len(e.laneStarved) < 16 && !slices.Contains(e.laneStarved, v.seg.ID) {
		e.laneStarved = append(e.laneStarved, v.seg.ID)
	}
}

// dropLane fades out the lane playing. Under lock.
func (e *Engine) dropLane(fade time.Duration) {
	if e.lane == nil {
		return
	}
	for _, v := range e.lane.voices {
		e.fadeLaneVoice(v, fade)
	}
	e.lane = nil
}

// fadeLaneVoice lets a stretch fade out for good. Under lock.
func (e *Engine) fadeLaneVoice(v *laneVoice, fade time.Duration) {
	if v.song == nil {
		return
	}
	if !v.started {
		v.song.close()
		return
	}
	f := &voice{song: v.song, gain: 1, target: 1}
	f.fadeTo(0, fade)
	e.laneOut = append(e.laneOut, f)
}

// streamLane adds the lane to out. heard is when out[0] will be heard, on
// the local clock. Under lock.
func (e *Engine) streamLane(out [][2]float64, heard int64) {
	if e.lane == nil && len(e.laneOut) == 0 {
		return
	}
	if cap(e.laneBuf) < len(out) {
		e.laneBuf = make([][2]float64, len(out))
	}
	buf := e.laneBuf[:len(out)]
	clear(buf)
	ln := e.lane
	if ln != nil {
		e.fillLane(ln, buf, heard)
		if ln.enter < 1 {
			for i := range buf {
				ln.enter = min(1, ln.enter+ln.enterStep)
				a := ln.enter * ln.enter
				buf[i][0] *= a
				buf[i][1] *= a
			}
		}
	}
	for i := 0; i < len(e.laneOut); {
		v := e.laneOut[i]
		if ended := e.mix(v, buf); ended || v.silent() {
			v.song.close()
			e.laneOut = slices.Delete(e.laneOut, i, i+1)
			continue
		}
		i++
	}
	gain, now := 0.0, 0.0
	if ln != nil {
		gain, now = ln.gain, ln.gainNow
	} else {
		gain, now = e.laneGainOut, e.laneGainOut
	}
	step := 1 / float64(SampleRate.N(volumeGlide))
	for i := range buf {
		if now < gain {
			now = min(gain, now+step)
		} else if now > gain {
			now = max(gain, now-step)
		}
		a := now * now
		out[i][0] += buf[i][0] * a
		out[i][1] += buf[i][1] * a
	}
	if ln != nil {
		ln.gainNow = now
		e.laneGainOut = now
	}
}

// fillLane plays the plan's stretches into buf. Under lock.
func (e *Engine) fillLane(ln *laneState, buf [][2]float64, heard int64) {
	if ln.toPlan == nil {
		return
	}
	t0 := ln.toPlan(heard + ln.latency)
	n := len(buf)
	// Spinning (spin.go): the stretch heard goes free. Let go and not cut
	// by a new plan within freeHold, it goes back to the plan.
	if e.spin > 0 && ln.free == nil {
		if ln.free = ln.sounding(t0); ln.free != nil {
			ln.freeSegUntil, ln.spotAt = ln.free.seg.Until, 0
		}
	}
	if f := ln.free; f != nil && ln.freeUntil != 0 && Now() > ln.freeUntil && !ln.freeCut(f) {
		ln.free = nil
	}
	spun := ln.free != nil && e.spinning()
	// idx is the first sample at or after plan time t. Rounded the same
	// way for every stretch, so one that starts where another stops
	// follows it without a gap or an overlap.
	idx := func(t int64) int {
		if t == math.MaxInt64 {
			return n
		}
		x := math.Ceil(float64(t-t0) / nsPerSample)
		return int(max(0, min(float64(n), x)))
	}
	if cap(e.scratch) < n {
		e.scratch = make([][2]float64, n)
	}
	for i := 0; i < len(ln.voices); {
		v := ln.voices[i]
		s := &v.seg
		free := v == ln.free
		stop := s.stop()
		if free && !ln.freeCut(v) {
			// Off the plan, its end there means nothing: it plays to the
			// end of its song, or until the plan cuts it.
			stop = math.MaxInt64
		}
		if t0 >= stop {
			// Over: the song is done with.
			if v.song != nil {
				v.song.close()
			}
			if free {
				ln.free = nil
			}
			ln.voices = slices.Delete(ln.voices, i, i+1)
			continue
		}
		i++
		i0, i1 := idx(s.From), idx(stop)
		v.missed = false
		if i0 >= i1 {
			continue
		}
		if spun && !free && !v.started {
			// While one stretch is spun, the plan's next ones wait: they
			// would sound at the plan's time, over the spun song.
			continue
		}
		if v.song == nil {
			v.missed = true
			continue
		}
		// Where the song should be at sample i0, in seconds.
		target := (float64(t0-s.Origin) + float64(i0)*nsPerSample) / float64(time.Second)
		if !v.started {
			if err := v.song.laneSeek(target); err != nil {
				e.noteStarved(v)
				v.song.close()
				v.song = nil
				continue
			}
			v.started, v.pos, v.speed = true, target, 1
			if late := float64(t0) + float64(i0)*nsPerSample - float64(s.From); late > float64(lateJoin) && late > float64(s.FadeIn) {
				v.join, v.joinStep = 0, 1/float64(SampleRate.N(FadePause))
			}
		} else if free {
			// Off the plan: neither caught up nor jumped (fillFree).
			v.err = 0
		} else {
			v.err = v.pos - target
			if math.Abs(v.err) > jumpOver.Seconds() {
				// Too far off to catch up: a jump, crossfaded like a seek.
				old := &voice{song: v.song.ahead(FadeSeek), gain: 1, target: 1}
				old.fadeTo(0, FadeSeek)
				e.laneOut = append(e.laneOut, old)
				if err := v.song.laneSeek(target); err != nil {
					e.noteStarved(v)
					v.song.close()
					v.song = nil
					continue
				}
				v.pos, v.speed, v.err = target, 1, 0
				v.join, v.joinStep = 0, 1/float64(SampleRate.N(FadeSeek))
			} else {
				v.speed = 1 - max(-maxCorrection, min(maxCorrection, v.err/correctOver))
				v.song.setSpeed(v.speed)
			}
		}
		tmp := e.scratch[:i1-i0]
		var m int
		if free {
			m = e.fillFree(v, tmp)
			ln.spotPos, ln.spotAt = v.pos, t0+int64(float64(i0+m)*nsPerSample)
		} else {
			m = v.song.fill(tmp)
		}
		// The free stretch ignores the plan's fades until the plan cuts it:
		// then it fades out where the leader's new stretch fades in.
		plainGain := free && !ln.freeCut(v)
		for k := range tmp[:m] {
			g := 1.0
			if !plainGain {
				g = s.gainAt(float64(t0) + float64(i0+k)*nsPerSample)
			}
			if v.join < 1 {
				v.join = min(1, v.join+v.joinStep)
				g *= v.join
			}
			a := g * g
			buf[i0+k][0] += tmp[k][0] * a
			buf[i0+k][1] += tmp[k][1] * a
		}
		if !free {
			v.pos += float64(m) * v.speed / float64(SampleRate) // fillFree counts its own
		}
		if m < len(tmp) {
			// The song ran out before its plan said; nothing more to come.
			// Spun to its end, that is the spinning, not its source.
			v.seg.Until, v.seg.FadeOut = t0, 0
			if !free {
				e.noteStarved(v)
			}
		}
	}
}

// ---- the song's side ----------------------------------------------------------

// skipMax is how far a song on a lane moves forward by decoding and
// dropping what lies between, rather than by the decoder's Seek. A Seek in
// a FLAC goes back to the file's last seek point and decodes from there:
// measured 06.12.2026 on a 96 kHz/24 bit song, 120 ms and 3.5 MB for a
// jump of 30 ms. Read from another player, those megabytes come over the
// network, under the engine's lock - longer than the output buffer, so the
// lane fell behind, jumped again, and stuttered without end. Dropping three
// seconds costs some 40 ms of decoding of what is read ahead anyway.
const skipMax = 3 * time.Second

// PrepareLane puts a song where its lane will want it, before it is handed
// to the engine: a member joining in the middle of a song jumps there
// while loading, outside the engine's lock, and the engine is left with a
// short way forward. pos is the position in the song; a little early is
// right, late costs a Seek.
func (s *Song) PrepareLane(pos time.Duration) error { return s.laneSeek(pos.Seconds()) }

// laneSeek puts a song at a position, in seconds, to be played at a speed
// that can change: through a resampler even at the output rate.
func (s *Song) laneSeek(pos float64) error {
	if s.live != nil {
		return nil
	}
	// Down to the sample: the sample handed out first lies up to one
	// sample after the time the plan names.
	p := int(math.Floor(pos*float64(s.rate) + 1e-6))
	p = max(0, min(p, s.dec.Len()-1))
	if cur := s.dec.Position(); p >= cur && p-cur <= s.rate.N(skipMax) {
		if err := s.skip(p - cur); err != nil {
			return err
		}
	} else if err := s.dec.Seek(p); err != nil {
		return err
	}
	// The plan says where the song stops (LaneSeg.End), in plan time;
	// stopping it at a sample of its own as well, rounded another way,
	// would leave a sample's gap before the next song.
	s.end = s.dec.Len()
	s.rs = beep.ResampleRatio(resampleQuality, float64(s.rate)/float64(SampleRate), bounded{s})
	s.out = s.rs
	return nil
}

// skip decodes n samples and drops them.
func (s *Song) skip(n int) error {
	var buf [512][2]float64
	for n > 0 {
		k, ok := s.dec.Stream(buf[:min(n, len(buf))])
		n -= k
		if !ok {
			return s.dec.Err()
		}
	}
	return nil
}

// setSpeed plays a song placed with laneSeek faster (above 1) or slower.
func (s *Song) setSpeed(speed float64) {
	if s.rs != nil {
		s.rs.SetRatio(float64(s.rate) / float64(SampleRate) * speed)
	}
}

// ---- the click ----------------------------------------------------------------

// clickLength is how long the test click goes on.
const clickLength = 12 * time.Hour

// NewClick is a song of clicks, one a second, on every full second of its
// position: the test sound by which the latency of a speaker is set by ear.
func NewClick(id int64) *Song {
	d := &clickDec{n: SampleRate.N(clickLength)}
	s := &Song{ID: id, name: "click", dec: d, rate: SampleRate, end: d.n, Measured: true}
	s.out = bounded{s}
	return s
}

// clickDec makes the clicks: 5 ms of a 1 kHz tone, falling off.
type clickDec struct{ pos, n int }

func (c *clickDec) Stream(buf [][2]float64) (int, bool) {
	tone := SampleRate.N(5 * time.Millisecond)
	k := 0
	for k < len(buf) && c.pos < c.n {
		phase := c.pos % int(SampleRate)
		v := 0.0
		if phase < tone {
			v = 0.7 * math.Sin(2*math.Pi*1000*float64(phase)/float64(SampleRate)) * (1 - float64(phase)/float64(tone))
		}
		buf[k] = [2]float64{v, v}
		k++
		c.pos++
	}
	return k, k > 0
}

func (c *clickDec) Err() error    { return nil }
func (c *clickDec) Len() int      { return c.n }
func (c *clickDec) Position() int { return c.pos }
func (c *clickDec) Close() error  { return nil }
func (c *clickDec) Seek(p int) error {
	c.pos = max(0, min(p, c.n))
	return nil
}
