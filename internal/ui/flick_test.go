package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
)

// A page that scrolls (the Sources) coasts like the lists. On a phone Fyne's
// scroll container takes drags itself, so what lies in it must take them first
// and hand them to the flick. And the finger that stops the page presses no
// button.
func TestPagesCoast(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	pressed := 0
	box := container.NewVBox()
	for range 40 {
		box.Add(newButton("Hide", nil, func() { pressed++ }))
	}
	s := container.NewVScroll(box)
	f := newScrollFlick(s)
	w := test.NewWindow(f)
	defer w.Close()
	w.Resize(fyne.NewSize(360, 300))

	inner, ok := s.Content.(fyne.Draggable)
	if !ok {
		t.Fatal("the scroll container's content does not take drags")
	}
	inner.Dragged(&fyne.DragEvent{Dragged: fyne.Delta{DY: -50}})
	if f.offset() != 50 || !f.held {
		t.Errorf("dragged by 50: at %v, held %v", f.offset(), f.held)
	}
	// The whole page can be reached: the pad is as high as what is in it.
	f.by(1e6)
	if want := box.MinSize().Height - s.Size().Height; f.offset() != want {
		t.Errorf("the end is at %v, want %v", f.offset(), want)
	}
	f.held = false

	b := box.Objects[0].(*button)
	f.coasting = true
	f.TouchDown(nil)
	if b.Tapped(nil); pressed != 0 || f.coasting {
		t.Errorf("stopping the page: %d pressed, coasting %v", pressed, f.coasting)
	}
	if b.Tapped(nil); pressed != 1 {
		t.Errorf("the tap after it: %d pressed", pressed)
	}
	// A finger that stopped the page and never tapped does not cost a
	// later tap.
	f.coasting = true
	f.TouchDown(nil)
	caughtAt = time.Now().Add(-2 * time.Second)
	if b.Tapped(nil); pressed != 2 {
		t.Errorf("a tap much later: %d pressed", pressed)
	}
}
