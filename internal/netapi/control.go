package netapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"multiplayer/internal/db"
)

// Another player steering this one sees what this one's interface shows -
// the Walze, the song, the volume - and presses the same buttons. It keeps a
// stream of events open (/api/events) that carries the whole state after
// every change, and sends its button presses as commands (/api/control).
//
// Songs travel as keys (db.Key), never as ids: an id is only good in the
// database it comes from. A row of the Walze travels as its number, with the
// Walze's revision; a number read before the Walze changed is turned away.

// Song is a song as another player shows it.
type Song struct {
	Key      db.Key `json:"key"`
	Title    string `json:"title,omitempty"`
	Artist   string `json:"artist,omitempty"`
	Album    string `json:"album,omitempty"`
	Filename string `json:"file,omitempty"`
	Duration int64  `json:"dur,omitempty"` // ms of music, when measured
}

// Row is a row of the Walze; Kind is a queue.Kind.
type Row struct {
	Song
	Kind int `json:"kind"`
}

// Now is the song heard, with audio.Status.
type Now struct {
	Song
	Position    int64  `json:"pos"` // ms
	Length      int64  `json:"len"` // ms
	Paused      bool   `json:"paused,omitempty"`
	Live        bool   `json:"live,omitempty"`
	Buffered    int64  `json:"buffered,omitempty"` // ms
	Target      int64  `json:"target,omitempty"`   // ms
	Buffering   bool   `json:"buffering,omitempty"`
	StreamTitle string `json:"streamTitle,omitempty"`
	StreamErr   string `json:"streamErr,omitempty"`
}

// State is everything another player shows of this one.
type State struct {
	Name    string  `json:"name"`
	Rev     int64   `json:"rev"`
	Rows    []Row   `json:"rows"`
	Playing int     `json:"playing"`
	Repeat  bool    `json:"repeat"`
	Volume  float64 `json:"volume"`
	Now     *Now    `json:"now,omitempty"`
	// Virtual is set for a virtual player (virtual.go).
	Virtual *Virtual `json:"virtual,omitempty"`
}

// What a Command asks for (Command.Op). These are the words on the network:
// players of other versions know them, so none may change.
const (
	OpPause       = "pause" // or play on
	OpNext        = "next"
	OpPrev        = "prev"
	OpSeek        = "seek"       // to Ms
	OpSeekBy      = "seekBy"     // by Ms
	OpPlayNow     = "playNow"    // Key
	OpInsertNext  = "insertNext" // Keys
	OpAppend      = "append"     // Keys
	OpMove        = "move"       // row I to To, as of Rev
	OpRemove      = "remove"     // row I, as of Rev
	OpJumpTo      = "jumpTo"     // row I, as of Rev
	OpClearPlayed = "clearPlayed"
	OpRepeat      = "repeat" // On
	OpVolume      = "volume" // V
	// Only a player:
	OpSpin = "spin" // V
	// Only a virtual player:
	OpSeekAt   = "seekAt"   // Ms, At
	OpTest     = "test"     // On: the test click
	OpStarving = "starving" // Seg, From
)

// Command is a button pressed on another player. Which fields count depends
// on Op.
type Command struct {
	Op   string   `json:"op"`
	Key  db.Key   `json:"key"`
	Keys []db.Key `json:"keys,omitempty"`
	Ms   int64    `json:"ms,omitempty"`
	Rev  int64    `json:"rev,omitempty"`
	I    int      `json:"i,omitempty"`
	To   int      `json:"to,omitempty"`
	On   bool     `json:"on,omitempty"`
	V    float64  `json:"v,omitempty"`
	// Seg names a stretch of a virtual player's plan: "starving" says a
	// member cannot read its song fast enough.
	Seg int64 `json:"seg,omitempty"`
	// From is the member that sends "starving": one alone does not stop
	// the others (leader.starving).
	From string `json:"from,omitempty"`
	// At is the plan time (the leader's clock, ns) at which a virtual
	// player's song is at Ms: "seekAt", sent by the member that spun it.
	At int64 `json:"at,omitempty"`
}

// stateEvery sends the state even when nothing changed: the position the
// other side counts on by itself is set right, and a dead connection is
// noticed.
const stateEvery = 5 * time.Second

// coalesce gathers the changes of a moment into one message: a song
// starting changes the Walze, the song and the position at once.
const coalesce = 100 * time.Millisecond

type watchers struct {
	mu   sync.Mutex
	subs map[chan struct{}]bool
}

func (s *Server) control(mux *http.ServeMux) {
	if s.player == nil {
		return // a test of the library alone
	}
	s.watch.subs = map[chan struct{}]bool{}
	s.player.Listen(func() {
		s.watch.mu.Lock()
		for ch := range s.watch.subs {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		s.watch.mu.Unlock()
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, s.State(), false)
	})
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("POST /api/control", s.command)
}

func (s *Server) key(id int64) db.Key {
	if id <= 0 {
		return db.Key{} // a file opened from outside: no other player has it
	}
	k, _ := s.db.KeyOf(id) // empty for a song no longer in the library
	return k
}

func (s *Server) song(t db.Track) Song {
	out := Song{Key: s.key(t.ID), Title: t.Title, Artist: t.Artist, Album: t.Album, Filename: t.Filename}
	if out.Title == "" {
		out.Title = t.DisplayTitle()
	}
	if t.Bounds != nil {
		out.Duration = (t.Bounds.End - t.Bounds.Start).Milliseconds()
	}
	return out
}

// State is what the interface of this player shows now.
func (s *Server) State() State {
	v := s.player.View()
	st := State{Name: s.db.Name(), Rev: v.Rev, Rows: make([]Row, len(v.Rows)), Playing: v.Playing,
		Repeat: v.Repeat, Volume: s.player.Volume()}
	for i, r := range v.Rows {
		st.Rows[i] = Row{Song: s.song(r.Track), Kind: int(r.Kind)}
	}
	if t, a, ok := s.player.NowPlaying(); ok {
		st.Now = &Now{Song: s.song(t), Position: a.Position.Milliseconds(), Length: a.Length.Milliseconds(),
			Paused: a.Paused, Live: a.Live, Buffered: a.Buffered.Milliseconds(), Target: a.BufferTarget.Milliseconds(),
			Buffering: a.Buffering, StreamTitle: a.StreamTitle, StreamErr: a.StreamErr}
	}
	return st
}

// events streams the state as server-sent events, one "data:" line each.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	s.log.Info("steered by another player", "from", r.RemoteAddr)
	defer s.log.Info("no longer steered", "from", r.RemoteAddr)
	ServeEvents(w, r, func(ch chan struct{}) func() {
		s.watch.mu.Lock()
		s.watch.subs[ch] = true
		s.watch.mu.Unlock()
		return func() {
			s.watch.mu.Lock()
			delete(s.watch.subs, ch)
			s.watch.mu.Unlock()
		}
	}, func() any { return s.State() })
}

// errStale is a row number read before the Walze changed.
var errStale = fmt.Errorf("the Walze changed meanwhile")

func (s *Server) command(w http.ResponseWriter, r *http.Request) {
	var c Command
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&c); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Do(c); err != nil {
		code := http.StatusBadRequest
		if err == errStale {
			code = http.StatusConflict
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Do carries out a command.
func (s *Server) Do(c Command) error {
	p := s.player
	rowOK := func() error {
		if v := p.View(); v.Rev != c.Rev || c.I < 0 || c.I >= len(v.Rows) {
			return errStale
		}
		return nil
	}
	ms := time.Duration(c.Ms) * time.Millisecond
	switch c.Op {
	case OpPause:
		p.TogglePause()
	case OpNext:
		p.Next()
	case OpPrev:
		p.Prev()
	case OpSeek:
		p.Seek(ms)
	case OpSeekBy:
		p.SeekBy(ms)
	case OpSpin:
		p.Spin(c.V)
	case OpPlayNow:
		id, err := s.db.Resolve(c.Key)
		if err != nil {
			return err
		}
		p.PlayNow(id)
	case OpInsertNext, OpAppend:
		var ids []int64
		var last error
		for _, k := range c.Keys {
			id, err := s.db.Resolve(k)
			if err != nil {
				last = err
				continue
			}
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			if last == nil {
				last = fmt.Errorf("no songs")
			}
			return last
		}
		if c.Op == OpAppend {
			p.Append(ids)
		} else {
			p.InsertNext(ids)
		}
	case OpMove:
		if err := rowOK(); err != nil {
			return err
		}
		p.Move(c.I, c.To)
	case OpRemove:
		if err := rowOK(); err != nil {
			return err
		}
		p.Remove(c.I)
	case OpJumpTo:
		if err := rowOK(); err != nil {
			return err
		}
		p.JumpTo(c.I)
	case OpClearPlayed:
		p.ClearPlayed()
	case OpRepeat:
		p.SetRepeat(c.On)
	case OpVolume:
		p.SetVolume(min(1, max(0, c.V)))
	default:
		return fmt.Errorf("unknown command %q", c.Op)
	}
	return nil
}
