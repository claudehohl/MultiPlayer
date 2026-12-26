//go:build !android

package ui

import (
	"os"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"github.com/go-gl/glfw/v3.4/glfw"
)

func TestPlaceIsKept(t *testing.T) {
	for _, p := range []place{
		{X: 120, Y: 64, W: 1100, H: 720},
		{X: -1800, Y: -30, W: 812.5, H: 480, Max: true}, // a screen to the left
	} {
		if got, ok := parsePlace(p.String()); !ok || got != p {
			t.Errorf("%v came back as %v, %v", p, got, ok)
		}
	}
	for _, s := range []string{"", "1 2 3", "a b c d e", "0 0 0 0 0", "0 0 -5 400 0", "0 0 NaN NaN 0", "0 0 +Inf 400 0"} {
		if p, ok := parsePlace(s); ok {
			t.Errorf("%q is taken for %v", s, p)
		}
	}
}

func TestReachable(t *testing.T) {
	two := []area{{0, 27, 1920, 1053}, {-1280, 0, 1280, 1024}}
	for _, c := range []struct {
		x, y, w int
		want    bool
	}{
		{100, 100, 1100, true},
		{-1200, 50, 1100, true},
		{-500, 50, 1100, true},   // on both
		{1900, 100, 1100, false}, // 20 pixels to grab
		{-1050, 1100, 1100, false},
		{100, 1070, 1100, false}, // below the task bar
		{2500, 100, 1100, false}, // the screen that was there is gone
	} {
		if got := reachable(c.x, c.y, c.w, two); got != c.want {
			t.Errorf("a window %d wide at %d, %d: reachable %v", c.w, c.x, c.y, got)
		}
	}
	if reachable(0, 0, 800, nil) {
		t.Error("reachable without a screen")
	}
}

func TestFrameWatch(t *testing.T) {
	stored := place{X: 100, Y: 100, W: 1100, H: 720}
	f := frameWatch{kept: stored}
	down := place{X: 105, Y: 124, W: 1100, H: 720}
	if f.look(down) || f.look(down) || f.look(down) {
		t.Fatal("where the window manager put the window counts as a change")
	}
	// Dragged: only where it stops.
	for x := 110; x < 200; x += 10 {
		if f.look(place{X: x, Y: 124, W: 1100, H: 720}) {
			t.Fatal("kept in the middle of a drag")
		}
	}
	there := place{X: 190, Y: 124, W: 1100, H: 720}
	if !f.look(there) || f.kept != there || f.look(there) {
		t.Fatalf("the end of the drag is not kept once: %v", f.kept)
	}
	// Maximized: the size from before stays.
	big := place{X: 0, Y: 27, W: 1920, H: 1053}
	max := big
	max.Max = true
	want := there
	want.Max = true
	if f.look(big) || f.look(max) || !f.look(max) || f.kept != want {
		t.Fatalf("maximized: %v, want %v", f.kept, want)
	}
	if f.look(there) || !f.look(there) || f.kept != there {
		t.Fatalf("back from it: %v", f.kept)
	}
	// Opened maximized, as it was closed: no change.
	f = frameWatch{kept: want}
	if f.look(there) || f.look(max) || f.look(max) || f.kept != want {
		t.Fatalf("opened maximized: %v", f.kept)
	}
}

// fyneWindow is a window of Fyne's desktop driver, never shown.
var fyneWindow fyne.Window

// TestMain makes fyneWindow: Fyne makes windows on the main goroutine only,
// and no test runs there - one that asked for a window waited for ever.
func TestMain(m *testing.M) {
	// GLFW without a display, for a machine that has none.
	glfw.InitHint(glfw.PlatformHint, int(glfw.PlatformNull))
	fyneWindow = app.New().NewWindow("test")
	os.Exit(m.Run())
}

// frame reads a field inside Fyne's window. An update of Fyne that renames it
// must be noticed here, as the player only forgets its window then.
func TestFrameFindsGLFW(t *testing.T) {
	if _, ok := viewport(fyneWindow); !ok {
		t.Fatalf("no GLFW window in Fyne's %T", fyneWindow)
	}
}
