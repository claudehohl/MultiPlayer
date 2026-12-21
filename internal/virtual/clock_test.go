package virtual

import (
	"context"
	"log/slog"
	"math/rand"
	"testing"
	"time"
)

// fakeNet is a leader whose clock is off by skew and drifts, behind a
// network that delays each packet, either way, at random.
type fakeNet struct {
	local int64 // the member's clock, moved by the test
	skew  int64
	drift float64
	rnd   *rand.Rand
}

func (f *fakeNet) leader(local int64) int64 {
	return local + f.skew + int64(f.drift*float64(local))
}

// delay is a WLAN's: mostly 1 to 4 ms, and one packet in four held up by
// as much as 40 ms more.
func (f *fakeNet) delay() int64 {
	d := int64(time.Millisecond) + f.rnd.Int63n(int64(3*time.Millisecond))
	if f.rnd.Intn(4) == 0 {
		d += f.rnd.Int63n(int64(40 * time.Millisecond))
	}
	return d
}

func (f *fakeNet) ask(_ context.Context, t1 int64) (int64, int64, error) {
	f.local += f.delay()
	t2 := f.leader(f.local)
	f.local += int64(50 * time.Microsecond)
	t3 := f.leader(f.local)
	f.local += f.delay()
	return t2, t3, nil
}

func TestClockFollowsLeader(t *testing.T) {
	f := &fakeNet{local: int64(time.Hour), skew: int64(-3*time.Second + 123456789), drift: 80e-6, rnd: rand.New(rand.NewSource(1))}
	s := &syncer{ask: f.ask, now: func() int64 { return f.local }, log: slog.Default(),
		sleep: func(_ context.Context, d time.Duration) bool { f.local += int64(d); return true }}
	ctx := context.Background()
	worst := time.Duration(0)
	for i := range 90 { // three minutes
		s.burst(ctx)
		s.sleep(ctx, burstEvery)
		if i < 15 {
			continue // the drift is known after half a minute
		}
		err := time.Duration(s.est.toPlan(f.local) - f.leader(f.local))
		worst = max(worst, err.Abs())
	}
	if worst > 2*time.Millisecond {
		t.Errorf("the clock was off by up to %v (%s)", worst, s.est.String())
	}
	back := s.est.toLocal(s.est.toPlan(f.local))
	if d := time.Duration(back - f.local).Abs(); d > time.Microsecond {
		t.Errorf("toLocal(toPlan(t)) is %v off t", d)
	}
}

func TestClockFallsBack(t *testing.T) {
	local := int64(0)
	dead := func(context.Context, int64) (int64, int64, error) { return 0, 0, context.DeadlineExceeded }
	asked := 0
	alive := func(_ context.Context, t1 int64) (int64, int64, error) { asked++; return t1 + 5, t1 + 5, nil }
	s := &syncer{ask: dead, fallback: alive, now: func() int64 { return local }, log: slog.Default(),
		sleep: func(_ context.Context, d time.Duration) bool { local += int64(d); return true }}
	for range 3 {
		s.burst(context.Background())
	}
	if asked == 0 || !s.est.ready() {
		t.Error("UDP gave no answer, and HTTP was not asked")
	}
}
