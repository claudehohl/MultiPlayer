package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"multiplayer/internal/netapi"
)

// notLeader answers a request meant for the leader.
func (s *Service) notLeader(w http.ResponseWriter, id string) {
	who := ""
	if d, ok := s.def(id); ok {
		who = s.leaderOf(d)
	}
	http.Error(w, "not the leader of this virtual player; ask "+who, http.StatusConflict)
}

func (s *Service) serveEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ld := s.leading(id)
	if ld == nil {
		s.notLeader(w, id)
		return
	}
	// The stream ends with the leading. Kept open, it went on sending the
	// last state of a leader no longer leading, every few seconds, and the
	// members took that for a leader alive: they played its plan for ever,
	// deaf to the next one's pause and volume.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(ld.ctx, cancel)()
	r = r.WithContext(ctx)
	netapi.ServeEvents(w, r, func(ch chan struct{}) func() {
		ld.mu.Lock()
		ld.subs[ch] = true
		ld.mu.Unlock()
		return func() {
			ld.mu.Lock()
			delete(ld.subs, ch)
			ld.mu.Unlock()
		}
	}, func() any {
		d, _ := s.def(id)
		return ld.l.State(d.Name)
	})
}

func (s *Service) serveControl(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ld := s.leading(id)
	if ld == nil {
		s.notLeader(w, id)
		return
	}
	var c netapi.Command
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&c); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := ld.l.Do(c); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errStale) {
			code = http.StatusConflict
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveMember tells how this player stands in a virtual player: whom it
// takes for the leader, whether it leads, and how its member follows.
func (s *Service) serveMember(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, ok := s.def(id)
	if !ok {
		http.Error(w, "no such virtual player", http.StatusNotFound)
		return
	}
	out := map[string]any{"self": s.self, "leaderOf": s.leaderOf(d), "speakers": s.arb.speakers()}
	if t, ok := s.leadTerm(s.self, id); ok {
		out["leads"] = t
	}
	s.mu.Lock()
	out["termSeen"] = s.terms[id]
	s.mu.Unlock()
	if m := s.member(id); m != nil {
		out["member"] = m.report()
	}
	netapi.WriteJSON(w, r, out)
}
