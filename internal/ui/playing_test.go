package ui

import (
	"math"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
)

func TestSplitStreamTitle(t *testing.T) {
	for _, c := range []struct{ in, artist, title string }{
		{"Radio Bern - Gschächnütschlimmers", "Radio Bern", "Gschächnütschlimmers"},
		// Only the first dash splits: titles have dashes of their own.
		{"Queen - Bohemian Rhapsody - Remastered 2011", "Queen", "Bohemian Rhapsody - Remastered 2011"},
		{"Morgensendung", "", "Morgensendung"},
		{"Jay-Z", "", "Jay-Z"},
		{" - Untitled", "", "- Untitled"},
		{"", "", ""},
	} {
		a, ti := splitStreamTitle(c.in)
		if a != c.artist || ti != c.title {
			t.Errorf("splitStreamTitle(%q) = %q, %q; want %q, %q", c.in, a, ti, c.artist, c.title)
		}
	}
}

// TestPlayingFitsThePi: the Pi's screen is 480 high, the tab row takes
// tabBarHeight+1 of it. A page asking for more made the window taller than
// the screen, and the tab row was cut off at the top.
func TestPlayingFitsThePi(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	u := &UI{grabMouse: true}
	p := u.buildPlaying()
	p.artist.SetText("Artist")
	p.title.SetText("Title")
	p.clock.SetText("1:23 / 4:56")
	p.seek.set(0.5, true)
	p.seek.setWave(make([]byte, 400))
	p.members.SetText("BLUE ▶ · PURPLE ▶ · RGB ▶ · nixos ▶ · Livingroom ▶ · claude-handy (elsewhere)")
	room := float32(480 - tabBarHeight - 1)
	if h := p.root.MinSize().Height; h > room {
		t.Fatalf("Playing asks for %v, the Pi has %v", h, room)
	}
	// In the Pi's room the title stays and the players go first.
	p.root.Resize(fyne.NewSize(800, room))
	p.column.Refresh()
	if !p.title.Visible() || !p.clock.Visible() {
		t.Errorf("title shown %v, time shown %v; want both", p.title.Visible(), p.clock.Visible())
	}
	below := func() {
		t.Helper()
		buttons := p.column.Objects[len(p.column.Objects)-1]
		if y := p.clock.Position().Y + p.clock.Size().Height; p.seek.Position().Y != y {
			t.Errorf("the bar is at %v, the time ends at %v", p.seek.Position().Y, y)
		}
		// The same in every window. Less, and a finger that misses a button
		// makes the song jump.
		if gap := buttons.Position().Y - p.seek.Position().Y - p.seek.Size().Height; gap < transportGap-1 || gap > transportGap+1 {
			t.Errorf("%v between the bar and the buttons, want %v", gap, transportGap)
		}
		if end := buttons.Position().Y + buttons.Size().Height; end > p.column.Size().Height {
			t.Errorf("the buttons end at %v of %v", end, p.column.Size().Height)
		}
	}
	below()
	// With room for everything, everything is shown.
	p.root.Resize(fyne.NewSize(800, 1000))
	p.column.Refresh()
	below()
	for _, l := range []*widget.Label{p.artist, p.title, p.clock, p.members} {
		if !l.Visible() {
			t.Errorf("%q hidden with room for it", l.Text)
		}
	}
	// No players line, no room taken.
	p.members.SetText("")
	p.column.Refresh()
	if p.members.Visible() {
		t.Error("empty members line shown")
	}
}

// Fyne makes a pop-up smaller with the window, but not bigger again.
func TestPagesFollowTheWindow(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	u := &UI{win: test.NewWindow(widget.NewLabel("under it"))}
	u.win.SetPadded(false)
	u.win.Resize(fyne.NewSize(800, 480))
	pop := u.fullPopUp(widget.NewLabel("page"), nil, nil)
	pop.Show()
	for _, size := range []fyne.Size{{Width: 800, Height: 480}, {Width: 1400, Height: 900}, {Width: 600, Height: 400}, {Width: 1400, Height: 900}} {
		u.win.Resize(size)
		if got := pop.Content.Size(); got != size || pop.Position() != (fyne.Position{}) {
			t.Errorf("in a window of %v the page is %v at %v", size, got, pop.Position())
		}
	}
}

// phoneWindow is a window whose canvas reaches under the bars of the system,
// as on a phone: 24 units at the top and 48 at the bottom.
type phoneWindow struct{ fyne.Window }

func (w phoneWindow) Canvas() fyne.Canvas { return phoneCanvas{w.Window.Canvas()} }

type phoneCanvas struct{ fyne.Canvas }

func (c phoneCanvas) InteractiveArea() (fyne.Position, fyne.Size) {
	return fyne.NewPos(0, 24), c.Size().SubtractWidthHeight(0, 24+48)
}

// On a phone a page gets the room between the bars of the system. A page as
// high as the whole canvas lost its lowest buttons.
func TestPagesFitBetweenTheBars(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := phoneWindow{test.NewWindow(widget.NewLabel("under it"))}
	w.SetPadded(false)
	u := &UI{win: w}
	w.Resize(fyne.NewSize(360, 780))
	pop := u.fullPopUp(widget.NewLabel("page"), nil, nil)
	pop.Show()
	for _, size := range []fyne.Size{{Width: 360, Height: 780}, {Width: 780, Height: 360}, {Width: 360, Height: 780}} {
		w.Resize(size)
		// Fyne's mobile driver lays the pop-ups out in the area, the
		// test driver in the whole canvas.
		_, area := w.Canvas().InteractiveArea()
		w.Canvas().Overlays().Top().Resize(area)
		if got := pop.Content.Size(); got != area {
			t.Errorf("on a phone of %v the page is %v, want %v", size, got, area)
		}
	}
}

// The waveform takes the place of the track and the knob, and only of them:
// the bar keeps its height and hears taps as before.
func TestBarWave(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	got := -1.0
	b := newBar(false, 64, func(f float64) { got = f })
	test.WidgetRenderer(b)
	min := b.MinSize()
	b.Resize(fyne.NewSize(800, 64))
	b.set(0.5, true)
	points := make([]byte, 400)
	points[200] = 255
	b.setWave(points)
	shown := func() (n, played int) {
		for _, c := range b.cols {
			if c.Visible() {
				n++
				if c.FillColor == b.fill {
					played++
				}
			}
		}
		return n, played
	}
	n, played := shown()
	if n < 100 || played != (n+1)/2 {
		t.Errorf("%d columns, %d played; want half of over 100", n, played)
	}
	if b.track.Visible() || b.knob.Visible() || b.MinSize() != min {
		t.Error("the plain bar shows beside the waveform, or the height changed")
	}
	loud := b.cols[200*n/400].Size().Height
	if loud < 50 || loud > 64 || b.cols[0].Size().Height > 5 {
		t.Errorf("loud column %v, silent one %v", loud, b.cols[0].Size().Height)
	}
	b.TouchDown(nil)
	b.TouchUp(nil)
	b.Tapped(&fyne.PointEvent{Position: fyne.NewPos(400, 10)})
	if got != 0.5 {
		t.Errorf("a tap in the middle seeks to %v", got)
	}
	b.set(1, true)
	if _, played := shown(); played != n {
		t.Errorf("at the end %d of %d columns are played", played, n)
	}
	// Any width: more columns than points, and hardly any room.
	for _, w := range []float32{4000, 30, 0, 300} {
		b.Resize(fyne.NewSize(w, 64))
	}
	// The radio's buffer, and a song without a waveform.
	b.show(0.5)
	if n, _ := shown(); n != 0 || !b.track.Visible() {
		t.Errorf("%d columns shown for the radio", n)
	}
	b.set(0.5, true)
	b.setWave(nil)
	if n, _ := shown(); n != 0 || !b.track.Visible() || !b.knob.Visible() {
		t.Errorf("%d columns shown without a waveform", n)
	}
}

// Fyne hands a drag to the bar as soon as the pointer is over it, wherever the
// button went down. Only a press on the bar itself may move it.
func TestBarWantsThePress(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	got := -1.0
	b := newBar(false, 64, func(f float64) { got = f })
	test.WidgetRenderer(b)
	b.Resize(fyne.NewSize(800, 64))
	b.set(0.1, true)
	drag := func() { b.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(400, 10)}}) }
	left := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
	still := func(what string) {
		t.Helper()
		if got != -1 || b.value != 0.1 {
			t.Fatalf("%s moved the bar to %v and called %v", what, b.value, got)
		}
	}

	drag()
	b.MouseUp(left)
	b.DragEnd()
	still("a press elsewhere, moved across the bar,")
	b.MouseUp(left)
	b.Tapped(&fyne.PointEvent{Position: fyne.NewPos(400, 10)})
	still("a press elsewhere, lifted on the bar,")
	b.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonTertiary})
	drag()
	b.DragEnd()
	still("the middle button")
	b.TouchDown(nil)
	b.TouchCancel(nil)
	drag()
	b.DragEnd()
	still("a finger that left the bar before it dragged")

	// The bar's own press, mouse and finger. The finger may leave the bar,
	// and the phone tells of no TouchUp after a drag.
	b.MouseDown(left)
	drag()
	b.MouseUp(left)
	b.DragEnd()
	if got != 0.5 {
		t.Errorf("a drag with the mouse seeks to %v", got)
	}
	got = -1
	b.TouchDown(nil)
	drag()
	b.TouchCancel(nil)
	drag()
	b.DragEnd()
	if got != 0.5 {
		t.Errorf("a drag with a finger seeks to %v", got)
	}
	// Nothing of it is left for the next press.
	b.set(0.1, true)
	got = -1
	drag()
	b.DragEnd()
	still("a press elsewhere, after a drag on the bar,")
}

// A bar with steps has its knob on one of them all through a drag and after a
// tap, and tells of the same place.
func TestBarSteps(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	moved, got := -1.0, -1.0
	b := newBar(false, 44, func(f float64) { got = f }).stepped(10)
	b.onMove = func(f float64) { moved = f }
	test.WidgetRenderer(b)
	b.Resize(fyne.NewSize(1000+2*barKnob, 44))
	at := func(x float32) fyne.PointEvent { return fyne.PointEvent{Position: fyne.NewPos(barKnob+x, 10)} }

	b.TouchDown(nil)
	for _, c := range []struct {
		x    float32
		want float64
	}{{260, 0.3}, {340, 0.3}, {360, 0.4}, {-50, 0}, {1200, 1}, {740, 0.7}} {
		b.Dragged(&fyne.DragEvent{PointEvent: at(c.x)})
		if b.drawn != c.want || moved != c.want {
			t.Errorf("a finger at %v draws the knob at %v and tells %v, want %v", c.x, b.drawn, moved, c.want)
		}
	}
	b.DragEnd()
	if got != 0.7 {
		t.Errorf("the drag ends at %v, want 0.7", got)
	}
	b.TouchDown(nil)
	b.TouchUp(nil)
	tap := at(120)
	b.Tapped(&tap)
	if b.drawn != 0.1 || got != 0.1 {
		t.Errorf("a tap draws the knob at %v and sets %v, want 0.1", b.drawn, got)
	}
	// From outside, a value between two steps stays what it is.
	b.set(0.25, true)
	if b.drawn != 0.25 {
		t.Errorf("a value between two steps is drawn at %v", b.drawn)
	}
}

// A jump of the song's position is seen as a short glide, everything else is
// drawn where it is. The test driver runs an animation to its end at once, so
// the way between is looked at by hand.
func TestBarGlides(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	for _, wave := range [][]byte{nil, make([]byte, 400)} {
		b := newBar(false, 64, func(float64) {}).gliding()
		test.WidgetRenderer(b)
		b.Resize(fyne.NewSize(800, 64))
		b.setWave(wave)
		b.set(0.2, true)
		// mid puts the bar on its way from 0.2 to its value.
		mid := func(f float32) {
			b.from, b.slide = 0.2, fyne.NewAnimation(barGlide, b.glideTo)
			b.glideTo(f)
		}
		near := func(what string, want float64) {
			t.Helper()
			if math.Abs(b.drawn-want) > 1e-6 {
				t.Errorf("%s: drawn at %v, want %v", what, b.drawn, want)
			}
		}
		b.set(0.6, true)
		mid(0.5)
		near("half the way", 0.4)
		if wave != nil && b.played != b.playedCols(b.waveCols(800)) {
			t.Error("the waveform does not follow")
		} else if x := b.knob.Position().X; wave == nil && (x < 300 || x > 310) {
			t.Errorf("the knob is at %v", x)
		}
		// The song plays on, and the aim with it.
		b.set(0.602, true)
		near("the aim moved", 0.4)
		b.glideTo(0.5)
		near("half the way to the new aim", 0.401)
		b.glideTo(1)
		near("the end", 0.602)
		if b.slide != nil {
			t.Error("it never ends")
		}
		b.set(0.604, true)
		near("the song playing on", 0.604)
		// The radio takes the bar in the middle of a glide.
		mid(0.3)
		b.show(0.9)
		b.glideTo(0.5)
		near("the radio's buffer", 0.9)
	}
}

// What starts a glide, and what does not.
func TestBarGlidesForJumpsOnly(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	b := newBar(false, 64, func(float64) {}).gliding()
	test.WidgetRenderer(b)
	b.Resize(fyne.NewSize(800, 64))
	glided := func(do func()) bool {
		b.from = -1 // moveTo sets it when a glide starts
		do()
		return b.from != -1
	}
	at := func(x float32) *fyne.DragEvent {
		return &fyne.DragEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(x, 10)}}
	}
	for _, c := range []struct {
		what string
		do   func()
		want bool
	}{
		{"the first song", func() { b.set(0.5, true) }, false},
		{"playing on", func() { b.set(0.51, true) }, false},
		{"the song before", func() { b.set(0, true) }, true},
		{"back from another tab", func() { b.heard = time.Now().Add(-2 * barPause); b.set(0.4, true) }, false},
		{"a tap", func() { b.TouchDown(nil); b.Tapped(&at(700).PointEvent) }, true},
		{"the start of a drag", func() { b.TouchDown(nil); b.Dragged(at(100)) }, true},
		{"the finger moving on", func() { b.Dragged(at(400)) }, false},
		{"nothing playing", func() { b.DragEnd(); b.set(0, false) }, false},
	} {
		if got := glided(c.do); got != c.want {
			t.Errorf("%s: glides %v", c.what, got)
		}
	}
	vol := newBar(true, 52, func(float64) {})
	vol.Resize(fyne.NewSize(800, 52))
	vol.set(0.1, true)
	vol.set(0.9, true)
	if vol.from != 0 || vol.drawn != 0.9 {
		t.Error("the volume glides")
	}
	vol.TouchDown(nil)
	vol.Tapped(&fyne.PointEvent{Position: fyne.NewPos(400, 10)})
	vol.set(0.8, true)
	if vol.value != 0.8 {
		t.Errorf("after a tap the volume waits at %v", vol.value)
	}
}

// A player steered tells the old position until it has heard of the jump. The
// bar must not go back for it.
func TestBarWaitsForThePlayer(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	b := newBar(false, 64, func(float64) {}).gliding()
	test.WidgetRenderer(b)
	b.Resize(fyne.NewSize(800, 64))
	tap := func() {
		b.set(0.2, true)
		b.TouchDown(nil)
		b.Tapped(&fyne.PointEvent{Position: fyne.NewPos(400, 10)})
	}
	tap()
	b.set(0.201, true)
	b.set(0.203, true)
	if b.value != 0.5 {
		t.Fatalf("back at %v", b.value)
	}
	b.set(0.505, true) // it has jumped
	b.set(0.2, true)   // and this is somebody else's jump
	if b.value != 0.2 {
		t.Errorf("a jump after the own one is ignored: %v", b.value)
	}
	// A player that never jumps is believed in the end.
	tap()
	b.sought = time.Now().Add(-barWait)
	b.set(0.21, true)
	if b.value != 0.21 {
		t.Errorf("the bar stays at %v, where the song is not", b.value)
	}
}

// unmeasured plays a song whose length is not known.
type unmeasured struct {
	Controller
	length time.Duration
}

func (c *unmeasured) NowPlaying() (db.Track, audio.Status, bool) {
	return db.Track{Title: "Mix"}, audio.Status{Current: 1, Position: 17 * time.Second, Length: c.length}, true
}

// A song without a length left the bar where the song before was, and the
// time said "0:17 / 0:00" (26.12.2026).
func TestPlayingWithoutALength(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	c := &unmeasured{length: 34 * time.Second}
	u := &UI{grabMouse: true, player: c}
	p := u.buildPlaying()
	p.update()
	if p.clock.Text != "0:17 / 0:34" || p.seek.value != 0.5 || !p.seek.enabled {
		t.Fatalf("time %q, bar at %v", p.clock.Text, p.seek.value)
	}
	c.length = 0
	p.update()
	if p.clock.Text != "0:17" || p.seek.value != 0 || p.seek.enabled {
		t.Errorf("time %q, bar at %v, enabled %v; want 0:17 and an empty bar that does nothing",
			p.clock.Text, p.seek.value, p.seek.enabled)
	}
}
