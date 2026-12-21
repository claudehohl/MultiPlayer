package ui

import (
	"sync"

	"fyne.io/fyne/v2"
)

// do runs fn on the goroutine that draws, like fyne.Do - but never before the
// app runs. Every widget change from another goroutine goes through here.
//
// On a phone, fyne.Do called before the app's loop has started runs fn at
// once, on the caller's goroutine (the mobile driver's DoFromGoroutine: "before
// the app actually starts"). Run installs the callbacks of the scanner, the
// player and the network while it is still building the window on the main
// goroutine, and the scan of a folder source reports within a few hundred
// milliseconds. Its progress then set a label while Run measured text for
// another, and go-text's shaper, which is not made for two at once, panicked
// with an index out of range: the app died at start, now and then, as the
// race went. The desktop driver queues instead, so only the phone crashed.
//
// What arrives before the start waits in pending; the app's OnStarted, which
// the driver calls from its loop once fyne.Do queues, runs it there in order.
func do(fn func()) {
	early.mu.Lock()
	if !early.started {
		early.pending = append(early.pending, fn)
		early.mu.Unlock()
		return
	}
	early.mu.Unlock()
	fyne.Do(fn)
}

var early struct {
	mu      sync.Mutex
	started bool
	pending []func()
}

// started is the app's OnStarted (set in Run). A phone calls it again each
// time the app comes back to life; by then nothing is pending.
func started() {
	early.mu.Lock()
	early.started = true
	fns := early.pending
	early.pending = nil
	early.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}
