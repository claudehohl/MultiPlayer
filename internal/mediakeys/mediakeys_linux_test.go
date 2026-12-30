//go:build !android

package mediakeys

import (
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestMetadata(t *testing.T) {
	p := &props{}
	meta := func(m map[string]dbus.Variant) map[string]dbus.Variant {
		return m["Metadata"].Value().(map[string]dbus.Variant)
	}

	first := p.show(State{Loaded: true, Playing: true, Title: "A", Artist: "B", Album: "C", Length: 2 * time.Second})
	if got := first["PlaybackStatus"].Value(); got != "Playing" {
		t.Errorf("status %v, want Playing", got)
	}
	if got := meta(first)["mpris:length"].Value(); got != int64(2_000_000) {
		t.Errorf("length %v, want 2000000", got)
	}

	paused := p.show(State{Loaded: true, Title: "A", Artist: "B", Album: "C"})
	if got := paused["PlaybackStatus"].Value(); got != "Paused" {
		t.Errorf("status %v, want Paused", got)
	}
	if meta(paused)["mpris:trackid"] != meta(first)["mpris:trackid"] {
		t.Error("a pause made a new song of it")
	}

	// A name that is no UTF-8 would get the player thrown off the bus.
	second := meta(p.show(State{Loaded: true, Title: "b\xe4r\x00"}))
	if got := second["xesam:title"].Value(); got != "b\uFFFDr" {
		t.Errorf("title %q", got)
	}
	if _, ok := second["xesam:album"]; ok {
		t.Error("the album of the song before is still there")
	}
	if second["mpris:trackid"] == meta(first)["mpris:trackid"] {
		t.Error("the second song has the id of the first")
	}

	none := p.show(State{})
	if got := none["PlaybackStatus"].Value(); got != "Stopped" || len(meta(none)) != 0 {
		t.Errorf("nothing loaded: %v, %v", got, meta(none))
	}
}

// Show keeps only the newest state while nobody fetches it.
func TestShowKeepsTheNewest(t *testing.T) {
	k := &Keys{states: make(chan State, 1)}
	k.Show(State{Title: "A"})
	k.Show(State{Title: "B"})
	if got := <-k.states; got.Title != "B" {
		t.Errorf("got %q, want B", got.Title)
	}
	k.Show(State{Title: "B"})
	if len(k.states) != 0 {
		t.Error("the same state was sent twice")
	}
	(*Keys)(nil).Show(State{Title: "A"}) // Windows, macOS, Android
}
