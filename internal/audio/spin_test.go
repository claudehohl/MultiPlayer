package audio

import (
	"math"
	"testing"
	"time"
)

// curPos is the current song's position.
func curPos(e *Engine) time.Duration { return e.Status().Position }

func TestSpinPlaysFasterAndBack(t *testing.T) {
	e := NewEngine()
	e.Play(rampSong(1, 60*time.Second), Replace)
	run(e, time.Second)
	p0 := curPos(e)

	e.SetSpin(2)
	run(e, time.Second)
	p1 := curPos(e)
	// 1x to 2x glides over 45 ms: a second of output is a little under 2 s.
	if d := p1 - p0; d < 1950*time.Millisecond || d > 2010*time.Millisecond {
		t.Errorf("a second at 2x moved the song by %v", d)
	}

	e.SetSpin(10)
	run(e, time.Second)
	p2 := curPos(e)
	// 2x to 10x glides over 105 ms at 5x on average: half a second less.
	if d := p2 - p1; d < 9400*time.Millisecond || d > 9550*time.Millisecond {
		t.Errorf("a second at 10x moved the song by %v", d)
	}

	e.SetSpin(0)
	run(e, time.Second)
	if e.Spinning() {
		t.Error("still spinning a second after it was let go")
	}
	p3 := curPos(e)
	// 10x down to 1x glides over 150 ms at 3.9x on average.
	if d := p3 - p2; d < 1380*time.Millisecond || d > 1470*time.Millisecond {
		t.Errorf("a second after letting go moved the song by %v", d)
	}
	run(e, time.Second)
	if d := curPos(e) - p3; !near(d, time.Second, 15*time.Millisecond) {
		t.Errorf("back at its own speed, a second moved the song by %v", d)
	}
}

func TestSpinGoesOnIntoTheNextSong(t *testing.T) {
	e := NewEngine()
	e.Play(rampSong(1, time.Second), Replace)
	e.SetNext(rampSong(2, 60*time.Second))
	e.SetSpin(5)
	run(e, 500*time.Millisecond)
	if ev := <-e.Events(); ev.Kind != Advanced || ev.Now != 2 {
		t.Fatalf("event = %+v", ev)
	}
	p := curPos(e)
	run(e, 200*time.Millisecond)
	if d := curPos(e) - p; !near(d, time.Second, 20*time.Millisecond) {
		t.Errorf("the next song, spun at 5x, moved %v in 200 ms", d)
	}
}

// heardPos is the song position heard at the last sample, in seconds.
func (r *laneRig) heardPos() float64 {
	return float64(played(r.out, len(r.out)-1)) / float64(SampleRate)
}

func TestLaneSpinsFreeAndGoesBack(t *testing.T) {
	r := newLaneRig(t)
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity,
		Segs: []LaneSeg{{ID: 1, Origin: 0, From: 0, Song: rampSong(1, 60*time.Second)}}}, 0)
	r.run(time.Second)

	r.e.SetSpin(4)
	r.run(3 * time.Second)
	// Two seconds at 4x (less the glide) from 1 s: about 9 s, not the
	// plan's 3 s: the lane did not pull it back.
	if p := r.heardPos(); p < 8.5 || p > 9.05 {
		t.Fatalf("after 2 s at 4x the song is at %.2f s", p)
	}

	r.e.SetSpin(0)
	r.run(3100 * time.Millisecond)
	pos, at, ok := r.e.LaneSpot()
	if !ok {
		t.Fatal("no spot while free")
	}
	// The spot is the song's position at plan time at, as heard.
	heard := float64(played(r.out, len(r.out)-1)) / float64(SampleRate)
	want := pos.Seconds() - float64(at-int64(r.now)-int64(10*time.Millisecond))/1e9
	if math.Abs(heard-want) > 0.002 {
		t.Errorf("heard %.4f s, the spot says %.4f s", heard, want)
	}
	p := r.heardPos()
	r.run(4 * time.Second)
	// Let go: on at its own speed, still off the plan.
	if d := r.heardPos() - p; math.Abs(d-0.9) > 0.01 {
		t.Errorf("0.9 s after letting go the song moved %.3f s", d)
	}

	// Nobody answered: after freeHold the plan has it back.
	r.run(7 * time.Second)
	if p := r.heardPos(); math.Abs(p-7) > 0.005 {
		t.Errorf("long after letting go the song is at %.3f s, the plan at 7 s", p)
	}
	if _, _, ok := r.e.LaneSpot(); ok {
		t.Error("still free")
	}
}

func TestLaneSpinIsTakenOverByThePlan(t *testing.T) {
	r := newLaneRig(t)
	song := rampSong(1, 60*time.Second)
	seg := LaneSeg{ID: 1, Origin: 0, From: 0}
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity, Segs: []LaneSeg{func() LaneSeg { s := seg; s.Song = song; return s }()}}, 0)
	r.run(time.Second)
	r.e.SetSpin(3)
	r.run(2 * time.Second)
	r.e.SetSpin(0)
	r.run(2100 * time.Millisecond)
	pos, at, ok := r.e.LaneSpot()
	if !ok {
		t.Fatal("no spot")
	}

	// The leader's answer: the old stretch cut at 3.6 s, a new one of the
	// same song where the free one is.
	cutAt := sec(3.6)
	old := seg
	old.Until, old.FadeOut = cutAt, FadeSeek
	origin := at - int64(pos)
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity, Segs: []LaneSeg{old,
		{ID: 2, Origin: origin, From: cutAt, FadeIn: FadeSeek, Song: rampSong(1, 60*time.Second)}}}, 0)
	r.run(7 * time.Second)

	// Long past freeHold the song is where the new stretch says, and was
	// all along: no jump back to the old plan's 7 s.
	want := float64(int64(SampleRate.D(len(r.out)-1))-origin) / 1e9
	if p := r.heardPos(); math.Abs(p-want) > 0.002 {
		t.Errorf("the song is at %.4f s, the new stretch at %.4f s", p, want)
	}
	if _, _, ok := r.e.LaneSpot(); ok {
		t.Error("still free after the plan cut it")
	}
	if got := r.e.LaneStarving(); len(got) > 0 {
		t.Errorf("starving reported: %v", got)
	}
}
