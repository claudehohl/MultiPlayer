package peer

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/player"
)

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("waited in vain: " + what)
}

// A player steered from here: its Walze and volume follow the buttons
// pressed here, and once it is gone the steering gives up and says so.
func TestRemote(t *testing.T) {
	d := openDB(t, "owner.db")
	src, _ := d.AddSource("file:///nowhere", "", "")
	put(t, d, src, 0, "", "m", 1,
		db.Track{Path: "a.mp3", Filename: "a.mp3", Title: "A", Size: 1, MTime: 1},
		db.Track{Path: "b.mp3", Filename: "b.mp3", Title: "B", Size: 1, MTime: 1})
	a, _ := d.OwnTrack(src, "a.mp3")
	b, _ := d.OwnTrack(src, "b.mp3")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := player.New(ctx, d, audio.NewEngine(), quiet)
	srvCtx, stopSrv := context.WithCancel(ctx)
	srv, err := netapi.Start(srvCtx, "127.0.0.1:0", d, p, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}

	// The steering side, with the owner's database: keys of its own songs
	// are what any copy would send.
	n := &Network{ctx: ctx, db: d, log: quiet, reg: NewRegistry("steering", nil)}
	n.reg.Heard(Announce{ID: d.InstanceID(), Name: "Kitchen", Port: srv.Port()}, net.ParseIP("127.0.0.1"))

	r, err := n.Connect(d.InstanceID())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Name() != d.Name() {
		t.Fatalf("name %q", r.Name())
	}
	lost := make(chan struct{})
	r.OnLost(func() { close(lost) })

	r.Append([]int64{a.ID, b.ID})
	waitUntil(t, "the Walze there", func() bool { return len(p.View().Rows) == 2 })
	waitUntil(t, "the Walze here", func() bool { v := r.View(); return len(v.Rows) == 2 && v.Rows[1].Track.Title == "B" })
	r.Move(1, 0)
	waitUntil(t, "a row moved", func() bool { v := p.View(); return len(v.Rows) == 2 && v.Rows[0].Track.ID == b.ID })

	for _, v := range []float64{0.1, 0.2, 0.3} { // a finger dragging
		r.SetVolume(v)
	}
	if r.Volume() != 0.3 {
		t.Fatalf("volume shown while it travels: %v", r.Volume())
	}
	waitUntil(t, "the volume there", func() bool { return p.Volume() == 0.3 })

	stopSrv()
	select {
	case <-lost:
	case <-time.After(10 * time.Second):
		t.Fatal("the player went, and the steering did not notice")
	}
}

// Buttons pressed reach the player steered in the order they were pressed,
// also when it is slow to answer the first; of the volumes set meanwhile
// only the last is sent.
func TestCommandsArriveInOrder(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var c netapi.Command
		json.NewDecoder(req.Body).Decode(&c)
		mu.Lock()
		first := len(got) == 0
		if first {
			got = append(got, "") // its place, should others overtake it
		}
		mu.Unlock()
		if first {
			time.Sleep(200 * time.Millisecond)
		}
		mu.Lock()
		s := c.Op
		if c.Op == "volume" {
			s += strconv.FormatFloat(c.V, 'f', 1, 64)
		}
		got = append(got, s)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := strings.TrimPrefix(srv.URL, "http://")
	r := &Remote{n: &Network{log: quiet}, ctx: ctx, cancel: cancel, path: "/api", target: func() (string, bool) { return addr, true }}
	r.SetVolume(0.1)
	time.Sleep(50 * time.Millisecond) // on its way
	r.TogglePause()
	r.SetVolume(0.2)
	r.Next()
	r.SetVolume(0.3)
	r.Prev()
	want := []string{"", "volume0.1", "pause", "next", "volume0.3", "prev"}
	waitUntil(t, "every command", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) >= len(want) })
	time.Sleep(100 * time.Millisecond) // nothing more may come
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("arrived %q, want %q", got[1:], want[1:])
	}
}

// A leader that has not measured the song yet sends no length; the library
// here may know it.
func TestRemoteLengthFromTheLibraryHere(t *testing.T) {
	d := openDB(t, "here.db")
	src, _ := d.AddSource("file:///nowhere", "", "")
	put(t, d, src, 0, "", "m", 1, db.Track{Path: "a.mp3", Filename: "a.mp3", Title: "A", Size: 1, MTime: 1})
	a, _ := d.OwnTrack(src, "a.mp3")
	k, _ := d.KeyOf(a.ID)
	r := &Remote{n: &Network{db: d, log: quiet}}
	now := &netapi.Now{Song: netapi.Song{Key: k}, Paused: true}
	r.state.Now = now
	length := func() time.Duration {
		r.resolveNow(now)
		_, st, _ := r.NowPlaying()
		return st.Length
	}
	if l := length(); l != 0 {
		t.Fatalf("length %v, known to nobody", l)
	}
	if err := d.SetBounds(a.ID, db.Bounds{Duration: time.Hour, End: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if l := length(); l != time.Hour {
		t.Errorf("length %v, want the hour measured here meanwhile", l)
	}
	now.Length = 5000
	if l := length(); l != 5*time.Second {
		t.Errorf("length %v, want what the leader says", l)
	}
}
