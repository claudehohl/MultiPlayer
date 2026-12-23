package ui

import (
	"testing"

	"multiplayer/internal/peer"
	"multiplayer/internal/player"
)

// The interface shows what was heard here last. (A virtual player pausing is
// not among the cases: nothing is heard then, so nothing asks.)
func TestFollowsWhatIsHeard(t *testing.T) {
	r := &peer.Remote{}
	for _, c := range []struct {
		name string
		u    *UI
		now  string
		want bool
	}{
		{"a virtual player starts", &UI{}, "party", true},
		{"it starts again, this player chosen meanwhile", &UI{heard: "party"}, "party", true},
		{"another virtual player takes over", &UI{remote: r, steerVP: "party", heard: "party"}, "b", true},
		{"the own song comes back", &UI{remote: r, steerVP: "party", heard: "party"}, "", true},
		{"the next own song, a virtual player chosen but not started", &UI{remote: r, steerVP: "party"}, "", false},
		{"another player steered, a virtual one starts", &UI{remote: r}, "party", false},
		{"another player steered, the own song comes back", &UI{remote: r, heard: "party"}, "", false},
		{"waiting for the player chosen", &UI{choosing: true, heard: "party"}, "", false},
	} {
		if got := c.u.follows(c.now); got != c.want {
			t.Errorf("%s: follows %v, want %v", c.name, got, c.want)
		}
	}
}

// The mouse at the panel steers what was heard there last.
func TestMouseSteersWhatWasHeard(t *testing.T) {
	r, own := &peer.Remote{}, &player.Player{}
	for _, c := range []struct {
		name           string
		steerVP, heard string
		want           Controller
	}{
		{"a virtual player shown and heard, paused or not", "party", "party", r},
		{"one shown, but not heard yet", "party", "", own},
		{"one heard, another player shown", "", "party", own},
	} {
		u := &UI{player: r, remote: r, local: own, steerVP: c.steerVP, heard: c.heard}
		if u.speakers() != c.want {
			t.Errorf("%s: the mouse steers the wrong player", c.name)
		}
	}
}
