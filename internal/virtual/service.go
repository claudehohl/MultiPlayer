package virtual

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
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
	s.arb = newArbiter(realStage{s}, d, s.log)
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
