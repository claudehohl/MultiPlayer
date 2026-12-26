package peer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/player"
	"multiplayer/internal/queue"
)

// Remote is another player, steered from here. It shows what that player's
// interface would - its Walze, its song, its volume - and its buttons press
// that player's. The interface treats it like the player of its own.
//
// The state arrives as server-sent events, whole each time. Between two of
// them the position of the song is counted on here, so the clock runs
// smoothly without asking the network four times a second.
type Remote struct {
	n      *Network
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	// path is where its API is: /api for a player, /api/virtual/<id> for
	// a virtual player.
	path string
	// target says where to reach it; nil asks the registry for player id.
	target func() (string, bool)
	// retries is how often a lost connection is tried again before OnLost;
	// below 0, for ever.
	retries int

	mu    sync.Mutex
	state netapi.State
	at    time.Time // when state arrived
	have  bool
	// nowID is the id here of the song playing there, nowKey, looked up when
	// nowGone was db.Removals (resolveNow).
	nowID   int64
	nowKey  db.Key
	nowGone int64
	// nowLen is its length by the library here, 0 if that does not know it:
	// a virtual player's leader may still be measuring the song.
	nowLen    time.Duration
	listeners []func()
	lost      func()
	refused   func(string)

	// volume is what the finger set last, at volumeAt: shown until the state
	// that confirms it arrives.
	volume   float64
	volumeAt time.Time
	// queue holds the commands to send, in the order the buttons were
	// pressed; sending says a goroutine is at it (drain).
	queue   []queued
	sending bool
}

// queued is a command waiting to be sent.
type queued struct {
	c  netapi.Command
	at time.Time // when the button was pressed
}

// volumeEvery spaces the volume commands while a finger drags the slider.
const volumeEvery = 50 * time.Millisecond

// staleAfter is how long a command may wait for the ones before it. A
// button pressed longer ago than that, on a player that did not answer
// meanwhile, must not have its effect out of the blue.
const staleAfter = 5 * time.Second

// retries is how often a lost connection is tried again before the player
// counts as gone.
const retries = 3

// eventClient reads streams: no timeout on the whole, but on the answer.
// A frozen player (a phone in a pocket: Android stops the app without
// ending it) still has its connections accepted by the system, and then
// never answers. Without a limit a member asking it again would wait for
// ever, deaf to the next leader.
var eventClient = &http.Client{Transport: func() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 5 * time.Second
	t.DialContext = (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return t
}()}

// Connect starts steering a player. It returns once the first state has
// arrived, or fails.
func (n *Network) Connect(id string) (*Remote, error) {
	if !n.Online(id) {
		return nil, errors.New("this player is offline")
	}
	return n.Follow(id, "/api", nil, retries, true)
}

// Follow connects to an API that streams a State: a player's, or a virtual
// player's (path /api/virtual/<id>), wherever target says it is now. With
// wait it returns once the first state has arrived, or fails; without, it
// keeps trying in the background.
func (n *Network) Follow(id, path string, target func() (string, bool), retries int, wait bool) (*Remote, error) {
	ctx, cancel := context.WithCancel(n.ctx)
	r := &Remote{n: n, id: id, ctx: ctx, cancel: cancel, path: path, target: target, retries: retries}
	if !wait {
		go r.run(nil)
		return r, nil
	}
	first := make(chan error, 1)
	go r.run(first)
	select {
	case err := <-first:
		if err != nil {
			cancel()
			return nil, err
		}
		return r, nil
	case <-time.After(5 * time.Second):
		cancel()
		return nil, errors.New("the player does not answer")
	}
}

// Close stops steering.
func (r *Remote) Close() { r.cancel() }

// ID is the instance id of the player steered.
func (r *Remote) ID() string { return r.id }

// Name is what the player steered is called.
func (r *Remote) Name() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Name != "" {
		return r.state.Name
	}
	p, _ := r.n.Peer(r.id)
	return p.Name
}

// OnLost is called once the player cannot be reached any more.
func (r *Remote) OnLost(f func()) {
	r.mu.Lock()
	r.lost = f
	r.mu.Unlock()
}

// Listen calls f whenever the state changed. From any goroutine.
func (r *Remote) Listen(f func()) {
	r.mu.Lock()
	r.listeners = append(r.listeners, f)
	r.mu.Unlock()
}

func (r *Remote) notify() {
	r.mu.Lock()
	ls := slices.Clone(r.listeners)
	r.mu.Unlock()
	for _, f := range ls {
		f()
	}
}

// OnRefused is called with the reason when a button press is turned down:
// a station put on a virtual player's Walze.
func (r *Remote) OnRefused(f func(string)) {
	r.mu.Lock()
	r.refused = f
	r.mu.Unlock()
}

// State is the last state that arrived, and when; ok is false before the
// first.
func (r *Remote) State() (st netapi.State, at time.Time, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state, r.at, r.have
}

func (r *Remote) addr() (string, bool) {
	if r.target != nil {
		return r.target()
	}
	p, ok := r.n.Peer(r.id)
	return p.Addr, ok && p.Usable()
}

// run keeps the event stream open, and opens it again when it breaks.
func (r *Remote) run(first chan error) {
	fails := 0
	for r.ctx.Err() == nil {
		got, err := r.stream(&first)
		if r.ctx.Err() != nil {
			return
		}
		if first != nil {
			// Never connected: that is Connect's answer, not a loss.
			first <- err
			return
		}
		if got {
			fails = 0 // it was there again for a while
		}
		fails++
		if r.retries < 0 {
			r.n.log.Debug("lost the connection, trying again", "path", r.path, "error", err)
		} else {
			r.n.log.Info("lost the player steered", "error", err, "try", fails)
		}
		if r.retries >= 0 && fails >= r.retries {
			r.mu.Lock()
			lost := r.lost
			r.mu.Unlock()
			if lost != nil {
				lost()
			}
			return
		}
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// stream reads the events of one connection, and says whether any came.
// The first state ever answers Connect, and *first is nil from then on.
func (r *Remote) stream(first *chan error) (bool, error) {
	addr, ok := r.addr()
	if !ok {
		return false, errors.New("the player is offline")
	}
	req, _ := http.NewRequestWithContext(r.ctx, http.MethodGet, "http://"+addr+r.path+"/events", nil)
	resp, err := eventClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, errors.New("the player answers " + resp.Status)
	}
	got := false
	// A state comes at least every few seconds; silence for longer is a
	// connection gone dead without saying so.
	alive := time.AfterFunc(10*time.Second, func() { resp.Body.Close() })
	defer alive.Stop()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20) // a long Walze is a long line
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var st netapi.State
		if err := json.Unmarshal([]byte(data), &st); err != nil {
			continue
		}
		alive.Reset(10 * time.Second)
		r.resolveNow(st.Now)
		r.mu.Lock()
		r.state, r.at, r.have = st, time.Now(), true
		r.mu.Unlock()
		got = true
		if *first != nil {
			*first <- nil
			*first = nil
		}
		r.notify()
	}
	if err := sc.Err(); err != nil {
		return got, err
	}
	return got, errors.New("the player ended the connection")
}

// resolveNow finds the song playing there in the library here, for
// NowPlaying: the library holds every player's music, and the waveform of the
// song is asked for by its id here. It asks the database only when the song
// changes, or while it is not found - its owner's library may still be on
// its way - or its length is not known there nor here. Only the goroutine of stream calls it.
func (r *Remote) resolveNow(now *netapi.Now) {
	var k db.Key
	if now != nil && !now.Live {
		k = now.Key // empty for a file opened from outside there
	}
	gone := r.n.db.Removals()
	r.mu.Lock()
	known := k == r.nowKey && r.nowID != 0 && gone == r.nowGone && (r.nowLen > 0 || now.Length > 0)
	r.mu.Unlock()
	if known {
		return
	}
	var id int64
	var length time.Duration
	if k != (db.Key{}) {
		id, _ = r.n.db.Resolve(k)
	}
	if id != 0 {
		if t, err := r.n.db.Track(id); err == nil && t.Bounds != nil {
			length = t.Bounds.Duration
		}
	}
	r.mu.Lock()
	r.nowID, r.nowKey, r.nowGone, r.nowLen = id, k, gone, length
	r.mu.Unlock()
}

// Send presses a button there; see send.
func (r *Remote) Send(c netapi.Command) { r.send(c) }

// send presses a button there. It does not wait: the answer is the next
// state.
//
// The commands go out one after the other. Each on a goroutine of its own,
// they overtook each other on a slow WLAN: the volume a finger had passed
// long ago arrived last and stayed, and a speed could arrive after the
// button was let go. Of the volume and the speed only the last one asked for
// is worth sending.
func (r *Remote) send(c netapi.Command) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if latestOnly(c.Op) {
		r.queue = slices.DeleteFunc(r.queue, func(q queued) bool { return q.c.Op == c.Op })
	}
	r.queue = append(r.queue, queued{c, time.Now()})
	if !r.sending {
		r.sending = true
		go r.drain()
	}
}

// latestOnly says whether a command makes those of its kind before it
// pointless.
func latestOnly(op string) bool { return op == netapi.OpVolume || op == netapi.OpSpin }

// drain sends the commands queued until there are none.
func (r *Remote) drain() {
	var volumeSent time.Time
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.sending = false
			r.mu.Unlock()
			return
		}
		if r.queue[0].c.Op == netapi.OpVolume {
			// A finger dragging the slider: wait a little for where it
			// gets to.
			if wait := volumeEvery - time.Since(volumeSent); wait > 0 {
				r.mu.Unlock()
				time.Sleep(wait)
				volumeSent = time.Time{}
				continue
			}
			volumeSent = time.Now()
		}
		q := r.queue[0]
		r.queue = r.queue[1:]
		r.mu.Unlock()
		if waited := time.Since(q.at); waited > staleAfter {
			r.n.log.Info("a button pressed for the player steered came too late", "op", q.c.Op, "waited", waited.Round(time.Millisecond))
			continue
		}
		r.sendNow(q.c)
	}
}

// sendNow sends a command and waits for the answer.
func (r *Remote) sendNow(c netapi.Command) {
	addr, ok := r.addr()
	if !ok {
		return
	}
	body, _ := json.Marshal(c)
	ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+r.path+"/control", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.n.log.Warn("cannot reach the player steered", "error", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		why, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		r.n.log.Info("the player steered did not do it", "op", c.Op, "status", resp.Status, "why", strings.TrimSpace(string(why)))
		r.mu.Lock()
		f := r.refused
		r.mu.Unlock()
		if f != nil && resp.StatusCode == http.StatusBadRequest {
			f(strings.TrimSpace(string(why)))
		}
	}
}

func (r *Remote) keys(ids []int64) []db.Key {
	var out []db.Key
	for _, id := range ids {
		if k, err := r.n.db.KeyOf(id); err == nil {
			out = append(out, k)
		}
	}
	return out
}

// ---- ui.Controller ---------------------------------------------------------------

func track(s netapi.Song) db.Track {
	t := db.Track{Title: s.Title, Artist: s.Artist, Album: s.Album, Filename: s.Filename}
	if s.Duration > 0 {
		t.Bounds = &db.Bounds{End: time.Duration(s.Duration) * time.Millisecond}
	}
	return t
}

func (r *Remote) View() player.View {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := player.View{Rows: make([]player.Row, len(r.state.Rows)), Playing: r.state.Playing,
		Repeat: r.state.Repeat, Rev: r.state.Rev}
	if !r.have {
		v.Playing = -1
	}
	for i, row := range r.state.Rows {
		v.Rows[i] = player.Row{Track: track(row.Song), Kind: queue.Kind(row.Kind)}
	}
	return v
}

// NowPlaying is the song playing there. Its ID is the one of the song in the
// library here, 0 if it is not in it.
func (r *Remote) NowPlaying() (db.Track, audio.Status, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.state.Now
	if now == nil {
		return db.Track{}, audio.Status{}, false
	}
	ms := time.Millisecond
	st := audio.Status{Current: 1, Position: time.Duration(now.Position) * ms, Length: time.Duration(now.Length) * ms,
		Paused: now.Paused, Live: now.Live, Buffered: time.Duration(now.Buffered) * ms,
		BufferTarget: time.Duration(now.Target) * ms, Buffering: now.Buffering,
		StreamTitle: now.StreamTitle, StreamErr: now.StreamErr}
	if st.Length == 0 && !st.Live && now.Key == r.nowKey {
		st.Length = r.nowLen
	}
	if !st.Paused && !st.Buffering {
		st.Position += time.Since(r.at)
		if st.Length > 0 {
			st.Position = min(st.Position, st.Length)
		}
	}
	t := track(now.Song)
	t.ID = r.nowID
	return t, st, true
}

func (r *Remote) TogglePause()      { r.send(netapi.Command{Op: netapi.OpPause}) }
func (r *Remote) Next()             { r.send(netapi.Command{Op: netapi.OpNext}) }
func (r *Remote) Prev()             { r.send(netapi.Command{Op: netapi.OpPrev}) }
func (r *Remote) ClearPlayed()      { r.send(netapi.Command{Op: netapi.OpClearPlayed}) }
func (r *Remote) SetRepeat(on bool) { r.send(netapi.Command{Op: netapi.OpRepeat, On: on}) }
func (r *Remote) Seek(d time.Duration) {
	r.send(netapi.Command{Op: netapi.OpSeek, Ms: d.Milliseconds()})
}
func (r *Remote) SeekBy(d time.Duration) {
	r.send(netapi.Command{Op: netapi.OpSeekBy, Ms: d.Milliseconds()})
}

// SeekAt tells a virtual player's leader where the song this player spun
// on its own is: at pos at the plan time at (audio.Engine.LaneSpot).
func (r *Remote) SeekAt(pos time.Duration, at int64) {
	r.send(netapi.Command{Op: netapi.OpSeekAt, Ms: pos.Milliseconds(), At: at})
}

// Spin asks the player steered to spin its song (player.Player.Spin).
func (r *Remote) Spin(speed float64) { r.send(netapi.Command{Op: netapi.OpSpin, V: speed}) }

func (r *Remote) PlayNow(id int64) {
	if k, err := r.n.db.KeyOf(id); err == nil {
		r.send(netapi.Command{Op: netapi.OpPlayNow, Key: k})
	}
}

func (r *Remote) InsertNext(ids []int64) {
	if ks := r.keys(ids); len(ks) > 0 {
		r.send(netapi.Command{Op: netapi.OpInsertNext, Keys: ks})
	}
}

func (r *Remote) Append(ids []int64) {
	if ks := r.keys(ids); len(ks) > 0 {
		r.send(netapi.Command{Op: netapi.OpAppend, Keys: ks})
	}
}

func (r *Remote) rev() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Rev
}

func (r *Remote) Move(from, to int) {
	r.send(netapi.Command{Op: netapi.OpMove, Rev: r.rev(), I: from, To: to})
}
func (r *Remote) JumpTo(i int) { r.send(netapi.Command{Op: netapi.OpJumpTo, Rev: r.rev(), I: i}) }

func (r *Remote) Remove(i int) bool {
	r.send(netapi.Command{Op: netapi.OpRemove, Rev: r.rev(), I: i})
	return true
}

// SetVolume sends the volume, the last one set every volumeEvery at most
// (drain).
func (r *Remote) SetVolume(v float64) {
	r.mu.Lock()
	r.volume, r.volumeAt = v, time.Now()
	r.mu.Unlock()
	r.send(netapi.Command{Op: netapi.OpVolume, V: v})
}

// Volume is the player's volume, or what the finger set a moment ago: the
// state that confirms it is still on its way.
func (r *Remote) Volume() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.volumeAt) < time.Second {
		return r.volume
	}
	return r.state.Volume
}
