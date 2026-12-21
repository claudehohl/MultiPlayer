package remote

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSendReachesTheListener(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s.sock")
	if Send(sock, []string{"/a.mp3"}) {
		t.Fatal("sent with nobody listening")
	}
	// A stale socket file, as a crashed player leaves it, is taken over.
	os.WriteFile(sock, nil, 0o600)

	got := make(chan string, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop, err := Listen(ctx, sock, func(p string) { got <- p })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if !Send(sock, []string{"/a.mp3", "/b c.flac"}) {
		t.Fatal("not delivered")
	}
	for _, want := range []string{"/a.mp3", "/b c.flac"} {
		select {
		case p := <-got:
			if p != want {
				t.Fatalf("got %q, want %q", p, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("nothing arrived")
		}
	}
}
