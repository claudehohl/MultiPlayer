package audio

import (
	"math"
	"testing"
	"time"
)

// rampDec is a song whose every sample says where in it it is: sample p is
// (p+1)/1e6, so the output shows which sample of the song was played.
type rampDec struct{ pos, n, seeks int }

func (r *rampDec) Stream(buf [][2]float64) (int, bool) {
	k := 0
	for k < len(buf) && r.pos < r.n {
		v := float64(r.pos+1) / 1e6
		buf[k] = [2]float64{v, v}
		k++
		r.pos++
	}
	return k, k > 0
}
func (r *rampDec) Err() error       { return nil }
func (r *rampDec) Len() int         { return r.n }
func (r *rampDec) Position() int    { return r.pos }
func (r *rampDec) Close() error     { return nil }
func (r *rampDec) Seek(p int) error { r.pos = p; r.seeks++; return nil }

func rampSong(id int64, d time.Duration) *Song {
	dec := &rampDec{n: SampleRate.N(d)}
	s := &Song{ID: id, dec: dec, rate: SampleRate, end: dec.n}
	s.out = bounded{s}
	return s
}

// laneRig runs an engine against a clock the test moves: every Stream
// call is a buffer of 10 ms, asked for exactly when it is due.
type laneRig struct {
	t   *testing.T
	e   *Engine
	now int64
	out [][2]float64 // everything played, from local time 0
}

const rigBuf = 441 // 10 ms

func newLaneRig(t *testing.T) *laneRig {
	r := &laneRig{t: t, e: NewEngine()}
	r.e.SetVolume(1)
	SetClock(func() int64 { return r.now })
	t.Cleanup(func() { clockFn.Store(nil) })
	return r
}

// run plays until local time d.
func (r *laneRig) run(d time.Duration) {
	for SampleRate.D(len(r.out)) < d {
		buf := make([][2]float64, rigBuf)
		r.now = int64(SampleRate.D(len(r.out)))
		r.e.Stream(buf)
		r.out = append(r.out, buf...)
	}
}

func identity(t int64) int64 { return t }

func sec(f float64) int64 { return int64(f * float64(time.Second)) }

// at is the index of the first sample at or after time t.
func at(t int64) int { return int(math.Ceil(float64(t) / nsPerSample)) }

func TestLaneStartsOnTheSample(t *testing.T) {
	r := newLaneRig(t)
	from := sec(1.005)
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity,
		Segs: []LaneSeg{{ID: 1, Origin: from, From: from, Song: rampSong(1, 10*time.Second)}}}, 0)
	r.run(1200 * time.Millisecond)
	i := at(from)
	if r.out[i-1][0] != 0 {
		t.Errorf("sound before the start: %v", r.out[i-1][0])
	}
	if got := r.out[i][0]; math.Abs(got-1e-6) > 1e-12 {
		t.Errorf("first sample %v, want the song's first (1e-6)", got)
	}
	if got, want := r.out[i+1000][0], 1001e-6; math.Abs(got-want) > 1e-9 {
		t.Errorf("sample 1000 after the start is %v, want %v", got, want)
	}
}

func TestLaneGapless(t *testing.T) {
	r := newLaneRig(t)
	a, end := sec(0.5), 301300*time.Microsecond
	b := a + int64(end)
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity, Segs: []LaneSeg{
		{ID: 1, Origin: a, From: a, End: end, Song: rampSong(1, 10*time.Second)},
		{ID: 2, Origin: b, From: b, Song: rampSong(2, 10*time.Second)},
	}}, 0)
	r.run(time.Second)
	k := at(b)
	if got := r.out[k][0]; math.Abs(got-1e-6) > 1e-12 {
		t.Errorf("the second song starts with %v, want its first sample", got)
	}
	want := float64(k-at(a)) / 1e6 // the last of the first song
	if got := r.out[k-1][0]; math.Abs(got-want) > 1e-9 {
		t.Errorf("the first song ends with %v, want %v", got, want)
	}
}

// played is the song position heard at sample i, from the ramp.
func played(out [][2]float64, i int) int { return int(math.Round(out[i][0]*1e6)) - 1 }

func TestLaneCatchesUp(t *testing.T) {
	r := newLaneRig(t)
	// The plan's clock runs 100 ppm fast, and jumps 10 ms after 5 s: the
	// song has to speed up to stay on it.
	toPlan := func(l int64) int64 {
		p := l + l/10000
		if l > sec(5) {
			p += sec(0.010)
		}
		return p
	}
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: toPlan,
		Segs: []LaneSeg{{ID: 1, Origin: 0, From: 0, Song: rampSong(1, 60*time.Second)}}}, 0)
	r.run(30 * time.Second)
	i := len(r.out) - 1
	want := float64(toPlan(int64(SampleRate.D(i)))) / nsPerSample
	if err := float64(played(r.out, i)) - want; math.Abs(err) > float64(SampleRate.N(time.Millisecond)) {
		t.Errorf("after 30 s the song is %.1f ms off its plan", err*nsPerSample/1e6)
	}
	if d, _ := r.e.LaneError(); d.Abs() > time.Millisecond {
		t.Errorf("LaneError %v", d)
	}
}

func TestLaneJumps(t *testing.T) {
	r := newLaneRig(t)
	offset := int64(0)
	toPlan := func(l int64) int64 { return l + offset }
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: toPlan,
		Segs: []LaneSeg{{ID: 1, Origin: 0, From: 0, Song: rampSong(1, 60*time.Second)}}}, 0)
	r.run(time.Second)
	offset = sec(0.2)
	r.run(1500 * time.Millisecond)
	// After the crossfade the song plays from where the plan says.
	i := len(r.out) - 1
	want := int(float64(toPlan(int64(SampleRate.D(i)))) / nsPerSample)
	if got := played(r.out, i); abs(got-want) > 2 {
		t.Errorf("after a jump of the plan the song is at %d, want %d", got, want)
	}
}

func TestLaneJoinsLate(t *testing.T) {
	r := newLaneRig(t)
	r.run(2 * time.Second)
	// A stretch that started a second ago: the song comes in where the
	// others are.
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity,
		Segs: []LaneSeg{{ID: 1, Origin: sec(1), From: sec(1), Song: rampSong(1, 60*time.Second)}}}, 0)
	r.run(3 * time.Second)
	i := len(r.out) - 1
	want := int(float64(int64(SampleRate.D(i))-sec(1)) / nsPerSample)
	if got := played(r.out, i); abs(got-want) > 2 {
		t.Errorf("joined at %d, want %d", got, want)
	}
}

func TestLaneOwnVolume(t *testing.T) {
	r := newLaneRig(t)
	r.e.SetVolume(0) // the player's own songs, not the lane's
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity,
		Segs: []LaneSeg{{ID: 1, Origin: 0, From: 0, Song: rampSong(1, 60*time.Second)}}}, 0)
	r.run(time.Second)
	if r.out[len(r.out)-1][0] == 0 {
		t.Error("the lane is silent with the player's own volume at 0")
	}
}

func TestLaneFadesOutWhenCleared(t *testing.T) {
	r := newLaneRig(t)
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity,
		Segs: []LaneSeg{{ID: 1, Origin: 0, From: 0, Song: NewClick(1)}}}, 0)
	r.run(time.Second)
	r.e.ClearLane(FadePause)
	r.run(1500 * time.Millisecond)
	r.run(3 * time.Second)
	for i := at(sec(2)); i < len(r.out); i++ {
		if r.out[i][0] != 0 {
			t.Fatalf("still sounding at %v", SampleRate.D(i))
		}
	}
	if r.e.LaneID() != "" {
		t.Error("the lane is still there")
	}
}

func abs(x int) int { return max(x, -x) }

// A song behind its plan moves forward by decoding, not by the decoder's
// Seek, which costs megabytes of a FLAC read over the network; one ahead
// of it has to seek back.
func TestLaneJumpsForwardWithoutSeeking(t *testing.T) {
	r := newLaneRig(t)
	offset := int64(0)
	toPlan := func(l int64) int64 { return l + offset }
	song := rampSong(1, 60*time.Second)
	dec := song.dec.(*rampDec)
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: toPlan,
		Segs: []LaneSeg{{ID: 1, Origin: 0, From: 0, Song: song}}}, 0)
	r.run(time.Second)
	offset = sec(0.2)
	r.run(1500 * time.Millisecond)
	i := len(r.out) - 1
	want := int(float64(toPlan(int64(SampleRate.D(i)))) / nsPerSample)
	if got := played(r.out, i); abs(got-want) > 2 {
		t.Errorf("after a jump forward the song is at %d, want %d", got, want)
	}
	if dec.seeks != 0 {
		t.Errorf("%d seeks for a jump forward, want none", dec.seeks)
	}
	offset = 0
	r.run(2500 * time.Millisecond)
	if dec.seeks != 1 {
		t.Errorf("%d seeks for a jump back, want 1", dec.seeks)
	}
}

// A song prepared where the plan will be leaves the engine a short way
// forward when the member joins in the middle of it.
func TestLanePreparedSongNeedsNoSeek(t *testing.T) {
	r := newLaneRig(t)
	r.run(time.Second)
	song := rampSong(1, 600*time.Second)
	dec := song.dec.(*rampDec)
	// The song started 300 s ago on the plan; prepared half a second early.
	origin := int64(SampleRate.D(len(r.out))) - sec(300)
	if err := song.PrepareLane(300*time.Second - 500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if dec.seeks != 1 {
		t.Fatalf("PrepareLane: %d seeks, want 1", dec.seeks)
	}
	r.e.SetLane(Lane{ID: "a", Gain: 1, ToPlan: identity,
		Segs: []LaneSeg{{ID: 1, Origin: origin, From: origin, Song: song}}}, 0)
	r.run(2 * time.Second)
	i := len(r.out) - 1
	want := int(float64(int64(SampleRate.D(i))-origin) / nsPerSample)
	if got := played(r.out, i); abs(got-want) > 2 {
		t.Errorf("the song is at %d, want %d", got, want)
	}
	if dec.seeks != 1 {
		t.Errorf("%d seeks in all, want only PrepareLane's", dec.seeks)
	}
}
