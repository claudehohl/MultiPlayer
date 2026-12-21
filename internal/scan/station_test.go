package scan

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"multiplayer/internal/db"
)

func TestScanStation(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// 192.0.2.1 is reserved for documentation: nothing answers there, so a
	// scan that went to the network would fail or hang.
	const url = "http://192.0.2.1/stream.mp3"
	id, _ := d.AddStation("Test Radio", url)
	s := New(d, slog.New(slog.NewTextHandler(io.Discard, nil)))

	for range 2 { // a rescan keeps the station as it is
		if p := scanOnce(t, s, d, id); p.Err != nil || p.Tracks != 1 {
			t.Fatalf("progress = %+v", p)
		}
	}
	roots, _ := d.Roots()
	if len(roots) != 1 || roots[0].Name != "Test Radio" {
		t.Fatalf("roots = %+v", roots)
	}
	tracks, _ := d.FolderTracks(roots[0].ID)
	if len(tracks) != 1 {
		t.Fatalf("tracks = %+v", tracks)
	}
	tr := tracks[0]
	if tr.Path != url || tr.Title != "Test Radio" || tr.Album != StationAlbum {
		t.Fatalf("track = %+v", tr)
	}
	if found, _ := d.SearchTracks(context.Background(), "radio"); len(found) != 1 {
		t.Fatalf("a search for radio finds %d songs", len(found))
	}
}
