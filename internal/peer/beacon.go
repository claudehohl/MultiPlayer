package peer

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"sync"

	"golang.org/x/net/ipv4"
)

// The beacon goes to a multicast group of the site-local range, port 47100
// like the HTTP server. Multicast rather than broadcast: it reaches only
// those who joined the group, and a router does not pass it on (TTL 1).
var group = &net.UDPAddr{IP: net.IPv4(239, 255, 47, 100), Port: 47100}

// beaconTag starts every beacon, so a stray packet on the group is not
// taken for one. The digit is the beacon's version.
const beaconTag = "multiplayer1 "

type beacon struct {
	log  *slog.Logger
	recv *net.UDPConn
	rp   *ipv4.PacketConn
	sp   *ipv4.PacketConn

	mu     sync.Mutex
	joined map[string]bool // interfaces the group was joined on, by name
	// fresh is set when join took in an interface that was not there
	// before: the network came up after the start, so the others have not
	// heard this player's hello yet.
	fresh bool
	// answer handles other packets to the port (HandleUDP).
	answer []udpHandler
}

type udpHandler struct {
	tag []byte
	f   func(pkt []byte, from *net.UDPAddr) []byte
}

// openBeacon joins the group on every interface that can carry it. Several
// players on one machine can all listen: Go sets SO_REUSEADDR on a
// multicast socket.
func openBeacon(log *slog.Logger) (*beacon, error) {
	recv, err := net.ListenMulticastUDP("udp4", nil, group)
	if err != nil {
		return nil, err
	}
	send, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		recv.Close()
		return nil, err
	}
	b := &beacon{log: log, recv: recv, rp: ipv4.NewPacketConn(recv), sp: ipv4.NewPacketConn(send), joined: map[string]bool{}}
	b.sp.SetMulticastTTL(1)
	// Other players on this same machine hear it too.
	b.sp.SetMulticastLoopback(true)
	b.join()
	b.fresh = false // the start says hello anyway
	return b, nil
}

// interfaces are those up, running and able to multicast, with an IPv4
// address. Not a VPN tunnel (point-to-point, no multicast), not a network
// card without a cable.
func interfaces() []net.Interface {
	all, _ := net.Interfaces()
	var out []net.Interface
	for _, ifi := range all {
		const need = net.FlagUp | net.FlagRunning | net.FlagMulticast
		if ifi.Flags&need != need || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				out = append(out, ifi)
				break
			}
		}
	}
	return out
}

// join joins the group on interfaces that came up since the last time - the
// laptop's WLAN, connected after the player started.
//
// An interface that went away (WLAN lost, laptop asleep) is forgotten, so
// it is joined again when it comes back: the system may have dropped the
// membership with it, and the player would then hear nobody on it while
// still sending - the others would see it, and it would lose them all.
func (b *beacon) join() []net.Interface {
	ifis := interfaces()
	b.mu.Lock()
	defer b.mu.Unlock()
	up := map[string]bool{}
	for _, ifi := range ifis {
		up[ifi.Name] = true
	}
	for name := range b.joined {
		if !up[name] {
			delete(b.joined, name)
			b.log.Debug("network interface gone", "interface", name)
		}
	}
	for _, ifi := range ifis {
		if b.joined[ifi.Name] {
			continue
		}
		// Left first: a membership the system kept across the gap would
		// make the join fail with "address in use".
		b.rp.LeaveGroup(&ifi, group)
		if err := b.rp.JoinGroup(&ifi, group); err != nil {
			b.log.Debug("cannot join the beacon group", "interface", ifi.Name, "error", err)
			continue
		}
		b.joined[ifi.Name] = true
		b.fresh = true
		b.log.Debug("listening for other players", "interface", ifi.Name)
	}
	return ifis
}

// rejoin leaves the group and joins it again on every interface. A join
// is what makes the system tell the network (IGMP) that this machine wants
// the group. Switches and WLAN access points with IGMP snooping keep that
// only for a few minutes unless a router asks again - and in many homes
// nothing asks, so the beacons silently stop arriving until the next join.
// Joining again every minute keeps the membership alive there.
func (b *beacon) rejoin() {
	b.mu.Lock()
	clear(b.joined)
	b.mu.Unlock()
	b.join()
	b.mu.Lock()
	b.fresh = false // the same interfaces as before: nobody new to greet
	b.mu.Unlock()
}

// newInterface says whether an interface came up since the last call.
func (b *beacon) newInterface() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := b.fresh
	b.fresh = false
	return f
}

// send puts a beacon out on every interface: a laptop on cable and WLAN at
// once is found from both.
func (b *beacon) send(a Announce) {
	data, _ := json.Marshal(a)
	data = append([]byte(beaconTag), data...)
	ifis := b.join()
	if len(ifis) == 0 {
		b.sp.WriteTo(data, nil, group) // whatever the system picks
		return
	}
	for _, ifi := range ifis {
		if err := b.sp.SetMulticastInterface(&ifi); err != nil {
			continue
		}
		if _, err := b.sp.WriteTo(data, nil, group); err != nil {
			b.log.Debug("cannot send the beacon", "interface", ifi.Name, "error", err)
		}
	}
}

// receive calls heard with every beacon until the socket is closed.
func (b *beacon) receive(heard func(Announce, net.IP)) {
	buf := make([]byte, 2048)
	for {
		n, from, err := b.recv.ReadFromUDP(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		if b.handle(buf[:n], from) {
			continue
		}
		data, ok := bytes.CutPrefix(buf[:n], []byte(beaconTag))
		if !ok {
			continue
		}
		var a Announce
		if json.Unmarshal(data, &a) != nil {
			continue
		}
		heard(a, from.IP)
	}
}

// handle answers a packet that is not a beacon, if a handler takes it.
func (b *beacon) handle(pkt []byte, from *net.UDPAddr) bool {
	b.mu.Lock()
	hs := b.answer
	b.mu.Unlock()
	for _, h := range hs {
		if bytes.HasPrefix(pkt, h.tag) {
			if out := h.f(pkt, from); out != nil {
				b.recv.WriteToUDP(out, from)
			}
			return true
		}
	}
	return false
}

func (b *beacon) close() {
	b.recv.Close()
	b.sp.Close()
}
