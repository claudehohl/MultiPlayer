package stream

import (
	"io"
	"testing"
	"time"
)

// shortWindows makes starving a matter of milliseconds.
func shortWindows(t *testing.T) {
	b, w, a, st, j := starveBelow, starveWindow, waitAlarm, settleAfter, waitAlarmJump
	starveBelow, starveWindow, waitAlarm = 10*time.Second, 50*time.Millisecond, 30*time.Millisecond
	settleAfter, waitAlarmJump = 0, 30*time.Millisecond
	t.Cleanup(func() { starveBelow, starveWindow, waitAlarm, settleAfter, waitAlarmJump = b, w, a, st, j })
}

// A source that stops delivering while the song plays on is starving
// before the reader runs dry, and only then: while the stretch ahead is
// still full, nothing is wrong.
func TestStarvingBeforeRunningDry(t *testing.T) {
	fast(t)
	shortWindows(t)
	sh := &share{data: randomData(40 * blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// 40 blocks over 40 s: a block a second, 30 blocks read ahead.
	s.ReadAhead(40 * time.Second)
	waitFor(t, func() bool { b, _ := s.aheadOf(); return b >= 30*blockSize })
	if s.Starving() {
		t.Fatal("starving with 30 s ahead")
	}
	// The source goes away; the reader plays on to 8 s before what is in
	// memory runs out, through two looks.
	sh.fail.Store(1 << 30)
	buf := make([]byte, blockSize)
	for i := 0; i < 22; i++ {
		io.ReadFull(s, buf)
	}
	s.Starving()
	time.Sleep(60 * time.Millisecond)
	for i := 0; i < 2; i++ {
		io.ReadFull(s, buf)
	}
	if !s.Starving() {
		t.Fatal("not starving with the source gone and 6 s left")
	}
}

// At the start of a song the stretch ahead is short and growing: no alarm.
func TestNotStarvingWhileGrowing(t *testing.T) {
	shortWindows(t)
	sh := &share{data: randomData(40 * blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.mu.Lock()
	s.bps = float64(blockSize) // a block a second
	s.mu.Unlock()
	s.Starving()
	time.Sleep(60 * time.Millisecond)
	s.ReadAhead(40 * time.Second)
	waitFor(t, func() bool { b, _ := s.aheadOf(); return b >= 8*blockSize })
	if s.Starving() {
		t.Fatal("starving while the stretch ahead grows")
	}
}

// A song whose rest is in memory is never starving, whatever its source.
func TestNotStarvingAtTheEnd(t *testing.T) {
	shortWindows(t)
	sh := &share{data: randomData(3 * blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.ReadAhead(3 * time.Second)
	waitFor(t, func() bool { _, all := s.aheadOf(); return all })
	sh.fail.Store(1 << 30)
	s.Starving()
	time.Sleep(60 * time.Millisecond)
	if s.Starving() {
		t.Fatal("starving with the whole rest in memory")
	}
}

// Once the engine has the song, a read waits only AudioPatience, then the
// song is over, marked as failed.
func TestPatienceGivesUpQuickly(t *testing.T) {
	sh := &share{data: randomData(40 * blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sh.fail.Store(1 << 30)
	s.SetPatience(50 * time.Millisecond)
	s.Seek(30*blockSize, io.SeekStart) // far beyond what was read ahead
	start := time.Now()
	if _, err := s.Read(make([]byte, 10)); err == nil {
		t.Fatal("read worked without a source")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("waited %v", d)
	}
	if !s.Failed() || !s.Starving() {
		t.Fatal("not marked as failed")
	}
}

func (s *Stream) aheadOf() (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.aheadLocked()
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// Waiting for the first block after a jump is no alarm unless it takes
// waitAlarmJump; later, waitAlarm is enough.
func TestWaitAfterAJump(t *testing.T) {
	shortWindows(t)
	settleAfter, waitAlarmJump = 200*time.Millisecond, 100*time.Millisecond
	sh := &share{data: randomData(40 * blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sh.fail.Store(1 << 30) // block 20 never comes
	s.mu.Lock()
	s.bps = float64(blockSize)
	// The reader waits for block 20 since 50 ms, just after a jump.
	s.want, s.waitSince, s.jumped = 20, time.Now().Add(-50*time.Millisecond), time.Now()
	s.mu.Unlock()
	if s.Starving() {
		t.Fatal("starving 50 ms into the wait after a jump")
	}
	s.mu.Lock()
	s.jumped = time.Now().Add(-time.Second) // settled
	s.mu.Unlock()
	if !s.Starving() {
		t.Fatal("not starving 50 ms into a wait well after the jump")
	}
	s.mu.Lock()
	s.jumped, s.waitSince = time.Now(), time.Now().Add(-150*time.Millisecond)
	s.mu.Unlock()
	if !s.Starving() {
		t.Fatal("not starving 150 ms into the wait after a jump")
	}
}
