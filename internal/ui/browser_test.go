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

// With one column, on a phone held upright, a folder opens in place of the
// list it is in, and the way up leads to the list of the sources.
func TestOneColumn(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kitchenTheme{})
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	folder := func(src, parent int64, path, name string) int64 {
		t.Helper()
		f, err := d.BeginFolder(src, parent, path, name, 1)
		if err != nil {
			t.Fatal(err)
		}
		song := db.Track{Path: path + "/song.mp3", Filename: "song.mp3", Title: "Song in " + name}
		if err := f.Put(song); err != nil {
			t.Fatal(err)
		}
		if err := f.Commit(); err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	src, err := d.AddSource("file:///music", "", "")
	if err != nil {
		t.Fatal(err)
	}
	music := folder(src, 0, "", "Music")
	folder(src, music, "Abba", "Abba")
	venn := folder(src, music, "Venn", "Venn")
	folder(src, venn, "Venn/Harbour", "Harbour")

	u := &UI{db: d, drag: newDragLayer(), rootNames: map[int64]string{}}
	u.keyboard = u.newKeyboard(func() {})
	u.win = test.NewWindow(nil)
	defer u.win.Close()
	b := u.buildBrowser()
	rows := func() string {
		s := ""
		for _, e := range b.right {
			if e.folder != nil {
				s += "[" + e.folder.Name + "]"
			} else {
				s += "(" + e.track.Title + ")"
			}
		}
		return s
	}
	want := func(when, list string, up bool) {
		t.Helper()
		if got := rows(); got != list || b.parent.disabled == up {
			t.Errorf("%s: %s, the way up is off: %v; want %s", when, got, b.parent.disabled, list)
		}
	}

	b.reload() // two columns, as before the first layout
	b.setOne(true)
	want("start", "[Abba][Venn](Song in Music)", true)
	b.tapRight(1)
	want("in Venn", "[Harbour](Song in Venn)", true)
	b.tapRight(0)
	want("in Harbour", "(Song in Harbour)", true)
	b.up()
	b.up()
	want("up twice", "[Abba][Venn](Song in Music)", true)
	b.up()
	want("the top", "[Music]", false)
	b.reload()
	want("the top, read again", "[Music]", false)
	b.up()
	want("up from the top", "[Music]", false)

	// Turned on its side at the top, and back while in a folder.
	b.setOne(false)
	if b.selected != music || len(b.left) != 1 {
		t.Errorf("across: folder %d chosen of %d, want %d", b.selected, len(b.left), music)
	}
	b.tapRight(1)
	b.setOne(true)
	want("turned back in Venn", "[Harbour](Song in Venn)", true)

	// A folder found by searching opens like any other.
	b.query = "abba"
	b.right = []entry{{folder: &db.Folder{ID: venn, ParentID: music, SourceID: src, Name: "Venn"}}}
	b.search.Text = "abba"
	b.tapRight(0)
	want("found", "[Harbour](Song in Venn)", true)
	if b.query != "" {
		t.Errorf("still searching for %q", b.query)
	}
}
