// Package netapi is what one MultiPlayer offers the others on the network:
// who it is, its library, its songs as files, and - for a player steered
// from elsewhere - what it plays and the buttons to press.
//
// It is plain HTTP with JSON, open to every device in the home network.
// That was decided on purpose: no key, no pairing. What it
// keeps out is anything from outside the private address ranges, should a
// router ever forward the port by mistake.
package netapi

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/player"
)

// Info is what a player says about itself.
type Info struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Lib     string `json:"lib"` // db.LibraryVersion
	Version string `json:"ver"`
	// What the player says of virtual players, as in its beacon
	// (peer.Announce): for players found by address, whose beacon does not
	// arrive.
	VPs   string `json:"vps,omitempty"`
	Plays string `json:"plays,omitempty"`
	Leads string `json:"leads,omitempty"`
	// Mobile is a phone (peer.Announce).
	Mobile bool `json:"mobile,omitempty"`
	// Upd is what the player passes on as an update (peer.Announce).
	Upd string `json:"upd,omitempty"`
}

type Server struct {
	db      *db.DB
	player  *player.Player
	log     *slog.Logger
	version string
	srv     *http.Server
	port    int
	watch   watchers // control.go
	visitor atomic.Pointer[func(announce, from string)]
	extra   atomic.Pointer[func(*Info)]
	offer   atomic.Pointer[func() string]
	mux     *http.ServeMux
}

// AnnounceHeader carries, on a request for /api/info from another player,
// that player's own beacon (peer.Announce as JSON). Asking is then also
// telling: the asked one learns of the asking one over TCP, where the
// multicast beacon may not get through.
const AnnounceHeader = "X-Multiplayer-Announce"

// DefaultPort is where a player listens unless told otherwise. Taken, the
// player listens on any free port and says which in its beacon.
const DefaultPort = 47100

// Start listens on addr ("host:port", ":47100") and serves until ctx ends.
func Start(ctx context.Context, addr string, d *db.DB, p *player.Player, version string, log *slog.Logger) (*Server, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		// Another player on this machine has the port: any other will do,
		// the beacon tells the others where to find this one.
		host, _, _ := net.SplitHostPort(addr)
		var err2 error
		if l, err2 = net.Listen("tcp", net.JoinHostPort(host, "0")); err2 != nil {
			return nil, err
		}
		log.Info("network port taken, using another", "wanted", addr, "port", l.Addr().(*net.TCPAddr).Port)
	}
	s := &Server{db: d, player: p, log: log, version: version, port: l.Addr().(*net.TCPAddr).Port}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/info", s.info)
	mux.HandleFunc("GET /api/library", s.library)
	mux.HandleFunc("GET /api/file", s.file)
	mux.HandleFunc("HEAD /api/file", s.file)
	mux.HandleFunc("GET /api/wave", s.wave)
	// Every goroutine's stack, to see what a player that hangs waits for -
	// on a Windows PC there is no other way to ask (14.12.2026: a player
	// froze there and left nothing behind). Open to the home network like
	// everything here; it shows file names, nothing more secret.
	mux.HandleFunc("GET /api/debug/stacks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		pprof.Lookup("goroutine").WriteTo(w, 2)
	})
	s.control(mux)
	s.mux = mux
	s.srv = &http.Server{Handler: homeOnly(mux, log), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	go func() {
		if err := s.srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn("network server stopped", "error", err)
		}
	}()
	log.Info("listening on the network", "port", s.port)
	return s, nil
}

// Port is the TCP port the server listens on.
func (s *Server) Port() int { return s.port }

func (s *Server) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// Shutdown waits for requests to end; an event stream to a player
	// steering this one never does, so it is cut after the second.
	if s.srv.Shutdown(ctx) != nil {
		s.srv.Close()
	}
}

// homeOnly turns away whatever does not come from the home network, and
// whatever a web page sends. A page open in a browser at home runs there, so
// its requests come from a home address; the browser names the page in the
// header Origin, on every POST and on what goes to another site. No player
// sends that header.
func homeOnly(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !HomeAddress(r.RemoteAddr) {
			log.Warn("refused a request from outside the home network", "from", r.RemoteAddr)
			http.Error(w, "only for the home network", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			log.Warn("refused a request from a web page", "page", o, "from", r.RemoteAddr)
			http.Error(w, "not for web pages", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// HomeAddress says whether host:port is in a private range: 10/8,
// 172.16/12, 192.168/16, fc00::/7, loopback or link-local.
func HomeAddress(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()
}

func (s *Server) Info() Info {
	i := Info{ID: s.db.InstanceID(), Name: s.db.Name(), Lib: s.db.LibraryVersion(), Version: s.version,
		Mobile: runtime.GOOS == "android"}
	if f := s.extra.Load(); f != nil {
		(*f)(&i)
	}
	if f := s.offer.Load(); f != nil {
		i.Upd = (*f)()
	}
	return i
}

// SetOffer lets f say what this player passes on as an update (Info.Upd):
// package update.
func (s *Server) SetOffer(f func() string) { s.offer.Store(&f) }

// SetExtra lets f add to Info: package virtual.
func (s *Server) SetExtra(f func(*Info)) { s.extra.Store(&f) }

// Handle serves more of the API: package virtual, which netapi cannot
// import, brings its own. Requests still come from the home network only.
func (s *Server) Handle(pattern string, h http.HandlerFunc) { s.mux.HandleFunc(pattern, h) }

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	if a := r.Header.Get(AnnounceHeader); a != "" {
		if f := s.visitor.Load(); f != nil {
			(*f)(a, r.RemoteAddr)
		}
	}
	writeJSON(w, r, s.Info(), false)
}

// OnVisit calls f with the announcement of every player that asks for
// /api/info, and the address it asked from. Set by package peer, which
// netapi cannot import.
func (s *Server) OnVisit(f func(announce, from string)) { s.visitor.Store(&f) }

// library hands out the library, unless the asker has it already: its ETag
// is the library version.
func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	etag := `"` + s.db.LibraryVersion() + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	started := time.Now()
	ex, err := s.db.Export()
	if err != nil {
		s.log.Warn("cannot export the library", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, ex, true)
	s.log.Info("library sent", "to", r.RemoteAddr, "songs", len(ex.Tracks), "took", time.Since(started).Round(time.Millisecond))
}

// asked is the song a request names by its source here and its path there, or
// answers that there is none.
func (s *Server) asked(w http.ResponseWriter, r *http.Request) (db.Track, bool) {
	src, err := strconv.ParseInt(r.URL.Query().Get("s"), 10, 64)
	if err != nil {
		http.Error(w, "no source", http.StatusBadRequest)
		return db.Track{}, false
	}
	t, err := s.db.OwnTrack(src, r.URL.Query().Get("p"))
	if err != nil {
		http.NotFound(w, r)
		return db.Track{}, false
	}
	return t, true
}

// wave hands out a song's waveform, a byte for each point (audio.Wave). The
// first time it is made while the asker waits; one that hangs up, because
// another song plays there by now, ends the work.
func (s *Server) wave(w http.ResponseWriter, r *http.Request) {
	t, ok := s.asked(w, r)
	if !ok {
		return
	}
	points, err := s.player.Wave(r.Context(), t.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(points)
}

// file hands out a song, with ranges: the asker plays it as it arrives and
// jumps in it like in a file of its own.
func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	t, ok := s.asked(w, r)
	if !ok {
		return
	}
	f, err := s.player.OpenSong(t)
	if err != nil {
		s.log.Warn("cannot hand out a song", "path", t.Path, "error", err)
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer f.Close()
	if r.Method == http.MethodGet {
		s.log.Debug("song asked for", "by", r.RemoteAddr, "path", t.Path, "range", r.Header.Get("Range"))
	}
	http.ServeContent(w, r, t.Filename, time.Unix(t.MTime, 0), f)
}

// writeJSON answers with v, gzipped when it is big and the asker can take it.
func writeJSON(w http.ResponseWriter, r *http.Request, v any, big bool) {
	w.Header().Set("Content-Type", "application/json")
	if big && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		json.NewEncoder(gz).Encode(v)
		return
	}
	json.NewEncoder(w).Encode(v)
}
