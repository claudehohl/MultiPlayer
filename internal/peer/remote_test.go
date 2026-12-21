package peer

import (
	"context"
	"net"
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
