package virtual

import (
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"multiplayer/internal/audio"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// fakeStage is a player whose own Walze and members sound as a test says.
type fakeStage struct {
	own     bool
	members map[string]*fakeMember
	did     []string
}

func (f *fakeStage) OwnSounds() bool { return f.own }
func (f *fakeStage) Hold() bool {
	was := f.own
	f.own = false
	f.did = append(f.did, "hold")
	return was
}
func (f *fakeStage) Release()   { f.own = true; f.did = append(f.did, "release") }
func (f *fakeStage) ClearLane() { f.did = append(f.did, "clear") }
func (f *fakeStage) Performer(vp string) (performer, bool) {
	m, ok := f.members[vp]
	return m, ok
}

// fakeMember is a member of a virtual player.
type fakeMember struct {
	sounds, active bool
	enter          time.Duration
}

func (m *fakeMember) sounding() bool               { return m.sounds }
func (m *fakeMember) activate(enter time.Duration) { m.active, m.enter = true, enter }
func (m *fakeMember) deactivate()                  { m.active = false }

type fakeSettings struct {
	one  map[string]string
	list map[string][]string
}

func (f *fakeSettings) Setting(k, def string) string {
	if v, ok := f.one[k]; ok {
		return v
	}
	return def
}
func (f *fakeSettings) SetSetting(k, v string) error              { f.one[k] = v; return nil }
func (f *fakeSettings) SettingList(k string) []string             { return f.list[k] }
func (f *fakeSettings) SetSettingList(k string, v []string) error { f.list[k] = v; return nil }

func newStage() (*fakeStage, *fakeSettings, *arbiter) {
	st := &fakeStage{members: map[string]*fakeMember{"a": {}, "b": {}}}
	set := &fakeSettings{map[string]string{}, map[string][]string{}}
	return st, set, newArbiter(st, set, quiet)
}

// has checks what has the speakers, and that no other member plays.
func has(t *testing.T, st *fakeStage, a *arbiter, want string) {
	t.Helper()
	if got := a.speakers(); got != want {
		t.Errorf("%s has the speakers, want %s", name(got), name(want))
	}
	for id, m := range st.members {
		if m.active != (id == want) {
			t.Errorf("member %s active: %v, with the speakers at %s", id, m.active, name(want))
		}
	}
}

// The one chosen last plays; when it stops the one before comes back, and
// the own Walze after the last, if it was playing.
func TestSpeakersGoToTheLastChosen(t *testing.T) {
	st, _, a := newStage()
	st.own = true
	st.members["a"].sounds, st.members["b"].sounds = true, true
	a.evaluate(false)
	has(t, st, a, own) // sounding is not enough: nobody chose them here

	a.chose("a")
	has(t, st, a, "a")
	if st.own || st.members["a"].enter != 0 {
		t.Errorf("chosen: own Walze sounds %v, fade in %v, want silent and none", st.own, st.members["a"].enter)
	}
	a.chose("b")
	has(t, st, a, "b")

	st.members["b"].sounds = false
	a.evaluate(false)
	has(t, st, a, "a")
	if got := st.members["a"].enter; got != audio.FadeResume {
		t.Errorf("coming back, a fades in over %v, want %v", got, audio.FadeResume)
	}
	st.members["a"].sounds = false
	a.evaluate(false)
	has(t, st, a, own)
	if !st.own {
		t.Error("the own Walze did not go on")
	}
	if want := []string{"hold", "clear", "release"}; !slices.Equal(st.did, want) {
		t.Errorf("the player was told %v, want %v", st.did, want)
	}
}

// An own Walze that was paused stays paused.
func TestPausedWalzeStaysPaused(t *testing.T) {
	st, _, a := newStage()
	st.members["a"].sounds = true
	a.chose("a")
	st.members["a"].sounds = false
	a.evaluate(false)
	has(t, st, a, own)
	if st.own {
		t.Error("the own Walze plays, though it was paused before")
	}
}

// A press on the own Walze takes the speakers back while the virtual player
// plays on elsewhere.
func TestOwnWalzeChosen(t *testing.T) {
	st, _, a := newStage()
	st.members["a"].sounds = true
	a.chose("a")
	st.own = true // play was pressed
	a.chose(own)
	has(t, st, a, own)
	a.evaluate(false)
	has(t, st, a, own)
}

// Leaving a virtual player gives the speakers back.
func TestForgottenMemberLosesTheSpeakers(t *testing.T) {
	st, _, a := newStage()
	st.own = true
	st.members["a"].sounds = true
	a.chose("a")
	a.forget("a")
	a.evaluate(false)
	has(t, st, a, own)
	if !st.own {
		t.Error("the own Walze did not go on")
	}
}

// The list and the held song survive a restart.
func TestArbiterRemembers(t *testing.T) {
	st, set, a := newStage()
	st.own = true
	st.members["a"].sounds = true
	a.chose("b")
	a.chose("a")

	b := newArbiter(st, set, quiet)
	if want := []string{"a", "b", own}; !slices.Equal(b.order, want) || !b.held {
		t.Errorf("after a restart: %q, held %v, want %q, held", b.order, b.held, want)
	}
}
