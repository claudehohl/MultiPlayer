package virtual

import (
	"context"
	"sync"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/netapi"
	"multiplayer/internal/peer"
)

// A member follows the leader of a virtual player it belongs to: the
// leader's state streams in (the same stream a steering player reads), its
// clock is measured against the leader's, and - while the arbiter gives
// this virtual player the speakers - the plan goes to the engine with the
// songs it names, loaded here from wherever they are.
type member struct {
	s      *Service
	vp     string
	ctx    context.Context
	cancel context.CancelFunc
	remote *peer.Remote

	// pushMu is held while a plan is put together and handed to the engine
	// (push), and to take the speakers away (deactivate). With mu alone,
	// a plan put together before the speakers changed hands could reach the
	// engine after them: the virtual player sounded on, beside what had the
	// speakers now. Taken before mu.
	pushMu sync.Mutex

	mu sync.Mutex
	st netapi.State
	// have is set once a state arrived.
	have bool
	// leader and clock name the clock measured; sync measures it, nil when
	// this player leads (its own clock is the plan's).
	leader, clock string
	sync          *syncer
	syncStop      context.CancelFunc
	// next is the clock of a new leader while it is being measured: until
	// it can be read, the old leader's plan plays on by the old clock
	// (handover). pending is the new leader's state meanwhile.
	next *handover
	// active is set while this virtual player has the speakers; enter is
	// the fade for its first plan then.
	active bool
	enter  time.Duration
	// The songs of the plan: loaded and not handed to the engine yet,
	// handed over, being loaded, not to be had.
	songs   map[int64]*audio.Song
	given   map[int64]bool
	loading map[int64]bool
	failed  map[int64]bool
	// starved are the stretches this member told its leader it cannot
	// read fast enough, so it says so once.
	starved map[int64]bool
	// chosen is the leader's count of presses that chose it, as last seen.
	chosen int64
	seen   bool
	ready  bool // the clock was known at the last look
}

// handover is a new leader's clock being measured.
type handover struct {
	leader, clock string
	sync          *syncer
	stop          context.CancelFunc
	st            netapi.State
	since         time.Time
}

// prepareEarly is how far before the plan's time a song loaded for it is
// put: by the time the engine plays it, the plan has moved on, and the
// engine goes forward the rest of the way.
const prepareEarly = 500 * time.Millisecond

// handoverMax is how long the old plan plays on while the new leader's
// clock cannot be measured. Then the member waits for it in silence.
const handoverMax = 20 * time.Second

func newMember(s *Service, vp string) *member {
	ctx, cancel := context.WithCancel(s.ctx)
	m := &member{s: s, vp: vp, ctx: ctx, cancel: cancel, songs: map[int64]*audio.Song{},
		given: map[int64]bool{}, loading: map[int64]bool{}, failed: map[int64]bool{}, starved: map[int64]bool{}}
	m.remote, _ = s.net.Follow(vp, "/api/virtual/"+vp, func() (string, bool) { return s.leaderAddr(vp) }, -1, false)
	m.remote.Listen(m.changed)
	go m.watch()
	return m
}

// close stops following. The arbiter takes the speakers back first.
func (m *member) close() {
	m.cancel()
	m.remote.Close()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.syncStop != nil {
		m.syncStop()
	}
	if m.next != nil {
		m.next.stop()
		m.next = nil
	}
	m.dropSongs()
}

// dropSongs closes the songs not handed over. Under lock.
func (m *member) dropSongs() {
	for id, s := range m.songs {
		s.Close()
		delete(m.songs, id)
	}
	clear(m.given)
}

// state is the last state from the leader.
func (m *member) state() (netapi.State, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st, m.have && m.st.Virtual != nil
}

// changed takes in a new state.
func (m *member) changed() {
	st, _, ok := m.remote.State()
	if !ok || st.Virtual == nil || st.Virtual.ID != m.vp {
		return
	}
	v := st.Virtual
	m.s.sawTerm(m.vp, v.Term)
	m.mu.Lock()
	if h := m.next; h != nil && (v.Leader != h.leader || v.Clock != h.clock) {
		// Yet another leader before the last one's clock was known.
		h.stop()
		m.next = nil
	}
	switch {
	case m.next != nil:
		// The new leader's clock is still being measured.
		m.next.st = st
		m.mu.Unlock()
		return
	case v.Leader == m.leader && v.Clock == m.clock:
	case v.Leader != m.s.self && m.have && m.active && m.clockReady():
		// Another leader, or the same one started again: another clock.
		// Its plan is the old one in its own time, which cannot be read
		// before its clock is measured - a few seconds. Meanwhile the old
		// plan plays on by the old clock: the songs heard now are on it,
		// and the old leader's clock goes on where it was, gone or not.
		if addr, ok := m.s.addrOf(v.Leader); ok {
			ctx, cancel := context.WithCancel(m.ctx)
			m.next = &handover{leader: v.Leader, clock: v.Clock, sync: newSyncer(ctx, addr, m.s.log),
				stop: cancel, st: st, since: time.Now()}
			m.mu.Unlock()
			return
		}
		m.switchClock(v.Leader, v.Clock, nil, nil)
	default:
		sync, stop := m.syncWith(v.Leader)
		m.switchClock(v.Leader, v.Clock, sync, stop)
	}
	chosen := m.take(st)
	m.mu.Unlock()
	if chosen {
		m.s.arb.chose(m.vp)
	} else {
		m.s.arb.evaluate(false)
	}
	m.push()
}

// syncWith starts measuring a leader's clock: by the leader the state
// names, not by whom this member asks next - the two differ while the
// leading changes hands. nil for this player's own, and while the leader
// cannot be reached (watch tries again).
func (m *member) syncWith(leader string) (*syncer, context.CancelFunc) {
	if leader == m.s.self {
		return nil, nil
	}
	addr, ok := m.s.addrOf(leader)
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	return newSyncer(ctx, addr, m.s.log), cancel
}

// switchClock makes the plan's times read by another clock. Under lock.
func (m *member) switchClock(leader, clock string, sync *syncer, stop context.CancelFunc) {
	if m.syncStop != nil {
		m.syncStop()
	}
	m.leader, m.clock, m.sync, m.syncStop = leader, clock, sync, stop
}

// handedOver finishes a handover once the new leader's clock is known, or
// has taken too long: its plan replaces the old one.
func (m *member) handedOver() {
	m.mu.Lock()
	h := m.next
	if h == nil || !h.sync.est.ready() && time.Since(h.since) < handoverMax {
		m.mu.Unlock()
		return
	}
	m.next = nil
	m.switchClock(h.leader, h.clock, h.sync, h.stop)
	chosen := m.take(h.st)
	m.mu.Unlock()
	m.s.log.Info("following the new leader of the virtual player", "virtual", m.vp, "leader", h.leader)
	if chosen {
		m.s.arb.chose(m.vp)
	} else {
		m.s.arb.evaluate(false)
	}
	m.push()
}

// take keeps a state from the leader and forgets the songs no longer on
// its plan. It says whether the virtual player was chosen since the last
// one. Under lock.
func (m *member) take(st netapi.State) (chosen bool) {
	v := st.Virtual
	m.st, m.have = st, true
	chosen = m.seen && v.Chosen > m.chosen
	m.chosen, m.seen = v.Chosen, true
	// Forget what is no longer on the plan.
	on := map[int64]bool{}
	for _, s := range v.Segs {
		on[s.ID] = true
	}
	for id := range m.failed {
		if !on[id] {
			delete(m.failed, id)
		}
	}
	for id, s := range m.songs {
		if !on[id] {
			s.Close()
			delete(m.songs, id)
		}
	}
	return chosen
}

// clockReady says whether the plan's times can be turned into local ones.
// Under lock.
func (m *member) clockReady() bool {
	if m.leader == m.s.self {
		return true
	}
	return m.sync != nil && m.sync.est.ready()
}

func (m *member) clockReadyLocked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clockReady()
}

// toLocal maps the leader's clock onto the local one.
func (m *member) toLocal() func(int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leader == m.s.self || m.sync == nil {
		return func(t int64) int64 { return t }
	}
	return m.sync.est.toLocal
}

// sounding says whether the virtual player is heard now, and could be
// here.
func (m *member) sounding() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.have && m.st.Virtual != nil && m.st.Virtual.Sounding && m.clockReady()
}

// toPlan maps the local clock onto the leader's. Under lock.
func (m *member) toPlan() func(int64) int64 {
	if m.leader == m.s.self || m.sync == nil {
		return func(t int64) int64 { return t }
	}
	return m.sync.est.toPlan
}

// activate gives this virtual player the speakers: its plan goes to the
// engine, fading in over enter.
func (m *member) activate(enter time.Duration) {
	m.mu.Lock()
	m.active, m.enter = true, enter
	clear(m.given)
	m.mu.Unlock()
	m.push()
}

// deactivate takes the speakers away. The engine fades out what it had of
// the plan; songs loaded and not handed over are closed.
func (m *member) deactivate() {
	m.pushMu.Lock()
	defer m.pushMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active = false
	m.dropSongs()
}

// push hands the plan to the engine, with the songs that arrived since,
// and starts loading those still missing.
func (m *member) push() {
	m.pushMu.Lock()
	defer m.pushMu.Unlock()
	m.mu.Lock()
	if !m.active || !m.have || m.st.Virtual == nil || !m.clockReady() {
		m.mu.Unlock()
		return
	}
	def, _ := m.s.def(m.vp)
	me, _ := def.Member(m.s.self)
	toPlan := m.toPlan()
	now := toPlan(audio.Now())
	lane := audio.Lane{ID: m.vp, Gain: m.st.Volume * me.Gain, ToPlan: toPlan,
		Latency: time.Duration(me.LatencyMs) * time.Millisecond}
	for _, s := range m.st.Virtual.Segs {
		ls := audio.LaneSeg{ID: s.ID, Origin: s.Origin, From: s.From, FadeIn: time.Duration(s.FadeIn),
			Until: s.Until, FadeOut: time.Duration(s.FadeOut), End: time.Duration(s.End)}
		if ls.Until != 0 && ls.Until+int64(ls.FadeOut) < now || ls.End > 0 && ls.Origin+int64(ls.End) < now {
			continue // over
		}
		if song, ok := m.songs[s.ID]; ok {
			ls.Song = song
			delete(m.songs, s.ID)
			m.given[s.ID] = true
		} else if !m.given[s.ID] && !m.loading[s.ID] && !m.failed[s.ID] {
			m.loading[s.ID] = true
			go m.load(s)
		}
		lane.Segs = append(lane.Segs, ls)
	}
	enter := m.enter
	m.enter = 0
	m.mu.Unlock()
	m.s.eng.SetLane(lane, enter)
}

// load opens a stretch's song.
func (m *member) load(s netapi.Seg) {
	var song *audio.Song
	var err error
	if s.Click {
		song = audio.NewClick(s.ID)
	} else {
		var id int64
		if id, err = m.s.db.Resolve(s.Key); err == nil {
			var b *audio.Bounds
			if s.End > 0 {
				b = &audio.Bounds{Duration: time.Duration(s.Duration), Start: time.Duration(s.Start), End: time.Duration(s.End)}
			}
			song, err = m.s.player.LoadSong(id, b)
		}
	}
	if err == nil {
		// Where the plan will be when the engine takes it, half a second
		// early: the engine then has a short way forward, and the jump
		// into the middle of a song happens here, outside its lock (see
		// audio.skipMax).
		m.mu.Lock()
		now := m.toPlan()(audio.Now())
		m.mu.Unlock()
		at := max(s.From, now-int64(prepareEarly))
		if err = song.PrepareLane(time.Duration(at - s.Origin)); err != nil {
			song.Close()
		}
	}
	m.mu.Lock()
	delete(m.loading, s.ID)
	if err != nil {
		m.failed[s.ID] = true
		m.mu.Unlock()
		m.s.log.Warn("cannot play a song of the virtual player here", "virtual", m.vp, "song", s.Key.Path, "error", err)
		return
	}
	if !m.active {
		m.mu.Unlock()
		song.Close()
		return
	}
	m.songs[s.ID] = song
	m.mu.Unlock()
	m.push()
}

// watch hands over the plan once the clock is known, and logs how well
// the speakers keep to it.
func (m *member) watch() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for i := 1; ; i++ {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
		}
		m.handedOver()
		m.mu.Lock()
		if m.have && m.sync == nil && m.leader != "" && m.leader != m.s.self && m.next == nil {
			// The leader could not be reached when its state came: without
			// this, its clock was never measured and the member stayed
			// silent until the next leader.
			if sync, stop := m.syncWith(m.leader); sync != nil {
				m.sync, m.syncStop = sync, stop
			}
		}
		ready := m.clockReady()
		was := m.ready
		m.ready = ready
		active := m.active
		var clock string
		if m.sync != nil {
			clock = m.sync.est.String()
		}
		m.mu.Unlock()
		if ready != was {
			m.s.arb.evaluate(false)
			m.push()
		}
		if active {
			m.reportStarving()
		}
		if active && i%10 == 0 {
			if d, ok := m.s.eng.LaneError(); ok {
				m.s.log.Debug("virtual player in step", "virtual", m.vp, "off", d.Round(100*time.Microsecond), "clock", clock)
			}
		}
	}
}

// reportStarving tells the leader of stretches whose song this member
// cannot read fast enough (audio.Engine.LaneStarving): a guest's phone
// leaving the house. The leader plans another song for every member while
// what was read ahead still plays; waiting for the phone to drop off the
// network, the members stuttered one after the other and then fell silent.
func (m *member) reportStarving() {
	ids := m.s.eng.LaneStarving()
	if len(ids) == 0 {
		return
	}
	m.mu.Lock()
	if len(m.starved) > 64 {
		clear(m.starved)
	}
	var tell []int64
	for _, id := range ids {
		if !m.starved[id] {
			m.starved[id] = true
			tell = append(tell, id)
		}
	}
	m.mu.Unlock()
	for _, id := range tell {
		m.s.log.Warn("cannot read a song of the virtual player fast enough; telling the leader", "virtual", m.vp, "seg", id)
		m.remote.Send(netapi.Command{Op: netapi.OpStarving, Seg: id, From: m.s.self})
	}
}

// report is how the member stands, for GET /api/virtual/{id}/member: to
// see from outside why a member plays what it plays.
func (m *member) report() map[string]any {
	_, at, got := m.remote.State()
	lane, laneOK := m.s.eng.LaneError()
	m.mu.Lock()
	defer m.mu.Unlock()
	r := map[string]any{"have": m.have, "active": m.active, "leader": m.leader, "clock": m.clock,
		"clockReady": m.clockReady(), "chosen": m.chosen}
	if got {
		r["stateAge"] = time.Since(at).Round(time.Millisecond).String()
	}
	if m.sync != nil {
		r["sync"] = m.sync.est.String()
	}
	if laneOK {
		r["laneOff"] = lane.Round(100 * time.Microsecond).String()
	}
	if h := m.next; h != nil {
		r["handover"] = map[string]any{"leader": h.leader, "clock": h.clock,
			"since": time.Since(h.since).Round(time.Millisecond).String(), "ready": h.sync.est.ready()}
	}
	if v := m.st.Virtual; m.have && v != nil {
		r["rev"], r["term"], r["paused"], r["volume"], r["sounding"] = m.st.Rev, v.Term, v.Paused, m.st.Volume, v.Sounding
		var segs []map[string]any
		now := m.toPlan()(audio.Now())
		for _, s := range v.Segs {
			_, loaded := m.songs[s.ID]
			// at is how far into the song the plan is now (s), end where
			// its music ends.
			segs = append(segs, map[string]any{"id": s.ID, "song": s.Key.Path, "main": s.ID == v.Main,
				"at": float64(now-s.Origin) / 1e9, "end": float64(s.End) / 1e9, "until": s.Until != 0,
				"loaded": loaded, "given": m.given[s.ID], "loading": m.loading[s.ID], "failed": m.failed[s.ID]})
		}
		r["segs"] = segs
	}
	return r
}
