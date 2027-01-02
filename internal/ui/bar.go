package ui

import (
	"image/color"
	"math"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/widget"
)

// bar is a horizontal slider made for a finger: a thick track, a big knob,
// and the whole height of the widget to hit. The song position and the
// volume both use it.
//
// A tap jumps to where it lands. A drag moves the knob along; a live bar
// reports every step - the volume should follow the finger - and any other
// reports only where the finger lifts, so a song is not chopped up while the
// finger looks for the place.
type bar struct {
	widget.BaseWidget
	value    float64 // 0..1
	enabled  bool
	live     bool
	minH     float32
	onChange func(float64)
	dragging bool
	noKnob   bool
	// held says that the press now going on came down on this bar, tapped
	// that the one just lifted did (see press).
	held, tapped bool
	// glide lets a jump be seen (gliding): drawn is the position on the
	// screen, and moves from the spot from to value while slide runs. At
	// rest, slide is nil and drawn is value.
	glide bool
	drawn float64
	from  float64
	slide *fyne.Animation
	// heard is when set was last called. sought is when a finger last made
	// the bar jump, zero once the player is there too, and left is where the
	// bar was before (stale).
	heard, sought time.Time
	left          float64
	// display makes the bar something to look at only: filled, no knob, deaf
	// to fingers. The radio's buffer, where there is nothing to jump to.
	display bool
	// origin is where the filled part starts, 0..1: a bar around a zero
	// in its middle (latency) fills from there towards the knob, either
	// way.
	origin float64
	// steps, if not 0, is how many equal steps the bar has: a finger moves
	// the knob from one to the next, never between two (stepped).
	steps int
	// onMove follows every step of a drag, live or not: a number beside
	// the bar shows where the finger is before it lifts.
	onMove func(float64)
	// locking (see lockable) keeps the bar shut until a tap opens it;
	// locked says it is shut now. scroll is the page a drag on a shut bar
	// moves instead, and relock shuts it again after barRelock untouched.
	locking, locked bool
	scroll          *flick
	relock          *time.Timer
	fill            color.Color
	// wave is the song's waveform (setWave), drawn in place of the track and
	// the knob; nil without one. cols are its columns, as many as fit, and
	// played is how many of them are in the colour of what was played.
	wave   []byte
	cols   []*canvas.Rectangle
	played int

	track, done *canvas.Rectangle
	knob        *canvas.Circle
}

const (
	barThickness = 12 * zoom
	barKnob      = 18 * zoom // radius

	// barGlide is how long a jump takes on the screen.
	barGlide = 120 * time.Millisecond
	// barPause is how long set may be silent before a jump is not shown: the
	// bar was out of sight, on another tab or on a dark screen, and only
	// catches up.
	barPause = time.Second
	// barWait is how long the bar stays where a finger put it, while the
	// player still tells the position from before.
	barWait = time.Second

	waveCol = 4 * zoom // a column's width at least
	waveGap = 2 * zoom
	// waveUp is the share of a column above the line the columns stand on;
	// the rest hangs below it like a reflection.
	waveUp = 0.7
	// waveMin is the height of a silent column: a dot, so the bar can be seen
	// and hit there.
	waveMin = 3 * zoom
)

func newBar(live bool, minH float32, onChange func(float64)) *bar {
	b := &bar{
		live:     live,
		minH:     minH * zoom,
		onChange: onChange,
		enabled:  true,
		track:    canvas.NewRectangle(colRaised),
		done:     canvas.NewRectangle(colAccent),
		knob:     canvas.NewCircle(colAccent),
		fill:     colAccent,
	}
	b.track.CornerRadius = barThickness / 2
	b.done.CornerRadius = barThickness / 2
	b.ExtendBaseWidget(b)
	return b
}

// plain draws the bar in another colour and without its knob: for the
// volume, which sits in the tab row and should not look like the song's
// position.
func (b *bar) plain(fill color.Color) *bar {
	b.fill = fill
	b.done.FillColor = fill
	b.noKnob = true
	b.Refresh()
	return b
}

// around makes the bar fill from origin (0..1) to the knob, not from its
// left end.
func (b *bar) around(origin float64) *bar {
	b.origin = origin
	b.Refresh()
	return b
}

// stepped divides the bar into n equal steps, for a value that only has
// these: the knob then stands where the number beside it says, not where
// the finger is between two of them. A value set from outside (set) may lie
// between two steps and is shown there.
func (b *bar) stepped(n int) *bar {
	b.steps = n
	return b
}

// gliding makes the bar move to a place far off, within barGlide, and not
// change to it from one picture to the next: the eye sees where the song went.
// For the position of the song only. The volume has to follow at once.
func (b *bar) gliding() *bar {
	b.glide = true
	return b
}

// moveTo sets the position. A way longer than the knob's radius is a jump and
// glides, if jump allows it. A shorter one is a song playing on. While the bar
// glides, its aim may move, with the song or with a finger.
func (b *bar) moveTo(v float64, jump bool) {
	far := math.Abs(v-b.value)*float64(b.Size().Width-2*barKnob) > barKnob
	b.value = v
	if b.glide && jump && far && fyne.CurrentApp().Settings().ShowAnimations() {
		b.halt()
		b.from = b.drawn
		a := fyne.NewAnimation(barGlide, b.glideTo)
		a.Curve = fyne.AnimationLinear
		b.slide = a
		a.Start()
		return
	}
	if b.slide == nil {
		b.drawn = v
	}
}

// glideTo draws the bar at the share f of its way.
func (b *bar) glideTo(f float32) {
	if b.slide == nil {
		return // halted, with a tick still under way
	}
	b.drawn = b.from + (b.value-b.from)*float64(f)
	if f >= 1 {
		b.drawn, b.slide = b.value, nil
	}
	b.redraw()
}

// halt ends a glide where it is.
func (b *bar) halt() {
	if b.slide != nil {
		b.slide.Stop()
		b.slide = nil
	}
}

// redraw follows a new position. A column of the waveform is some seconds
// wide: the Pi redraws only when one changes its colour.
func (b *bar) redraw() {
	if b.showsWave() && b.playedCols(b.waveCols(b.Size().Width)) == b.played {
		return
	}
	b.Refresh()
}

// stale says whether v is still the position from before a finger moved the
// bar. A player steered over the network hears of the jump a moment later, and
// until then it tells the old one: the bar would glide there, back, and there
// again. The new one is known by being nearer to where the finger went than to
// where the bar was. After barWait the player is believed, whatever it says.
func (b *bar) stale(v float64) bool {
	if !b.glide || b.sought.IsZero() {
		return false
	}
	if time.Since(b.sought) < barWait && math.Abs(v-b.left) < math.Abs(v-b.value) {
		return true
	}
	b.sought = time.Time{}
	return false
}

// barRelock is how long an opened bar stays open without a finger on it.
const barRelock = 5 * time.Second

// lockable makes the bar shut until it is tapped, for bars on a page that
// scrolls: on the Pi a finger that meant to scroll the page landed on a
// latency bar and moved it. The driver hands a drag to the innermost
// Draggable under the finger, the bar, so the page never saw it. A shut bar
// is drawn grey and passes drags on to scroll; a tap only opens it, and
// barRelock after the last touch it shuts again.
func (b *bar) lockable(scroll *flick) *bar {
	b.locking, b.locked, b.scroll = true, true, scroll
	b.Refresh()
	return b
}

// touched (re)starts the time until the bar shuts again.
func (b *bar) touched() {
	if !b.locking {
		return
	}
	if b.relock != nil {
		b.relock.Stop()
	}
	b.relock = time.AfterFunc(barRelock, func() {
		do(func() {
			if b.dragging {
				b.touched()
				return
			}
			b.locked = true
			b.Refresh()
		})
	})
}

// setWave draws the bar as the song's waveform, points from its start to its
// end (audio.Wave); nil makes it the plain bar again.
//
// Without a knob: the colour changes at the position, and a knob would cover
// a good part of the picture.
func (b *bar) setWave(points []byte) {
	if len(points) == 0 && b.wave == nil {
		return
	}
	b.wave = points
	if len(points) == 0 {
		b.wave = nil
	}
	b.Refresh()
}

// showsWave says whether the waveform is what is drawn now.
func (b *bar) showsWave() bool { return b.wave != nil && b.enabled && !b.display }

// waveCols is how many columns the bar has at a width: as many as fit, at
// most one for each point.
func (b *bar) waveCols(width float32) int {
	return max(1, min(len(b.wave), int((width-2*barKnob+waveGap)/(waveCol+waveGap))))
}

// playedCols is how many of n columns lie before the position.
func (b *bar) playedCols(n int) int { return int(math.Round(b.drawn * float64(n))) }

// set moves the knob from outside. A finger on the bar wins.
func (b *bar) set(v float64, enabled bool) {
	seen := time.Since(b.heard) < barPause
	b.heard = time.Now()
	if b.dragging || enabled && b.stale(v) || (b.value == v && b.enabled == enabled && !b.display) {
		return
	}
	same := b.enabled == enabled && !b.display
	b.enabled, b.display = enabled, false
	b.moveTo(v, seen && same && enabled)
	if same {
		b.redraw()
	} else {
		b.Refresh()
	}
}

// show makes the bar a display filled to v (see display).
func (b *bar) show(v float64) {
	if b.display && b.value == v {
		return
	}
	b.halt()
	b.value, b.drawn, b.display, b.dragging = v, v, true, false
	b.Refresh()
}

// at is the position under a finger at x, on a step if the bar has steps.
func (b *bar) at(x float32) float64 {
	w := b.Size().Width - 2*barKnob
	v := float64(fyne.Max(0, fyne.Min(1, (x-barKnob)/w)))
	if b.steps > 0 {
		v = math.Round(v*float64(b.steps)) / float64(b.steps)
	}
	return v
}

// press and lift tell a press on the bar from one that only passes over it.
// Fyne's drivers hand a drag to whatever Draggable is under the pointer when
// it moves, not to the one it came down on. So a mouse button pressed on an
// empty spot and moved across the bar dragged it, and the song jumped. Only a
// press that began here may move the bar; a drag that did may leave it again.
//
// The desktop driver (the Pi too) tells of a press with MouseDown, the mobile
// one with TouchDown.
func (b *bar) press() {
	b.held, b.tapped = true, false
	if b.scroll != nil {
		b.scroll.catch() // the press lands here, not on the page (flick.catch)
	}
}

// lift comes before Tapped and before DragEnd.
func (b *bar) lift() { b.held, b.tapped = false, b.held }

func (b *bar) MouseDown(ev *desktop.MouseEvent) {
	if ev.Button == desktop.MouseButtonPrimary {
		b.press()
	}
}
func (b *bar) MouseUp(*desktop.MouseEvent)  { b.lift() }
func (b *bar) TouchDown(*mobile.TouchEvent) { b.press() }
func (b *bar) TouchUp(*mobile.TouchEvent)   { b.lift() }

// TouchCancel comes when the finger leaves the bar. A drag already going on
// goes on (Dragged).
func (b *bar) TouchCancel(*mobile.TouchEvent) { b.held, b.tapped = false, false }

func (b *bar) Tapped(ev *fyne.PointEvent) {
	ours := b.held || b.tapped
	b.held, b.tapped = false, false
	if !ours || !b.enabled || b.display {
		return
	}
	if b.scroll != nil && b.scroll.scrolling() {
		// The tap stopped the coasting page; it was not meant for the bar.
		b.scroll.tapped()
		return
	}
	if b.locked {
		b.locked = false
		b.touched()
		b.Refresh()
		return
	}
	b.touched()
	b.left, b.sought = b.value, time.Now()
	b.moveTo(b.at(ev.Position.X), true)
	b.Refresh()
	b.onChange(b.value)
}

func (b *bar) Dragged(ev *fyne.DragEvent) {
	if !b.enabled || b.display {
		return
	}
	if b.locked {
		if b.scroll != nil {
			b.scroll.Dragged(ev)
		}
		return
	}
	if !b.held && !b.dragging {
		return // pressed somewhere else (press)
	}
	b.touched()
	if !b.dragging {
		b.left = b.value
	}
	b.moveTo(b.at(ev.Position.X), !b.dragging)
	b.dragging = true
	b.Refresh()
	if b.onMove != nil {
		b.onMove(b.value)
	}
	if b.live {
		b.onChange(b.value)
	}
}

func (b *bar) DragEnd() {
	b.held, b.tapped = false, false // a phone tells of no TouchUp after a drag
	if !b.dragging {
		if b.locked && b.scroll != nil {
			b.scroll.DragEnd()
		}
		return
	}
	b.touched()
	b.dragging = false
	b.sought = time.Now()
	if !b.live {
		b.onChange(b.value)
	}
}

func (b *bar) CreateRenderer() fyne.WidgetRenderer { return &barRenderer{b} }

type barRenderer struct{ b *bar }

func (r *barRenderer) Layout(size fyne.Size) {
	b := r.b
	if b.showsWave() {
		r.layoutWave(size)
		return
	}
	for _, c := range b.cols {
		c.Hide()
	}
	b.track.Show()
	w := size.Width - 2*barKnob
	y := (size.Height - barThickness) / 2
	b.track.Resize(fyne.NewSize(w, barThickness))
	b.track.Move(fyne.NewPos(barKnob, y))
	f := float32(max(0, min(1, b.drawn)))
	o := float32(max(0, min(1, b.origin)))
	lo, hi := min(o, f), max(o, f)
	b.done.Resize(fyne.NewSize(w*(hi-lo), barThickness))
	b.done.Move(fyne.NewPos(barKnob+w*lo, y))
	b.knob.Resize(fyne.NewSquareSize(2 * barKnob))
	b.knob.Move(fyne.NewPos(w*f, (size.Height-2*barKnob)/2))
	fill := b.fill
	if b.locked {
		fill = colDim
	}
	b.done.FillColor, b.knob.FillColor = fill, fill
	if b.enabled && !b.noKnob && !b.display {
		b.knob.Show()
	} else {
		b.knob.Hide()
	}
	// A rounded rectangle narrower than its corners still draws a dot.
	if (b.enabled || b.display) && w*(hi-lo) >= barThickness {
		b.done.Show()
	} else {
		b.done.Hide()
	}
}

// layoutWave draws the waveform. Its ends are where the knob's middle would
// be at either end, so a tap means the same place with it and without it.
func (r *barRenderer) layoutWave(size fyne.Size) {
	b := r.b
	b.track.Hide()
	b.done.Hide()
	b.knob.Hide()
	n := b.waveCols(size.Width)
	for len(b.cols) < n {
		c := canvas.NewRectangle(colWave)
		c.CornerRadius = waveCol / 4
		b.cols = append(b.cols, c)
	}
	b.played = b.playedCols(n)
	step := (size.Width - 2*barKnob + waveGap) / float32(n)
	pad := float32(4 * zoom)
	full := size.Height - 2*pad
	line := pad + full*waveUp
	for i, c := range b.cols {
		if i >= n {
			c.Hide()
			continue
		}
		// The loudest of the points it stands for: an average would level
		// out the beats, more so in a narrow window.
		top := slices.Max(b.wave[i*len(b.wave)/n : (i+1)*len(b.wave)/n])
		h := fyne.Max(waveMin, full*float32(top)/255)
		c.Resize(fyne.NewSize(step-waveGap, h))
		c.Move(fyne.NewPos(barKnob+step*float32(i), line-h*waveUp))
		c.FillColor = colWave
		if i < b.played {
			c.FillColor = b.fill
		}
		c.Show()
	}
}

func (r *barRenderer) MinSize() fyne.Size { return fyne.NewSize(120, r.b.minH) }

func (r *barRenderer) Refresh() {
	r.Layout(r.b.Size())
	canvas.Refresh(r.b)
}

func (r *barRenderer) Objects() []fyne.CanvasObject {
	objs := []fyne.CanvasObject{r.b.track, r.b.done, r.b.knob}
	for _, c := range r.b.cols {
		objs = append(objs, c)
	}
	return objs
}

func (r *barRenderer) Destroy() {}
