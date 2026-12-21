package ui

import (
	"context"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"multiplayer/internal/mouse"
)

// mouseArea is the player's control by mouse on a desktop: right click for
// the next song, the wheel for the volume. The kitchen panel does it
// differently (startMouse): there the mouse is no pointer at all, and its
// left button is play/pause.
//
// A left click does nothing here. On a desktop the pointer can reach the
// play button, and a song that stops because somebody clicked somewhere on
// the window to focus it is a surprise. (It used to pause.)
//
// It lies beneath the Playing tab's content, in a stack. Fyne hands a click to
// the topmost widget that takes it, so the buttons and the position bar keep
// their own clicks, and only a click on bare ground gets here - labels take
// none. The wheel is taken by nothing else on that tab, so it works over the
// buttons too.
type mouseArea struct {
	widget.BaseWidget
	u *UI
}

func newMouseArea(u *UI) *mouseArea {
	m := &mouseArea{u: u}
	m.ExtendBaseWidget(m)
	return m
}

func (m *mouseArea) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(&fyne.Container{})
}

func (m *mouseArea) TappedSecondary(*fyne.PointEvent) { m.u.player.Next() }

func (m *mouseArea) Scrolled(ev *fyne.ScrollEvent) {
	if m.u.setVolume != nil {
		m.u.setVolume(volumeAfterScroll(m.u.player.Volume(), ev.Scrolled.DY))
	}
}

// startMouse hands the mouse to package mouse (Options.GrabMouse). Its
// handlers run on the reader's goroutine; what touches the interface goes
// through do.
func (u *UI) startMouse(ctx context.Context) {
	mouse.Watch(ctx, u.log, mouse.Handlers{
		// Somebody is there: keep the panel lit, or light it. Unlike a tap in
		// the dark, which only wakes the panel, the click then does its work
		// as well - nobody picks the mouse up to press something by accident.
		Activity: func() {
			do(func() {
				if b := u.blank; b != nil {
					if b.dark() {
						b.wake()
					} else {
						b.touched()
					}
				}
			})
		},
		// The mouse at the panel plays what the panel's speakers play,
		// whatever its screen steers: whoever presses it stands in front
		// of them. That is the panel's own Walze, or the virtual player
		// that has the speakers.
		Left:  func() { do(func() { u.speakers().TogglePause() }) },
		Right: func() { do(func() { u.speakers().Next() }) },
		Wheel: func(notches int) {
			do(func() {
				c := u.speakers()
				v := volumeAfterNotches(c.Volume(), float64(notches))
				if u.setVolume != nil && c == u.player {
					u.setVolume(v)
				} else {
					c.SetVolume(v)
				}
			})
		},
	})
}

const (
	// wheelNotch is how far Fyne's scroll distance goes for one notch of the
	// wheel on Linux and Windows (scrollSpeed in its GLFW driver).
	wheelNotch = 25
	// wheelStep is the volume change for one notch: 20 notches from silence
	// to full.
	wheelStep = 0.05
	// wheelMax bounds one event: Fyne accelerates a fast spin, and one event
	// should not throw the volume from one end to the other.
	wheelMax = 0.15
)

// volumeAfterScroll turns a scroll distance into a new volume. Scrolling up
// (dy > 0) is louder.
func volumeAfterScroll(v float64, dy float32) float64 {
	return volumeAfterNotches(v, float64(dy)/wheelNotch)
}

// volumeAfterNotches is the same for a count of wheel notches, as the kernel
// reports them.
func volumeAfterNotches(v, notches float64) float64 {
	d := notches * wheelStep
	d = max(-wheelMax, min(wheelMax, d))
	return max(0, min(1, v+d))
}
