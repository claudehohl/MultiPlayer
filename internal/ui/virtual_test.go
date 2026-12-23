package ui

import (
	"testing"

	"multiplayer/internal/virtual"
)

// "elsewhere" is only said of a member while the virtual player plays, or
// if it plays another one.
func TestMembersText(t *testing.T) {
	m := func(name, plays string, online bool) virtual.MemberState {
		return virtual.MemberState{Name: name, Plays: plays, Online: online}
	}
	for _, c := range []struct {
		name string
		ms   []virtual.MemberState
		want string
	}{
		{"playing", []virtual.MemberState{m("A", "party", true), m("B", "", true), m("C", "", false)}, "A ▶ · B (elsewhere) · C (offline)"},
		{"paused", []virtual.MemberState{m("A", "", true), m("B", "", true), m("C", "", false)}, "A · B · C (offline)"},
		{"paused, one in another virtual player", []virtual.MemberState{m("A", "", true), m("B", "other", true)}, "A · B (elsewhere)"},
	} {
		if got := membersText(c.ms, "party"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
