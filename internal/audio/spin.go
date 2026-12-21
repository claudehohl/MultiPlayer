package audio

import (
	"math"
	"time"

	"github.com/gopxl/beep/v2"
)

// Spinning: while the next button is held, the song plays faster - 2x,
// up to 10x as the finger moves right - and higher, as a record does when
// the platter turns faster. Let go, it plays on at its own speed from where
// it got to. A prototype (Plan: "Spulen mit dem Next-Knopf").
//
// The song is played through a resampler whose ratio is the speed, the same
// beep.Resampler the lane already uses to keep a song on its plan. Nothing is
// skipped: at 10x the decoder reads and decodes ten times as fast.
//
// On a virtual player only the player whose button is held spins: its lane
// lets the song heard leave the plan (laneState.free), and when the button
// is let go the leader is told where the song is now (LaneSpot), so that
// every member jumps there and this one, already there, hears no jump.

const (
	// SpinMax is the fastest a song is spun.
	SpinMax = 10.0
	// spinGlide is how long the speed takes from 1x to SpinMax, gliding in
	// even steps of pitch. A platter gathers speed and slows down; a jump in
	// speed would also be a jump in the wave, and click.
	spinGlide = 150 * time.Millisecond
	// spinEndMargin is how close to its end a song on a lane goes back to
	// its own speed: run out before its plan, it would count as starved.
	spinEndMargin = time.Second
	// freeHold is how long a lane's song goes on at its own speed after the
	// button was let go, off the plan, waiting for the leader's new one. If
	// the leader never heard, the lane jumps back to the plan after it.
	freeHold = 3 * time.Second
)

// SetSpin asks for a speed, 1 to SpinMax; 0 (or anything below 1) ends
// spinning. The speed glides there (spinGlide). It applies to the lane
// while one plays, else to the current song.
func (e *Engine) SetSpin(speed float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if speed < 1 {
		speed = 0
	}
	e.spin = min(speed, SpinMax)
	if ln := e.lane; ln != nil {
		switch {
		case speed > 0:
			ln.freeUntil = 0
		case ln.free != nil && ln.freeUntil == 0:
			ln.freeUntil = Now() + int64(freeHold)
		}
	}
}

// Spinning says whether a speed is asked for, or the speed has not yet
// glided back to 1.
func (e *Engine) Spinning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.spinning()
}

func (e *Engine) spinning() bool { return e.spin > 0 || e.spinNow > 1 }

// spinTick moves the speed heard towards the one asked for, by what n
// samples allow, and returns it. Under lock.
func (e *Engine) spinTick(n int) float64 {
	target := max(1, e.spin)
	now := max(1, e.spinNow)
	if now != target {
		step := math.Log(SpinMax) * float64(n) / float64(SampleRate.N(spinGlide))
		l, lt := math.Log(now), math.Log(target)
		switch {
		case math.Abs(lt-l) <= step:
			now = target
		case lt > l:
			now = math.Exp(l + step)
		default:
			now = math.Exp(l - step)
		}
	}
	e.spinNow = now
	return now
}

// spinOn makes a song's speed adjustable: its playable range through a
// resampler from where the decoder is. A song at the output rate has no
// resampler in the way and goes on without a gap; one at another rate
// loses the few samples its old resampler held - a prototype puts up with
// that.
func (s *Song) spinOn() {
	if s.rs != nil || s.live != nil || s.dec == nil {
		return
	}
	s.rs = beep.ResampleRatio(resampleQuality, float64(s.rate)/float64(SampleRate), bounded{s})
	s.out = s.rs
}

// sounding is the stretch heard now, at plan time t0: the last one started
// that has not begun to fade out. Under lock.
func (ln *laneState) sounding(t0 int64) *laneVoice {
	for i := len(ln.voices) - 1; i >= 0; i-- {
		v := ln.voices[i]
		if v.started && v.song != nil && v.seg.From <= t0 && (v.seg.Until == 0 || v.seg.Until > t0) {
			return v
		}
	}
	return nil
}

// freeCut says whether the plan has moved the end of the free stretch
// since it went free: the leader's answer to LaneSpot, after which it
// fades out where the plan now says, under the new stretch fading in.
func (ln *laneState) freeCut(v *laneVoice) bool {
	return v.seg.Until != ln.freeSegUntil
}

// fillFree plays the free stretch into buf at the spin's speed, deaf to
// the plan, and returns how much it filled. Under lock.
func (e *Engine) fillFree(v *laneVoice, buf [][2]float64) int {
	end := v.song.Length().Seconds()
	if v.seg.End > 0 {
		end = min(end, v.seg.End.Seconds())
	}
	m := 0
	for m < len(buf) {
		want := min(chunk, len(buf)-m)
		sp := e.spinTick(want)
		if v.pos > end-spinEndMargin.Seconds() {
			sp = 1
		}
		v.speed = sp
		v.song.setSpeed(sp)
		k := v.song.fill(buf[m : m+want])
		v.pos += float64(k) * sp / float64(SampleRate)
		m += k
		if k < want {
			break
		}
	}
	return m
}

// LaneSpot says where the free stretch of the lane is: at plan time at
// (the leader's clock), its song is at pos. ok is false when no stretch
// is free. Sent to the leader when the button is let go (seekAt).
func (e *Engine) LaneSpot() (pos time.Duration, at int64, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ln := e.lane
	if ln == nil || ln.free == nil || ln.spotAt == 0 {
		return 0, 0, false
	}
	return time.Duration(ln.spotPos * float64(time.Second)), ln.spotAt, true
}
