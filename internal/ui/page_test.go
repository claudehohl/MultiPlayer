package ui

import (
	"errors"
	"math"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Fyne's list finds its top row by dividing the offset by the distance of the
// rows. That has to come out right for every row, on a phone too: with 39.6
// the list jumped by a row while row 29 was at the top.
func TestListPitchIsExact(t *testing.T) {
	wrong := func(pitch float32) int {
		for k := range 100000 {
			if int(math.Floor(float64(float32(k)*pitch/pitch))) != k {
				return k
			}
		}
		return -1
	}
	if k := wrong(39.6); k != 29 {
		t.Errorf("with 39.6 the first wrong row is %d, not 29: this test checks nothing", k)
	}
	pad := theme.SizeNamePadding
	for z, row := range map[float32]float32{1: 60, 0.6: 60 * 0.6} {
		if k := wrong(row + scaled(pad, z)); k >= 0 {
			t.Errorf("zoom %v: row %d is taken for the one before", z, k)
		}
	}
}

// The text of Fyne's widgets is as big as that of the hand-drawn ones.
func TestTextSizes(t *testing.T) {
	for n, want := range map[fyne.ThemeSizeName][2]float32{
		theme.SizeNameText: {20, 12}, theme.SizeNameCaptionText: {15, 9},
	} {
		if a, b := scaled(n, 1), scaled(n, 0.6); a != want[0] || math.Abs(float64(b-want[1])) > 0.01 {
			t.Errorf("%s: %v on the panel, %v on a phone; want %v", n, a, b, want)
		}
	}
}

func TestAskText(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	for _, panel := range []bool{false, true} {
		u := &UI{win: test.NewWindow(widget.NewLabel("under it")), panel: panel}
		u.win.Resize(fyne.NewSize(800, 480))
		var got string
		var fail error
		ask := func() *touchEntry {
			t.Helper()
			got = ""
			u.askText("Name", "", "Küche", "Save", func(s string) error { got = s; return fail })
			e, ok := u.win.Canvas().Focused().(*touchEntry)
			if !ok {
				t.Fatal("the field is not in focus")
			}
			return e
		}
		press := func(e *touchEntry, k fyne.KeyName) { e.TypedKey(&fyne.KeyEvent{Name: k}) }

		// Typing goes on behind the name, and Enter saves.
		e := ask()
		e.TypedRune('2')
		press(e, fyne.KeyReturn)
		if got != "Küche2" || u.page() != nil {
			t.Errorf("Enter saved %q, page open %v", got, u.page() != nil)
		}
		// A name refused leaves the page open; Escape closes it.
		fail = errors.New("no")
		e = ask()
		if press(e, fyne.KeyEnter); u.page() == nil {
			t.Error("the page closed on an error")
		}
		got = ""
		if press(e, fyne.KeyEscape); u.page() != nil || got != "" {
			t.Errorf("Escape: page open %v, saved %q", u.page() != nil, got)
		}
		// The on-screen keyboard is the panel's alone.
		kb := u.newKeyboard(nil)
		if kb.show(e); kb.root.Visible() != panel {
			t.Errorf("panel %v: keyboard shown %v", panel, kb.root.Visible())
		}
	}
}

// With no field in focus the keys are the page's too, the top one's first,
// and never the library's behind it (there is none here: it would panic).
func TestPageKeys(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	u := &UI{win: test.NewWindow(widget.NewLabel("under it"))}
	did := 0
	u.confirm("First?", "Yes", func() { did++ })
	u.confirm("Second?", "Yes", func() { did += 10 })
	u.key(fyne.KeyDown)
	u.key(fyne.KeyTab)
	if u.key(fyne.KeyEscape); did != 0 || u.page() == nil {
		t.Fatalf("after Escape: %d done, page open %v", did, u.page() != nil)
	}
	if u.key(fyne.KeyReturn); did != 1 || u.page() != nil {
		t.Errorf("after Enter: %d done, page open %v", did, u.page() != nil)
	}
}

// The lines of a card follow each other closely and do not overlap, also
// when one wraps.
func TestTightLines(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	name, long := widget.NewLabel("Kitchen"), smallLabel("Online · 1042 songs · copied 27.12.2026 11:21 · 192.168.1.23")
	c := lines(name, long, smallLabel("the end")).(*fyne.Container)
	for _, width := range []float32{800, 200} {
		c.Resize(fyne.NewSize(width, c.MinSize().Height))
		c.Resize(fyne.NewSize(width, c.MinSize().Height))
		m := tightLines{}.margin()
		end := float32(0)
		for _, o := range c.Objects {
			top := o.Position().Y + m
			if math.Abs(float64(top-end)) > 0.1 {
				t.Errorf("%v wide: %q begins at %v, the line before ends at %v", width, o.(*widget.Label).Text, top, end)
			}
			end = o.Position().Y + o.Size().Height - m
		}
		if h := c.Size().Height; math.Abs(float64(h-end)) > 0.1 {
			t.Errorf("%v wide: %v high, the text ends at %v", width, h, end)
		}
	}
	if one := long.MinSize().Height; one < 2*smallLabel("x").MinSize().Height-2*(tightLines{}.margin()) {
		t.Errorf("the long line did not wrap: %v high", one)
	}
}

// Upright the Walze has the whole height beside the library, which is a single
// column. Across, all three are side by side.
func TestSearchUpright(t *testing.T) {
	a, b := widget.NewLabel(""), widget.NewLabel("")
	objs := []fyne.CanvasObject{a, b}
	search := fixedRatio{share: 0.6, upright: 0.5}
	library := libraryLayout{b: &browser{}, upright: true, two: fixedRatio{share: 0.45}}

	search.Layout(objs, fyne.NewSize(360, 670))
	if a.Size().Height != 670 || b.Size().Height != 670 || a.Size().Width != b.Size().Width ||
		b.Position().X < a.Size().Width {
		t.Errorf("upright: library %v, Walze %v at %v", a.Size(), b.Size(), b.Position())
	}
	library.Layout(objs, fyne.NewSize(178, 600))
	if a.Visible() || b.Size() != fyne.NewSize(178, 600) || b.Position() != fyne.NewPos(0, 0) {
		t.Errorf("upright: folders shown %v, songs %v at %v", a.Visible(), b.Size(), b.Position())
	}
	for _, l := range []fyne.Layout{library, search} { // the library first: it shows the folders again
		share := float32(0.6)
		if l == library {
			share = 0.45
		}
		l.Layout(objs, fyne.NewSize(670, 360))
		if !a.Visible() || a.Size().Height != 360 || b.Size().Height != 360 || b.Position().X < a.Size().Width ||
			math.Abs(float64(a.Size().Width/(a.Size().Width+b.Size().Width)-share)) > 0.01 {
			t.Errorf("across: %v and %v at %v, want a share of %v", a.Size(), b.Size(), b.Position(), share)
		}
	}
}
