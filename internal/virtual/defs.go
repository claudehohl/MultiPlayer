package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/peer"
)

func (s *Service) def(id string) (Def, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.defs[id]
	return d, ok && !d.Deleted
}

// Defs lists the virtual players, by name.
func (s *Service) Defs() []Def {
	s.mu.Lock()
	var out []Def
	for _, d := range s.defs {
		if !d.Deleted {
			out = append(out, d)
		}
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b Def) int { return strings.Compare(strings.ToLower(a.Name)+a.ID, strings.ToLower(b.Name)+b.ID) })
	return out
}

// Def is one virtual player.
func (s *Service) Def(id string) (Def, bool) { return s.def(id) }

// keep stores a definition if it is newer than the one known, and says
// whether it was. Under lock.
func (s *Service) keep(d Def) bool {
	if old, ok := s.defs[d.ID]; ok && !d.newer(old) {
		return false
	}
	body, _ := json.Marshal(Def{Name: d.Name, Members: d.Members})
	if err := s.db.PutVirtual(db.VirtualRow{ID: d.ID, Ver: d.Ver, By: d.By, Deleted: d.Deleted, Def: string(body)}); err != nil {
		s.log.Warn("cannot keep a virtual player", "error", err)
		return false
	}
	old, had := s.defs[d.ID]
	s.defs[d.ID] = d
	// A player added is a player that joins: it plays the party at once,
	// as if it had been chosen.
	_, was := old.Member(s.self)
	if _, is := d.Member(s.self); is && !d.Deleted && (!had || !was) {
		go s.arb.chose(d.ID)
	}
	return true
}

// Save changes a virtual player, or makes a new one when d.ID is empty. It
// returns it as kept.
func (s *Service) Save(d Def) (Def, error) {
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" && !d.Deleted {
		return d, errors.New("a virtual player needs a name")
	}
	for i := range d.Members {
		m := &d.Members[i]
		m.Gain = max(0, min(1, m.Gain))
		m.LatencyMs = max(MinLatency, min(MaxLatency, m.LatencyMs))
	}
	s.mu.Lock()
	if d.ID == "" {
		d.ID = newVPID()
	}
	d.Ver = s.defs[d.ID].Ver + 1
	d.By = s.self
	s.keep(d)
	s.mu.Unlock()
	s.log.Info("virtual player changed", "name", d.Name, "members", len(d.Members), "deleted", d.Deleted)
	s.reconcile()
	s.notify()
	return d, nil
}

// Delete removes a virtual player, everywhere.
func (s *Service) Delete(id string) error {
	d, ok := s.def(id)
	if !ok {
		return errors.New("no such virtual player")
	}
	d.Deleted = true
	_, err := s.Save(d)
	return err
}

// serveDefs hands out every definition known, deleted ones too.
func (s *Service) serveDefs(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	out := make([]Def, 0, len(s.defs))
	for _, d := range s.defs {
		out = append(out, d)
	}
	s.mu.Unlock()
	netapi.WriteJSON(w, r, out)
}

// fetchNewer fetches the definitions of players that know newer ones.
func (s *Service) fetchNewer() {
	for _, p := range s.net.Peers() {
		if !p.Usable() || p.VPs == "" {
			continue
		}
		s.mu.Lock()
		newer := false
		for id, ver := range parseSummary(p.VPs) {
			if d, ok := s.defs[id]; !ok || ver > d.Ver {
				newer = true
			}
		}
		due := time.Since(s.fetched[p.ID]) > 2*time.Second
		if newer && due {
			s.fetched[p.ID] = time.Now()
		}
		s.mu.Unlock()
		if newer && due {
			go s.fetch(p)
		}
	}
}

func (s *Service) fetch(p peer.Peer) {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+p.Addr+"/api/virtuals", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var defs []Def
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&defs) != nil {
		return
	}
	changed := false
	s.mu.Lock()
	for _, d := range defs {
		if d.ID != "" && s.keep(d) {
			changed = true
			s.log.Info("virtual player heard of", "name", d.Name, "from", p.Name, "deleted", d.Deleted)
		}
	}
	s.mu.Unlock()
	if changed {
		s.reconcile()
		s.notify()
	}
}

func (s *Service) allDefs() []Def {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Def, 0, len(s.defs))
	for _, d := range s.defs {
		out = append(out, d)
	}
	return out
}
