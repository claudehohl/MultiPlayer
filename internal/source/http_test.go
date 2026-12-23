package source

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// serve hands out one file the way a player does, counting the requests.
func serve(t *testing.T, data []byte) (*httptest.Server, *int) {
	t.Helper()
	n := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("p") == "gone.mp3" {
			http.NotFound(w, r)
			return
		}
		*n++
		http.ServeContent(w, r, "x.mp3", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	return srv, n
}

func TestHTTPFile(t *testing.T) {
	data := make([]byte, 100_000)
	for i := range data {
		data[i] = byte(i * 7)
	}
	srv, requests := serve(t, data)
	f, err := OpenHTTP(t.Context(), srv.URL+"/api/file?s=1&p=x.mp3", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if end, _ := f.Seek(0, io.SeekEnd); end != int64(len(data)) {
		t.Fatalf("size %d", end)
	}
	f.Seek(0, io.SeekStart)
	*requests = 0
	all, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(all, data) {
		t.Fatalf("read %d bytes, %v", len(all), err)
	}
	if *requests != 1 {
		t.Fatalf("reading straight on took %d requests", *requests)
	}

	// A jump reads from there; the end of a chunk is not the end of the file.
	f.Chunk = 1000
	f.Seek(-5000, io.SeekEnd)
	rest, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(rest, data[len(data)-5000:]) {
		t.Fatalf("after a jump: %d bytes, %v", len(rest), err)
	}
	buf := make([]byte, 10)
	f.Seek(42, io.SeekStart)
	if _, err := io.ReadFull(f, buf); err != nil || !bytes.Equal(buf, data[42:52]) {
		t.Fatalf("jump back: %v %v", buf, err)
	}

	if _, err := OpenHTTP(t.Context(), srv.URL+"/api/file?s=1&p=gone.mp3", nil); !errors.Is(err, ErrExpired) {
		t.Fatalf("a song gone: %v", err)
	}
}

// A server that ignores ranges cannot be read from the middle; that must be
// an error, not the wrong bytes.
func TestHTTPFileNoRanges(t *testing.T) {
	data := []byte(strings.Repeat("abcdefghij", 100))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write(data)
	}))
	defer srv.Close()
	f, err := OpenHTTP(t.Context(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.Seek(500, io.SeekStart)
	if _, err := f.Read(make([]byte, 10)); err == nil {
		t.Fatal("read from the middle of a whole-file answer")
	}
}

func TestPeerFS(t *testing.T) {
	srv, _ := serve(t, []byte("music"))
	addr := strings.TrimPrefix(srv.URL, "http://")
	defer func(old func(string) (string, string, bool)) { PeerAddr = old }(PeerAddr)
	online := false
	PeerAddr = func(id string) (string, string, bool) { return addr, "Workstation", online }

	fs, err := Open(Location{Scheme: "multiplayer", Host: "abc"}, Credentials{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Open("3/Rock/x.mp3"); err == nil || !strings.Contains(err.Error(), "Workstation is offline") {
		t.Fatalf("offline: %v", err)
	}
	online = true
	r, err := fs.Open("3/Rock/x.mp3")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	if string(got) != "music" {
		t.Fatalf("got %q", got)
	}
	u, _ := url.Parse(FileURL("h:1", "3/Rock & Roll/x?.mp3"))
	if u.Query().Get("s") != "3" || u.Query().Get("p") != "Rock & Roll/x?.mp3" {
		t.Fatalf("file URL %s", u)
	}
}

// A server that stops sending but keeps the connection open - a phone
// frozen in a pocket - is hung up on, and the file reads on from there with
// the next request.
func TestHTTPFileHangsUpOnASilentServer(t *testing.T) {
	was := stallAfter
	stallAfter = 100 * time.Millisecond
	defer func() { stallAfter = was }()
	data := bytes.Repeat([]byte("0123456789"), 1000)
	frozen := make(chan struct{})
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && asked.Add(1) == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Write(data[:5000])
			w.(http.Flusher).Flush()
			<-frozen
			return
		}
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	defer close(frozen)
	f, err := OpenHTTP(context.Background(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := make([]byte, 0, len(data))
	failed := make(chan error, 1)
	go func() {
		b, err := io.ReadAll(f)
		got = append(got, b...)
		failed <- err
	}()
	select {
	case err := <-failed:
		if err == nil {
			t.Fatal("half a file read as if it were whole")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for a server that went silent")
	}
	rest, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(append(got, rest...), data) {
		t.Fatalf("read %d and %d of %d bytes, %v", len(got), len(rest), len(data), err)
	}
}
