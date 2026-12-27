package ui

import (
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// flick makes a list scroll by dragging anywhere on it, the way a phone does,
// and coast on after the finger lifts. Taken from GaGa WLED, where it is
// explained at length: the Pi runs Fyne's desktop driver, a touch arrives as a
// mouse, and without this nothing scrolls but the thin bar at the edge.
//
// The rows of the lists here are draggable themselves - a sideways drag picks
// a song up - so the driver hands a drag to the row, not to the flick. A row
// that finds the drag going up or down passes it on through Dragged and
// DragEnd, which is why those are also called directly.
type flick struct {
	widget.BaseWidget

	content fyne.CanvasObject
	offset  func() float32
	scroll  func(float32) // absolute offset, clamped by the caller's target
	limit   func() float32

	// trail holds the finger's recent places (the sum of its steps) to
	// measure its speed when it lifts. gen invalidates a running coast when
	// a new drag begins, so two of them can never fight over the offset.
	trail []mark
	gen   int
	held  bool
	// moved says this gesture was a scroll rather than a tap.
	moved bool
	// coasting is true while the list runs on by itself. caught says the
	// finger that came down stopped such a coast: the tap that follows is
	// only that, not a tap on the row it landed on.
	coasting, caught bool
	// touched is when the list was last moved by hand, so the Walze knows to
	// leave the view alone for a while.
	touched time.Time
}

// mark is one place of the finger: y is the sum of the steps so far.
type mark struct {
	at time.Time
	y  float32
}

// Deceleration per second of coasting, and the speed below which it stops.
// Lower friction coasts further. 0.135 per second is iOS's normal scroll
// deceleration (0.998 per millisecond): a flick runs out over two seconds or
// so and travels about half its release speed. GaGa's 0.006 stopped too
// abruptly for scrolling through a long library.
//
// The finger's speed is measured over the last flickWindow, not over its
// last step alone: touch events come unevenly, and a single step can be
// half or double the true speed. A finger that rested flickRest before
// lifting does not throw the list.
const (
	flickFriction = 0.135
	flickStop     = 20
	flickTick     = 16 * time.Millisecond
	flickWindow   = 100 * time.Millisecond
	flickRest     = 80 * time.Millisecond
)

func (f *flick) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(f.content)
}

// Fyne's touch driver (2.8.1, phones only) coasts by itself when the
// finger lifts: it sends the last step again and again, each 0.92 of the
// one before, every 16 ms, and DragEnd only when the step is down to 2
// pixels. That brakes to a crawl within half a second, and the flick used
// to take those steps for the finger and coast on from the crawl. The
// driver's steps carry AbsolutePosition (the finger's moves on a phone
// leave it empty) and share one event, so the flick knows them, zeroes the
// step to end the driver's loop, and coasts on from the finger's own
// speed. The desktop driver (the Pi) fills AbsolutePosition in always and
// does not coast.
func (f *flick) Dragged(ev *fyne.DragEvent) {
	if !ev.AbsolutePosition.IsZero() && fyne.CurrentDevice().IsMobile() {
		ev.Dragged = fyne.Delta{}
		f.lift()
		return
	}
	now := time.Now()
	if !f.held {
		f.held, f.caught = true, false
		f.trail = f.trail[:0]
		f.gen++ // any coast still running belongs to the previous gesture
	}
	y := ev.Dragged.DY
	if n := len(f.trail); n > 0 {
		y += f.trail[n-1].y
	}
	f.trail = append(f.trail, mark{now, y})
	// Keep one mark older than the window, so the window is always spanned.
	for len(f.trail) > 2 && now.Sub(f.trail[1].at) > flickWindow {
		f.trail = f.trail[1:]
	}
	if ev.Dragged.DY != 0 {
		f.moved = true
	}
	f.touched = now
	f.by(-ev.Dragged.DY)
}

// DragEnd comes at once when the last step was short, otherwise (on a
// phone) after the driver's coast; lift ignores the second.
func (f *flick) DragEnd() { f.lift() }

// lift ends the gesture and coasts on with the finger's speed.
func (f *flick) lift() {
	if !f.held {
		return
	}
	f.held = false
	f.touched = time.Now()
	if v := f.speed(); f.moved && float32(math.Abs(float64(v))) > flickStop {
		f.coasting = true
		go f.coast(f.gen, v)
	}
}

// speed is the finger's speed in pixels per second over the last
// flickWindow, 0 when it rested before lifting.
func (f *flick) speed() float32 {
	n := len(f.trail)
	if n < 2 || time.Since(f.trail[n-1].at) > flickRest {
		return 0
	}
	first, last := f.trail[0], f.trail[n-1]
	dt := last.at.Sub(first.at).Seconds()
	if dt <= 0 {
		return 0
	}
	return (last.y - first.y) / float32(dt)
}

// coast keeps the content moving after the finger has gone. It runs off the
// drawing goroutine, so every touch of a widget goes through do.
func (f *flick) coast(gen int, v float32) {
	for range time.Tick(flickTick) {
		v *= float32(math.Pow(flickFriction, flickTick.Seconds()))
		stop := make(chan bool, 1)
		do(func() {
			if gen != f.gen {
				stop <- true
				return
			}
			before := f.offset()
			f.by(-v * float32(flickTick.Seconds()))
			f.touched = time.Now()
			// Hitting either end ends the coast - otherwise it would go on
			// decaying against a wall for another second.
			done := f.offset() == before || float32(math.Abs(float64(v))) < flickStop
			if done {
				f.coasting = false
			}
			stop <- done
		})
		if <-stop {
			return
		}
	}
}

// halt stops a coast, for a list whose content is about to be replaced.
func (f *flick) halt() { f.gen++; f.coasting = false }

// catch stops a coasting list the moment a finger (or the mouse) comes down
// on it, the way a phone does, instead of only when it moves or lifts again.
//
// The desktop driver (the Pi) tells of that with MouseDown, the mobile one
// only with TouchDown: a phone sends no mouse events, and without TouchDown
// the list ran on under a resting finger until it moved. Either driver hands
// the press to the innermost widget under it that takes it - a row, not the
// list - so every row passes both on to here.
func (f *flick) catch() {
	if f.coasting {
		f.halt()
		f.caught = true
		caughtBy, caughtAt = f, time.Now()
	}
}

// caughtBy is the last list stopped by a finger coming down on it, and when.
var (
	caughtBy *flick
	caughtAt time.Time
)

// onlyCaught says whether the tap that just came is of the finger that
// stopped a coasting list. A button on a page that scrolls asks this: it does
// not know its list, and stopping the Sources must not press the "Hide" that
// happened to be under the finger.
func onlyCaught() bool {
	f := caughtBy
	caughtBy = nil
	if f == nil || !f.caught || time.Since(caughtAt) > time.Second {
		return false
	}
	f.tapped()
	return true
}

func (f *flick) MouseDown(*desktop.MouseEvent) { f.catch() }
func (f *flick) MouseUp(*desktop.MouseEvent)   {}

func (f *flick) TouchDown(*mobile.TouchEvent)   { f.catch() }
func (f *flick) TouchUp(*mobile.TouchEvent)     {}
func (f *flick) TouchCancel(*mobile.TouchEvent) {}

func (f *flick) by(d float32) {
	o := f.offset() + d
	if o < 0 {
		o = 0
	}
	if max := f.limit(); o > max {
		o = max
	}
	f.scroll(o)
}

// scrolling reports whether the last gesture was a scroll and is still close
// enough in time to count. A row under the finger asks this before acting on
// a tap: stopping a coasting list by grabbing it should not also play what it
// was grabbed by.
func (f *flick) scrolling() bool {
	return f.caught || f.moved && (f.held || time.Since(f.touched) < 300*time.Millisecond)
}

// idleFor says how long the list has been left alone.
func (f *flick) idleFor() time.Duration { return time.Since(f.touched) }

// Tapped resets the gesture. It is the first event of the next one that is not
// a drag, which is the only reliable moment to forget the last drag.
func (f *flick) Tapped(*fyne.PointEvent) { f.tapped() }

// tapped is the same for a row that took the tap itself.
func (f *flick) tapped() { f.moved, f.caught = false, false; f.halt() }

// dragPad is what lies in a scroll container, and hands the drags on it to
// the flick around the container.
//
// On a phone Fyne's scroll container takes drags itself, on a desktop it does
// not. The driver gives a drag to the innermost widget that takes one, so the
// container got it and not the flick around it: the Sources stopped soon after
// the finger lifted, with the driver's own coasting, while the lists ran on.
type dragPad struct {
	widget.BaseWidget
	content fyne.CanvasObject
	f       *flick
}

func (p *dragPad) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(p.content) }
func (p *dragPad) Dragged(ev *fyne.DragEvent)          { p.f.Dragged(ev) }
func (p *dragPad) DragEnd()                            { p.f.DragEnd() }

// newScrollFlick wraps an ordinary scroll container.
func newScrollFlick(s *container.Scroll) *flick {
	f := &flick{
		content: s,
		offset:  func() float32 { return s.Offset.Y },
		scroll:  func(o float32) { s.ScrollToOffset(fyne.NewPos(0, o)) },
		limit: func() float32 {
			return fyne.Max(0, s.Content.MinSize().Height-s.Size().Height)
		},
	}
	pad := &dragPad{content: s.Content, f: f}
	pad.ExtendBaseWidget(pad)
	s.Content = pad
	f.ExtendBaseWidget(f)
	return f
}

// listPitch is the distance from one row of a widget.List to the next. The
// gap between rows is the theme's padding - not the separator's thickness,
// which is only drawn in the middle of it.
//
// It must be a whole number. Fyne's list takes the row at the top from the
// offset divided by this distance, in float32. With 39.6 on a phone the
// division came out just below the whole number for some rows (29, 53, 58,
// 63 …): while such a row was at the top, the list showed the row before it
// there, and everything jumped down by one row and back again.
func listPitch() float32 {
	return rowHeight + theme.Size(theme.SizeNamePadding)
}

// newListFlick wraps a widget.List, which keeps its own scroller and does not
// expose it. The end of the list has to be worked out from the row height
// because List.ScrollToOffset will happily scroll a screenful past the last
// row.
func newListFlick(l *widget.List, count func() int) *flick {
	f := &flick{
		content: l,
		offset:  l.GetScrollOffset,
		scroll:  l.ScrollToOffset,
	}
	f.limit = func() float32 { return listLimit(l, count()) }
	f.ExtendBaseWidget(f)
	return f
}

func listLimit(l *widget.List, n int) float32 {
	h := float32(n)*listPitch() - theme.Size(theme.SizeNamePadding)
	return fyne.Max(0, h-l.Size().Height)
}

// gesture tells a row's drag apart: up and down scrolls the list, a push to
// the right picks the row up. The first few pixels decide, and are kept, so a
// scroll that was undecided for a moment does not lose them. On a phone a
// finger that rests first picks the row up too (libRow.pickUp).
type gesture struct {
	mode gestureMode
	acc  fyne.Delta
}

type gestureMode int

const (
	undecided gestureMode = iota
	scrolling
	dragging
)

// decideAfter is how far a finger moves before its intention counts as
// known. Less, and a slightly slanted scroll picks songs up by accident.
const decideAfter = 12

func (g *gesture) feed(ev *fyne.DragEvent) gestureMode {
	if g.mode != undecided {
		return g.mode
	}
	g.acc.DX += ev.Dragged.DX
	g.acc.DY += ev.Dragged.DY
	dx, dy := math.Abs(float64(g.acc.DX)), math.Abs(float64(g.acc.DY))
	if math.Max(dx, dy) < decideAfter {
		return undecided
	}
	if g.acc.DX > 0 && dx > dy {
		g.mode = dragging
	} else {
		g.mode = scrolling
	}
	return g.mode
}

// pending is the movement made while undecided, handed on once decided.
func (g *gesture) pending(ev *fyne.DragEvent) *fyne.DragEvent {
	out := *ev
	out.Dragged = g.acc
	return &out
}

func (g *gesture) reset() { *g = gesture{} }
