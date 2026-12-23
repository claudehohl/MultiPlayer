package virtual

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/peer"
	"multiplayer/internal/player"
)

// grace is how long a player listens after its start before it leads a
// virtual player itself: the leader already there - most likely with the
// music playing - must be heard of first, or a restarted member with an
// older state would take over.
const grace = 6 * time.Second

// frozenAfter is the gap between two looks after which this player takes
// itself for having been frozen: Android stops an app in the background
// (a phone in a pocket) without ending it, and a phone asleep stops it
// too. The others have most likely chosen another leader meanwhile.
const frozenAfter = 5 * time.Second

// Service is this player's part in the virtual players.
type Service struct {
	ctx    context.Context
	db     *db.DB
	player *player.Player
	eng    *audio.Engine
	net    *peer.Network
	srv    *netapi.Server
	log    *slog.Logger
	self   string
	arb    *arbiter

	// recMu keeps reconcile to one at a time: run from the loop and from
	// every network change at once, two of them saw nobody leading and
	// both started, and the first leader ran on unseen.
	recMu sync.Mutex
	start time.Time // of this player, or of its thaw; under recMu

	mu        sync.Mutex
	defs      map[string]Def
	leaders   map[string]*leading
	members   map[string]*member
	listeners []func()
	fetched   map[string]time.Time // when a player's definitions were last fetched
	saveAt    map[string]time.Time // when a virtual player's state was last saved
	// terms is the highest term heard of per virtual player: a new leader
	// takes the next.
	terms map[string]int64
}

// leading is a virtual player this player leads.
type leading struct {
	l      *leader
	term   int64
	ctx    context.Context // ends when the leading does
	cancel context.CancelFunc
	mu     sync.Mutex
	subs   map[chan struct{}]bool
}

// Start brings the virtual players this player knows of to life.
func Start(ctx context.Context, d *db.DB, p *player.Player, eng *audio.Engine, nw *peer.Network, srv *netapi.Server, log *slog.Logger) *Service {
	s := &Service{ctx: ctx, db: d, player: p, eng: eng, net: nw, srv: srv, log: log.With("part", "virtual"),
		self: d.InstanceID(), start: time.Now(), defs: map[string]Def{}, leaders: map[string]*leading{},
		members: map[string]*member{}, fetched: map[string]time.Time{}, saveAt: map[string]time.Time{},
		terms: map[string]int64{}}
	if rows, err := d.Virtuals(); err == nil {
		for _, r := range rows {
			var def Def
			if json.Unmarshal([]byte(r.Def), &def) == nil {
				def.ID, def.Ver, def.By, def.Deleted = r.ID, r.Ver, r.By, r.Deleted
				s.defs[def.ID] = def
			}
		}
	}
	s.arb = newArbiter(s)
	srv.Handle("GET /api/virtuals", s.serveDefs)
	srv.Handle("GET /api/virtual/clock", clockHandler)
	srv.Handle("GET /api/virtual/{id}/events", s.serveEvents)
	srv.Handle("POST /api/virtual/{id}/control", s.serveControl)
	srv.Handle("GET /api/virtual/{id}/member", s.serveMember)
	// The beacon holds UDP 47100 on every address; where the HTTP server
	// has that port too, the questions arrive at the beacon's socket.
	nw.HandleUDP(clockTag, clockReply)
	if err := serveClock(ctx, srv.Port(), s.log); err != nil {
		s.log.Info("clock questions are answered on the beacon's socket (or over HTTP)", "port", srv.Port(), "error", err)
	}
	nw.SetExtra(func(a *peer.Announce) { a.VPs, a.Plays, a.Leads = s.beacon() })
	srv.SetExtra(func(i *netapi.Info) { i.VPs, i.Plays, i.Leads = s.beacon() })
	nw.Listen(func() { go s.networkChanged() })
	p.OnChosen(func() { s.arb.chose(own) })
	p.Listen(func() { go s.arb.evaluate(false) })
	go s.loop()
	return s
}

// beacon is what this player says of virtual players.
func (s *Service) beacon() (vps, plays, leads string) {
	s.mu.Lock()
	vps = summary(s.defs)
	var ls []string
	for id, ld := range s.leaders {
		ls = append(ls, id+":"+strconv.FormatInt(ld.term, 10))
	}
	s.mu.Unlock()
	slices.Sort(ls)
	return vps, s.arb.speakers(), strings.Join(ls, ",")
}

func (s *Service) loop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	s.reconcile()
	last := time.Now()
	for {
		select {
		case <-s.ctx.Done():
			s.stopAll()
			return
		case <-t.C:
		}
		// By the wall clock as well: the monotonic one stands still while
		// a phone sleeps.
		now := time.Now()
		gap := max(now.Sub(last), now.Round(0).Sub(last.Round(0)))
		last = now
		if gap > frozenAfter {
			s.thawed(gap)
		}
		s.reconcile()
		s.saveStates()
	}
}

// thawed hands on what this player led before it was frozen, and listens
// for grace again before it leads anything: whoever took over meanwhile
// is heard of first. Its plan was made before the freeze; the members
// play on by the plan they have until the next leader's. A player that
// was frozen once - a phone - will be again, and a member that is not a
// phone is preferred as the next.
func (s *Service) thawed(gap time.Duration) {
	s.log.Warn("this player was frozen; handing on what it led", "for", gap.Round(time.Second))
	s.recMu.Lock()
	s.start = time.Now()
	s.recMu.Unlock()
	s.stopAll()
}

func (s *Service) networkChanged() {
	s.fetchNewer()
	s.reconcile()
	s.notify()
}

// ---- definitions ------------------------------------------------------------------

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

// ---- who leads, who follows ---------------------------------------------------------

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

func (s *Service) allDefs() []Def {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Def, 0, len(s.defs))
	for _, d := range s.defs {
		out = append(out, d)
	}
	return out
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

// ---- HTTP -------------------------------------------------------------------------------

func (s *Service) leading(id string) *leading {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leaders[id]
}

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

// ---- what the interface asks --------------------------------------------------------

// Listen calls f when the virtual players or their members change.
func (s *Service) Listen(f func()) {
	s.mu.Lock()
	s.listeners = append(s.listeners, f)
	s.mu.Unlock()
}

func (s *Service) notify() {
	s.mu.Lock()
	ls := slices.Clone(s.listeners)
	s.mu.Unlock()
	for _, f := range ls {
		f()
	}
}

// OnSpeakers calls f with what the speakers play after every change: ""
// for the own Walze, else a virtual player's id.
func (s *Service) OnSpeakers(f func(string)) {
	s.arb.mu.Lock()
	s.arb.onChange = append(s.arb.onChange, f)
	s.arb.mu.Unlock()
}

// Speakers is what the speakers play: "" for the own Walze, else a virtual
// player's id.
func (s *Service) Speakers() string { return s.arb.speakers() }

// Self is this player's id.
func (s *Service) Self() string { return s.self }

// Connect steers a virtual player: its leader's stream, wherever the leader
// is. It returns once the first state arrived.
func (s *Service) Connect(id string) (*peer.Remote, error) {
	d, ok := s.def(id)
	if !ok {
		return nil, errors.New("no such virtual player")
	}
	if s.leaderOf(d) == "" {
		return nil, errors.New("none of its players is online")
	}
	// A leader handing over takes up to the 15 s a player needs to count
	// as gone: the connection keeps trying that long.
	return s.net.Follow(id, "/api/virtual/"+id, func() (string, bool) { return s.leaderAddr(id) }, 30, true)
}

// Command presses a button on a virtual player, wherever its leader is.
func (s *Service) Command(id string, c netapi.Command) error {
	addr, ok := s.leaderAddr(id)
	if !ok {
		return errors.New("none of its players is online")
	}
	body, _ := json.Marshal(c)
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/api/virtual/"+id+"/control", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		why, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return errors.New(strings.TrimSpace(string(why)))
	}
	return nil
}

// MemberState is how a member of a virtual player stands.
type MemberState struct {
	Member
	Name   string
	Online bool
	// Plays is what its speakers play: this virtual player, another one
	// ("other"), or its own Walze ("").
	Plays string
	Self  bool
}

// Members says how the members of a virtual player stand.
func (s *Service) Members(id string) []MemberState {
	d, ok := s.def(id)
	if !ok {
		return nil
	}
	var out []MemberState
	for _, m := range d.Members {
		ms := MemberState{Member: m, Self: m.ID == s.self}
		if ms.Self {
			ms.Name, ms.Online, ms.Plays = s.net.Name(), true, s.arb.speakers()
		} else if p, ok := s.net.Peer(m.ID); ok {
			ms.Name, ms.Online, ms.Plays = p.Name, p.Usable(), p.Plays
		} else if src, ok := s.db.PeerSource(m.ID); ok {
			ms.Name = src.Name
		} else {
			ms.Name = "Unknown player"
		}
		if ms.Plays != "" && ms.Plays != id {
			ms.Plays = "other"
		}
		out = append(out, ms)
	}
	return out
}

// Present says whether a virtual player belongs here: this player is a
// member, and another member is online (or there is none yet, just made).
// Definitions travel to every player that hears of them, and with a phone
// or laptop from one house to the next: on 14.12.2026 the house's "Party"
// and "PA" showed up in the game garage's list, next to its own "Party".
// The user wants separate ones per place, under the same names if they
// like, and only the members to see one. The others are kept and passed
// on; they show again where their members are.
func (s *Service) Present(id string) bool {
	ms := s.Members(id)
	self, others, online := false, 0, false
	for _, m := range ms {
		switch {
		case m.Self:
			self = true
		default:
			others++
			online = online || m.Online
		}
	}
	return self && (others == 0 || online)
}

// Sounding says whether any member plays a virtual player now.
func (s *Service) Sounding(id string) bool {
	for _, m := range s.Members(id) {
		if m.Online && m.Plays == id {
			return true
		}
	}
	return false
}

// ---- the player as the leader's library -------------------------------------------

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
