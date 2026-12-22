// Package peer finds the other MultiPlayers on the network, keeps their
// libraries copied into this one, and steers them.
//
// Every player sends a beacon to a multicast group every few seconds (who it
// is, its port, its library version) and listens for the others'. Those it
// has heard from lately are online; their music is a source here
// (multiplayer://<id>), copied again whenever their library version changes.
// Where multicast does not get through - some WLANs drop it - a player can
// be named by its address, and is then asked directly.
package peer

import (
	"net"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Announce is a beacon: what a player says about itself.
type Announce struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Port int    `json:"port"`
	Lib  string `json:"lib"`
	Ver  string `json:"ver"`
	// Hello asks everyone listening to answer at once, so a player that just
	// started sees the others within a moment rather than seconds.
	Hello bool `json:"hello,omitempty"`
	// Bye is a player quitting: it is offline now, not in 15 seconds.
	Bye bool `json:"bye,omitempty"`
	// Run is new with every start of the player. The same id with another
	// run is the player started again - its Bye may have been lost, its
	// port may have changed - or, when it is this player's own id, a copy
	// of its database running somewhere else.
	Run string `json:"run,omitempty"`

	// What the player says about virtual players (package virtual): the
	// versions of those it knows ("id:ver,..."), the one its speakers play,
	// and those it leads ("id,..."). Strings, so an Announce stays
	// comparable.
	VPs   string `json:"vps,omitempty"`
	Plays string `json:"plays,omitempty"`
	Leads string `json:"leads,omitempty"`
	// Mobile is a phone: it may be frozen in a pocket at any moment, so it
	// leads a virtual player only when no other member can.
	Mobile bool `json:"mobile,omitempty"`
	// Upd is what the player passes on to others as an update: the
	// machine its signed program is for ("linux-arm64", update.Arch), ""
	// for none (package update, self.go).
	Upd string `json:"upd,omitempty"`
}

// Peer is another player as far as it is known.
type Peer struct {
	ID      string
	Name    string
	Addr    string // host:port of its HTTP server
	Lib     string
	Version string
	Run     string
	Seen    time.Time
	Online  bool
	// Unreachable is why its HTTP port does not answer although its beacon
	// came through - most often a firewall that lets UDP in but not TCP.
	// Empty while it answers, or has not been asked yet.
	Unreachable string
	// What its beacon says about virtual players (Announce).
	VPs, Plays, Leads string
	Mobile            bool
	// Upd is what it passes on as an update (Announce.Upd).
	Upd string
}

// Usable says whether the player can be read from and steered: online,
// and its port not known to be blocked.
func (p Peer) Usable() bool { return p.Online && p.Unreachable == "" }

// EventKind is what changed about a player.
type EventKind int

const (
	Found       EventKind = iota // heard from for the first time, or again after being offline
	Renamed                      // it has a new name
	Library                      // its library version changed
	Lost                         // not heard from for offlineAfter, or it said bye
	Unreachable                  // its beacon comes, but its port does not answer
	Reachable                    // its port answers again
	Virtual                      // what it says about virtual players changed
	Offers                       // its version, or what it passes on as an update, changed
)

type Event struct {
	Kind EventKind
	Peer Peer
}

// offlineAfter is how long a player may stay silent. Beacons come every
// beaconEvery; three in a row lost, and its port not answering either
// (Network asks it once a beacon is late), means it is gone.
const offlineAfter = 15 * time.Second

// Registry is the list of the other players.
type Registry struct {
	self string
	now  func() time.Time

	mu    sync.Mutex
	peers map[string]*Peer
}

func NewRegistry(self string, now func() time.Time) *Registry {
	if now == nil {
		now = time.Now
	}
	return &Registry{self: self, now: now, peers: map[string]*Peer{}}
}

// Heard takes in a beacon (or an answer to /api/info) from ip, and says
// what changed. A player's own beacons come back to it; they are ignored.
func (r *Registry) Heard(a Announce, ip net.IP) []Event {
	if a.ID == "" || a.ID == r.self || a.Port <= 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.heard(a, ip)
}

// heard is Heard under the lock.
func (r *Registry) heard(a Announce, ip net.IP) []Event {
	p, known := r.peers[a.ID]
	if a.Bye {
		if !known || !p.Online {
			return nil
		}
		p.Online = false
		return []Event{{Lost, *p}}
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(a.Port))
	if !known {
		p = &Peer{ID: a.ID}
		r.peers[a.ID] = p
	}
	var evs []Event
	wasOnline := p.Online
	renamed := known && p.Name != a.Name
	newLib := known && p.Lib != a.Lib
	virtual := known && (p.VPs != a.VPs || p.Plays != a.Plays || p.Leads != a.Leads)
	offers := known && (p.Version != a.Ver || p.Upd != a.Upd)
	p.VPs, p.Plays, p.Leads, p.Mobile, p.Upd = a.VPs, a.Plays, a.Leads, a.Mobile, a.Upd
	// Started again while still taken for online: found anew, so its port
	// is asked again and its library copied, as after a proper Bye.
	restarted := known && a.Run != "" && p.Run != "" && a.Run != p.Run
	p.Name, p.Addr, p.Lib, p.Version, p.Seen, p.Online = a.Name, addr, a.Lib, a.Ver, r.now(), true
	if a.Run != "" {
		p.Run = a.Run
	}
	switch {
	case !wasOnline || restarted:
		if restarted {
			p.Unreachable = ""
		}
		evs = append(evs, Event{Found, *p})
	default:
		if renamed {
			evs = append(evs, Event{Renamed, *p})
		}
		if newLib {
			evs = append(evs, Event{Library, *p})
		}
		if virtual {
			evs = append(evs, Event{Virtual, *p})
		}
		if offers {
			evs = append(evs, Event{Offers, *p})
		}
	}
	return evs
}

// Reach notes whether a player's port answered: why not, or "" when it
// did. It says when that changed.
func (r *Registry) Reach(id, why string) []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.peers[id]
	if !ok || !p.Online {
		return nil
	}
	was := p.Unreachable
	p.Unreachable = why
	switch {
	case was == "" && why != "":
		return []Event{{Unreachable, *p}}
	case was != "" && why == "":
		return []Event{{Reachable, *p}}
	}
	return nil
}

// Answered takes in what a player said on its port: as good as a beacon for
// one that is online. One that went offline is not brought back by it: the
// answer may be older than its bye.
func (r *Registry) Answered(a Announce, ip net.IP) []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.peers[a.ID]; !ok || !p.Online {
		return nil
	}
	return r.heard(a, ip)
}

// Late lists the players online but not heard from for longer than after:
// their beacon may have been lost on the way, so Network asks them
// directly before Sweep gives up on them.
func (r *Registry) Late(after time.Duration) []Peer {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Peer
	for _, p := range r.peers {
		if p.Online && r.now().Sub(p.Seen) > after {
			out = append(out, *p)
		}
	}
	return out
}

// Sweep finds the players that have gone quiet.
func (r *Registry) Sweep() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var evs []Event
	for _, p := range r.peers {
		if p.Online && r.now().Sub(p.Seen) > offlineAfter {
			p.Online = false
			evs = append(evs, Event{Lost, *p})
		}
	}
	return evs
}

// Get is a player by its id.
func (r *Registry) Get(id string) (Peer, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.peers[id]
	if !ok {
		return Peer{}, false
	}
	return *p, true
}

// All lists every player heard from since the start, by name.
func (r *Registry) All() []Peer {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Peer, 0, len(r.peers))
	for _, p := range r.peers {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b Peer) int {
		if a.Name != b.Name {
			if a.Name < b.Name {
				return -1
			}
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		return 1
	})
	return out
}
