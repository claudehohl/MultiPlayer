package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
)

// Fyne has no drag and drop between widgets: a drag belongs to the widget it
// started on, from the first movement to the release. So the row that was
// picked up keeps receiving the drag and reports it here, and this works out
// what is under the finger.
//
// What is seen moving is a ghost: a copy of the row's title drawn on a layer
// laid over the whole window. The layer is a plain container, not a pop-up,
// so it takes no input and taps go through it as if it were not there.

// payload is what is being carried: a song, or a folder with everything in
// it.
type payload struct {
	track  int64
	folder int64
	label  string
}

// dropTarget is somewhere a payload can be let go. over is called as the
// finger moves and reports whether the finger is on the target; drop is
// called on release over it.
type dropTarget interface {
	over(abs fyne.Position, p payload) bool
	leave()
	drop(abs fyne.Position, p payload)
}

type dragLayer struct {
	root    *fyne.Container
	ghost   *fyne.Container
	bg      *canvas.Rectangle
	text    *canvas.Text
	targets []dropTarget
	hover   dropTarget
	active  bool
	cargo   payload
}

func newDragLayer() *dragLayer {
	d := &dragLayer{bg: canvas.NewRectangle(colAccent), text: canvas.NewText("", colOnAccent)}
	d.bg.CornerRadius = 8
	d.text.TextSize = textMain
	d.text.TextStyle.Bold = true
	d.ghost = container.NewWithoutLayout(d.bg, d.text)
	d.ghost.Hide()
	d.root = container.NewWithoutLayout(d.ghost)
	return d
}

const ghostMaxWidth = 320 * zoom

// start picks a payload up at a point on the window.
func (d *dragLayer) start(p payload, abs fyne.Position) {
	d.cargo, d.active = p, true
	d.showGhost(p.label, abs)
	d.move(abs)
}

// showGhost puts a label under the finger. The Walze uses the ghost alone
// for moving its rows, which have nowhere else to go.
func (d *dragLayer) showGhost(label string, abs fyne.Position) {
	d.text.Text = fit(label, d.text.TextSize, d.text.TextStyle, ghostMaxWidth-24)
	ts := d.text.MinSize()
	size := fyne.NewSize(ts.Width+24, ts.Height+16)
	d.bg.Resize(size)
	d.text.Move(fyne.NewPos(12, 8))
	d.text.Resize(ts)
	d.ghost.Resize(size)
	d.setColor(colAccent, colOnAccent)
	d.ghost.Show()
	d.moveGhost(abs)
}

// moveGhost keeps the ghost up and to the left of the finger, so the finger
// does not hide what it carries.
func (d *dragLayer) moveGhost(abs fyne.Position) {
	s := d.ghost.Size()
	d.ghost.Move(fyne.NewPos(abs.X-s.Width/2, abs.Y-s.Height-24))
	d.root.Refresh()
}

func (d *dragLayer) hideGhost() {
	d.ghost.Hide()
	d.root.Refresh()
}

func (d *dragLayer) setColor(bg, fg color.Color) {
	if d.bg.FillColor != bg {
		d.bg.FillColor, d.text.Color = bg, fg
		d.bg.Refresh()
		d.text.Refresh()
	}
}

// move follows the finger and tells the targets where it is.
func (d *dragLayer) move(abs fyne.Position) {
	if !d.active {
		return
	}
	d.moveGhost(abs)

	var now dropTarget
	for _, t := range d.targets {
		if t.over(abs, d.cargo) {
			now = t
			break
		}
	}
	if d.hover != nil && d.hover != now {
		d.hover.leave()
	}
	d.hover = now
}

// end lets go. Over a target the payload is dropped there; anywhere else it
// simply goes back.
func (d *dragLayer) end(abs fyne.Position) {
	if !d.active {
		return
	}
	d.active = false
	d.hideGhost()
	for _, t := range d.targets {
		if t.over(abs, d.cargo) {
			t.leave()
			t.drop(abs, d.cargo)
			d.hover = nil
			return
		}
	}
	if d.hover != nil {
		d.hover.leave()
		d.hover = nil
	}
}

// dragAt is where on the window a drag is, o being the object dragged (as
// the canvas knows it: a widget embedded in another is not in its tree, and
// its position comes out as 0,0).
//
// Fyne's mobile driver fills in AbsolutePosition only on release, and a
// finger that stopped before lifting gets no event at all then: everything
// a phone dragged came out at the window's top left corner, and nothing
// landed on the Walze. And on release it is the screen's, status bar
// included, while AbsolutePositionForObject, which the drop targets go by,
// leaves the status bar out. So on a phone it is always worked out from the
// object and Position, relative to it, which is filled in every time.
func dragAt(o fyne.CanvasObject, ev *fyne.DragEvent) fyne.Position {
	if !fyne.CurrentDevice().IsMobile() {
		return ev.AbsolutePosition
	}
	return fyne.CurrentApp().Driver().AbsolutePositionForObject(o).Add(ev.Position)
}

// inside says whether an absolute position lies on an object.
func inside(o fyne.CanvasObject, abs fyne.Position) (fyne.Position, bool) {
	if o == nil || !o.Visible() {
		return fyne.Position{}, false
	}
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(o)
	rel := abs.Subtract(at)
	s := o.Size()
	return rel, rel.X >= 0 && rel.Y >= 0 && rel.X < s.Width && rel.Y < s.Height
}
