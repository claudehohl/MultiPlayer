package peer

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func openDB(t *testing.T, name string) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func put(t *testing.T, d *db.DB, src, parent int64, p, name string, gen int64, tracks ...db.Track) int64 {
	t.Helper()
	b, err := d.BeginFolder(src, parent, p, name, gen)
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

// syncOnce copies the owner's library and waits for the copy to end.
func syncOnce(t *testing.T, sc *scan.Scanner, done chan scan.Progress, d *db.DB, id string) scan.Progress {
	t.Helper()
	src, ok := d.PeerSource(id)
	if !ok {
		t.Fatal("no peer source")
	}
	sc.Start(context.Background(), src)
	select {
	case p := <-done:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("the copy did not end")
	}
	return scan.Progress{}
}

// A player's library arrives in another one as folders and songs under the
// player's name, browsable like any source, bounds included; unchanged it is
// not fetched again, and a song gone there goes here too.
func TestLibraryCopy(t *testing.T) {
	owner, here := openDB(t, "owner.db"), openDB(t, "here.db")
	music, _ := owner.AddSource("file:///music", "", "")
	root := put(t, owner, music, 0, "", "Music", 1,
		db.Track{Path: "loose.mp3", Filename: "loose.mp3", Size: 1, MTime: 1})
	rock := put(t, owner, music, root, "Rock", "Rock", 1)
	put(t, owner, music, rock, "Rock/AC DC", "AC DC", 1,
		db.Track{Path: "Rock/AC DC/01 Hells Bells.mp3", Filename: "01 Hells Bells.mp3", Title: "Hells Bells", Artist: "AC/DC", Size: 100, MTime: 7},
		db.Track{Path: "Rock/AC DC/02 Shoot.mp3", Filename: "02 Shoot.mp3", Size: 100, MTime: 7})
	bells, _ := owner.OwnTrack(music, "Rock/AC DC/01 Hells Bells.mp3")
	owner.SetBounds(bells.ID, db.Bounds{Duration: 5 * time.Minute, Start: time.Second, End: 4 * time.Minute})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := netapi.Start(ctx, "127.0.0.1:0", owner, nil, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:" + strconv.Itoa(srv.Port())
	defer func(old func(string) (string, string, bool)) { source.PeerAddr = old }(source.PeerAddr)
	source.PeerAddr = func(string) (string, string, bool) { return addr, "Workstation", true }

	id := owner.InstanceID()
	here.AddPeer(id, "Workstation")
	sc := scan.New(here, quiet)
	done := make(chan scan.Progress, 1)
	sc.OnProgress = func(p scan.Progress) {
		if !p.Running {
			done <- p
		}
	}
	if p := syncOnce(t, sc, done, here, id); p.Err != nil || p.Tracks != 3 {
		t.Fatalf("first copy: %+v", p)
	}

	roots, _ := here.Roots()
	if len(roots) != 1 || roots[0].Name != "Workstation" {
		t.Fatalf("roots %+v", roots)
	}
	srcs, _ := here.SubFolders(roots[0].ID)
	if len(srcs) != 1 || srcs[0].Name != "Music" {
		t.Fatalf("the owner's sources: %+v", srcs)
	}
	loose, _ := here.FolderTracks(srcs[0].ID)
	if len(loose) != 1 || loose[0].Filename != "loose.mp3" {
		t.Fatalf("songs at the top of the owner's source: %+v", loose)
	}
	sub, _ := here.SubFolders(srcs[0].ID)
	if len(sub) != 1 || sub[0].Name != "Rock" {
		t.Fatalf("below the source: %+v", sub)
	}
	under, _ := here.TracksUnder(sub[0].ID)
	if len(under) != 2 || under[0].Title != "Hells Bells" || under[0].Bounds == nil || under[0].Bounds.End != 4*time.Minute {
		t.Fatalf("songs under Rock: %+v", under)
	}
	// The key here is the key there.
	k, _ := here.KeyOf(under[0].ID)
	if back, err := owner.Resolve(k); err != nil || back != bells.ID {
		t.Fatalf("key %+v resolves to %d, %v", k, back, err)
	}

	// Unchanged: a 304, the songs stay.
	if p := syncOnce(t, sc, done, here, id); p.Err != nil || p.Tracks != 3 {
		t.Fatalf("unchanged copy: %+v", p)
	}
	if all, _ := here.TracksUnder(roots[0].ID); len(all) != 3 {
		t.Fatalf("unchanged copy lost songs: %d", len(all))
	}

	// A song gone there.
	put(t, owner, music, 0, "", "Music", 2, db.Track{Path: "loose.mp3", Filename: "loose.mp3", Size: 1, MTime: 1})
	put(t, owner, music, root, "Rock", "Rock", 2)
	put(t, owner, music, rock, "Rock/AC DC", "AC DC", 2,
		db.Track{Path: "Rock/AC DC/01 Hells Bells.mp3", Filename: "01 Hells Bells.mp3", Title: "Hells Bells", Size: 100, MTime: 7})
	owner.Sweep(music, 2)
	if p := syncOnce(t, sc, done, here, id); p.Err != nil || p.Tracks != 2 {
		t.Fatalf("copy after a song went: %+v", p)
	}

	// Offline: the copy fails, and keeps what it had.
	source.PeerAddr = func(string) (string, string, bool) { return "", "Workstation", false }
	if p := syncOnce(t, sc, done, here, id); p.Err == nil {
		t.Fatal("copied from a player offline")
	}
	if all, _ := here.TracksUnder(roots[0].ID); len(all) != 2 {
		t.Fatalf("offline lost songs: %d", len(all))
	}
}
