// Package virtual lets several players play as one: a virtual player has
// members - players on the network - and a Walze of its own, and every
// member plays its songs at the same moment (docs/architecture.md).
//
// One member leads (leader.go): it keeps the Walze and turns every press of
// a button into a plan - which song is heard from when, on its clock. The
// members follow the plan (member.go): each measures its clock against the
// leader's (clock.go) and hands the plan to its engine (audio.Lane), which
// plays it on the sample. A member in several virtual players plays the one
// chosen last (arbiter.go). Service ties it together and speaks HTTP.
package virtual

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

// Def is a virtual player as anyone may change it: its name and members.
type Def struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []Member `json:"members"`
	// Ver counts its changes; By is the player that made the last one. The
	// higher Ver wins, and on a tie the larger By.
	Ver     int64  `json:"ver"`
	By      string `json:"by"`
	Deleted bool   `json:"deleted,omitempty"`
}

// Member is a player in a virtual player.
type Member struct {
	ID string `json:"id"`
	// Gain is its share of the volume, 0 to 1: speakers that are louder
	// than the others are turned down here.
	Gain float64 `json:"gain"`
	// LatencyMs is how late its speakers sound, a Bluetooth box's delay:
	// it plays that much earlier. Below 0 when it sounds earlier than
	// thought.
	LatencyMs int `json:"latencyMs"`
}

// Latency limits, in ms.
const (
	MinLatency = -200
	MaxLatency = 1000
)

// newer says whether d replaces old.
func (d Def) newer(old Def) bool {
	if d.Ver != old.Ver {
		return d.Ver > old.Ver
	}
	return d.By > old.By
}

// Member is the member with id, if it is one.
func (d Def) Member(id string) (Member, bool) {
	i := slices.IndexFunc(d.Members, func(m Member) bool { return m.ID == id })
	if i < 0 {
		return Member{}, false
	}
	return d.Members[i], true
}

// maxLatency is the largest latency of its members, or 0.
func (d Def) maxLatency() int {
	n := 0
	for _, m := range d.Members {
		n = max(n, m.LatencyMs)
	}
	return n
}

func newRunID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func newVPID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// summary is what the beacon says of the virtual players known:
// "id:ver,id:ver", sorted.
func summary(defs map[string]Def) string {
	var parts []string
	for _, d := range defs {
		parts = append(parts, d.ID+":"+strconv.FormatInt(d.Ver, 10))
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// parseSummary reads a summary.
func parseSummary(s string) map[string]int64 {
	out := map[string]int64{}
	for _, p := range strings.Split(s, ",") {
		id, v, ok := strings.Cut(p, ":")
		if !ok {
			continue
		}
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			out[id] = n
		}
	}
	return out
}

// leadsTerm finds a virtual player in what a player says it leads
// ("id:term,..."; a bare id, from a version before terms, is term 0).
func leadsTerm(list, vp string) (int64, bool) {
	if vp == "" {
		return 0, false
	}
	for _, item := range strings.Split(list, ",") {
		id, term, _ := strings.Cut(item, ":")
		if id == vp {
			t, _ := strconv.ParseInt(term, 10, 64)
			return t, true
		}
	}
	return 0, false
}
