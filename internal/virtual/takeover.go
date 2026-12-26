package virtual

import (
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/queue"
)

// saved is what is kept of a virtual player in the database.
type saved struct {
	Rows    []db.Key     `json:"rows"`
	Current int          `json:"current"`
	Spont   int          `json:"spont"`
	Repeat  bool         `json:"repeat,omitempty"`
	Volume  float64      `json:"volume"`
	Pos     int64        `json:"pos"` // ns, of the song heard
	Held    *netapi.Held `json:"held,omitempty"`
	Chosen  int64        `json:"chosen"`
	Term    int64        `json:"term"`
}

// toSaved is the state as kept.
func toSaved(st netapi.State, now int64) saved {
	v := st.Virtual
	sv := saved{Current: v.Current, Spont: v.Spont, Repeat: st.Repeat, Volume: st.Volume, Held: v.Held,
		Chosen: v.Chosen, Term: v.Term, Pos: v.PausedAt}
	for _, r := range st.Rows {
		sv.Rows = append(sv.Rows, r.Key)
	}
	for _, s := range v.Segs {
		if s.ID == v.Main {
			sv.Pos = max(0, now-s.Origin)
		}
	}
	return sv
}

// restoreWalze puts the rows back, by their keys: songs not in this
// library are left out.
func (l *leader) restoreWalze(rows []db.Key, current, spont int, repeat bool) {
	var ids []int64
	newCur, newSpont := -1, -1
	for i, k := range rows {
		id, err := l.lib.Resolve(k)
		if err != nil {
			if i < current {
				current--
			}
			if i < spont {
				spont--
			}
			continue
		}
		if i == current {
			newCur = len(ids)
		}
		if i == spont {
			newSpont = len(ids)
		}
		ids = append(ids, id)
	}
	if newCur < 0 {
		newCur = min(max(current, 0), len(ids))
		if current < 0 || current >= len(rows) {
			newCur = len(ids)
		}
	}
	l.w = queue.Restore(ids, newCur, newSpont, repeat)
}

// restoreSaved starts from what the database kept: paused where it was.
func (l *leader) restoreSaved(sv saved) {
	l.restoreWalze(sv.Rows, sv.Current, sv.Spont, sv.Repeat)
	l.volume = sv.Volume
	l.chosen, l.term = sv.Chosen, sv.Term+1
	if l.w.Playing() >= 0 {
		l.paused, l.pausedAt = true, time.Duration(sv.Pos)
	}
	if sv.Held != nil && l.w.SpontActive() {
		if id, err := l.lib.Resolve(sv.Held.Key); err == nil {
			l.held = &heldSong{track: id, pos: time.Duration(sv.Held.Pos)}
		}
	}
}

// restoreState takes over from the leader before, whose last state this
// member kept. Its times are on that leader's clock; toLocal turns them
// into this one's. The stretches keep their ids, so the members play on.
func (l *leader) restoreState(st netapi.State, toLocal func(int64) int64) {
	v := st.Virtual
	l.restoreWalze(keysOf(st.Rows), v.Current, v.Spont, st.Repeat)
	l.volume = st.Volume
	l.chosen, l.term = v.Chosen, v.Term+1
	l.paused, l.pausedAt = v.Paused, time.Duration(v.PausedAt)
	if v.Held != nil {
		if id, err := l.lib.Resolve(v.Held.Key); err == nil {
			l.held = &heldSong{track: id, pos: time.Duration(v.Held.Pos)}
		}
	}
	for _, ns := range v.Segs {
		s := &seg{Seg: ns}
		if !s.Click {
			id, err := l.lib.Resolve(s.Key)
			if err != nil {
				continue
			}
			s.track = id
			if t, ok := l.track(id); ok && t.Bounds == nil && s.End > 0 {
				// The leader before had measured it. The library here may
				// not know, and with the song's owner gone - often that
				// leader itself - it could not be measured now.
				t.Bounds = &db.Bounds{Duration: time.Duration(s.Duration), Start: time.Duration(s.Start), End: time.Duration(s.End)}
				l.cache[id] = t
			}
		}
		shift := func(t int64) int64 {
			if t == 0 {
				return 0
			}
			return toLocal(t)
		}
		s.Origin, s.From, s.Until = toLocal(s.Origin), toLocal(s.From), shift(s.Until)
		l.segs = append(l.segs, s)
		l.nextID = max(l.nextID, s.ID)
		switch s.ID {
		case v.Main:
			l.main = s
		case v.Follow:
			l.follow = s
		case v.Test:
			l.test = s
		}
	}
	l.planFollow()
}

func keysOf(rows []netapi.Row) []db.Key {
	out := make([]db.Key, len(rows))
	for i, r := range rows {
		out[i] = r.Key
	}
	return out
}
