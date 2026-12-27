package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/db"
)

// dropBelow stands for the Walze below the library: it takes what is let go
// lower than y.
type dropBelow struct {
	y   float32
	got []payload
}

func (d *dropBelow) over(at fyne.Position, _ payload) bool { return at.Y > d.y }
func (d *dropBelow) leave()                                {}
func (d *dropBelow) drop(_ fyne.Position, p payload)       { d.got = append(d.got, p) }

// On a phone held upright the Walze is below the library. A finger that rests
// on a row picks it up and may then go down; one that goes down at once
// scrolls.
func TestHoldPicksUp(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	walze := &dropBelow{y: 300}
	u := &UI{drag: newDragLayer()}
	u.drag.targets = []dropTarget{walze}
	b := &browser{u: u, left: make([]db.Folder, 100)}
	b.left[0] = db.Folder{ID: 7, Name: "Harbour Lights"}
	b.leftList = widget.NewList(func() int { return len(b.left) },
		func() fyne.CanvasObject { return newFolderRow(b, 0) }, func(widget.ListItemID, fyne.CanvasObject) {})
	b.leftFlick = newListFlick(b.leftList, func() int { return len(b.left) })
	r := newFolderRow(b, 0)
	w := test.NewWindow(b.leftFlick)
	defer w.Close()
	w.Resize(fyne.NewSize(360, 300))
	b.leftFlick.by(200)
	start := b.leftFlick.offset()
	if start == 0 {
		t.Fatal("the list does not scroll: this test checks nothing")
	}

	down := func() { r.TouchDown(&mobile.TouchEvent{}) }
	drag := func(y, dy float32) {
		r.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: fyne.NewPos(50, y)}, Dragged: fyne.Delta{DY: dy}})
	}

	// Held, then straight down onto the Walze.
	down()
	r.pickUp(fyne.NewPos(50, 10))
	if !u.drag.active || !u.drag.ghost.Visible() {
		t.Fatal("holding did not pick the folder up")
	}
	drag(200, 190)
	drag(400, 200)
	r.DragEnd()
	if len(walze.got) != 1 || walze.got[0].folder != 7 || u.drag.ghost.Visible() {
		t.Errorf("dropped %v, label shown %v", walze.got, u.drag.ghost.Visible())
	}
	if o := b.leftFlick.offset(); o != start {
		t.Errorf("the list scrolled from %v to %v meanwhile", start, o)
	}

	// Down at once: a scroll, also when the time runs out during it.
	walze.got = nil
	down()
	press := r.press
	drag(100, 50)
	if r.press == press {
		t.Error("the wait goes on during a scroll")
	}
	r.pickUp(fyne.NewPos(50, 10))
	drag(400, 50)
	b.leftFlick.trail = nil // no coasting on
	r.DragEnd()
	if len(walze.got) != 0 || u.drag.active || b.leftFlick.offset() >= start {
		t.Errorf("dropped %v, carrying %v, list at %v from %v", walze.got, u.drag.active, b.leftFlick.offset(), start)
	}

	// Held and let go without moving: no DragEnd comes. The tap after it
	// does not open the folder (it would need the database, and panic).
	down()
	r.pickUp(fyne.NewPos(50, 10))
	r.TouchUp(nil)
	r.Tapped(nil)
	if u.drag.active || u.drag.ghost.Visible() || r.g.mode != undecided {
		t.Error("the folder is still being carried")
	}
	// The next press is a new one.
	if down(); r.picked {
		t.Error("the next tap is taken for the end of the hold")
	}
	r.TouchUp(nil)
}
