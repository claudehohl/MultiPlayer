// Command multiplayer is a music player for a Raspberry Pi with a touchscreen.
//
// One binary does everything: it scans the music sources, plays from memory
// and draws the interface. There is nothing else to install or keep running.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	rtdebug "runtime/debug"
	"runtime/pprof"
	"strconv"
	"syscall"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/netapi"
	"multiplayer/internal/peer"
	"multiplayer/internal/player"
	"multiplayer/internal/remote"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
	"multiplayer/internal/sysmem"
	"multiplayer/internal/ui"
	"multiplayer/internal/update"
	"multiplayer/internal/virtual"
)

// version is stamped in at build time (tools/build-linux.sh,
// tools/install-dev.sh, deploy/pi/build.sh): date and time of the build.
var version = "dev"

func main() {
	var (
		dbPath     = flag.String("db", defaultDB(), "path to the database")
		fullscreen = flag.Bool("fullscreen", false, "fill the screen, as on the kitchen panel")
		blank      = flag.Duration("blank-after", 0, "switch the display off after this long without a touch (0 keeps it on)")
		grabMouse  = flag.Bool("grab-mouse", false, "control the player with a mouse (left: play/pause, right: next, wheel: volume) and take it away from X, as on the kitchen panel (Linux)")
		noAudio    = flag.Bool("no-audio", false, "play silently, without opening the sound card")
		debug      = flag.Bool("debug", false, "log more")
		showVer    = flag.Bool("version", false, "print the version and exit")
		heapProf   = flag.String("heapprofile", "", "write a heap profile to this file every few seconds, to find what fills the memory")
		listen     = flag.String("listen", ":"+strconv.Itoa(netapi.DefaultPort), "share the music with other players on the network and let them steer this one, on this address (empty: stay off the network)")
		name       = flag.String("name", "", "what other players call this one (kept; the host name until set)")
		record     = flag.String("record", "", "write what would be heard to this WAV file instead of the sound card, for comparing players (tools/synccheck)")
		clockSkew  = flag.Duration("clock-skew", 0, "pretend this player's clock is off by this much (testing virtual players on one machine)")
		beacon     = flag.Bool("multicast", true, "find other players by the multicast beacon (off: by address only, for test players that must stay out of the home network)")
		clockDrift = flag.Float64("clock-drift", 0, "pretend this player's clock runs fast by this many ppm (testing virtual players on one machine)")
		selfUpdate = flag.Bool("self-update", runtime.GOOS == "linux" || runtime.GOOS == "windows", "take newer signed programs from other players into this program's file, used from the next start, and pass this one on (stamped builds only)")
		whenQuiet  = flag.Bool("update-when-quiet", false, "with -self-update, as on a Pi: install a newer program only once nothing has played for 5 minutes, keep the old one for deploy/pi/xinitrc to go back to, and restart")
	)
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: %s [flags] [file]\n\nA file given plays at once, in the player already running if there is one.\n\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVer {
		fmt.Println(version)
		return
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(logOutput(*dbPath), &slog.HandlerOptions{Level: level}))
	if *heapProf != "" {
		// Set before anything is allocated, so the profile sees it all.
		runtime.MemProfileRate = 64 << 10
		go writeHeapProfiles(*heapProf, log)
	}

	// On a Pi 3 the player shares 905 MB with X. Go lets the heap grow to
	// twice what is live before collecting; a limit at half the RAM makes the
	// collector work harder instead of pushing the Pi into swap, where the
	// music stutters. GOMEMLIMIT, when set, is left to rule.
	if ram := sysmem.Total(); ram > 0 && os.Getenv("GOMEMLIMIT") == "" {
		rtdebug.SetMemoryLimit(ram / 2)
	}

	// One song is played from the command line - the one a file manager
	// hands over. A player already running takes it, and this one is done.
	open := openedFile(flag.Args(), log)
	sock := remote.SocketPath(*dbPath)
	var send []string
	if open != "" {
		send = []string{open}
	}
	if remote.Send(sock, send) {
		log.Info("handed over to the running player", "file", open)
		return
	}
	log.Info("starting", "version", version, "db", *dbPath)
	// The program's file is named now: once replaced by an update, Linux
	// names the running one "... (deleted)".
	prog, progErr := update.Program()
	keepCrashes(*dbPath, log)

	d, err := db.Open(*dbPath)
	if err != nil {
		log.Error("cannot open the database", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *clockSkew != 0 || *clockDrift != 0 {
		// On one machine every player shares one clock, and the clock
		// synchronisation would have nothing to do.
		skew, drift := int64(*clockSkew), *clockDrift*1e-6
		audio.SetClock(func() int64 { t := audio.RealNow(); return t + skew + int64(drift*float64(t)) })
		log.Info("pretending the clock is off", "skew", *clockSkew, "drift ppm", *clockDrift)
	}
	eng := audio.NewEngine()
	audio.Start(eng, log, *noAudio, *record)
	p := player.New(ctx, d, eng, log)
	sc := scan.New(d, log)

	// Every source is looked at again on start. An unchanged file costs only
	// a directory listing, and music copied over while the player was off
	// turns up without anyone having to ask for it. Other players are not:
	// their libraries are copied once they are heard from.
	if srcs, err := d.Sources(); err == nil {
		for _, s := range srcs {
			if !source.IsPeer(s.URL) {
				sc.Start(ctx, s)
			}
		}
	}
	go askForStorage(ctx, d, sc, log)

	if *name != "" {
		if err := d.SetName(*name); err != nil {
			log.Warn("cannot set the name", "error", err)
		}
	}
	var nw *peer.Network
	var vs *virtual.Service
	if *listen != "" {
		if srv, err := netapi.Start(ctx, *listen, d, p, version, log); err != nil {
			log.Warn("cannot go on the network", "address", *listen, "error", err)
		} else {
			if !*beacon {
				peer.NoMulticast()
			}
			serveLog(srv, *dbPath)
			nw = peer.Start(ctx, d, sc, p, srv, log)
			vs = virtual.Start(ctx, d, p, eng, nw, srv, log)
			if *selfUpdate {
				if progErr != nil {
					log.Warn("update: cannot tell which file this program is, updates are off", "error", progErr)
				} else {
					startSelfUpdate(ctx, prog, *whenQuiet, srv, nw, eng, vs, stop, log)
				}
			}
			// The virtual players led here are handed on before the bye.
			closers = append(closers, vs.Close, nw.Close)
		}
	}

	if _, err := remote.Listen(ctx, sock, p.OpenFile); err != nil {
		log.Warn("cannot listen for files to open", "socket", sock, "error", err)
	}
	if open != "" {
		go p.OpenFile(open)
	}

	// Fyne insists on owning the main goroutine, so a signal ends the process
	// here rather than closing the window politely first.
	go func() {
		<-ctx.Done()
		quit(p, eng, d, log)
	}()
	ui.Run(ctx, d, p, sc, log, ui.Options{Fullscreen: *fullscreen, BlankAfter: *blank, Opening: open != "", GrabMouse: *grabMouse, Net: nw, Virtual: vs})
	quit(p, eng, d, log)
}

// startSelfUpdate lets the player take newer programs from the others and
// pass its own on (package update, self.go).
func startSelfUpdate(ctx context.Context, prog string, quiet bool, srv *netapi.Server, nw *peer.Network, eng *audio.Engine,
	vs *virtual.Service, stop func(), log *slog.Logger) {
	// Busy is anything heard here, and any virtual player sounding on any
	// of its members: the players of a party update together once it is
	// over, rather than one by one while it plays on mixed programs.
	busy := func() bool {
		if st := eng.Status(); st.Current != 0 && !st.Paused {
			return true
		}
		if eng.LaneID() != "" {
			return true
		}
		for _, def := range vs.Defs() {
			if vs.Sounding(def.ID) {
				return true
			}
		}
		return false
	}
	// stop ends the player the way SIGTERM does: saved, faded out.
	u := update.NewSelf(ctx, prog, version, quiet, log, busy, stop)
	// Every player offering something may be asked, not only the one
	// heard of: those waiting spread over all that have the program.
	u.SetSources(func() []update.Source {
		var out []update.Source
		for _, p := range nw.Peers() {
			if p.Usable() && p.Upd != "" {
				out = append(out, update.Source{Upd: p.Upd, Addr: p.Addr})
			}
		}
		return out
	})
	u.Start()
	srv.SetOffer(u.Offer)
	srv.Handle("GET /api/update", u.ServeProgram)
	srv.Handle("GET /api/update.sig", u.ServeSig)
	heard := func(p peer.Peer) {
		if p.Usable() {
			u.Heard(p.Upd, p.Addr)
		}
	}
	nw.OnPeer(heard)
	// Found before OnPeer was set: their next events may be long in coming.
	for _, p := range nw.Peers() {
		heard(p)
	}
}

// openedFile picks the first playable file from the arguments, as an
// absolute path: the running player may sit in another directory.
func openedFile(args []string, log *slog.Logger) string {
	for i, a := range args {
		if !audio.Supported(a) {
			log.Warn("cannot play this kind of file", "file", a)
			continue
		}
		abs, err := filepath.Abs(a)
		if err != nil {
			continue
		}
		if rest := len(args) - i - 1; rest > 0 {
			log.Warn("only one file is played at a time", "ignored", rest)
		}
		return abs
	}
	return ""
}

// quit keeps the Walze and the place in the song, lets the music fade out the
// way the pause button does, and only then ends the process.
func quit(p *player.Player, eng *audio.Engine, d *db.DB, log *slog.Logger) {
	for _, c := range closers {
		c()
	}
	p.Save()
	audio.Quiet(eng)
	p.Close() // what the fade asked to save comes too late; the save above has it
	d.Close()
	log.Info("stopped")
	os.Exit(0)
}

// closers end what has to be ended before the process: saying bye on the
// network, so the other players need not wait to notice.
var closers []func()

// writeHeapProfiles keeps a heap profile of the running player on disk, fresh
// every two seconds. It is how a player that runs out of memory on the Pi -
// and is killed for it, too fast to ask - shows what it spent it on: the
// last profile written before the kill. Read it with go tool pprof -top.
func writeHeapProfiles(path string, log *slog.Logger) {
	for range time.Tick(2 * time.Second) {
		tmp := path + ".tmp"
		f, err := os.Create(tmp)
		if err != nil {
			log.Warn("cannot write heap profile", "error", err)
			return
		}
		err = pprof.WriteHeapProfile(f)
		f.Close()
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			log.Warn("cannot write heap profile", "error", err)
			return
		}
	}
}

// serveLog lets another machine read the end of multiplayer.log (Windows,
// macOS and Android, logout_file.go) at /api/debug/log: a PC without ssh, or a
// phone without adb, has no other way to hand it over. Elsewhere the log goes to stderr and there is no file.
func serveLog(srv *netapi.Server, dbPath string) {
	path := filepath.Join(filepath.Dir(dbPath), "multiplayer.log")
	srv.Handle("GET /api/debug/log", func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(path)
		if err != nil {
			http.Error(w, "no log file here", http.StatusNotFound)
			return
		}
		defer f.Close()
		const tail = 2 << 20
		if st, err := f.Stat(); err == nil && st.Size() > tail {
			f.Seek(st.Size()-tail, io.SeekStart)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.Copy(w, f)
	})
}
