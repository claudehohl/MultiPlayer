package peer

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

// probe tells a player that answers from a closed port and from some other
// program on it.
func TestProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(netapi.Info{ID: "ws", Name: "Workstation"})
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	ctx := context.Background()
	if _, why := probe(ctx, addr, "ws", ""); why != "" {
		t.Fatalf("answering player: %q", why)
	}
	if _, why := probe(ctx, addr, "laptop", ""); !strings.Contains(why, "another program") {
		t.Fatalf("other id: %q", why)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().String()
	l.Close()
	if _, why := probe(ctx, closed, "ws", ""); !strings.Contains(why, "refuses") {
		t.Fatalf("closed port: %q", why)
	}
}

// Two players without multicast: the one that remembers where the other
// was found asks it at the start, and both see each other - the asked one
// through the announcement in the request. A restart of the asking one is
// seen by the other at once, without waiting for it to go quiet.
func TestFoundOverTCP(t *testing.T) {
	multicast = false
	defer func() { multicast = true }()
	defer func(old func(string) (string, string, bool)) { source.PeerAddr = old }(source.PeerAddr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := func(ctx context.Context, d *db.DB) (*Network, string) {
		srv, err := netapi.Start(ctx, "127.0.0.1:0", d, nil, "test", quiet)
		if err != nil {
			t.Fatal(err)
		}
		return Start(ctx, d, scan.New(d, quiet), nil, srv, quiet), "127.0.0.1:" + strconv.Itoa(srv.Port())
	}
	kitchen, laptop := openDB(t, "kitchen.db"), openDB(t, "laptop.db")
	kitchen.SetName("Kitchen")
	laptop.SetName("Laptop")
	// Hidden from each other: they are still found, but no library is
	// copied. A copy reads source.PeerAddr, which every Start sets - one
	// per process in the player, three here.
	kitchen.SetSettingList(hiddenKey, []string{laptop.InstanceID()})
	laptop.SetSettingList(hiddenKey, []string{kitchen.InstanceID()})
	k, kAddr := start(ctx, kitchen)
	laptop.SetSettingList(lastKey, []string{kAddr})
	lctx, lcancel := context.WithCancel(ctx)
	l, _ := start(lctx, laptop)

	waitFor(t, "the laptop finds the kitchen", func() bool { return l.Online(kitchen.InstanceID()) })
	waitFor(t, "the kitchen learns of the laptop", func() bool { return k.Online(laptop.InstanceID()) })
	if got := kitchen.SettingList(lastKey); len(got) != 1 {
		t.Fatalf("the kitchen remembers %v", got)
	}
	first, _ := k.Peer(laptop.InstanceID())

	// The laptop quits without a Bye getting through, and starts again on
	// another port: the kitchen has the new address at once.
	lcancel()
	_, l2Addr := start(ctx, laptop)
	waitFor(t, "the kitchen sees the restart", func() bool {
		p, _ := k.Peer(laptop.InstanceID())
		return p.Online && p.Addr == l2Addr && p.Run != first.Run
	})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal(what + ": not within 5 s")
}
