package stream_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"multiplayer/internal/source"
	"multiplayer/internal/stream"
)

// A song from another player is read through source.HTTPFile, block by
// block, past the first block and with jumps - as it plays.
func TestStreamOverHTTP(t *testing.T) {
	data := make([]byte, 1_300_000)
	for i := range data {
		data[i] = byte(i * 13)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "x.wav", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	s, err := stream.Open(func() (io.ReadSeekCloser, error) {
		return source.OpenHTTP(context.Background(), srv.URL, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := io.ReadAll(s)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %d of %d bytes, %v", len(got), len(data), err)
	}
	s.Seek(700_000, io.SeekStart)
	buf := make([]byte, 100)
	if _, err := io.ReadFull(s, buf); err != nil || !bytes.Equal(buf, data[700_000:700_100]) {
		t.Fatalf("after a jump: %v", err)
	}
}
