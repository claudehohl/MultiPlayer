package ui

import (
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"multiplayer/internal/db"
)

// Every song found says which device it is on, once there is more than one.
func TestDevice(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.SetName("Laptop"); err != nil {
		t.Fatal(err)
	}
	add := func(url string) int64 {
		t.Helper()
		id, err := d.AddSource(url, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	own, share, port := add("file:///music"), add("smb://nas/music/pop"), add("smb://box:4450/music")
	radio := add("http://example.org/stream")

	u := &UI{db: d}
	u.readSources()
	if name, _ := u.device(own); name != "" {
		t.Errorf("alone, the own songs are tagged %q", name)
	}

	phone, err := d.AddPeer("abc", "Phone")
	if err != nil {
		t.Fatal(err)
	}
	u.readSources()
	for _, c := range []struct {
		src   int64
		name  string
		other bool
	}{{own, "Laptop", false}, {share, "nas", false}, {port, "box", false}, {radio, "", false}, {phone, "Phone", true}} {
		if name, other := u.device(c.src); name != c.name || other != c.other {
			t.Errorf("device(%d) = %q, %v; want %q, %v", c.src, name, other, c.name, c.other)
		}
	}
}

// The tag stays inside the row and the text ends before it, however long
// both are - and gets its room back when a recycled row has no tag.
func TestRowTag(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	const width = 258 * zoom // a song's column on the Pi
	r := newRowLook(nil, 0)
	r.addTag()
	r.layout(fyne.NewSize(width, rowHeight))
	r.set("A title that is much too long for the row", "Artist · Album · 3:07", colText, colDim, colSurface, false)
	full := r.title.Size().Width

	for _, name := range []string{"Phone", "The phone of somebody with a very long name"} {
		r.setTag(name, colText)
		if !r.tag.Visible() || r.tag.Text == "" {
			t.Fatalf("no tag for %q", name)
		}
		left, right := r.tagBg.Position().X, r.tagBg.Position().X+r.tagBg.Size().Width
		if right > width {
			t.Errorf("%q: the tag ends at %v, the row at %v", name, right, width)
		}
		if end := r.title.Position().X + r.title.MinSize().Width; end > left {
			t.Errorf("%q: the title ends at %v, the tag begins at %v", name, end, left)
		}
		if w := r.tagBg.Size().Width; w > full*tagShare+1 {
			t.Errorf("%q: the tag is %v wide, of %v", name, w, full)
		}
	}
	if r.setTag("Phone", colText); r.tag.Text != "Phone" {
		t.Errorf("a short name is cut to %q", r.tag.Text)
	}
	r.setTag("", colDim)
	if r.tag.Visible() || r.tagBg.Visible() || r.title.Size().Width != full {
		t.Errorf("without a tag: shown %v, title %v wide, want %v", r.tag.Visible(), r.title.Size().Width, full)
	}
}

// The search words are highlighted whichever way the title writes its umlaut.
func TestMarkUmlaut(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	for _, title := range []string{"N\u00fct isch r\u00e4cht", "Nu\u0308t isch ra\u0308cht"} {
		r := newRowLook(nil, 0)
		r.layout(fyne.NewSize(600, rowHeight))
		r.set(title, "", colText, colDim, colSurface, false)
		r.mark([]string{db.SearchQuery("isch r\u00e4")})
		if !r.marks[0].Visible() {
			t.Errorf("%+q: nothing is highlighted", title)
		}
	}
}
