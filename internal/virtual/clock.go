package virtual

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"

	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/netapi"
)

// The plan's times are on the leader's clock (audio.Now there). Every
// member measures how its own clock stands to it, the way NTP does: it
// sends its time, the leader answers with its own on arrival and on
// departure, and the member notes when the answer came back. Half the
// round trip, if the way there is as long as the way back, gives the
// offset. A home network's WLAN delays packets by anything up to tens of
// milliseconds, but rarely all of a burst: of eight questions, the one with
// the shortest round trip is the one least delayed, and only that one
// counts. Over two minutes of those, a straight line gives the offset and the
// rate at which the two clocks drift apart.
//
// The questions go by UDP to the port the leader's HTTP server listens on
// (the number is unique per player; TCP and UDP 47100 are open for the
// network anyway). Where UDP does not get through, they go over HTTP, which
// is slower and less exact.

// clockTag starts every clock packet.
var clockTag = []byte("mpclock1")

// Bursts.
const (
	burstSize  = 8
	burstGap   = 20 * time.Millisecond
	burstEvery = 2 * time.Second
	// window is how many bursts the line is fitted through: two minutes.
	window = 60
	// maxDrift bounds the rate two clocks may drift apart: 500 ppm is far
	// beyond any real crystal, so a larger fit is noise.
	maxDrift = 500e-6
)

// serveClock answers clock questions on UDP port port until ctx ends.
func serveClock(ctx context.Context, port int, log *slog.Logger) error {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	go func() {
		buf := make([]byte, 64)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				continue
			}
			if out := clockReply(buf[:n], from); out != nil {
				conn.WriteToUDP(out, from)
			}
		}
	}()
	log.Debug("answering clock questions", "port", port)
	return nil
}

// clockReply is the answer to a clock question, nil for anything else. The
// beacon's socket hands its questions here too (peer.Network.HandleUDP).
func clockReply(pkt []byte, from *net.UDPAddr) []byte {
	t2 := audio.Now()
	if len(pkt) != 16 || !bytes.Equal(pkt[:8], clockTag) || !netapi.HomeAddress(from.String()) {
		return nil
	}
	out := make([]byte, 32)
	copy(out, pkt)
	binary.LittleEndian.PutUint64(out[16:], uint64(t2))
	binary.LittleEndian.PutUint64(out[24:], uint64(audio.Now()))
	return out
}

// clockAnswer is the HTTP form of an answer.
type clockAnswer struct {
	T2 int64 `json:"t2"`
	T3 int64 `json:"t3"`
}

func clockHandler(w http.ResponseWriter, r *http.Request) {
	t2 := audio.Now()
	netapi.WriteJSON(w, r, clockAnswer{T2: t2, T3: audio.Now()})
}

// askFunc asks the leader's clock once: t1 is the local time sent, t2 and
// t3 the leader's on arrival and departure.
type askFunc func(ctx context.Context, t1 int64) (t2, t3 int64, err error)

// udpAsk asks over UDP.
func udpAsk(addr string) (askFunc, func(), error) {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, nil, err
	}
	conn, err := net.DialUDP("udp", nil, ua)
	if err != nil {
		return nil, nil, err
	}
	buf := make([]byte, 64)
	ask := func(ctx context.Context, t1 int64) (int64, int64, error) {
		q := make([]byte, 16)
		copy(q, clockTag)
		binary.LittleEndian.PutUint64(q[8:], uint64(t1))
		if _, err := conn.Write(q); err != nil {
			return 0, 0, err
		}
		conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		for {
			n, err := conn.Read(buf)
			if err != nil {
				return 0, 0, err
			}
			// An answer to an earlier question, late, is not this one.
			if n == 32 && bytes.Equal(buf[:16], q) {
				return int64(binary.LittleEndian.Uint64(buf[16:])), int64(binary.LittleEndian.Uint64(buf[24:])), nil
			}
		}
	}
	return ask, func() { conn.Close() }, nil
}

// httpAsk asks over HTTP.
func httpAsk(addr string) askFunc {
	client := &http.Client{Timeout: time.Second}
	return func(ctx context.Context, t1 int64) (int64, int64, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/virtual/clock", nil)
		resp, err := client.Do(req)
		if err != nil {
			return 0, 0, err
		}
		defer resp.Body.Close()
		var a clockAnswer
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&a) != nil {
			return 0, 0, errors.New("no clock there: " + resp.Status)
		}
		return a.T2, a.T3, nil
	}
}

// clockPoint is the best answer of a burst.
type clockPoint struct {
	t     int64   // local time, halfway through the round trip
	off   float64 // leader minus local, ns
	delay int64   // round trip, less the leader's own time
}

// estimator fits the line through the points: offset and drift.
type estimator struct {
	mu   sync.Mutex
	pts  []clockPoint
	a, b float64 // offset at tref, and drift
	tref int64
	ok   bool
}

func (e *estimator) add(p clockPoint) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pts = append(e.pts, p)
	if len(e.pts) > window {
		e.pts = e.pts[len(e.pts)-window:]
	}
	e.fit()
}

// fit under lock. Only the better half of the points count, by their
// round trip: a burst that met a busy WLAN throughout tells less.
func (e *estimator) fit() {
	use := slices.Clone(e.pts)
	slices.SortFunc(use, func(x, y clockPoint) int { return int(min(1, max(-1, x.delay-y.delay))) })
	use = use[:max(min(len(use), 4), len(use)/2)]
	e.ok = true
	if len(use) < 4 {
		last := use[len(use)-1]
		e.a, e.b, e.tref = last.off, 0, last.t
		return
	}
	var mt, mo float64
	for _, p := range use {
		mt += float64(p.t)
		mo += p.off
	}
	mt /= float64(len(use))
	mo /= float64(len(use))
	var sxy, sxx float64
	for _, p := range use {
		dx := float64(p.t) - mt
		sxy += dx * (p.off - mo)
		sxx += dx * dx
	}
	b := 0.0
	if sxx > 0 {
		b = max(-maxDrift, min(maxDrift, sxy/sxx))
	}
	e.a, e.b, e.tref = mo, b, int64(mt)
}

// toPlan maps local time onto the leader's clock.
func (e *estimator) toPlan(local int64) int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return local + int64(e.a+e.b*float64(local-e.tref))
}

// toLocal maps the leader's clock onto local time.
func (e *estimator) toLocal(plan int64) int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	// plan = local + a + b(local - tref), solved for local.
	return int64((float64(plan) - e.a + e.b*float64(e.tref)) / (1 + e.b))
}

func (e *estimator) ready() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ok
}

// syncer keeps an estimator up to date with one leader.
type syncer struct {
	est   estimator
	ask   askFunc
	now   func() int64
	sleep func(context.Context, time.Duration) bool
	// fallback is asked when ask goes unanswered: HTTP for UDP.
	fallback askFunc
	failed   int
	log      *slog.Logger
	addr     string
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// newSyncer measures against the clock at addr.
func newSyncer(ctx context.Context, addr string, log *slog.Logger) *syncer {
	s := &syncer{now: audio.Now, sleep: sleepCtx, fallback: httpAsk(addr), log: log, addr: addr}
	if ask, closeConn, err := udpAsk(addr); err == nil {
		s.ask = ask
		context.AfterFunc(ctx, closeConn)
	} else {
		s.ask = s.fallback
		s.fallback = nil
	}
	go s.run(ctx)
	return s
}

func (s *syncer) run(ctx context.Context) {
	for ctx.Err() == nil {
		s.burst(ctx)
		if !s.sleep(ctx, burstEvery) {
			return
		}
	}
}

// burst asks burstSize times and keeps the best answer. It says whether any
// came.
func (s *syncer) burst(ctx context.Context) bool {
	var best *clockPoint
	for i := range burstSize {
		if i > 0 && !s.sleep(ctx, burstGap) {
			return false
		}
		t1 := s.now()
		t2, t3, err := s.ask(ctx, t1)
		t4 := s.now()
		if err != nil {
			continue
		}
		p := clockPoint{t: t1 + (t4-t1)/2, off: float64((t2-t1)+(t3-t4)) / 2, delay: (t4 - t1) - (t3 - t2)}
		if best == nil || p.delay < best.delay {
			best = &p
		}
	}
	if best == nil {
		s.failed++
		if s.failed == 2 && s.fallback != nil {
			s.log.Info("the clock gets no answer over UDP, asking over HTTP", "leader", s.addr)
			s.ask, s.fallback = s.fallback, nil
		}
		return false
	}
	s.failed = 0
	s.est.add(*best)
	return true
}

// String says how the clocks stand, for the log.
func (e *estimator) String() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strconv.FormatFloat(e.a/1e6, 'f', 2, 64) + " ms, drift " + strconv.FormatFloat(e.b*1e6, 'f', 1, 64) + " ppm"
}
