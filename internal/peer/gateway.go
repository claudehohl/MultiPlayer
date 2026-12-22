package peer

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"multiplayer/internal/netapi"
)

// A phone that makes a hotspot is the gateway of everyone in it - and often
// the one player there is to find. Multicast does not reliably get in or out
// of a hotspot, but the gateway's address is known to every guest without
// asking anybody. So a player asks its gateway, over TCP, whether it is a
// player too. Asking is telling (netapi.AnnounceHeader): one question makes
// both know each other.
//
// At home the gateway is a router, which has better things to do. So it is
// never asked on a timer, only when there is a reason to (Look): the start, a
// gateway that was not there before, the app coming to the front, the Sources
// tab being opened. A "no" holds until the next one.

// gateway is a default route: the next hop and the interface it is on.
type gateway struct {
	IP    net.IP
	Iface string
	// Tunnel is a point-to-point interface: a VPN.
	Tunnel bool
}

// lookTries is how often a gateway that does not answer at all is asked: the
// WLAN may have come up this very moment. One that refuses is asked once.
const lookTries = 3

// lookAgain is the pause between those. A variable for the tests.
var lookAgain = 2 * time.Second

// gatewayAddrs says where to ask: host:port of every gateway that may be a
// phone's hotspot.
func gatewayAddrs() []string {
	gws, _ := systemGateways()
	return askable(gws, runtime.GOOS == "android")
}

// askable picks those of the home network. Not the far end of a VPN: that is
// somebody's server. On a phone only the WLAN's (every Android names it
// wlan0, wlan1...): the others are the mobile network, whose operator must
// not be told what music plays here.
func askable(gws []gateway, phone bool) []string {
	var out []string
	for _, g := range gws {
		if g.Tunnel || !netapi.HomeAddress(g.IP.String()) || g.IP.IsLoopback() {
			continue
		}
		if phone && !strings.HasPrefix(g.Iface, "wlan") {
			continue
		}
		addr := net.JoinHostPort(g.IP.String(), strconv.Itoa(netapi.DefaultPort))
		if !slices.Contains(out, addr) {
			out = append(out, addr)
		}
	}
	return out
}

// Look asks the gateways, once each, whether they are players. For moments
// when the user may be waiting for another player to turn up.
func (n *Network) Look() {
	if n.gateways == nil {
		return
	}
	go func() {
		for _, addr := range n.gateways() {
			go n.askGateway(addr)
		}
	}()
}

// lookNew asks the gateways that were not there the last time: the machine
// joined another network. Finding that out asks only the system, so it may
// run every few seconds.
func (n *Network) lookNew() {
	if n.gateways == nil {
		return
	}
	now := n.gateways()
	for _, addr := range now {
		if !slices.Contains(n.gatewaysWere, addr) {
			go n.askGateway(addr)
		}
	}
	n.gatewaysWere = now
}

// looked is how the last question to a gateway went, for /api/debug/net.
type looked struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"`
}

func (n *Network) askGateway(addr string) {
	for _, p := range n.reg.All() {
		if p.Addr == addr && p.Usable() {
			return // found already
		}
	}
	n.mu.Lock()
	if n.looking[addr] {
		n.mu.Unlock()
		return
	}
	n.looking[addr] = true
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.looking, addr)
		n.mu.Unlock()
	}()
	for i := range lookTries {
		if i > 0 {
			select {
			case <-n.ctx.Done():
				return
			case <-time.After(lookAgain):
			}
			if !slices.Contains(n.gateways(), addr) {
				return // left that network again
			}
		}
		err := n.ask(addr)
		result := "a player"
		if err != nil {
			result = err.Error()
		}
		n.mu.Lock()
		n.looks[addr] = looked{At: time.Now(), Result: result}
		n.mu.Unlock()
		n.log.Debug("asked the gateway whether it is a player", "address", addr, "result", result)
		if err == nil || refused(err) || errors.Is(err, errNoPlayer) {
			return
		}
	}
}

// errNoPlayer is an answer, but not a player's.
var errNoPlayer = errors.New("another program answers there")

// refused says whether nothing listens on the port asked. Windows has a
// number of its own for that (WSAECONNREFUSED), which syscall.ECONNREFUSED
// does not match there.
func refused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.Errno(10061))
}

// ask fetches /api/info from a player named by its address: what its
// beacon would have said.
func (n *Network) ask(addr string) error {
	ctx, cancel := context.WithTimeout(n.ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/info", nil)
	if err != nil {
		return err
	}
	req.Header.Set(netapi.AnnounceHeader, n.header())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err // offline; Sweep notices
	}
	defer resp.Body.Close()
	var info netapi.Info
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&info) != nil || info.ID == "" {
		return errNoPlayer
	}
	host, portText, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portText)
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return errors.New("no IPv4 address")
	}
	n.handle(n.reg.Heard(told(info, port), ips[0]))
	return nil
}

// told is an answer to /api/info as the beacon would have said it. No run: an
// answer does not say which start it comes from, and must not look like a
// restart.
func told(info netapi.Info, port int) Announce {
	return Announce{ID: info.ID, Name: info.Name, Port: port, Lib: info.Lib, Ver: info.Version,
		VPs: info.VPs, Plays: info.Plays, Leads: info.Leads, Mobile: info.Mobile, Upd: info.Upd}
}

// debugNet is GET /api/debug/net: what the discovery sees and does. On a
// phone there is no other way to look: the log goes to logcat, which needs a
// cable. Its address can be asked from any player's machine.
func (n *Network) debugNet(w http.ResponseWriter, r *http.Request) {
	type route struct {
		Address   string `json:"address"`
		Interface string `json:"interface"`
		Tunnel    bool   `json:"tunnel,omitempty"`
	}
	type player struct {
		Name    string `json:"name"`
		Address string `json:"address"`
		Online  bool   `json:"online"`
		// Beacon is when its last beacon came by multicast; the zero time
		// for a player only ever asked, or heard asking, over TCP.
		Beacon time.Time `json:"beacon"`
	}
	out := struct {
		OS             string            `json:"os"`
		Multicast      bool              `json:"multicast"`
		Interfaces     []string          `json:"interfaces"`
		InterfaceError string            `json:"interfaceError,omitempty"`
		Joined         []string          `json:"joined"`
		SendErrors     map[string]string `json:"sendErrors,omitempty"`
		Routes         []route           `json:"routes"`
		RouteError     string            `json:"routeError,omitempty"`
		Asks           []string          `json:"asks"`
		Asked          map[string]looked `json:"asked"`
		Players        []player          `json:"players"`
	}{OS: runtime.GOOS, Multicast: n.beacon != nil, Asked: map[string]looked{}}
	ifis, err := interfaces()
	for _, ifi := range ifis {
		out.Interfaces = append(out.Interfaces, ifi.Name)
	}
	if err != nil {
		out.InterfaceError = err.Error()
	}
	if n.beacon != nil {
		out.Joined, out.SendErrors = n.beacon.state()
	}
	gws, err := systemGateways()
	for _, g := range gws {
		out.Routes = append(out.Routes, route{g.IP.String(), g.Iface, g.Tunnel})
	}
	if err != nil {
		out.RouteError = err.Error()
	}
	if n.gateways != nil {
		out.Asks = n.gateways()
	}
	n.mu.Lock()
	for a, l := range n.looks {
		out.Asked[a] = l
	}
	for _, p := range n.reg.All() {
		out.Players = append(out.Players, player{p.Name, p.Addr, p.Online, n.beaconAt[p.ID]})
	}
	n.mu.Unlock()
	netapi.WriteJSON(w, r, out)
}
