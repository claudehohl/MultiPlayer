package ui

import (
	"testing"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/mediakeys"
)

func TestMediaState(t *testing.T) {
	song := db.Track{Title: "Song", Artist: "Band", Album: "Record", Filename: "x.mp3"}
	radio := db.Track{Title: "Radio X"}
	for _, c := range []struct {
		name string
		t    db.Track
		st   audio.Status
		ok   bool
		want mediakeys.State
	}{
		{"nothing loaded", db.Track{}, audio.Status{}, false, mediakeys.State{}},
		{"a song plays", song, audio.Status{Current: 1, Length: time.Minute}, true,
			mediakeys.State{Loaded: true, Playing: true, Title: "Song", Artist: "Band", Album: "Record", Length: time.Minute}},
		{"a paused file without tags", db.Track{Filename: "x.mp3"}, audio.Status{Current: 1, Paused: true}, true,
			mediakeys.State{Loaded: true, Title: "x"}},
		{"a station", radio, audio.Status{Current: 1, Live: true}, true,
			mediakeys.State{Loaded: true, Playing: true, Title: "Radio X"}},
		{"a station that names its song", radio, audio.Status{Current: 1, Live: true, StreamTitle: "Band - Song"}, true,
			mediakeys.State{Loaded: true, Playing: true, Title: "Song", Artist: "Band", Album: "Radio X"}},
	} {
		if got := mediaState(c.t, c.st, c.ok); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// pausable is a player that only knows whether it plays.
type pausable struct {
	Controller
	loaded, paused bool
	toggled        int
}

func (p *pausable) NowPlaying() (db.Track, audio.Status, bool) {
	return db.Track{}, audio.Status{Paused: p.paused}, p.loaded
}
func (p *pausable) TogglePause() { p.toggled++ }

// A desktop that asks for pause must not start a paused song, nor the other
// way round.
func TestSetPlaying(t *testing.T) {
	for _, c := range []struct {
		name           string
		loaded, paused bool
		on             bool
		want           int
	}{
		{"play while playing", true, false, true, 0},
		{"play while paused", true, true, true, 1},
		{"play with nothing loaded", false, false, true, 1},
		{"pause while playing", true, false, false, 1},
		{"pause while paused", true, true, false, 0},
		{"pause with nothing loaded", false, false, false, 0},
	} {
		p := &pausable{loaded: c.loaded, paused: c.paused}
		(&UI{player: p}).setPlaying(c.on)
		if p.toggled != c.want {
			t.Errorf("%s: toggled %d times, want %d", c.name, p.toggled, c.want)
		}
	}
}
