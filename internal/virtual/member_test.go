package virtual

import (
	"sync"
	"testing"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/netapi"
)

// newTestMember is a member of "party" that leads it as well (so the plan's
// clock is its own), with a real engine and no network.
func newTestMember() *member {
	s := &Service{self: "me", log: quiet, eng: audio.NewEngine(), terms: map[string]int64{},
		defs: map[string]Def{"party": {ID: "party", Members: []Member{{ID: "me", Gain: 1}}}}}
	return &member{s: s, vp: "party", leader: "me", songs: map[int64]*audio.Song{}, given: map[int64]bool{},
		loading: map[int64]bool{}, failed: map[int64]bool{}, starved: map[int64]bool{}}
}

// plan is a state with the test click as every stretch: no song to load.
func plan(chosen int64, segs ...int64) netapi.State {
	v := &netapi.Virtual{ID: "party", Leader: "me", Chosen: chosen, Sounding: true}
	for _, id := range segs {
		v.Segs = append(v.Segs, netapi.Seg{ID: id, Origin: audio.Now(), From: audio.Now(), Click: true})
	}
	return netapi.State{Volume: 1, Virtual: v}
}

// Only a press after the member joined chooses the virtual player: the
// first state tells of presses from long ago.
func TestMemberSeesPresses(t *testing.T) {
	m := newTestMember()
	for i, c := range []struct {
		chosen int64
		want   bool
	}{{5, false}, {5, false}, {6, true}, {6, false}} {
		if got := m.take(plan(c.chosen)); got != c.want {
			t.Errorf("state %d: chosen %v, want %v", i, got, c.want)
		}
	}
}

// A song no longer on the plan is forgotten, one still on it kept.
func TestMemberForgetsWhatLeftThePlan(t *testing.T) {
	m := newTestMember()
	m.songs[1], m.songs[2] = audio.NewClick(1), audio.NewClick(2)
	m.failed[1], m.failed[2] = true, true
	m.take(plan(0, 2, 3))
	if m.songs[1] != nil || m.songs[2] == nil || m.failed[1] || !m.failed[2] {
		t.Errorf("kept songs %v, failed %v, want only 2", m.songs, m.failed)
	}
}

// With the speakers the plan goes to the engine, without them it does not.
func TestMemberPlaysOnlyWithTheSpeakers(t *testing.T) {
	m := newTestMember()
	m.take(plan(0, 1))
	m.push()
	if id := m.s.eng.LaneID(); id != "" {
		t.Fatalf("the engine plays %q before the speakers were given", id)
	}
	m.activate(0)
	if id := m.s.eng.LaneID(); id != "party" {
		t.Fatalf("the engine plays %q, want the plan", id)
	}
	deadline := time.Now().Add(5 * time.Second)
	for m.mu.Lock(); !m.given[1]; m.mu.Lock() {
		m.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("the song never reached the engine")
		}
		time.Sleep(time.Millisecond)
	}
	m.mu.Unlock()
}

// A plan on its way to the engine must not get there after the speakers
// were taken away: the virtual player sounded on beside what had them now.
func TestNoPlanAfterTheSpeakersAreGone(t *testing.T) {
	m := newTestMember()
	m.take(plan(0))
	for i := range 10000 {
		m.activate(0)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(m.push)
		}
		m.deactivate()
		m.s.eng.ClearLane(0) // as the arbiter does
		wg.Wait()
		if id := m.s.eng.LaneID(); id != "" {
			t.Fatalf("round %d: the engine plays %q after the speakers were taken away", i, id)
		}
	}
}
