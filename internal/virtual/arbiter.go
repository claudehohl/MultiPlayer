package virtual

import (
	"slices"
	"sync"

	"multiplayer/internal/audio"
)

// The arbiter decides what this player's speakers play: its own Walze, or
// one of the virtual players it belongs to. The rule (docs/architecture.md) is
// one list, newest first, of what was chosen - by a press that changes
// what is heard: play, a song tapped, next, previous, seeking, the test
// click. The speakers play the first entry on it that is playing. So a
// member of A and B plays B once B is chosen, goes back to A when B
// stops, and back to its own song - if that was playing before - when
// neither plays any more.

// own is the player's own Walze on the list.
const own = ""

// Settings kept.
const (
	orderKey = "virtual_order" // the list, own as "-"
	heldKey  = "virtual_held"  // "1": the own song played when it was held
)

type arbiter struct {
	s *Service

	mu    sync.Mutex
	order []string
	// active is what has the speakers.
	active string
	// held says the own song was playing when a virtual player took the
	// speakers: it comes back when they are given back.
	held bool
	// onChange is told what has the speakers, after a change.
	onChange []func(string)
}

func newArbiter(s *Service) *arbiter {
	a := &arbiter{s: s}
	for _, e := range s.db.SettingList(orderKey) {
		if e == "-" {
			e = own
		}
		a.order = append(a.order, e)
	}
	if !slices.Contains(a.order, own) {
		a.order = append(a.order, own)
	}
	a.held = s.db.Setting(heldKey, "") == "1"
	return a
}

// save under lock.
func (a *arbiter) save() {
	list := make([]string, len(a.order))
	for i, e := range a.order {
		if e == own {
			e = "-"
		}
		list[i] = e
	}
	a.s.db.SetSettingList(orderKey, list)
	h := ""
	if a.held {
		h = "1"
	}
	a.s.db.SetSetting(heldKey, h)
}

// chose puts an entry at the top of the list.
func (a *arbiter) chose(entry string) {
	a.mu.Lock()
	a.order = slices.DeleteFunc(a.order, func(e string) bool { return e == entry })
	a.order = append([]string{entry}, a.order...)
	a.save()
	a.mu.Unlock()
	a.evaluate(true)
}

// forget takes a virtual player off the list: this player left it.
func (a *arbiter) forget(vp string) {
	a.mu.Lock()
	a.order = slices.DeleteFunc(a.order, func(e string) bool { return e == vp })
	a.save()
	a.mu.Unlock()
}

// ownPlaying says whether the own Walze plays, or played when a virtual
// player took over. Under lock.
func (a *arbiter) ownPlaying() bool {
	st := a.s.eng.Status()
	if st.Current != 0 && !st.Paused {
		return true
	}
	return a.active != own && a.held
}

// evaluate gives the speakers to the first entry that plays. chosen says a
// press caused it: the virtual player chosen starts as its plan says,
// rather than fading in over 4 s as one that is fallen back to does.
func (a *arbiter) evaluate(chosen bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	pick := own
	for _, e := range a.order {
		if e == own {
			if a.ownPlaying() {
				break
			}
			continue
		}
		if m := a.s.member(e); m != nil && m.sounding() {
			pick = e
			break
		}
	}
	if pick == a.active {
		return
	}
	from := a.active
	a.s.log.Info("the speakers change hands", "from", name(from), "to", name(pick), "chosen", chosen)
	if from == own {
		a.held = a.s.player.Hold()
	} else if m := a.s.member(from); m != nil {
		m.deactivate()
	}
	a.active = pick
	if pick == own {
		a.s.eng.ClearLane(audio.FadePause)
		if a.held {
			a.s.player.Release()
		}
		a.held = false
	} else if m := a.s.member(pick); m != nil {
		enter := audio.FadeResume
		if chosen {
			enter = 0
		}
		m.activate(enter)
	}
	a.save()
	fs := slices.Clone(a.onChange)
	go func() {
		for _, f := range fs {
			f(pick)
		}
	}()
}

func name(e string) string {
	if e == own {
		return "own Walze"
	}
	return e
}

// speakers is what has the speakers: own ("") or a virtual player's id.
func (a *arbiter) speakers() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active
}
