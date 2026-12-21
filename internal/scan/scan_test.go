package scan

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"multiplayer/internal/db"
)

func write(t *testing.T, root, name string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("not really audio"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scanOnce(t *testing.T, s *Scanner, d *db.DB, id int64) Progress {
	t.Helper()
	done := make(chan Progress, 100)
	s.OnProgress = func(p Progress) {
		if !p.Running {
			done <- p
		}
	}
	src, err := d.Source(id)
	if err != nil {
		t.Fatal(err)
	}
	s.Start(context.Background(), src)
	select {
	case p := <-done:
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("scan did not finish")
	}
	return Progress{}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Artist/Album/01 a.mp3")
	write(t, root, "Artist/Album/02 b.FLAC")
	write(t, root, "Artist/Album/cover.jpg")
	write(t, root, "Artist/Album/03 c.wv")
	write(t, root, "Artwork/front.jpg")
	write(t, root, ".hidden/x.mp3")
	write(t, root, "loose.ogg")

	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	id, _ := d.AddSource("file://"+root, "", "")
	s := New(d, slog.New(slog.NewTextHandler(io.Discard, nil)))

	p := scanOnce(t, s, d, id)
	if p.Err != nil || p.Tracks != 3 || p.Skipped[".wv"] != 1 {
		t.Fatalf("progress = %+v", p)
	}
	roots, _ := d.Roots()
	if len(roots) != 1 || roots[0].Name != filepath.Base(root) {
		t.Fatalf("roots = %+v", roots)
	}
	subs, _ := d.SubFolders(roots[0].ID)
	if len(subs) != 1 || subs[0].Name != "Artist" {
		t.Fatalf("folders under the root = %+v (Artwork should be gone)", subs)
	}

	// A file that went away is gone after the next scan, the rest stays.
	os.Remove(filepath.Join(root, "loose.ogg"))
	p = scanOnce(t, s, d, id)
	if p.Tracks != 2 {
		t.Fatalf("after removal = %+v", p)
	}
	src, _ := d.Source(id)
	if src.Tracks != 2 || src.Skipped[".wv"] != 1 || src.LastScan.IsZero() {
		t.Fatalf("source = %+v", src)
	}
}

func TestFailedScanKeepsTheLibrary(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.mp3")
	d, _ := db.Open(filepath.Join(t.TempDir(), "t.db"))
	defer d.Close()
	id, _ := d.AddSource("file://"+root, "", "")
	s := New(d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	scanOnce(t, s, d, id)

	os.RemoveAll(root) // the share went away
	if p := scanOnce(t, s, d, id); p.Err == nil {
		t.Fatal("scan of a missing folder succeeded")
	}
	roots, _ := d.Roots()
	ts, _ := d.TracksUnder(roots[0].ID)
	if len(ts) != 1 {
		t.Fatal("failed scan emptied the library")
	}
}

// Again while a scan runs lets it finish and then runs exactly one more,
// however often it was asked: another player's library said it changed
// every few seconds, and a copy cancelled each time never ended.
func TestAgainLetsTheScanFinish(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Artist/Album/01 a.mp3")
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	id, _ := d.AddSource("file://"+root, "", "")
	src, _ := d.Source(id)
	s := New(d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var mu sync.Mutex
	starts, ends, cut, inRun := 0, 0, 0, false
	allDone := make(chan struct{})
	s.OnProgress = func(p Progress) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case p.Running && !inRun:
			inRun = true
			starts++
			if starts == 1 {
				s.Again(context.Background(), src)
				s.Again(context.Background(), src)
			}
		case !p.Running:
			inRun = false
			ends++
			if p.Err != nil {
				cut++
			}
			if ends == 2 {
				close(allDone)
			}
		}
	}
	s.Again(context.Background(), src)
	select {
	case <-allDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the second scan never ended")
	}
	for s.Running(id) {
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if starts != 2 || ends != 2 || cut != 0 {
		t.Fatalf("%d scans started, %d ended, %d with an error; want 2, 2, 0", starts, ends, cut)
	}
}
