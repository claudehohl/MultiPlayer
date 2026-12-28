package netapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"multiplayer/internal/db"
)

// A virtual player (package virtual) is steered like a player: the same
// State and the same Commands, under /api/virtual/<id>/. Its state carries
// more: the plan its members play to.

// Virtual is what a virtual player's state adds to State.
type Virtual struct {
	ID string `json:"id"`
	// Leader is the member that keeps the Walze and makes the plan; Clock
	// names its clock (a new one with every start), which the plan's times
	// are on.
	Leader string `json:"leader"`
	Clock  string `json:"clock"`
	// Now is the leader's clock when the state was sent.
	Now  int64 `json:"now"`
	Segs []Seg `json:"segs"`
	// Main is the stretch of the song heard now, Follow the one planned
	// after it; Held is a song interrupted by a spontaneous one.
	Main    int64 `json:"main,omitempty"`
	Follow  int64 `json:"follow,omitempty"`
	Held    *Held `json:"held,omitempty"`
	Current int   `json:"current"`
	Spont   int   `json:"spont"`
	Paused  bool  `json:"paused,omitempty"`
	// PausedAt is where the paused song stands, ns.
	PausedAt int64 `json:"pausedAt,omitempty"`
	// Sounding says the virtual player is heard: a song plays, or the test
	// click.
	Sounding bool `json:"sounding,omitempty"`
	// Chosen counts the presses that choose it: play from pause, play now,
	// jump, next, previous, seek and test sound, but not the volume or a
	// change to the Walze. A member in several virtual players plays the one
	// chosen last.
	Chosen int64 `json:"chosen"`
	// Test is the stretch of the test click, 0 while it is off.
	Test int64 `json:"test,omitempty"`
	// Term counts the leaders it has had.
	Term int64 `json:"term"`
}

// Seg is a stretch of a song on the plan (audio.LaneSeg), times in ns on
// the leader's clock.
type Seg struct {
	ID      int64  `json:"id"`
	Key     db.Key `json:"key"`
	Click   bool   `json:"click,omitempty"`
	Origin  int64  `json:"origin"`
	From    int64  `json:"from"`
	FadeIn  int64  `json:"fadeIn,omitempty"`
	Until   int64  `json:"until,omitempty"`
	FadeOut int64  `json:"fadeOut,omitempty"`
	// Bounds of the song's music, ns; End 0 while not measured.
	Start    int64 `json:"start,omitempty"`
	End      int64 `json:"end,omitempty"`
	Duration int64 `json:"dur,omitempty"`
}

// Held is the song a spontaneous one interrupted, and where it stands.
type Held struct {
	Key db.Key `json:"key"`
	Pos int64  `json:"pos"` // ns
}

// ServeEvents streams state() as server-sent events: at once, then after
// every signal on the channel subscribe hands out (coalesced) and every
// stateEvery. subscribe returns what ends the subscription.
func ServeEvents(w http.ResponseWriter, r *http.Request, subscribe func(chan struct{}) func(), state func() any) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)
		return
	}
	ch := make(chan struct{}, 1)
	defer subscribe(ch)()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	send := func() bool {
		var buf bytes.Buffer
		buf.WriteString("data: ")
		json.NewEncoder(&buf).Encode(state()) // ends in a newline
		buf.WriteString("\n")
		if _, err := w.Write(buf.Bytes()); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	if !send() {
		return
	}
	tick := time.NewTicker(stateEvery)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			time.Sleep(coalesce)
			select {
			case <-ch:
			default:
			}
		case <-tick.C:
		}
		if !send() {
			return
		}
	}
}

// WriteJSON answers with v.
func WriteJSON(w http.ResponseWriter, r *http.Request, v any) { writeJSON(w, r, v, false) }
