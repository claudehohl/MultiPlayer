package virtual

import (
	"context"
	"encoding/json"
	"net"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/peer"
	"multiplayer/internal/player"
)

// leading is a virtual player this player leads.
type leading struct {
	l      *leader
	term   int64
	ctx    context.Context // ends when the leading does
	cancel context.CancelFunc
	mu     sync.Mutex
	subs   map[chan struct{}]bool
}

// online lists the members of a virtual player that can be reached now,
// sorted by id.
func (s *Service) online(d Def) []string {
	var out []string
	for _, m := range d.Members {
		if m.ID == s.self || s.net.Online(m.ID) {
			out = append(out, m.ID)
		}
	}
	slices.Sort(out)
	return out
}

// leaderOf is the member that leads a virtual player: see pickLeader. ""
// while nobody can.
func (s *Service) leaderOf(d Def) string {
	var cs []candidate
	for _, id := range s.online(d) {
		t, leads := s.leadTerm(id, d.ID)
		cs = append(cs, candidate{id: id, mobile: s.mobile(id), leads: leads, term: t})
	}
	return pickLeader(cs)
}

// candidate is a member online, as leaderOf sees it.
type candidate struct {
	id     string
	mobile bool
	leads  bool
	term   int64
}

// pickLeader chooses among the members online. Of those that say they lead,
// a player that is not a phone goes before a phone, then the one that took
// over last (the highest term), then the smallest id:
//
//   - A phone frozen in a pocket while it led still says so once it thaws,
//     with the term it had; whoever took over meanwhile has a higher one.
//   - A phone that lost the WLAN in a pocket sees nobody and leads alone,
//     with a term above the one it knew. Back in the network it must not
//     take the party over from the player that kept it going.
//   - A laptop or Pi that slept while it led steps down on waking (thawed).
//
// Nobody leading, it is the smallest id that is not a phone, a phone only
// if no other member is online.
func pickLeader(cs []candidate) string {
	better := func(a, b candidate) bool {
		if a.leads != b.leads {
			return a.leads
		}
		if a.mobile != b.mobile {
			return !a.mobile
		}
		if a.leads && a.term != b.term {
			return a.term > b.term
		}
		return a.id < b.id
	}
	var best *candidate
	for i := range cs {
		if best == nil || better(cs[i], *best) {
			best = &cs[i]
		}
	}
	if best == nil {
		return ""
	}
	return best.id
}

// leadTerm says whether a player leads a virtual player, and in which term.
func (s *Service) leadTerm(id, vp string) (int64, bool) {
	if id == s.self {
		s.mu.Lock()
		defer s.mu.Unlock()
		if ld := s.leaders[vp]; ld != nil {
			return ld.term, true
		}
		return 0, false
	}
	p, ok := s.net.Peer(id)
	if !ok {
		return 0, false
	}
	t, ok := leadsTerm(p.Leads, vp)
	if ok {
		s.sawTerm(vp, t)
	}
	return t, ok
}

// sawTerm notes a term heard of.
func (s *Service) sawTerm(vp string, t int64) {
	s.mu.Lock()
	s.terms[vp] = max(s.terms[vp], t)
	s.mu.Unlock()
}

// mobile says whether a player is a phone (peer.Announce.Mobile).
func (s *Service) mobile(id string) bool {
	if id == s.self {
		return runtime.GOOS == "android"
	}
	p, _ := s.net.Peer(id)
	return p.Mobile
}

// addrOf is where a player answers, this one included.
func (s *Service) addrOf(id string) (string, bool) {
	if id == s.self {
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(s.srv.Port())), true
	}
	p, ok := s.net.Peer(id)
	return p.Addr, ok && p.Usable()
}

// leaderAddr is where a virtual player's leader answers.
func (s *Service) leaderAddr(vp string) (string, bool) {
	d, ok := s.def(vp)
	if !ok {
		return "", false
	}
	id := s.leaderOf(d)
	if id == "" {
		return "", false
	}
	return s.addrOf(id)
}

// reconcile starts and stops leading and following as the definitions and
// the network say.
func (s *Service) reconcile() {
	s.recMu.Lock()
	defer s.recMu.Unlock()
	for _, d := range s.allDefs() {
		_, isMember := d.Member(s.self)
		isMember = isMember && !d.Deleted
		s.mu.Lock()
		m := s.members[d.ID]
		lead := s.leaders[d.ID]
		s.mu.Unlock()
		switch {
		case isMember && m == nil:
			m = newMember(s, d.ID)
			s.mu.Lock()
			s.members[d.ID] = m
			s.mu.Unlock()
		case !isMember && m != nil:
			s.mu.Lock()
			delete(s.members, d.ID)
			s.mu.Unlock()
			s.arb.forget(d.ID)
			s.arb.evaluate(false)
			m.close()
		}
		leader := ""
		if isMember {
			leader = s.leaderOf(d)
		}
		switch {
		case leader == s.self && lead == nil && time.Since(s.start) > grace:
			s.startLeading(d, m)
		case leader != s.self && lead != nil:
			s.log.Info("no longer leading the virtual player", "name", d.Name, "leader", leader)
			s.stopLeading(d.ID)
		}
	}
}

func (s *Service) member(vp string) *member {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.members[vp]
}

// startLeading makes this player the leader: from the last state of the
// leader before, if it heard one, else from what the database kept.
func (s *Service) startLeading(d Def, m *member) {
	ctx, cancel := context.WithCancel(s.ctx)
	l := newLeader(ctx, d.ID, s.self, realLib{s.db, s.player, s.net}, s.log.With("virtual", d.Name))
	l.latency = func() time.Duration {
		dd, _ := s.def(d.ID)
		return time.Duration(dd.maxLatency()) * time.Millisecond
	}
	l.sounding = func() int {
		n := 0
		for _, ms := range s.Members(d.ID) {
			if ms.Online && ms.Plays == d.ID {
				n++
			}
		}
		return n
	}
	from := "database"
	if st, ok := m.state(); ok && m.clockReadyLocked() {
		l.restoreState(st, m.toLocal())
		from = "last leader"
	} else if raw := s.db.VirtualState(d.ID); raw != "" {
		var sv saved
		if json.Unmarshal([]byte(raw), &sv) == nil {
			l.restoreSaved(sv)
		}
	}
	// A term above every one heard of: this leader wins against any that
	// led before, frozen or cut off, should it turn up again.
	s.mu.Lock()
	l.term = max(l.term, s.terms[d.ID]+1)
	s.terms[d.ID] = l.term
	s.mu.Unlock()
	ld := &leading{l: l, term: l.term, ctx: ctx, cancel: cancel, subs: map[chan struct{}]bool{}}
	l.changed = func() {
		ld.mu.Lock()
		for ch := range ld.subs {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		ld.mu.Unlock()
	}
	s.mu.Lock()
	s.leaders[d.ID] = ld
	s.mu.Unlock()
	go l.run()
	s.log.Info("leading the virtual player", "name", d.Name, "from", from, "term", l.term)
}

func (s *Service) stopLeading(id string) {
	s.mu.Lock()
	ld := s.leaders[id]
	delete(s.leaders, id)
	s.mu.Unlock()
	if ld != nil {
		s.saveState(id, ld)
		ld.cancel()
	}
}

func (s *Service) stopAll() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.leaders))
	for id := range s.leaders {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.stopLeading(id)
	}
}

// Close hands the leading on before the player quits: the members find
// the next leader at once rather than after 15 s.
func (s *Service) Close() { s.stopAll() }

// saveStates keeps the state of the virtual players led here, every few
// seconds.
func (s *Service) saveStates() {
	s.mu.Lock()
	var due []string
	for id := range s.leaders {
		if time.Since(s.saveAt[id]) > 5*time.Second {
			due = append(due, id)
		}
	}
	s.mu.Unlock()
	for _, id := range due {
		s.mu.Lock()
		ld := s.leaders[id]
		s.saveAt[id] = time.Now()
		s.mu.Unlock()
		if ld != nil {
			s.saveState(id, ld)
		}
	}
}

func (s *Service) saveState(id string, ld *leading) {
	d, _ := s.def(id)
	sv := toSaved(ld.l.State(d.Name), audio.Now())
	body, _ := json.Marshal(sv)
	if err := s.db.SetVirtualState(id, string(body)); err != nil {
		s.log.Warn("cannot keep the state of a virtual player", "error", err)
	}
}

func (s *Service) leading(id string) *leading {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leaders[id]
}

type realLib struct {
	d *db.DB
	p *player.Player
	n *peer.Network
}

func (r realLib) Reachable(k db.Key) bool {
	if k.Instance == r.d.InstanceID() {
		return true
	}
	p, ok := r.n.Peer(k.Instance)
	return ok && p.Usable()
}

func (r realLib) Unreliable(id int64) bool         { return r.p.Unreliable(id) }
func (r realLib) MarkUnreliable(id int64)          { r.p.MarkUnreliable(id) }
func (r realLib) ForgetUnreliable(id int64)        { r.p.ForgetUnreliable(id) }
func (r realLib) Removals() int64                  { return r.d.Removals() }
func (r realLib) Resolve(k db.Key) (int64, error)  { return r.d.Resolve(k) }
func (r realLib) KeyOf(id int64) (db.Key, error)   { return r.d.KeyOf(id) }
func (r realLib) Track(id int64) (db.Track, error) { return r.d.Track(id) }
func (r realLib) Measure(ctx context.Context, id int64) (audio.Bounds, error) {
	return r.p.Measure(ctx, id)
}
