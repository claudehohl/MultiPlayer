package peer

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/player"
	"multiplayer/internal/source"
)

// Another player's song is analysed by its owner, once; the one asking gets
// the waveform and keeps it.
func TestWaveFromTheOwner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	song, err := os.ReadFile("../audio/testdata/tone.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.mp3"), song, 0o644); err != nil {
		t.Fatal(err)
	}
	file := db.Track{Path: "a.mp3", Filename: "a.mp3", Title: "A", Size: int64(len(song)), MTime: 1}

	owner := openDB(t, "owner.db")
	src, _ := owner.AddSource("file://"+dir, "", "")
	put(t, owner, src, 0, "", "m", 1, file)
	theirs, _ := owner.OwnTrack(src, "a.mp3")
	op := player.New(ctx, owner, audio.NewEngine(), quiet)
	srv, err := netapi.Start(ctx, "127.0.0.1:0", owner, op, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}

	// The library here has the song as the scan copies it.
	here := openDB(t, "here.db")
	peerSrc, err := here.AddPeer(owner.InstanceID(), "Kitchen")
	if err != nil {
		t.Fatal(err)
	}
	copied := file
	copied.Path = strconv.FormatInt(src, 10) + "/a.mp3"
	put(t, here, peerSrc, 0, "", "Kitchen", 1, copied)
	k, _ := owner.KeyOf(theirs.ID)
	id, err := here.Resolve(k)
	if err != nil {
		t.Fatal(err)
	}
	p := player.New(ctx, here, audio.NewEngine(), quiet)

	addr, on := net.JoinHostPort("127.0.0.1", strconv.Itoa(srv.Port())), true
	before := source.PeerAddr
	defer func() { source.PeerAddr = before }()
	source.PeerAddr = func(string) (string, string, bool) { return addr, "Kitchen", on }

	got, err := p.Wave(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != audio.WavePoints || !bytes.Equal(got, op.KnownWave(theirs.ID)) {
		t.Fatalf("got %d points, not what the owner has", len(got))
	}
	on = false
	if again, err := p.Wave(ctx, id); err != nil || !bytes.Equal(again, got) {
		t.Fatalf("not kept here: %d points, %v", len(again), err)
	}
}

// A player of an older version answers 404: no waveform, and none is kept.
func TestNoWaveFromAnOldPlayer(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	before := source.PeerAddr
	defer func() { source.PeerAddr = before }()
	source.PeerAddr = func(string) (string, string, bool) {
		return strings.TrimPrefix(old.URL, "http://"), "Kitchen", true
	}
	d := openDB(t, "here.db")
	src, _ := d.AddPeer("feedface", "Kitchen")
	put(t, d, src, 0, "", "Kitchen", 1, db.Track{Path: "1/a.mp3", Filename: "a.mp3", Size: 1, MTime: 1})
	id, err := d.Resolve(db.Key{Instance: "feedface", Path: "1/a.mp3"})
	if err != nil {
		t.Fatal(err)
	}
	p := player.New(t.Context(), d, audio.NewEngine(), quiet)
	if w, err := p.Wave(t.Context(), id); err == nil || w != nil || p.KnownWave(id) != nil {
		t.Fatalf("%d points, error %v", len(w), err)
	}
}
