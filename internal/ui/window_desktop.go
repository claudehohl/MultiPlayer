//go:build !android

package ui

import (
	"reflect"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"github.com/go-gl/glfw/v3.4/glfw"
)

// openWindow shows the window where it was last, or in the middle of the
// screen. A panel's (fullscreen) has no place to remember.
func (u *UI) openWindow(fullscreen bool) {
	if fullscreen {
		u.win.Resize(fyne.NewSize(800, 480))
		u.win.SetFullScreen(true)
		u.win.Show()
		return
	}
	f := &frame{win: u.win, db: u.db, saves: make(chan place, 8), done: make(chan struct{})}
	last, known := parsePlace(u.db.Setting(windowKey, ""))
	if !known {
		last = place{W: firstWindow.Width, H: firstWindow.Height}
	}
	f.watch.kept = last
	u.win.Resize(fyne.NewSize(last.W, last.H))
	// The width is compared in the system's coordinates; Fyne's units are as
	// big or bigger, so this errs towards the middle of the screen.
	if w, ok := u.win.(desktop.Window); ok && known && reachable(last.X, last.Y, int(last.W), screens()) {
		w.RequestPosition(last.X, last.Y)
	} else {
		u.win.CenterOnScreen()
	}
	u.frame = f
	go f.write(f.saves)
	u.win.SetCloseIntercept(f.closing)
	u.win.Show()
	if g := f.glfw(); g != nil {
		if last.Max {
			g.Maximize()
		} else {
			f.fit(g)
		}
	}
}

// screens are the areas a window can be on.
func screens() []area {
	var out []area
	for _, m := range glfw.GetMonitors() {
		x, y, w, h := m.GetWorkarea()
		out = append(out, area{x, y, w, h})
	}
	return out
}

// fit cuts a window down that is bigger than its screen, and puts it in the
// middle. It is done once the window is there: only then its scale is known,
// which Fyne takes from the size of the screen in millimetres.
func (f *frame) fit(g *glfw.Window) {
	w, h := g.GetSize()
	x, y := 0, 0
	if glfw.GetPlatform() != glfw.PlatformWayland {
		x, y = g.GetPos()
	}
	all := screens()
	if len(all) == 0 || w <= 0 || h <= 0 {
		return
	}
	on := all[0] // the first is the primary one
	for _, s := range all {
		if cx, cy := x+w/2, y+h/2; cx >= s.X && cx < s.X+s.W && cy >= s.Y && cy < s.Y+s.H {
			on = s
		}
	}
	if w <= on.W && h <= on.H {
		return
	}
	// A little less than the screen: the title bar and the frame are not
	// part of w and h.
	size := f.win.Canvas().Size()
	size.Width *= min(1, float32(on.W)*0.9/float32(w))
	size.Height *= min(1, float32(on.H)*0.9/float32(h))
	f.win.Resize(size)
	f.win.CenterOnScreen()
}

// now is the place of the window, ok false while it has none: minimized, or
// gone.
func (f *frame) now() (p place, ok bool) {
	g := f.glfw()
	if g == nil || g.GetAttrib(glfw.Iconified) == glfw.True || g.GetAttrib(glfw.Visible) != glfw.True {
		return place{}, false
	}
	size := f.win.Canvas().Size()
	p = place{W: size.Width, H: size.Height, Max: g.GetAttrib(glfw.Maximized) == glfw.True}
	if glfw.GetPlatform() != glfw.PlatformWayland {
		p.X, p.Y = g.GetPos() // Wayland tells no program where it is
	}
	return p, true
}

// glfw is the window below Fyne's, nil if there is none. Fyne can put a window
// somewhere, but does not tell where it is or whether it is maximized. So this
// reads the field that Fyne keeps GLFW's window in. Should a later Fyne name
// it otherwise, the window is only no longer remembered (TestFrameFindsGLFW).
//
// Only for the goroutine that draws, like everything of GLFW.
func (f *frame) glfw() *glfw.Window {
	if v, ok := viewport(f.win); ok {
		return (*glfw.Window)(v.UnsafePointer())
	}
	return nil
}

// viewport is the field, nil in it while the window is not open.
func viewport(win fyne.Window) (v reflect.Value, ok bool) {
	w := reflect.ValueOf(win)
	if w.Kind() != reflect.Pointer || w.IsNil() || w.Elem().Kind() != reflect.Struct {
		return v, false
	}
	v = w.Elem().FieldByName("viewport")
	return v, v.IsValid() && v.Type() == reflect.TypeFor[*glfw.Window]()
}
