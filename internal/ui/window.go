package ui

import (
	"fmt"

	"fyne.io/fyne/v2"

	"multiplayer/internal/db"
)

// The window of a desktop opens where it was closed, as big as it was. The
// fullscreen panel and phones have no such window: the part that asks the
// system is in window_desktop.go, and empty on Android.

// windowKey is the setting that holds the window's place (place.String).
const windowKey = "window"

// firstWindow is the size of the window before anybody has changed it. The
// layout is drawn for the Pi's 800x480, but a desktop has room to spare: at
// this size the Search tab shows whole titles and about ten songs. On a
// smaller screen it is cut down (frame.fit).
var firstWindow = fyne.NewSize(1100, 720)

// place is where a window is and how big. X and Y are the system's own
// coordinates of the content's corner, which only the system can read; the
// size is in Fyne's units, so it keeps its look on a screen of another scale.
// Max says that it is maximized; the rest is then how it was before.
type place struct {
	X, Y int
	W, H float32
	Max  bool
}

func (p place) String() string {
	m := 0
	if p.Max {
		m = 1
	}
	return fmt.Sprintf("%d %d %.1f %.1f %d", p.X, p.Y, p.W, p.H, m)
}

// parsePlace reads what String wrote; ok is false for anything else.
func parsePlace(s string) (p place, ok bool) {
	var m int
	if n, err := fmt.Sscanf(s, "%d %d %f %f %d", &p.X, &p.Y, &p.W, &p.H, &m); err != nil || n != 5 {
		return place{}, false
	}
	// Never NaN either: every comparison with it is false.
	if !(p.W >= 1 && p.W < 100000 && p.H >= 1 && p.H < 100000) {
		return place{}, false
	}
	p.Max = m == 1
	return p, true
}

// area is a rectangle in the system's coordinates: a screen without its task
// bar.
type area struct{ X, Y, W, H int }

// reachable says whether a window at x, y and w wide can be seen and taken
// hold of. The screen it was on may be gone, and a window opened out there
// would never be found again. Its upper edge must be on a screen, with enough
// of it to grab the title bar just above.
func reachable(x, y, w int, screens []area) bool {
	const grab = 100
	for _, s := range screens {
		if y >= s.Y && y < s.Y+s.H-grab && min(x+w, s.X+s.W)-max(x, s.X) >= min(grab, w) {
			return true
		}
	}
	return false
}

// frameWatch decides which of the window's places is worth keeping.
type frameWatch struct {
	kept    place // as in the database, or as the window opened
	seen    place // the last one looked at
	settled bool  // the window has come to rest after opening
}

// look takes the place the window has now and says whether kept has changed.
//
// Only a place seen twice counts: while the window is dragged there is a new
// one each time, and one that is being maximized is for a moment big and not
// yet maximized. The first that counts is where the window came to rest. It
// is not a change: window managers put windows down a little beside the place
// asked for, and one kept from every start would wander over the screen.
func (f *frameWatch) look(now place) bool {
	if now != f.seen {
		f.seen = now
		return false
	}
	if now.Max {
		now = f.kept
		now.Max = true
	}
	if !f.settled {
		f.settled = true
		if now.Max == f.kept.Max {
			f.kept = now
			return false
		}
	}
	if now == f.kept {
		return false
	}
	f.kept = now
	return true
}

// frame keeps the place of the window in the database.
type frame struct {
	win   fyne.Window
	db    *db.DB
	watch frameWatch
	// changed says that the place is another one than when the window opened.
	changed bool
	// saves carries the places to write to the one goroutine that does (write):
	// the database may be busy with a scan, and the interface must not wait.
	// done is closed once that goroutine has ended.
	saves chan place
	done  chan struct{}
}

func (f *frame) write(saves <-chan place) {
	defer close(f.done)
	for p := range saves {
		f.db.SetSetting(windowKey, p.String())
	}
}

// tick looks at the window, a few times a second. A player that is ended by a
// signal or an update never comes to closing, so changes are written as they
// come.
func (f *frame) tick() {
	if f == nil || f.saves == nil {
		return
	}
	if p, ok := f.now(); ok && f.watch.look(p) {
		f.changed = true
		select {
		case f.saves <- f.watch.kept:
		default: // the database is slow; closing has the last word
		}
	}
}

// closing keeps the window as it is at the very end: moved and closed at
// once, no tick saw it. The process ends soon after, so this one waits for
// the database.
func (f *frame) closing() {
	if f.saves == nil {
		return // closing already
	}
	if p, ok := f.now(); ok {
		for range 2 { // look wants to see it twice
			f.changed = f.watch.look(p) || f.changed
		}
	}
	close(f.saves)
	f.saves = nil
	<-f.done
	if f.changed {
		f.db.SetSetting(windowKey, f.watch.kept.String())
	}
	f.win.Close()
}
