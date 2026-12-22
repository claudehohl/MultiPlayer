package peer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/player"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

// beaconEvery is how often a player says it is there.
const beaconEvery = 5 * time.Second

// lateAfter is when a player's beacon counts as late: one missed, and a
// little slack. It is then asked on its port, and an answer keeps it online
// - multicast over WLAN loses packets, TCP does not.
const lateAfter = beaconEvery + 2*time.Second

// rejoinEvery is how often the beacon group is joined again (beacon.rejoin).
const rejoinEvery = time.Minute

// Settings kept in the database.
const (
	hiddenKey = "hidden_peers" // players whose music is not wanted here
	addrsKey  = "peer_addrs"   // players named by address, host:port
	lastKey   = "peer_last"    // where players were found last, host:port
)

// remembered is how many of those addresses are kept.
const remembered = 16

// Network is this player on the network: the beacon, the list of the
// others, and their music kept copied in.
type Network struct {
	ctx    context.Context
	db     *db.DB
	scan   *scan.Scanner
	player *player.Player
	server *netapi.Server
	log    *slog.Logger
	reg    *Registry
	beacon *beacon // nil when multicast cannot be used

	// run is this start of the player (Announce.Run).
	run string

	mu        sync.Mutex
	listeners []func()
	// answered is when a hello from each player was last answered.
	answered map[string]time.Time
	// asking holds the players being asked on their port because their
	// beacon is late, so a slow answer is not asked for twice.
	asking map[string]bool
	// gateways lists where the gateways would answer (gateway.go), nil
	// when they are not to be asked. gatewaysWere is what it said last;
	// only Start and then loop use it.
	gateways     func() []string
	gatewaysWere []string
	// looking holds the gateways being asked now, looks how it went.
	looking map[string]bool
	looks   map[string]looked
	// beaconAt is when each player's beacon last came by multicast.
	beaconAt map[string]time.Time
	// twinWarned is when a copy of this player's database was last
	// reported.
	twinWarned time.Time
	// sent is what the last beacon said, so a change goes out at once.
	sent Announce
	// extra adds what the beacon says about virtual players (SetExtra).
	extra func(*Announce)
	// onPeer hears of players found, reachable again or offering
	// something new (OnPeer).
	onPeer []func(Peer)
}

// Start puts the player on the network. Without multicast (no network
// card yet, a sandbox) it still answers on its port and asks the players
// named by address.
func Start(ctx context.Context, d *db.DB, sc *scan.Scanner, p *player.Player, srv *netapi.Server, log *slog.Logger) *Network {
	n := &Network{ctx: ctx, db: d, scan: sc, player: p, server: srv, log: log,
		reg: NewRegistry(d.InstanceID(), nil), run: newRun(),
		answered: map[string]time.Time{}, asking: map[string]bool{},
		looking: map[string]bool{}, looks: map[string]looked{}, beaconAt: map[string]time.Time{}}
	n.gateways = testGateways
	if multicast {
		n.gateways = gatewayAddrs
	}
	source.PeerAddr = n.addr
	srv.OnVisit(n.visit)
	srv.Handle("GET /api/debug/net", n.debugNet)
	var b *beacon
	err := errors.New("switched off")
	if multicast {
		b, err = openBeacon(log)
	}
	if err != nil {
		log.Warn("cannot use multicast: other players are found by address only", "error", err)
	} else {
		n.beacon = b
		go b.receive(func(a Announce, ip net.IP) {
			n.mu.Lock()
			n.beaconAt[a.ID] = time.Now()
			n.mu.Unlock()
			n.heard(a, ip)
		})
		n.announce(true)
	}
	// The players found last time are asked straight away, over TCP: they
	// learn of this one from the asking (OnVisit), and it of them, even
	// before the first beacon - or where beacons do not get through.
	for _, addr := range d.SettingList(lastKey) {
		go n.ask(addr)
	}
	n.lookNew()
	go n.loop()
	return n
}

// multicast is switched off by tests: their beacons would reach the real
// players on the home network.
var multicast = true

// NoMulticast keeps the beacon off: other players are found by address
// only (peer_addrs). For test players on a development machine, which would
// otherwise turn up on every player in the house - with their virtual
// players. The gateway is not asked either.
func NoMulticast() { multicast = false }

// testGateways stands in for the machine's gateways in tests.
var testGateways func() []string

func newRun() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Close says bye, so the others need not wait to notice.
func (n *Network) Close() {
	a := n.announcement()
	a.Bye = true
	if n.beacon != nil {
		n.beacon.send(a)
		n.beacon.close()
	}
	// Said over TCP as well, to every player online: one that knows this
	// player by address only hears no beacon, and a beacon may be lost.
	// Without it they wait 15 s to call it offline - for a virtual
	// player this one leads, 15 s without a leader to take commands.
	data, _ := json.Marshal(a)
	var wg sync.WaitGroup
	for _, p := range n.reg.All() {
		if !p.Usable() {
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), byeTimeout)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+p.Addr+"/api/info", nil)
			req.Header.Set(netapi.AnnounceHeader, string(data))
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		})
	}
	wg.Wait()
}

// byeTimeout is how long quitting waits for the others to hear the bye.
const byeTimeout = time.Second

func (n *Network) loop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for i := 1; ; i++ {
		select {
		case <-n.ctx.Done():
			return
		case <-t.C:
		}
		// A late player is asked on its port before Sweep may give up on
		// it.
		for _, p := range n.reg.Late(lateAfter) {
			n.keepAlive(p)
		}
		n.handle(n.reg.Sweep())
		if n.beacon != nil && i%int(rejoinEvery/time.Second) == 0 {
			n.beacon.rejoin()
		}
		every := i%int(beaconEvery/time.Second) == 0
		switch {
		case i == 1 || i == 3 || (n.beacon != nil && n.beacon.newInterface()):
			// The hello is said three times over the first seconds: one
			// lost packet must not leave this player unseen until the next
			// beacon. And again when the network came up after the start.
			n.announce(true)
		case every || n.announcement() != n.lastSent():
			// A changed name or library is told at once, the rest every
			// few seconds.
			n.announce(false)
		}
		if every {
			n.lookNew()
			for _, addr := range n.db.SettingList(addrsKey) {
				go n.ask(addr)
			}
			// A player whose port was blocked is asked again: the firewall
			// may have been opened meanwhile.
			for _, p := range n.reg.All() {
				if p.Online && p.Unreachable != "" {
					go n.check(p.ID, false)
				}
			}
		}
	}
}

func (n *Network) announcement() Announce {
	info := n.server.Info()
	a := Announce{ID: info.ID, Name: info.Name, Port: n.server.Port(), Lib: info.Lib, Ver: info.Version, Run: n.run,
		Mobile: info.Mobile, Upd: info.Upd}
	n.mu.Lock()
	extra := n.extra
	n.mu.Unlock()
	if extra != nil {
		extra(&a)
	}
	return a
}

// OnPeer calls f when a player is found, answers on its port again, or
// says it runs another program or passes on another (Announce.Upd):
// package update, which looks for a newer program in what it is told and
// asks the network for nothing itself. f must not block.
func (n *Network) OnPeer(f func(Peer)) {
	n.mu.Lock()
	n.onPeer = append(n.onPeer, f)
	n.mu.Unlock()
}

// SetExtra lets f add to every beacon: package virtual, which peer cannot
// import, says there what it knows of virtual players. A change is sent
// within a second.
func (n *Network) SetExtra(f func(*Announce)) {
	n.mu.Lock()
	n.extra = f
	n.mu.Unlock()
}

// HandleUDP answers packets starting with tag that reach the beacon's
// socket: f's answer, unless nil, goes back from it. The beacon holds UDP
// 47100 on every address, so on a player whose HTTP server has that port
// too, the clock of the virtual players (package virtual) cannot have it,
// and its questions arrive here. Without the beacon nothing is handled.
func (n *Network) HandleUDP(tag []byte, f func(pkt []byte, from *net.UDPAddr) []byte) {
	if n.beacon == nil {
		return
	}
	n.beacon.mu.Lock()
	n.beacon.answer = append(n.beacon.answer, udpHandler{tag: tag, f: f})
	n.beacon.mu.Unlock()
}

// Announcement is what this player's beacon says now.
func (n *Network) Announcement() Announce { return n.announcement() }

// Self is this player's instance id.
func (n *Network) Self() string { return n.db.InstanceID() }

// Port is the port this player answers on.
func (n *Network) Port() int { return n.server.Port() }

// header is this player's announcement for AnnounceHeader.
func (n *Network) header() string {
	data, _ := json.Marshal(n.announcement())
	return string(data)
}

func (n *Network) lastSent() Announce {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.sent
}

func (n *Network) announce(hello bool) {
	a := n.announcement()
	n.mu.Lock()
	changed := a != n.sent
	n.sent = a
	n.mu.Unlock()
	if n.beacon == nil {
		// Without multicast the others hear of this player when it asks
		// them, and asking is telling: a change (a name, a virtual player)
		// is told at once that way, not at their next question in 5 s.
		if changed && !hello {
			for _, p := range n.reg.All() {
				if p.Usable() {
					go n.ask(p.Addr)
				}
			}
		}
		return
	}
	a.Hello = hello
	n.beacon.send(a)
}

func (n *Network) heard(a Announce, ip net.IP) {
	if a.ID == n.db.InstanceID() {
		n.twin(a, ip)
		return
	}
	if a.Hello {
		// Someone new: answer now - but each player once a second, as it
		// says hello three times. Per player, so two starting together
		// both get their answer.
		n.mu.Lock()
		answer := time.Since(n.answered[a.ID]) > time.Second
		if answer {
			n.answered[a.ID] = time.Now()
		}
		n.mu.Unlock()
		if answer {
			n.announce(false)
		}
	}
	n.handle(n.reg.Heard(a, ip))
}

// twin looks at a beacon with this player's own id. Its own come back
// (multicast loopback); one from another run is a second player with a
// copy of this database - copied with the project, or restored from a
// backup. The two would ignore each other and confuse everyone else, who
// see one player jump between two places: said in the log once a minute.
func (n *Network) twin(a Announce, ip net.IP) {
	if a.Run == "" || a.Run == n.run || a.Bye {
		return
	}
	n.mu.Lock()
	warn := time.Since(n.twinWarned) > time.Minute
	if warn {
		n.twinWarned = time.Now()
	}
	n.mu.Unlock()
	if warn {
		n.log.Warn("another player uses this player's id: its database is a copy of this one. Give one of them its own database (-db)",
			"its name", a.Name, "address", net.JoinHostPort(ip.String(), strconv.Itoa(a.Port)))
	}
}

// visit is a player asking for /api/info with its announcement: as good as
// its beacon.
func (n *Network) visit(header, from string) {
	var a Announce
	if json.Unmarshal([]byte(header), &a) != nil {
		return
	}
	host, _, err := net.SplitHostPort(from)
	if err != nil {
		return
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return
	}
	// No hello: the asking is the answer already. A bye comes from Close.
	a.Hello = false
	if a.ID == n.db.InstanceID() {
		n.twin(a, ip)
		return
	}
	n.handle(n.reg.Heard(a, ip))
}

// keepAlive asks a player whose beacon is late on its port; an answer
// keeps it online. What it says is taken in like a beacon: in a phone's
// hotspot no beacon may ever come, and this is how a new library or a
// virtual player is heard of there.
func (n *Network) keepAlive(p Peer) {
	n.mu.Lock()
	if n.asking[p.ID] {
		n.mu.Unlock()
		return
	}
	n.asking[p.ID] = true
	n.mu.Unlock()
	go func() {
		defer func() {
			n.mu.Lock()
			delete(n.asking, p.ID)
			n.mu.Unlock()
		}()
		if info, why := probe(n.ctx, p.Addr, p.ID, n.header()); why == "" {
			host, portText, _ := net.SplitHostPort(p.Addr)
			port, _ := strconv.Atoi(portText)
			n.handle(n.reg.Answered(told(info, port), net.ParseIP(host)))
		}
	}()
}

// remember keeps where a player was found, for asking it at the next
// start. The newest first.
func (n *Network) remember(addr string) {
	list := n.db.SettingList(lastKey)
	if len(list) > 0 && list[0] == addr {
		return
	}
	list = slices.DeleteFunc(list, func(s string) bool { return s == addr })
	list = append([]string{addr}, list...)
	if len(list) > remembered {
		list = list[:remembered]
	}
	if err := n.db.SetSettingList(lastKey, list); err != nil {
		n.log.Debug("cannot remember the player's address", "error", err)
	}
}

// handle follows what changed about other players: a player found becomes
// a source and its library is copied; a new library version is copied
// again; a new name is shown.
func (n *Network) handle(evs []Event) {
	if len(evs) == 0 {
		return
	}
	for _, ev := range evs {
		p := ev.Peer
		switch ev.Kind {
		case Found:
			n.log.Info("player found", "name", p.Name, "address", p.Addr)
			n.remember(p.Addr)
		case Lost:
			n.log.Info("player gone", "name", p.Name)
		case Renamed:
			n.log.Info("player renamed", "name", p.Name)
		case Unreachable:
			n.log.Warn("player found, but its port does not answer", "name", p.Name, "address", p.Addr, "why", p.Unreachable)
		case Reachable:
			n.log.Info("player's port answers again", "name", p.Name)
		case Virtual:
			n.log.Debug("player's virtual players changed", "name", p.Name, "vps", p.VPs, "plays", p.Plays, "leads", p.Leads)
		case Offers:
			n.log.Debug("player's program changed", "name", p.Name, "version", p.Version, "passes on", p.Upd)
		}
		// A hidden player's music is not wanted, but its program may be:
		// the signature says whether it is genuine.
		switch ev.Kind {
		case Found, Reachable, Offers:
			n.mu.Lock()
			fs := slices.Clone(n.onPeer)
			n.mu.Unlock()
			for _, f := range fs {
				f(p)
			}
		}
		if n.hidden(p.ID) {
			continue
		}
		switch ev.Kind {
		case Found:
			if _, err := n.db.AddPeer(p.ID, p.Name); err != nil {
				n.log.Warn("cannot add player as a source", "error", err)
				continue
			}
			n.rename(p)
			// Its port is asked first: a beacon gets through a firewall
			// that blocks TCP, and copying would only time out.
			go n.check(p.ID, true)
		case Library, Reachable:
			n.Sync(p.ID)
		case Renamed:
			n.rename(p)
		}
	}
	n.notify()
}

// check asks a player's port whether it answers, and copies its library
// when asked to and it does.
func (n *Network) check(id string, sync bool) {
	p, ok := n.reg.Get(id)
	if !ok || !p.Online {
		return
	}
	_, why := probe(n.ctx, p.Addr, id, n.header())
	evs := n.reg.Reach(id, why)
	n.handle(evs) // Reachable copies
	if sync && why == "" && len(evs) == 0 {
		n.Sync(id)
	}
}

// probe asks /api/info at addr. It returns the answer, and why it is no use
// or "" when the player with that id answers there. me is the asking player's
// announcement (AnnounceHeader), "" for none.
func probe(ctx context.Context, addr, id, me string) (info netapi.Info, why string) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	_, port, _ := net.SplitHostPort(addr)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/info", nil)
	if me != "" {
		req.Header.Set(netapi.AnnounceHeader, me)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var ne net.Error
		switch {
		case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded),
			errors.As(err, &ne) && ne.Timeout():
			return info, "no answer on TCP port " + port + ". Is it blocked by a firewall there?"
		case refused(err):
			return info, "TCP port " + port + " refuses the connection"
		}
		return info, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, "TCP port " + port + " answers " + resp.Status
	}
	if json.NewDecoder(resp.Body).Decode(&info) != nil || info.ID != id {
		return info, "another program answers on TCP port " + port
	}
	return info, ""
}

// probeTimeout is how long a port may take to answer. On a home network
// a second is plenty; a firewall that drops packets never answers.
const probeTimeout = 3 * time.Second

func (n *Network) rename(p Peer) {
	if src, ok := n.db.PeerSource(p.ID); ok && src.Name != p.Name && p.Name != "" {
		n.db.SetPeerName(src.ID, p.Name)
	}
}

// addr is source.PeerAddr: where a player answers, while it is online.
func (n *Network) addr(id string) (string, string, bool) {
	if p, ok := n.reg.Get(id); ok {
		return p.Addr, p.Name, p.Usable()
	}
	if src, ok := n.db.PeerSource(id); ok {
		return "", src.Name, false
	}
	return "", "", false
}

func (n *Network) notify() {
	n.mu.Lock()
	ls := slices.Clone(n.listeners)
	n.mu.Unlock()
	for _, f := range ls {
		f()
	}
}

// ---- what the interface asks ---------------------------------------------------

// Listen calls f whenever a player comes, goes or changes. From any
// goroutine.
func (n *Network) Listen(f func()) {
	n.mu.Lock()
	n.listeners = append(n.listeners, f)
	n.mu.Unlock()
}

// Name is this player's name; SetName changes it, and the others hear of it
// within a second.
func (n *Network) Name() string { return n.db.Name() }

func (n *Network) SetName(name string) error {
	if err := n.db.SetName(name); err != nil {
		return err
	}
	n.notify()
	return nil
}

// Peers lists the players heard from since the start, by name.
func (n *Network) Peers() []Peer { return n.reg.All() }

// Peer is one player, as far as it was heard from.
func (n *Network) Peer(id string) (Peer, bool) { return n.reg.Get(id) }

// Online says whether a player answers now: its beacon comes and its port
// is not blocked.
func (n *Network) Online(id string) bool {
	p, ok := n.reg.Get(id)
	return ok && p.Usable()
}

// Sync copies a player's library again; nothing is fetched when it has not
// changed.
func (n *Network) Sync(id string) {
	if src, ok := n.db.PeerSource(id); ok {
		// Not Start: a copy that runs is let finish (scan.Again).
		n.scan.Again(n.ctx, src)
	}
}

func (n *Network) hidden(id string) bool { return slices.Contains(n.db.SettingList(hiddenKey), id) }

// Hidden lists the players whose music is not wanted here.
func (n *Network) Hidden() []string { return n.db.SettingList(hiddenKey) }

// Hide takes a player's music out of the library, and keeps it out: it
// would otherwise come back with the next beacon.
func (n *Network) Hide(id string) error {
	list := n.db.SettingList(hiddenKey)
	if !slices.Contains(list, id) {
		if err := n.db.SetSettingList(hiddenKey, append(list, id)); err != nil {
			return err
		}
	}
	if src, ok := n.db.PeerSource(id); ok {
		n.scan.Stop(src.ID)
		if err := n.db.RemoveSource(src.ID); err != nil {
			return err
		}
		n.player.SourceRemoved(src.ID)
	}
	n.notify()
	return nil
}

// Unhide lets a player's music in again.
func (n *Network) Unhide(id string) {
	list := slices.DeleteFunc(n.db.SettingList(hiddenKey), func(s string) bool { return s == id })
	n.db.SetSettingList(hiddenKey, list)
	if p, ok := n.reg.Get(id); ok && p.Online {
		if _, err := n.db.AddPeer(p.ID, p.Name); err == nil {
			go n.check(id, true)
		}
	}
	n.notify()
}

// Addresses lists the players named by address.
func (n *Network) Addresses() []string { return n.db.SettingList(addrsKey) }

// AddAddress names a player by its address, for a network where the
// beacon does not get through. Without a port it is the default one.
func (n *Network) AddAddress(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	addr = strings.TrimPrefix(addr, "http://")
	addr = strings.TrimSuffix(addr, "/")
	if addr == "" || strings.ContainsAny(addr, ", /") {
		return "", errors.New("not an address: host or host:port")
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, strconv.Itoa(netapi.DefaultPort))
	}
	list := n.db.SettingList(addrsKey)
	if !slices.Contains(list, addr) {
		if err := n.db.SetSettingList(addrsKey, append(list, addr)); err != nil {
			return "", err
		}
	}
	go n.ask(addr)
	return addr, nil
}

// RemoveAddress forgets an address. A player found there stays until it
// goes quiet.
func (n *Network) RemoveAddress(addr string) {
	list := slices.DeleteFunc(n.db.SettingList(addrsKey), func(s string) bool { return s == addr })
	n.db.SetSettingList(addrsKey, list)
	n.notify()
}
