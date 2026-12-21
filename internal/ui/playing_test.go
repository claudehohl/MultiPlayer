package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

func TestSplitStreamTitle(t *testing.T) {
	for _, c := range []struct{ in, artist, title string }{
		{"Radio Bern - Gschächnütschlimmers", "Radio Bern", "Gschächnütschlimmers"},
		// Only the first dash splits: titles have dashes of their own.
		{"Queen - Bohemian Rhapsody - Remastered 2011", "Queen", "Bohemian Rhapsody - Remastered 2011"},
		{"Morgensendung", "", "Morgensendung"},
		{"Jay-Z", "", "Jay-Z"},
		{" - Untitled", "", "- Untitled"},
		{"", "", ""},
	} {
		a, ti := splitStreamTitle(c.in)
		if a != c.artist || ti != c.title {
			t.Errorf("splitStreamTitle(%q) = %q, %q; want %q, %q", c.in, a, ti, c.artist, c.title)
		}
	}
}

// TestPlayingFitsThePi: the Pi's screen is 480 high, the tab row takes
// tabBarHeight+1 of it. A page asking for more made the window taller than
// the screen, and the tab row was cut off at the top.
func TestPlayingFitsThePi(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	u := &UI{grabMouse: true}
	p := u.buildPlaying()
	p.artist.SetText("Artist")
	p.title.SetText("Title")
	p.clock.SetText("1:23 / 4:56")
	p.members.SetText("BLUE ▶ · PURPLE ▶ · RGB ▶ · nixos ▶ · Livingroom ▶ · claude-handy (elsewhere)")
	room := float32(480 - tabBarHeight - 1)
	if h := p.root.MinSize().Height; h > room {
		t.Fatalf("Playing asks for %v, the Pi has %v", h, room)
	}
	// In the Pi's room the title stays and the players go first.
	p.root.Resize(fyne.NewSize(800, room))
	p.column.Refresh()
	if !p.title.Visible() || !p.clock.Visible() {
		t.Errorf("title shown %v, time shown %v; want both", p.title.Visible(), p.clock.Visible())
	}
	// With room for everything, everything is shown.
	p.root.Resize(fyne.NewSize(800, 1000))
	p.column.Refresh()
	for _, l := range []*widget.Label{p.artist, p.title, p.clock, p.members} {
		if !l.Visible() {
			t.Errorf("%q hidden with room for it", l.Text)
		}
	}
	// No players line, no room taken.
	p.members.SetText("")
	p.column.Refresh()
	if p.members.Visible() {
		t.Error("empty members line shown")
	}
}
