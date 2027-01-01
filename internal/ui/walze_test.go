package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"multiplayer/internal/player"
	"multiplayer/internal/queue"
)

// longWalze is a player with a long Walze. Moving or removing a song above the
// one playing gives that one another index, as in the real one.
type longWalze struct {
	Controller
	rows, playing int
	changed       func()
}

func (c *longWalze) View() player.View {
	v := player.View{Rows: make([]player.Row, c.rows), Playing: c.playing}
	for i := range v.Rows {
		v.Rows[i].Kind = queue.Upcoming
	}
	return v
}

func (c *longWalze) Move(from, to int) {
	if from > c.playing && to <= c.playing {
		c.playing++
	}
	c.changed()
}

func (c *longWalze) Remove(i int) bool {
	c.rows--
	if i < c.playing {
		c.playing--
	}
	c.changed()
	return true
}

// Whatever a hand does on the Walze, it stays where it is for centerAfter.
// Only then the song playing comes back to the middle.
func TestWalzeStaysUnderTheHand(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})

	for name, work := range map[string]func(w *walzePanel){
		"nothing": nil,
		"flick": func(w *walzePanel) {
			w.fl.Dragged(&fyne.DragEvent{Dragged: fyne.Delta{DY: -300}})
			w.fl.trail = nil // no coasting on
			w.fl.DragEnd()
		},
		// A finger between two rows, or the mouse wheel: the flick hears
		// nothing of it.
		"scroller": func(w *walzePanel) { w.list.ScrollToOffset(w.list.GetScrollOffset() + 300) },
		"sort": func(w *walzePanel) {
			w.reorderMove(60, fyne.NewPos(20, 200))
			w.reorder.slot = 10
			w.reorderEnd()
		},
		"swipe": func(w *walzePanel) {
			r := newWalzeRow(w)
			r.Resize(fyne.NewSize(300, rowHeight))
			r.idx = 10
			r.Dragged(&fyne.DragEvent{Dragged: fyne.Delta{DX: 200}})
			r.DragEnd()
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := &longWalze{rows: 100, playing: 50}
			u := &UI{player: c, drag: newDragLayer()}
			p := u.buildWalze()
			c.changed = p.update
			w := test.NewWindow(p.root())
			defer w.Close()
			w.Resize(fyne.NewSize(300, 600))
			p.update()
			p.center(false)
			middle := p.list.GetScrollOffset()
			if middle == 0 {
				t.Fatal("the song playing is not in the middle: this test checks nothing")
			}
			if work == nil {
				// Left alone, it follows the next song at once.
				c.playing++
				if p.update(); p.list.GetScrollOffset() <= middle {
					t.Errorf("at %v, and the song before was at %v", p.list.GetScrollOffset(), middle)
				}
				return
			}

			work(p)
			at := p.list.GetScrollOffset()
			c.playing += 3 // and now other songs play
			p.update()
			p.center(false)
			if got := p.list.GetScrollOffset(); got != at {
				t.Fatalf("jumped from %v to %v", at, got)
			}

			past := time.Now().Add(-centerAfter)
			p.fl.touched, p.handled = past, past
			p.fl.held = true // a finger resting on it
			if p.center(false); p.list.GetScrollOffset() != at {
				t.Error("jumped under a resting finger")
			}
			p.fl.held = false
			if p.center(false); p.list.GetScrollOffset() == at {
				t.Error("the song playing does not come back to the middle")
			}
		})
	}
}
