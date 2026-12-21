package player

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPlayableUnderWalksFoldersInOrder(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"b/2.flac", "a/1.mp3", "a/cover.jpg", "a/.hidden.mp3", "c.opus"} {
		p := filepath.Join(dir, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, nil, 0o644)
	}
	got := playableUnder(dir)
	want := []string{filepath.Join(dir, "a/1.mp3"), filepath.Join(dir, "b/2.flac"), filepath.Join(dir, "c.opus")}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := playableUnder(filepath.Join(dir, "a/cover.jpg")); got != nil {
		t.Fatalf("a picture is playable: %v", got)
	}
}
