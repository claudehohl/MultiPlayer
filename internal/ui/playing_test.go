package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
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
	pop := u.fullPopUp(widget.NewLabel("page"))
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
	pop := u.fullPopUp(widget.NewLabel("page"))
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
