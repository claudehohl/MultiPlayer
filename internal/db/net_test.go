package db

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIdentity(t *testing.T) {
	d := open(t)
	id := d.InstanceID()
	if len(id) != 32 || d.InstanceID() != id {
		t.Fatalf("instance id %q not made once", id)
	}
	if d.Name() == "" {
		t.Fatal("no name before one is set")
	}
	if err := d.SetName("  "); err == nil {
		t.Fatal("an empty name was taken")
	}
	d.SetName("Küche")
	if d.Name() != "Küche" {
		t.Fatalf("name %q", d.Name())
	}
	d.SetSettingList("hidden", []string{"a", "b"})
	if got := d.SettingList("hidden"); len(got) != 2 || got[1] != "b" {
		t.Fatalf("list %v", got)
	}
	if got := d.SettingList("none"); len(got) != 0 {
		t.Fatalf("empty list %v", got)
	}
}

// A player's own music is exported with its bounds, and without what must
// not leave it: passwords, stations, music copied from other players.
func TestExport(t *testing.T) {
	d := open(t)
	share, _ := d.AddSource("smb://nas/music", "me", "secret")
	root := folder(t, d, share, 0, "", "music", 1)
	folder(t, d, share, root, "Rock", "Rock", 1,
		Track{Path: "Rock/a.mp3", Filename: "a.mp3", Title: "A", Size: 10, MTime: 5})
	folder(t, d, share, 0, "", "music", 1, Track{Path: "top.flac", Filename: "top.flac", Size: 1, MTime: 1})
	tr, _ := d.OwnTrack(share, "Rock/a.mp3")
	d.SetBounds(tr.ID, Bounds{Duration: 3 * time.Second, Start: 100 * time.Millisecond, End: 2900 * time.Millisecond})

	radio, _ := d.AddStation("Radio", "http://radio/x")
	folder(t, d, radio, 0, "", "Radio", 1, Track{Path: "http://radio/x", Filename: "Radio"})
	peer, _ := d.AddPeer("abc", "Workstation")
	proot := folder(t, d, peer, 0, "", "Workstation", 1)
	folder(t, d, peer, proot, "7", "theirs", 1, Track{Path: "7/b.mp3", Filename: "b.mp3", Size: 1, MTime: 1})

	ex, err := d.Export()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ex)
	for _, bad := range []string{"secret", "nas", "radio", "b.mp3", "Workstation"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("export has %q: %s", bad, raw)
		}
	}
	if len(ex.Sources) != 1 || ex.Sources[0].Name != "music" || len(ex.Folders) != 1 || len(ex.Tracks) != 2 {
		t.Fatalf("export %s", raw)
	}
	for _, et := range ex.Tracks {
		if et.Path == "Rock/a.mp3" && (len(et.Bounds) != 3 || et.Bounds[2] != 2900) {
			t.Errorf("bounds not exported: %+v", et)
		}
	}
	if _, err := d.OwnTrack(peer, "7/b.mp3"); err == nil {
		t.Error("a copied song is handed out as one's own")
	}
	if _, err := d.OwnTrack(share, "Rock/../../etc/passwd"); err == nil {
		t.Error("a path not in the library is found")
	}
}

// Keys name a song the same way on its owner and on a copy, and resolve
// back to the song on either side.
func TestKeys(t *testing.T) {
	owner, copy := open(t), open(t)
	src, _ := owner.AddSource("file:///m", "", "")
	root := folder(t, owner, src, 0, "", "m", 1, Track{Path: "x.mp3", Filename: "x.mp3", Size: 1, MTime: 1})
	_ = root
	own, _ := owner.OwnTrack(src, "x.mp3")
	k, err := owner.KeyOf(own.ID)
	if err != nil {
		t.Fatal(err)
	}
	if k.Instance != owner.InstanceID() || !strings.HasSuffix(k.Path, "/x.mp3") {
		t.Fatalf("key %+v", k)
	}

	peer, _ := copy.AddPeer(owner.InstanceID(), "Owner")
	proot := folder(t, copy, peer, 0, "", "Owner", 1)
	folder(t, copy, peer, proot, strings.Split(k.Path, "/")[0], "m", 1, Track{Path: k.Path, Filename: "x.mp3", Size: 1, MTime: 1})

	copied, err := copy.Resolve(k)
	if err != nil {
		t.Fatal(err)
	}
	if k2, _ := copy.KeyOf(copied); k2 != k {
		t.Fatalf("the copy names it %+v, the owner %+v", k2, k)
	}
	if back, err := owner.Resolve(k); err != nil || back != own.ID {
		t.Fatalf("owner resolves to %d, %v", back, err)
	}
	if _, err := owner.Resolve(Key{Instance: "nobody", Path: "1/x.mp3"}); err == nil {
		t.Fatal("a song from an unknown player resolved")
	}
}

// The library version moves with one's own music, not with copies of
// others' - two players would fetch from each other forever.
func TestLibraryVersion(t *testing.T) {
	d := open(t)
	v0 := d.LibraryVersion()
	peer, _ := d.AddPeer("abc", "W")
	folder(t, d, peer, 0, "", "W", 1, Track{Path: "1/a.mp3", Filename: "a.mp3", Size: 1, MTime: 1})
	if d.LibraryVersion() != v0 {
		t.Fatal("a copy of another player changed the version")
	}
	src, _ := d.AddSource("file:///m", "", "")
	folder(t, d, src, 0, "", "m", 1, Track{Path: "a.mp3", Filename: "a.mp3", Size: 1, MTime: 1})
	v1 := d.LibraryVersion()
	if v1 == v0 {
		t.Fatal("a new song left the version")
	}
	d.Sweep(src, 2)
	if d.LibraryVersion() == v1 {
		t.Fatal("a song gone left the version")
	}
	d.SetPeerName(peer, "Workstation")
	if roots, _ := d.Roots(); roots[0].Name != "Workstation" {
		t.Fatalf("peer root not renamed: %+v", roots)
	}
}

// While an own source is scanned the version holds still, and moves on
// once the scan ends; another player's copy holds nothing back.
func TestLibraryVersionWaitsForScan(t *testing.T) {
	d := open(t)
	src, _ := d.AddSource("file:///m", "", "")
	peer, _ := d.AddPeer("abc", "W")
	v0 := d.LibraryVersion()
	copying := d.Scanning(peer)
	done := d.Scanning(src)
	folder(t, d, src, 0, "", "m", 1, Track{Path: "a.mp3", Filename: "a.mp3", Size: 1, MTime: 1})
	if d.LibraryVersion() != v0 {
		t.Fatal("the version moved while the source was being scanned")
	}
	copying()
	if d.LibraryVersion() != v0 {
		t.Fatal("the end of a copy moved the version while the own scan ran")
	}
	done()
	v1 := d.LibraryVersion()
	if v1 == v0 {
		t.Fatal("the version did not move at the end of the scan")
	}
	done() // twice is once
	folder(t, d, src, 0, "", "m", 2, Track{Path: "b.mp3", Filename: "b.mp3", Size: 1, MTime: 1})
	if d.LibraryVersion() == v1 {
		t.Fatal("a change with no scan running left the version")
	}
}

// SQLite gives the ids of removed songs to new ones: the key kept for an id
// must not outlive its song.
func TestKeyOfAReusedID(t *testing.T) {
	d := open(t)
	add := func(name string) int64 {
		src, _ := d.AddSource("file:///"+name, "", "")
		folder(t, d, src, 0, "", "m", 1, Track{Path: name, Filename: name, Size: 1, MTime: 1})
		tr, err := d.OwnTrack(src, name)
		if err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	old := add("old.mp3")
	d.KeyOf(old)
	tr, _ := d.Track(old)
	if err := d.RemoveSource(tr.SourceID); err != nil {
		t.Fatal(err)
	}
	if k, err := d.KeyOf(old); err == nil {
		t.Errorf("a removed song still has the key %+v", k)
	}
	id := add("new.mp3")
	if id != old {
		t.Skipf("the id was not reused (%d, then %d)", old, id)
	}
	if k, _ := d.KeyOf(id); !strings.HasSuffix(k.Path, "/new.mp3") {
		t.Errorf("key %+v, want the new song's", k)
	}
}
