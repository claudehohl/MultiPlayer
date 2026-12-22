package peer

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

func TestAskable(t *testing.T) {
	gws := []gateway{
		{IP: net.IPv4(10, 20, 30, 1), Iface: "rmnet_data0"},
		{IP: net.IPv4(192, 168, 43, 1), Iface: "wlan0"},
		{IP: net.IPv4(192, 168, 43, 1), Iface: "wlan0"}, // a second table
		{IP: net.IPv4(10, 8, 0, 1), Iface: "tun0", Tunnel: true},
		{IP: net.IPv4(84, 1, 2, 3), Iface: "eth0"},
	}
	if got := askable(gws, true); !slices.Equal(got, []string{"192.168.43.1:47100"}) {
		t.Errorf("phone: %v", got)
	}
	if got := askable(gws, false); !slices.Equal(got, []string{"10.20.30.1:47100", "192.168.43.1:47100"}) {
		t.Errorf("computer: %v", got)
	}
}

// bare is a Network whose loop does not run, to be driven by hand.
func bare(t *testing.T, gws func() []string) *Network {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d := openDB(t, "bare.db")
	srv, err := netapi.Start(ctx, "127.0.0.1:0", d, nil, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	return &Network{ctx: ctx, db: d, server: srv, log: quiet, reg: NewRegistry(d.InstanceID(), nil), gateways: gws,
		answered: map[string]time.Time{}, asking: map[string]bool{},
		looking: map[string]bool{}, looks: map[string]looked{}, beaconAt: map[string]time.Time{}}
}

func (n *Network) lookedAt(addr string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.looks[addr].Result != "" && !n.looking[addr]
}

// A router that is no player is asked once, however long the player runs;
// another network's gateway once more.
func TestGatewayAskedOnce(t *testing.T) {
	var home, away atomic.Int32
	router := func(count *atomic.Int32) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count.Add(1)
			http.NotFound(w, r)
		}))
		t.Cleanup(s.Close)
		return strings.TrimPrefix(s.URL, "http://")
	}
	h, a := router(&home), router(&away)
	at := h
	n := bare(t, func() []string { return []string{at} })
	for range 20 {
		n.lookNew()
	}
	waitFor(t, "the router is asked", func() bool { return n.lookedAt(h) })
	n.lookNew()
	at = a
	for range 20 {
		n.lookNew()
	}
	waitFor(t, "the other router is asked", func() bool { return n.lookedAt(a) })
	time.Sleep(50 * time.Millisecond)
	if home.Load() != 1 || away.Load() != 1 {
		t.Fatalf("asked %d and %d times, not once each", home.Load(), away.Load())
	}
	// The Sources tab opened: once more.
	n.Look()
	waitFor(t, "asked on request", func() bool { return away.Load() == 2 })
}

// A gateway that says nothing at all is asked again, but not for ever. One
// that refuses has answered.
func TestGatewaySilent(t *testing.T) {
	defer func(old time.Duration) { lookAgain = old }(lookAgain)
	lookAgain = time.Millisecond
	var asked atomic.Int32
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			asked.Add(1)
			c.Close() // no HTTP answer
		}
	}()
	addr := l.Addr().String()
	n := bare(t, func() []string { return []string{addr} })
	n.askGateway(addr)
	if got := asked.Load(); got != lookTries {
		t.Errorf("asked %d times, want %d", got, lookTries)
	}

	c, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := c.Addr().String()
	c.Close()
	if err := n.ask(closed); !refused(err) {
		t.Errorf("closed port: %v", err)
	}
}

// A phone's hotspot: no multicast, no address known, but the phone is the
// laptop's gateway. The laptop asks it, and both know each other.
func TestFoundAsGateway(t *testing.T) {
	multicast = false
	defer func() { multicast = true; testGateways = nil }()
	defer func(old func(string) (string, string, bool)) { source.PeerAddr = old }(source.PeerAddr)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := func(d *db.DB) (*Network, string) {
		srv, err := netapi.Start(ctx, "127.0.0.1:0", d, nil, "test", quiet)
		if err != nil {
			t.Fatal(err)
		}
		return Start(ctx, d, scan.New(d, quiet), nil, srv, quiet), "127.0.0.1:" + strconv.Itoa(srv.Port())
	}
	phone, laptop := openDB(t, "phone.db"), openDB(t, "laptop.db")
	phone.SetSettingList(hiddenKey, []string{laptop.InstanceID()}) // see TestFoundOverTCP
	laptop.SetSettingList(hiddenKey, []string{phone.InstanceID()})
	p, pAddr := start(phone)
	testGateways = func() []string { return []string{pAddr} }
	l, _ := start(laptop)
	waitFor(t, "the laptop finds the phone", func() bool { return l.Online(phone.InstanceID()) })
	waitFor(t, "the phone learns of the laptop", func() bool { return p.Online(laptop.InstanceID()) })
}

// A player started without any network opens its beacon all the same, and
// joins the group once there is an interface.
func TestBeaconBeforeNetwork(t *testing.T) {
	real, err := interfaces()
	if err != nil || len(real) == 0 {
		t.Skip("no interface to join on", err)
	}
	// Not the players' own group and port: a real one may be running here.
	defer func(old *net.UDPAddr) { group = old }(group)
	group = &net.UDPAddr{IP: net.IPv4(239, 255, 47, 101), Port: 47199}
	var mu sync.Mutex
	var ifis []net.Interface
	defer func() { listInterfaces = interfaces }()
	listInterfaces = func() ([]net.Interface, error) {
		mu.Lock()
		defer mu.Unlock()
		if ifis == nil {
			return nil, errors.New("refused")
		}
		return ifis, nil
	}
	b, err := openBeacon(quiet)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	mu.Lock()
	ifis = real
	mu.Unlock()
	b.join()
	joined, _ := b.state()
	if len(joined) == 0 || slices.Contains(joined, anyInterface) {
		t.Fatalf("joined on %v", joined)
	}
	if !b.newInterface() {
		t.Error("a network that came up later is not greeted")
	}
}
