package audio

import (
	"log/slog"
	"sync"
	"time"
)

// What an output is doing (outputWatch).
const (
	stepEngine = "engine" // the engine fills a buffer
	stepWrite  = "write"  // the sound card takes it
	stepOpen   = "open"   // the sound card is opened again
)

const (
	// watchEvery is how often the output is looked at.
	watchEvery = time.Second
	// stuckAfter is how long one step may take. Each is over within a
	// fraction of a second when all is well.
	stuckAfter = 3 * time.Second
)

// outputWatch says in the log when the audio output hangs, and in what.
//
// On 30.12.2026 a phone froze the player in the background several times.
// Most times the sound was back at once when the app was opened, but twice
// the output stayed away with the app in front, and nothing told whether the
// engine, the write or opening the stream anew was waiting. (It was the write:
// see writeWait in output_android.go.)
//
// It only reports. What to do about a hang depends on where it is.
type outputWatch struct {
	log *slog.Logger

	mu       sync.Mutex
	step     string
	since    time.Time
	empty    int  // writes of this step that took nothing
	reported bool // the step was reported as stuck
	last     time.Time
}

func newOutputWatch(log *slog.Logger) *outputWatch {
	now := time.Now()
	return &outputWatch{log: log, step: stepEngine, since: now, last: now}
}

// enter notes that the output begins with a step.
func (w *outputWatch) enter(step string) { w.enterAt(step, time.Now()) }

func (w *outputWatch) enterAt(step string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.reported {
		w.log.Warn("audio output goes on", "was in", w.step, "for", now.Sub(w.since).Round(time.Millisecond), "empty writes", w.empty)
	}
	w.step, w.since, w.empty, w.reported = step, now, 0, false
}

// wroteNothing notes a write that came back without taking a sample.
func (w *outputWatch) wroteNothing() {
	w.mu.Lock()
	w.empty++
	w.mu.Unlock()
}

// run looks at the output for as long as the player lives.
func (w *outputWatch) run() {
	for range time.Tick(watchEvery) {
		w.check(time.Now())
	}
}

// check reports a step that takes too long, once.
func (w *outputWatch) check(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// By the wall clock as well: the monotonic one stands still while a
	// phone sleeps.
	gap := max(now.Sub(w.last), now.Round(0).Sub(w.last.Round(0)))
	w.last = now
	if gap > stuckAfter {
		// The whole process stood still, so the step is not to blame for
		// the time. It starts anew: one that hangs from here on is reported.
		w.log.Warn("the player was frozen", "for", gap.Round(time.Second), "audio output in", w.step)
		w.since = now
		return
	}
	if d := now.Sub(w.since); d > stuckAfter && !w.reported {
		w.reported = true
		w.log.Warn("audio output is stuck", "in", w.step, "for", d.Round(time.Millisecond), "empty writes", w.empty)
	}
}
