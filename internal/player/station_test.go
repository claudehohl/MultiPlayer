package player

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/scan"
)

// station puts a radio station into a fresh library and returns its song.
// Nothing here goes to the network: a station connects only when the engine
// reads it, and no sound card reads in a test.
func station(t *testing.T) (*db.DB, int64) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	id, _ := d.AddStation("Test Radio", "http://192.0.2.1/stream.mp3")
	src, _ := d.Source(id)
	s := scan.New(d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	done := make(chan struct{})
	s.OnProgress = func(p scan.Progress) {
		if !p.Running {
			close(done)
		}
	}
	s.Start(context.Background(), src)
	<-done
	roots, _ := d.Roots()
	tracks, _ := d.FolderTracks(roots[0].ID)
	if len(tracks) != 1 {
		t.Fatalf("the station has %d songs", len(tracks))
	}
	return d, tracks[0].ID
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("waited in vain: " + what)
}

func TestStationPlaysLiveAndNeverJumps(t *testing.T) {
	d, id := station(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng := audio.NewEngine()
	defer eng.Stop()
	p := New(ctx, d, eng, slog.New(slog.NewTextHandler(io.Discard, nil)))

	p.Append([]int64{id})
	p.JumpTo(0)
	waitFor(t, "the station to play", func() bool { return eng.Status().Current == id })

	// The station has said nothing about what it plays (it was never read):
	// its name is the title.
	tr, st, ok := p.NowPlaying()
	if !ok || !st.Live || tr.Title != "Test Radio" || tr.Artist != "" || tr.Album != "" {
		t.Fatalf("now playing %+v, %+v", tr, st)
	}
	p.Seek(time.Minute)
	p.SeekBy(10 * time.Second)
	if st := eng.Status(); st.Position != 0 {
		t.Fatalf("a station jumped to %v", st.Position)
	}
	// Back, with nothing before it on the Walze: the station plays on.
	p.Prev()
	if st := eng.Status(); st.Current != id {
		t.Fatalf("after back, %d plays", st.Current)
	}
	p.Save()
	if pos := d.Setting("position_ms", "?"); pos != "0" {
		t.Fatalf("saved position %s, want 0", pos)
	}
}
