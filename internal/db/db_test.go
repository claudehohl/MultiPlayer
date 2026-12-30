package db

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func open(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// folder stores a folder with songs, as one scan step would.
func folder(t *testing.T, d *DB, src, parent int64, path, name string, gen int64, tracks ...Track) int64 {
	t.Helper()
	b, err := d.BeginFolder(src, parent, path, name, gen)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range tracks {
		if err := b.Put(tr); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Commit(); err != nil {
		t.Fatal(err)
	}
	return b.ID
}

func paths(ts []Track) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Path)
	}
	return out
}

func TestLibrary(t *testing.T) {
	d := open(t)
	src, err := d.AddSource("file:///music", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddSource("file:///music", "", ""); err == nil {
		t.Fatal("the same source twice")
	}
	root := folder(t, d, src, 0, "", "music", 1)
	floyd := folder(t, d, src, root, "Pink Floyd", "Pink Floyd", 1)
	wall := folder(t, d, src, floyd, "Pink Floyd/The Wall", "The Wall", 1,
		Track{Path: "Pink Floyd/The Wall/02 Thin Ice.mp3", Filename: "02 Thin Ice.mp3", Title: "The Thin Ice", Artist: "Pink Floyd", Size: 1, MTime: 1},
		Track{Path: "Pink Floyd/The Wall/01 In the Flesh.mp3", Filename: "01 In the Flesh.mp3", Size: 1, MTime: 1})
	folder(t, d, src, floyd, "Pink Floyd/Empty", "Empty", 1)
	folder(t, d, src, root, "Pink Floyd 2", "Pink Floyd 2", 1,
		Track{Path: "Pink Floyd 2/x.mp3", Filename: "x.mp3", Size: 1, MTime: 1})

	// Before the sweep, while a scan still runs, the empty folder is already
	// left out - and "Pink Floyd 2/" does not count as below "Pink Floyd".
	if subs, _ := d.SubFolders(floyd); len(subs) != 1 || subs[0].ID != wall {
		t.Fatalf("empty folder listed during a scan: %+v", subs)
	}
	folder(t, d, src, root, "Pink Floyd 3", "Pink Floyd 3", 1)
	if subs, _ := d.SubFolders(root); len(subs) != 2 {
		t.Fatalf("root lists %+v", subs)
	}

	if n, err := d.Sweep(src, 1); err != nil || n != 3 {
		t.Fatalf("sweep = %d, %v", n, err)
	}
	subs, _ := d.SubFolders(floyd)
	if len(subs) != 1 || subs[0].ID != wall {
		t.Fatalf("empty folder not pruned: %+v", subs)
	}
	ts, _ := d.FolderTracks(wall)
	if got := paths(ts); got[0] != "Pink Floyd/The Wall/01 In the Flesh.mp3" {
		t.Fatalf("not in file name order: %v", got)
	}
	if ts[0].DisplayTitle() != "01 In the Flesh" || ts[1].DisplayTitle() != "The Thin Ice" {
		t.Fatalf("titles = %q, %q", ts[0].DisplayTitle(), ts[1].DisplayTitle())
	}
	// A folder's songs do not include those of a folder whose name merely
	// starts the same.
	under, _ := d.TracksUnder(floyd)
	if len(under) != 2 {
		t.Fatalf("under Pink Floyd: %v", paths(under))
	}
	all, _ := d.TracksUnder(root)
	if len(all) != 3 {
		t.Fatalf("under root: %v", paths(all))
	}

	found, _ := d.SearchTracks(context.Background(), "THIN ice")
	if len(found) != 1 || found[0].Title != "The Thin Ice" {
		t.Fatalf("search: %v", paths(found))
	}
	// The query is one piece of text, not words found anywhere.
	if phrase, _ := d.SearchTracks(context.Background(), "thin  ice"); len(phrase) != 1 {
		t.Fatalf("search for a phrase: %v", paths(phrase))
	}
	if apart, _ := d.SearchTracks(context.Background(), "ice thin"); len(apart) != 0 {
		t.Fatalf("words found apart: %v", paths(apart))
	}
	// Folders are found in the folder search, not again song by song.
	if byFolder, _ := d.SearchTracks(context.Background(), "wall"); len(byFolder) != 0 {
		t.Fatalf("songs found by their folder's name: %v", paths(byFolder))
	}
	if byFile, _ := d.SearchTracks(context.Background(), "flesh"); len(byFile) != 1 {
		t.Fatalf("search by file name: %v", paths(byFile))
	}
	fs, _ := d.SearchFolders(context.Background(), "floyd")
	if len(fs) != 2 {
		t.Fatalf("folder search: %+v", fs)
	}
}

// The same songs here and on other players: the own ones come first, then one
// player after the other - although their paths, which start with a number,
// sort before the own.
func TestSearchListsOwnSongsFirst(t *testing.T) {
	d := open(t)
	phone, _ := d.AddPeer("abc", "Phone")
	own, _ := d.AddSource("file:///m", "", "")
	tablet, _ := d.AddPeer("def", "Tablet")
	song := func(path, file string) Track {
		return Track{Path: path + file, Filename: file, Artist: "Venn", Album: "Lights", Size: 1, MTime: 1}
	}
	for _, src := range []int64{phone, own, tablet} {
		pre := "1/"
		if src == own {
			pre = "Venn/"
		}
		folder(t, d, src, 0, "", "m", 1, song(pre, "1 Tide.mp3"), song(pre, "2 Boats.mp3"))
	}
	// Another artist still comes after all of them.
	folder(t, d, own, 0, "", "m", 1, Track{Path: "z.mp3", Filename: "z.mp3", Artist: "Wren", Album: "Lights", Size: 1, MTime: 1})

	type hit struct {
		src  int64
		file string
	}
	var got []hit
	found, err := d.SearchTracks(context.Background(), "lights")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		got = append(got, hit{f.SourceID, f.Filename})
	}
	want := []hit{{own, "1 Tide.mp3"}, {own, "2 Boats.mp3"}, {phone, "1 Tide.mp3"}, {phone, "2 Boats.mp3"},
		{tablet, "1 Tide.mp3"}, {tablet, "2 Boats.mp3"}, {own, "z.mp3"}}
	if !slices.Equal(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
}

func TestBoundsGoWhenTheFileChanges(t *testing.T) {
	d := open(t)
	src, _ := d.AddSource("file:///m", "", "")
	root := folder(t, d, src, 0, "", "m", 1, Track{Path: "a.mp3", Filename: "a.mp3", Size: 10, MTime: 5})
	ts, _ := d.FolderTracks(root)
	b := Bounds{Duration: 3 * time.Second, Start: time.Second, End: 2 * time.Second}
	d.SetBounds(ts[0].ID, b)

	folder(t, d, src, 0, "", "m", 2, Track{Path: "a.mp3", Filename: "a.mp3", Size: 10, MTime: 5, Title: "retagged"})
	got, _ := d.Track(ts[0].ID)
	if got.Bounds == nil || *got.Bounds != b {
		t.Fatalf("bounds lost although the file is the same: %+v", got.Bounds)
	}
	folder(t, d, src, 0, "", "m", 3, Track{Path: "a.mp3", Filename: "a.mp3", Size: 11, MTime: 6})
	got, _ = d.Track(ts[0].ID)
	if got.Bounds != nil {
		t.Fatal("bounds kept for a changed file")
	}
}

func TestWaveGoesWithTheFile(t *testing.T) {
	d := open(t)
	src, _ := d.AddSource("file:///m", "", "")
	file := func(gen, size int64) Track {
		root := folder(t, d, src, 0, "", "m", gen, Track{Path: "a.mp3", Filename: "a.mp3", Size: size, MTime: 5})
		ts, _ := d.FolderTracks(root)
		return ts[0]
	}
	wave := func(id int64) string {
		t.Helper()
		w, err := d.Wave(id)
		if err != nil {
			t.Fatal(err)
		}
		return string(w)
	}
	old := file(1, 10)
	if w := wave(old.ID); w != "" {
		t.Fatalf("a waveform nobody made: %q", w)
	}
	if err := d.SetWave(old, []byte("one")); err != nil {
		t.Fatal(err)
	}
	file(2, 10)
	if w := wave(old.ID); w != "one" {
		t.Fatalf("waveform %q although the file is the same", w)
	}
	now := file(3, 11)
	if w := wave(old.ID); w != "" {
		t.Fatalf("waveform %q kept for a changed file", w)
	}
	// Made from the file as it was, and done only now.
	d.SetWave(old, []byte("late"))
	if w := wave(old.ID); w != "" {
		t.Fatalf("waveform %q of the old file taken for the new one", w)
	}
	d.SetWave(now, []byte("two"))
	if w := wave(now.ID); w != "two" {
		t.Fatalf("waveform %q, want the new one", w)
	}
	if err := d.RemoveSource(src); err != nil {
		t.Fatal(err)
	}
	n := -1
	d.sql.QueryRow(`SELECT COUNT(*) FROM waves`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d waveforms left of songs that are gone", n)
	}
}

func TestWalzeAndSettings(t *testing.T) {
	d := open(t)
	src, _ := d.AddSource("file:///m", "", "")
	root := folder(t, d, src, 0, "", "m", 1,
		Track{Path: "a.mp3", Filename: "a.mp3", Size: 1, MTime: 1},
		Track{Path: "b.mp3", Filename: "b.mp3", Size: 1, MTime: 1})
	ts, _ := d.FolderTracks(root)
	want := []int64{ts[1].ID, ts[0].ID, ts[1].ID}
	if err := d.SaveWalze(want); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Walze(); !reflect.DeepEqual(got, want) {
		t.Fatalf("walze = %v, want %v", got, want)
	}
	// A rescan that no longer finds b takes it off the Walze.
	folder(t, d, src, 0, "", "m", 2, Track{Path: "a.mp3", Filename: "a.mp3", Size: 1, MTime: 1})
	d.Sweep(src, 2)
	if got, _ := d.Walze(); !reflect.DeepEqual(got, []int64{ts[0].ID}) {
		t.Fatalf("walze after rescan = %v", got)
	}

	if d.Setting("x", "def") != "def" {
		t.Fatal("fallback")
	}
	d.SetSetting("x", "1")
	d.SetSetting("x", "2")
	if d.Setting("x", "def") != "2" {
		t.Fatal("setting not updated")
	}

	d.RemoveSource(src)
	if rs, _ := d.Roots(); len(rs) != 0 {
		t.Fatal("folders survived their source")
	}
}

// A folder with an umlaut in its path goes onto the Walze whole, like any
// other - and one whose name merely starts the same stays out.
func TestTracksUnderUmlaut(t *testing.T) {
	d := open(t)
	src, err := d.AddSource("file:///music", "", "")
	if err != nil {
		t.Fatal(err)
	}
	root := folder(t, d, src, 0, "", "music", 1)
	jorma := folder(t, d, src, root, "jorma", "jorma", 1)
	luegner := folder(t, d, src, jorma, "jorma/Lügner", "Lügner", 1,
		Track{Path: "jorma/Lügner/01 a.mp3", Filename: "01 a.mp3", Size: 1, MTime: 1},
		Track{Path: "jorma/Lügner/02 b.mp3", Filename: "02 b.mp3", Size: 1, MTime: 1})
	folder(t, d, src, jorma, "jorma/Lügnerin", "Lügnerin", 1,
		Track{Path: "jorma/Lügnerin/c.mp3", Filename: "c.mp3", Size: 1, MTime: 1})
	if got, _ := d.TracksUnder(luegner); len(got) != 2 {
		t.Fatalf("under Lügner: %v", paths(got))
	}
	if got, _ := d.TracksUnder(jorma); len(got) != 3 {
		t.Fatalf("under jorma: %v", paths(got))
	}
}

// "ä" is one character or an "a" with a combining diaeresis, as macOS and some
// taggers write it. Both look the same, so either finds the other.
func TestSearchUmlautBothWays(t *testing.T) {
	const one, two = "r\u00e4cht", "ra\u0308cht"
	d := open(t)
	src, err := d.AddSource("file:///music", "", "")
	if err != nil {
		t.Fatal(err)
	}
	root := folder(t, d, src, 0, "", "music", 1,
		Track{Path: "1.mp3", Filename: "1.mp3", Title: "Isch " + one, Size: 1, MTime: 1},
		Track{Path: "2.mp3", Filename: "2.mp3", Title: "Isch " + two, Size: 1, MTime: 1})
	folder(t, d, src, root, "a", one, 1)
	folder(t, d, src, root, "b", two, 1)
	for _, q := range []string{one, two} {
		if got, _ := d.SearchTracks(context.Background(), "isch "+q); len(got) != 2 {
			t.Errorf("songs for %+q: %v, want both", q, paths(got))
		}
		if got, _ := d.SearchFolders(context.Background(), q); len(got) != 2 {
			t.Errorf("folders for %+q: %d, want 2", q, len(got))
		}
	}
}

// Two sources scanned side by side - every start of the player - write their
// folders at the same time. Neither may fail with SQLITE_BUSY: a batch has to
// wait for the other one's write, not give up.
func TestScansWriteSideBySide(t *testing.T) {
	d := open(t)
	errs := make(chan error, 2)
	for _, url := range []string{"file:///a", "file:///b"} {
		src, err := d.AddSource(url, "", "")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			var root int64
			for i := range 300 {
				p := ""
				parent := root
				if i > 0 {
					p = "f" + itoa(i)
				}
				b, err := d.BeginFolder(src, parent, p, p, 1)
				if err != nil {
					errs <- err
					return
				}
				if i == 0 {
					root = b.ID
				}
				if err := b.Put(Track{Path: p + "/x.mp3", Filename: "x.mp3", Size: 1, MTime: 1}); err != nil {
					b.Rollback()
					errs <- err
					return
				}
				if err := b.Commit(); err != nil {
					errs <- err
					return
				}
			}
			errs <- nil
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

// Copies of other players under the old name (justplay://) are gone after
// the next open, with their songs and Walze rows; everything else stays.
func TestOldPeerSourcesDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	own, _ := d.AddSource("file:///m", "", "")
	old, _ := d.AddSource("justplay://abc", "", "")
	peer, _ := d.AddPeer("def", "W")
	folder(t, d, own, 0, "", "m", 1, Track{Path: "a.mp3", Filename: "a.mp3", Size: 1, MTime: 1})
	folder(t, d, old, 0, "", "Old", 1, Track{Path: "1/b.mp3", Filename: "b.mp3", Size: 1, MTime: 1})
	folder(t, d, peer, 0, "", "W", 1, Track{Path: "1/c.mp3", Filename: "c.mp3", Size: 1, MTime: 1})
	var ids []int64
	for _, src := range []int64{own, old, peer} {
		for _, tr := range tracksOf(t, d, src) {
			ids = append(ids, tr)
		}
	}
	if err := d.SaveWalze(ids); err != nil {
		t.Fatal(err)
	}
	d.Close()

	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	srcs, _ := d.Sources()
	var urls []string
	for _, s := range srcs {
		urls = append(urls, s.URL)
	}
	if len(srcs) != 2 || slices.Contains(urls, "justplay://abc") {
		t.Fatalf("sources %v, want the own one and the multiplayer:// peer", urls)
	}
	w, _ := d.Walze()
	if len(w) != 2 || w[0] != ids[0] || w[1] != ids[2] {
		t.Fatalf("walze %v, want %v without the old copy's song", w, []int64{ids[0], ids[2]})
	}
}

// tracksOf lists the ids of a source's songs.
func tracksOf(t *testing.T, d *DB, src int64) []int64 {
	t.Helper()
	rows, err := d.sql.Query(`SELECT id FROM tracks WHERE source_id = ? ORDER BY id`, src)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}
