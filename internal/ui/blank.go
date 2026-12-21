package ui

import (
	"context"
	"image/color"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/screen"
)

// blanker switches the backlight off after a while and brings it back on the
// next touch. Taken from GaGa WLED, where a panel that could not be switched
// off was the same complaint as here.
//
// Noticing that somebody is still there is done by reading the input devices
// directly, not through Fyne: a tap lands on whichever widget is under it, and
// there is no way to be told about all of them from up here.
//
// Waking up is done entirely inside Fyne, by a black sheet laid over the
// interface while the panel is dark. That sheet is what the tap hits, so the
// tap that brings the light back cannot also press something - a tap in the
// dark must never skip a song.
type blanker struct {
	u     *UI
	bl    *screen.Backlight
	after time.Duration

	mu    sync.Mutex
	last  time.Time
	sheet *widget.PopUp
}

// blankCheck is how often the idle time is looked at.
const blankCheck = 5 * time.Second

func (u *UI) startBlanking(ctx context.Context, after time.Duration) {
	if after <= 0 {
		return
	}
	bl, err := screen.FindBacklight()
	if err != nil {
		// A development PC has no backlight. Saying so once is enough.
		u.log.Info("no backlight found, the panel stays lit", "error", err)
		return
	}
	// A player that died in the dark - killed, out of memory - left the panel
	// off, and this one would take it for lit: a tap would play or pause
	// instead of waking it. So it starts by lighting it.
	if err := bl.Set(true); err != nil {
		u.log.Warn("cannot switch the backlight on", "error", err)
	}
	b := &blanker{u: u, bl: bl, after: after, last: time.Now()}
	u.blank = b
	screen.WatchInput(ctx, u.log, b.touched)
	go b.run(ctx)
}

// touched runs on an input reader's goroutine and touches nothing but a clock.
func (b *blanker) touched() {
	b.mu.Lock()
	b.last = time.Now()
	b.mu.Unlock()
}

// dark says the panel is off, so nothing on it needs drawing. On the drawing
// goroutine, like everything that reads the backlight's state.
func (b *blanker) dark() bool { return b != nil && b.bl.Dark() }

func (b *blanker) run(ctx context.Context) {
	t := time.NewTicker(blankCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			// Leave the panel lit. A service that stops should not leave a
			// dark display that nothing is left to wake.
			do(func() { b.bl.Set(true) })
			return
		case <-t.C:
			b.mu.Lock()
			idle := time.Since(b.last)
			b.mu.Unlock()
			if idle >= b.after {
				do(func() {
					if !b.bl.Dark() {
						b.sleep()
					}
				})
			}
		}
	}
}

// sleep dims the panel and lays the sheet over it. On the drawing goroutine.
func (b *blanker) sleep() {
	if b.sheet == nil {
		b.sheet = widget.NewModalPopUp(newSheet(b.wake), b.u.win.Canvas())
	}
	b.sheet.Resize(b.u.win.Canvas().Size())
	b.sheet.Show()
	if err := b.bl.Set(false); err != nil {
		b.u.log.Warn("cannot switch the backlight off", "error", err)
		b.sheet.Hide()
	}
}

// wake is what the sheet does when it is tapped. On the drawing goroutine.
func (b *blanker) wake() {
	if err := b.bl.Set(true); err != nil {
		b.u.log.Warn("cannot switch the backlight on", "error", err)
	}
	if b.sheet != nil {
		b.sheet.Hide()
	}
	b.touched()
	b.u.tick() // show the present at once, not a few seconds ago
}

// sheet is the black nothing that covers the interface while the panel is
// dark. Its only job is to be tapped instead of whatever is underneath.
type sheet struct {
	widget.BaseWidget
	onTap func()
}

func newSheet(onTap func()) *sheet {
	s := &sheet{onTap: onTap}
	s.ExtendBaseWidget(s)
	return s
}

func (s *sheet) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Black))
}

func (s *sheet) Tapped(*fyne.PointEvent) { s.onTap() }

// Dragged and DragEnd make a finger that slides count as a tap as well. A
// panel somebody wipes clean, or brushes past, should come back on.
func (s *sheet) Dragged(*fyne.DragEvent) { s.onTap() }
func (s *sheet) DragEnd()                {}
