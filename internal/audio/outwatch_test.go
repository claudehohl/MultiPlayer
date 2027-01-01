package audio

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// watchedLog is a watch that logs into a buffer, and the time it started.
func watchedLog() (*outputWatch, *bytes.Buffer, time.Time) {
	var b bytes.Buffer
	w := newOutputWatch(slog.New(slog.NewTextHandler(&b, nil)))
	return w, &b, w.last
}

func TestWatchReportsAHangOnce(t *testing.T) {
	w, log, t0 := watchedLog()
	w.enterAt(stepWrite, t0)
	w.wroteNothing()
	w.wroteNothing()
	for s := 1; s <= 10; s++ {
		w.check(t0.Add(time.Duration(s) * time.Second))
	}
	if got := log.String(); strings.Count(got, "\n") != 1 ||
		!strings.Contains(got, "is stuck") || !strings.Contains(got, "in=write") || !strings.Contains(got, `"empty writes"=2`) {
		t.Fatalf("log after a hang:\n%s", got)
	}
	w.enterAt(stepEngine, t0.Add(11*time.Second))
	if got := log.String(); !strings.Contains(got, "goes on") || !strings.Contains(got, "for=11s") {
		t.Fatalf("log after the hang ended:\n%s", got)
	}
}

func TestWatchIsQuietWhileTheOutputRuns(t *testing.T) {
	w, log, t0 := watchedLog()
	for i := 1; i <= 100; i++ {
		now := t0.Add(time.Duration(i) * 100 * time.Millisecond)
		w.enterAt(stepEngine, now)
		w.enterAt(stepWrite, now)
		if i%10 == 0 {
			w.check(now)
		}
	}
	if log.Len() != 0 {
		t.Fatalf("log of a running output:\n%s", log)
	}
}

// A frozen process is no hang of the output; an output that does not go on
// after the thaw is.
func TestWatchTellsAFreezeFromAHang(t *testing.T) {
	w, log, t0 := watchedLog()
	w.enterAt(stepWrite, t0)
	thaw := t0.Add(time.Minute)
	w.check(thaw)
	if got := log.String(); !strings.Contains(got, "was frozen") || strings.Contains(got, "is stuck") {
		t.Fatalf("log after a thaw:\n%s", got)
	}
	for s := 1; s <= 4; s++ {
		w.check(thaw.Add(time.Duration(s) * time.Second))
	}
	if got := log.String(); !strings.Contains(got, "is stuck") || !strings.Contains(got, "for=4s") {
		t.Fatalf("log of an output that hangs after a thaw:\n%s", got)
	}
}
