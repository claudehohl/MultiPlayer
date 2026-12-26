package ui

import (
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/driver/mobile"

	"multiplayer/internal/audio"
)

// The next button spins the song while it is held: 2x, up to 10x as the
// finger moves right towards the edge of the window, higher in pitch the way
// a record is (audio/spin.go). Let go, the song plays on from there. A tap
// is still the next song. A prototype.

const (
	// spinHold is how long the button is held before it spins. A tap is
	// shorter; a finger that moves spins at once.
	spinHold = 300 * time.Millisecond
	// spinMin is the speed held without moving, and the least to the left.
	spinMin = 2.0
	// spinRenew is how often the speed is asked for again while held: the
	// player lets go by itself a second after the last (player.Spin).
	spinRenew = 300 * time.Millisecond
	// spinEdge is how far from the window's right edge the speed is
	// audio.SpinMax.
	spinEdge = 16 * zoom
	// spinWait is how long, after letting go of a virtual player's song,
	// the speed may take to glide back before the spot is sent.
	spinWait = time.Second
)

// spinSpeed is the speed for a finger at x: spinMin at the button's
// middle x0 and to the left of it, audio.SpinMax at the window's right
// edge xmax, in even steps of pitch between - finer where it is slow.
func spinSpeed(x, x0, xmax float32) float64 {
	f := 0.0
	if xmax > x0 {
		f = float64((x - x0) / (xmax - x0))
	}
	f = max(0, min(1, f))
	return spinMin * math.Pow(audio.SpinMax/spinMin, f)
}

// spinButton is a button that, besides being tapped, can be held and
// dragged (on the Pi a touch comes as a mouse: desktop.Mouseable; on a
// phone mobile.Touchable).
type spinButton struct {
	button
	u *UI

	// held: the finger is down. spinning: the song spins at speed, through
	// spin, which end lets go of. spun: this press spun, so the tap that
	// may follow its release is no next song.
	held, spinning, spun bool
	speed                float64
	spin                 func(float64)
	end                  func()
	x0, xmax             float32
	gen                  int // the press, for timers of an earlier one
}

func newSpinButton(u *UI, icon fyne.Resource, onTap func()) *spinButton {
	b := &spinButton{u: u}
	b.button.init("", icon, onTap)
	b.button.big(64)
	b.ExtendBaseWidget(b)
	return b
}

var (
	_ desktop.Mouseable = (*spinButton)(nil)
	_ mobile.Touchable  = (*spinButton)(nil)
	_ fyne.Draggable    = (*spinButton)(nil)
	_ fyne.Tappable     = (*spinButton)(nil)
)

// MouseDown spins with the left button only, which is also what a finger on
// the Pi's panel arrives as.
func (b *spinButton) MouseDown(ev *desktop.MouseEvent) {
	if ev.Button == desktop.MouseButtonPrimary {
		b.press()
	}
}
func (b *spinButton) MouseUp(*desktop.MouseEvent)  { b.release() }
func (b *spinButton) TouchDown(*mobile.TouchEvent) { b.press() }
func (b *spinButton) TouchUp(*mobile.TouchEvent)   { b.release() }
func (b *spinButton) TouchCancel(*mobile.TouchEvent) {
	b.release()
}

// Tapped is the next song, unless the press spun.
func (b *spinButton) Tapped(ev *fyne.PointEvent) {
	if b.spun || b.spinning {
		return
	}
	b.button.Tapped(ev)
}

func (b *spinButton) press() {
	if b.disabled {
		return
	}
	b.gen++
	b.held, b.spun = true, false
	gen := b.gen
	time.AfterFunc(spinHold, func() {
		do(func() {
			if b.gen == gen && b.held && !b.spinning {
				b.start(spinMin)
			}
		})
	})
}

// Dragged sets the speed by where the finger is; one that moves before
// spinHold spins at once.
func (b *spinButton) Dragged(ev *fyne.DragEvent) {
	if !ev.AbsolutePosition.IsZero() && fyne.CurrentDevice().IsMobile() {
		// The phone's driver coasting on after the finger lifted (flick.go):
		// the finger is gone.
		ev.Dragged = fyne.Delta{}
		b.release()
		return
	}
	if !b.held {
		return
	}
	x := dragAt(b, ev).X
	if !b.spinning {
		b.start(spinMin)
	}
	if b.spinning {
		b.setSpeed(spinSpeed(x, b.x0, b.xmax))
	}
}

func (b *spinButton) DragEnd() { b.release() }

// start spins the player steered, if it can be: not a radio, not paused,
// and on a virtual player only where this player's speakers play it.
func (b *spinButton) start(speed float64) {
	spin, end := b.u.spinTarget()
	if spin == nil {
		return
	}
	b.spin, b.end = spin, end
	b.spinning, b.spun = true, true
	d := fyne.CurrentApp().Driver()
	b.x0 = d.AbsolutePositionForObject(b).X + b.Size().Width/2
	b.xmax = b.x0
	if c := d.CanvasForObject(b); c != nil {
		// A little short of the edge: a finger, or the pointer on the
		// Pi, does not reach its last pixel.
		b.xmax = c.Size().Width - spinEdge
	}
	b.speed = 0
	b.setSpeed(speed)
	b.bg.FillColor = colAccent
	b.bg.Refresh()
	gen := b.gen
	go func() {
		t := time.NewTicker(spinRenew)
		defer t.Stop()
		for range t.C {
			stop := false
			do(func() {
				if b.gen != gen || !b.spinning {
					stop = true
					return
				}
				b.spin(b.speed)
			})
			if stop {
				return
			}
		}
	}()
}

// setSpeed asks for a speed, unless it differs too little from the last
// to be worth a message: the ticker sends it again anyway.
func (b *spinButton) setSpeed(s float64) {
	if b.speed > 0 && math.Abs(s-b.speed)/b.speed < 0.05 {
		return
	}
	b.speed = s
	b.spin(s)
	if p := b.u.playing; p != nil {
		p.spinSpeed = s
		p.update()
	}
}

// release ends the press, and the spinning if it spun. It may come more
// than once (MouseUp and DragEnd, TouchUp and the coasting).
func (b *spinButton) release() {
	b.held = false
	if !b.spinning {
		return
	}
	b.spinning = false
	b.spin(0)
	if b.end != nil {
		b.end()
	}
	b.spin, b.end = nil, nil
	b.bg.FillColor = b.fill
	b.bg.Refresh()
	if p := b.u.playing; p != nil {
		p.spinSpeed = 0
		p.update()
	}
}

// spinTarget says how the next button spins what is steered: spin sets
// the speed, end (may be nil) follows letting go. nil when it cannot.
//
// A virtual player spins on this player alone, and only if its speakers
// play it: there would be nothing to hear otherwise. Let go, the leader
// is told where the song got to (seekAt), and every member jumps there.
func (u *UI) spinTarget() (spin func(float64), end func()) {
	if _, st, ok := u.player.NowPlaying(); !ok || st.Paused || st.Live {
		return nil, nil
	}
	if u.steerVP == "" {
		p := u.player
		return p.Spin, nil
	}
	if u.vs == nil || u.vs.Speakers() != u.steerVP {
		return nil, nil
	}
	seeker, ok := u.player.(interface{ SeekAt(time.Duration, int64) })
	if !ok {
		return nil, nil
	}
	local := u.local
	return local.Spin, func() {
		// The speed glides back to 1 first: the leader plans on from the
		// spot at the song's own speed.
		go func() {
			for t := time.Now(); local.Spinning() && time.Since(t) < spinWait; {
				time.Sleep(20 * time.Millisecond)
			}
			if pos, at, ok := local.LaneSpot(); ok {
				seeker.SeekAt(pos, at)
			}
		}()
	}
}
