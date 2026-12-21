package update

// Self keeps a player's program up to date from the other players, without
// the internet: a new build is put on one machine by hand (tools/deploy-pi
// for a Pi, tools/install-dev.sh into ~/go/bin), and the others of the
// same kind (Arch) take it from there.
//
// Nothing here asks the network on its own. A player hears of a newer
// program the way it hears of everything about the others: a beacon, a
// player asking it for /api/info (which every player does when it plays a
// song from another, steers it or follows its virtual player), an answer
// to a late beacon. peer.Network hands those on (OnPeer), and Heard
// decides from what it was told whether there is something to fetch.
//
// What a player passes on is the newest signed program it has: the one in
// its file on disk, not necessarily the one running (a build put into
// ~/go/bin while the player runs is offered at its next beacon, without a
// restart), or on a Pi the one fetched and waiting for quiet.
//
// The update is to spread like a rumour, doubling with every round, also
// when many players hear each other at once. So nobody queues: a player
// already passing on its program to serveMax others answers "busy" at
// once, and the one asking tries another player that offers the same
// version, chosen at random among all it knows of, and keeps trying with a
// short pause until it has the program. Each player that has it serves
// the next ones right away; a Pi does not wait for its own quiet and
// restart for that.
//
// Two ways of installing:
//
//   - On a desktop the fetched program replaces the file at once and is
//     used from the next start. Nothing is restarted: whoever sits at it
//     decides when the player starts again.
//   - On a Pi (quiet) it waits until nothing has played here for quietFor:
//     a party is not cut off mid-song, and all the players of a virtual
//     player stay on the same program while it plays. Then the old one is
//     kept as multiplayer.old, the new one takes its place, and the player
//     quits as on SIGTERM; systemd starts it again (Restart=always).
//     DIR/trial tells deploy/pi/xinitrc that a new program is on trial: if
//     it dies on start again and again, xinitrc puts the old one back and
//     writes the version into DIR/rejected, which this player never
//     fetches again.

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Files next to the program. Their names follow the program's, except for
// trial and rejected, which only a Pi's /opt/multiplayer has.
const (
	sigSuffix  = ".sig"
	oldSuffix  = ".old"
	newPrefix  = ".new-"    // ".multiplayer.new-*" (".MultiPlayer.exe.new-*.exe"): a download, unique per fetch
	trialFile  = "trial"    // the version on trial; xinitrc adds a line per start
	rejectFile = "rejected" // versions that failed, one per line
	lockFile   = ".deploy.lock"
)

var (
	// quietFor is how long nothing may have played before a Pi swaps its
	// program.
	quietFor = 5 * time.Minute
	// quietCheck is how often the player looks at itself while an update
	// waits. Only then, and only locally.
	quietCheck = 10 * time.Second
	// trialOK is how long a new program must run for xinitrc to stop
	// counting its starts.
	trialOK = time.Minute
	// busyWait is the pause when every player offering was busy: about
	// this long, give or take half, so that those waiting do not all ask
	// again at the same moment.
	busyWait = 5 * time.Second
	// retryAfter is the first pause before a player whose download failed
	// is asked again; it doubles with every failure, up to an hour.
	retryAfter = time.Minute
	// statEvery bounds how often the program file is looked at to see
	// whether another one was put there (Offer, at every beacon).
	statEvery = time.Second
)

// maxProgram bounds a download: the Pi's program is about 40 MB.
const maxProgram = 256 << 20

// serveMax is how many downloads a player serves at once. Few: a Pi 3
// shares its network and card with the music, and one serving at a time
// finishes the first sooner, which then serves too. Not one: a stalled
// asker would hold it for minutes.
const serveMax = 2

// errFinal ends the tries: the program came and is what it should be, but
// does not run here. Fetching it again would bring the same.
var errFinal = errors.New("final")

// errBusy is a player that serves serveMax others already.
var errBusy = errors.New("busy")

// Self is the updater of one running player.
type Self struct {
	ctx     context.Context
	prog    string // the program's file
	dir     string
	version string // running
	arch    string
	pub     ed25519.PublicKey
	quiet   bool // a Pi: install once quiet, keep the old one, restart
	log     *slog.Logger
	busy    func() bool // something plays here
	quit    func()      // ends the player as on SIGTERM
	tryRun  func(path, version string) error
	client  *http.Client
	serving chan struct{} // downloads served now, at most serveMax
	sources func() []Source

	mu       sync.Mutex
	on       bool      // Start found everything it needs
	canWrite bool      // the folder takes a new program
	disk     disk      // the program on disk, as last checked
	statAt   time.Time // when it was last looked at
	checking bool      // a check of it runs
	fetching bool      // the fetch loop runs
	kick     bool      // heard of something while it ran: look again
	wake     chan struct{}
	staged   *staged // a Pi's program waiting for quiet
	put      string  // the version this player put into its file
	waiting  bool    // the quiet watch runs
	done     bool    // a Pi installed and is quitting
	failed   map[string]bool
	heard    map[string]string // address -> offer, without SetSources
	bad      map[string]*strike
}

// Source is a player and what it offers (Announce.Upd).
type Source struct{ Upd, Addr string }

// strike is a player whose download failed (not busy): asked again only
// after a pause that grows with every failure, so that one that lies costs
// a download an hour, not one a minute.
type strike struct {
	n     int
	until time.Time
}

// disk is what was found in the program's file and its signature: the
// files' identities (a replaced file is another), and, when the signature
// checked out, the version and the signature's bytes, which are served as
// they were checked.
type disk struct {
	prog, sig os.FileInfo
	version   string
	sigData   []byte
}

// staged is a fetched and checked program that waits.
type staged struct {
	path    string
	version string
	sig     []byte
}

// NewSelf makes the updater for the program in the file prog, which runs
// as version. quiet is a Pi's way of installing; busy says whether
// something plays; quit ends the player.
func NewSelf(ctx context.Context, prog, version string, quiet bool, log *slog.Logger, busy func() bool, quit func()) *Self {
	s := &Self{ctx: ctx, prog: prog, dir: filepath.Dir(prog), version: version, arch: Arch(), pub: PublicKey(),
		quiet: quiet, log: log, busy: busy, quit: quit, client: &http.Client{Timeout: 5 * time.Minute},
		serving: make(chan struct{}, serveMax), failed: map[string]bool{}, heard: map[string]string{},
		bad: map[string]*strike{}, wake: make(chan struct{}, 1)}
	s.tryRun = s.run
	s.sources = s.heardSources
	return s
}

// SetSources gives the players known to offer something, as the list of
// players has them; asked whenever a program is to be fetched. Without
// it the players heard of through Heard are asked.
func (s *Self) SetSources(f func() []Source) { s.sources = f }

func (s *Self) heardSources() []Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Source, 0, len(s.heard))
	for a, u := range s.heard {
		out = append(out, Source{Upd: u, Addr: a})
	}
	return out
}

// Program is the file of the running program, for NewSelf: os.Executable
// with links followed. Read early: once the file is replaced, Linux names
// it "... (deleted)".
func Program() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	return filepath.EvalSymlinks(exe)
}

func (s *Self) path(name string) string { return filepath.Join(s.dir, name) }

// newPattern names a download for os.CreateTemp. On Windows it ends in
// .exe (exeSuffix), or the try with -version could not start it.
func (s *Self) newPattern() string {
	return "." + filepath.Base(s.prog) + newPrefix + "*" + exeSuffix
}

// Start checks the own program and ends a trial that went well.
func (s *Self) Start() {
	if s.pub == nil {
		s.log.Warn("update: no public key built in, updates are off")
		return
	}
	if !Stamped(s.version) {
		s.log.Info("update: not a stamped build, updates are off", "version", s.version)
		return
	}
	s.clean()
	// A folder this user may not write to (a package in /usr/bin) is
	// updated by whoever put the program there.
	canWrite := false
	if f, err := os.CreateTemp(s.dir, s.newPattern()); err == nil {
		f.Close()
		os.Remove(f.Name())
		canWrite = true
	} else {
		s.log.Info("update: the program's folder is not writable, newer programs are not taken", "folder", s.dir)
	}
	s.mu.Lock()
	s.on, s.canWrite = true, canWrite
	s.mu.Unlock()
	s.Offer() // checks the program on disk, in the background
	if !s.quiet {
		return
	}
	go func() {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(trialOK):
		}
		if v, err := os.ReadFile(s.path(trialFile)); err == nil {
			os.Remove(s.path(trialFile))
			s.log.Info("update: the new program runs", "version", strings.TrimSpace(firstLine(string(v))))
		}
	}()
}

// clean removes downloads left over from a player that stopped while
// fetching. Another player using the same file may be fetching right now,
// so only old ones. It also removes the program Windows moved aside when
// it installed this one (swap_windows.go); while that still runs (another
// player from the same folder), Windows refuses and the next start tries
// again. Elsewhere there is no such file: a Pi keeps its old program as
// "multiplayer.old", without the leading dot, for xinitrc.
func (s *Self) clean() {
	left, _ := filepath.Glob(s.path("." + filepath.Base(s.prog) + newPrefix + "*"))
	for _, p := range left {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > time.Hour {
			os.Remove(p)
		}
	}
	aside, _ := filepath.Glob(s.path("." + filepath.Base(s.prog) + oldSuffix + "*"))
	for _, p := range aside {
		os.Remove(p)
	}
	dropLock(s.path(lockFile)) // Windows only
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// Offer is what the beacon says this player passes on (Announce.Upd):
// "arch@version" of the signed program in its file, or "" while there is
// none. It looks at the file now and then: a new one there is checked in
// the background and offered from then on.
func (s *Self) Offer() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.on {
		return ""
	}
	if !s.checking && time.Since(s.statAt) >= statEvery {
		s.statAt = time.Now()
		prog, err1 := os.Stat(s.prog)
		sig, err2 := os.Stat(s.prog + sigSuffix)
		if err1 != nil || err2 != nil {
			if s.disk.version != "" {
				s.log.Info("update: the program on disk is no longer passed on", "why", errors.Join(err1, err2))
			}
			s.disk = disk{}
		} else if !same(prog, s.disk.prog) || !same(sig, s.disk.sig) {
			s.checking = true
			go s.check()
		}
	}
	_, _, _, v := s.offered()
	if v == "" {
		return ""
	}
	return s.arch + "@" + v
}

// offered is what is passed on: a Pi's program waiting for quiet if it is
// newer than the one on disk, else the one on disk. info is the file as
// checked (nil for a staged one, which nobody changes). Called with mu
// held.
func (s *Self) offered() (path string, info os.FileInfo, sig []byte, version string) {
	if s.staged != nil && Newer(s.staged.version, s.disk.version) {
		return s.staged.path, nil, s.staged.sig, s.staged.version
	}
	if s.disk.version == "" {
		return "", nil, nil, ""
	}
	return s.prog, s.disk.prog, s.disk.sigData, s.disk.version
}

// same says whether a and b are the same file, unchanged.
func same(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// check verifies the program on disk and its signature. What it read is
// remembered whether it checked out or not, so a file that does not is
// not read again until it changes.
func (s *Self) check() {
	d, err := s.readDisk()
	s.mu.Lock()
	was := s.disk.version
	s.disk = d
	s.checking = false
	s.mu.Unlock()
	switch {
	case err != nil:
		s.log.Info("update: the program on disk is not passed on to others", "why", err)
	case d.version != was:
		s.log.Info("update: the program on disk is signed and passed on to others", "version", d.version, "running", s.version)
	}
}

func (s *Self) readDisk() (disk, error) {
	var d disk
	sf, err := os.Open(s.prog + sigSuffix)
	if err != nil {
		return d, err
	}
	defer sf.Close()
	if d.sig, err = sf.Stat(); err != nil {
		return d, err
	}
	data, err := io.ReadAll(io.LimitReader(sf, 1<<16))
	if err != nil {
		return d, err
	}
	// The program is read through the same handle it was looked at by:
	// replaced in between, the check is of the one that is served.
	f, err := os.Open(s.prog)
	if err != nil {
		return d, err
	}
	defer f.Close()
	if d.prog, err = f.Stat(); err != nil {
		return d, err
	}
	var sig Sig
	if err := json.Unmarshal(data, &sig); err != nil {
		return d, fmt.Errorf("signature: %w", err)
	}
	if !Stamped(sig.Version) || sig.Arch != s.arch {
		return d, fmt.Errorf("the signature is for %s %s", sig.Version, sig.Arch)
	}
	if err := Verify(s.pub, f, sig); err != nil {
		return d, err
	}
	d.version, d.sigData = sig.Version, data
	return d, nil
}

// ServeProgram is GET /api/update: the program offered, if it is still the
// one checked. Busy with serveMax others, it says so at once (503): the
// one asking tries another player rather than wait here.
func (s *Self) ServeProgram(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	path, info, _, version := s.offered()
	s.mu.Unlock()
	if version == "" {
		http.Error(w, "no program to pass on", http.StatusNotFound)
		return
	}
	select {
	case s.serving <- struct{}{}:
		defer func() { <-s.serving }()
	default:
		w.Header().Set("Retry-After", "5")
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		// A staged program installed or replaced since.
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if info != nil && !same(st, info) {
		// Replaced since: the signature fetched before is not for it. The
		// fetcher would find out, but need not download it for that.
		http.Error(w, "the program changed, ask again", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// ServeSig is GET /api/update.sig: the signature of the program offered,
// as it was checked. Not limited: it is small.
func (s *Self) ServeSig(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	_, _, sig, version := s.offered()
	s.mu.Unlock()
	if version == "" {
		http.Error(w, "no program to pass on", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(sig)
}

// ParseOffer splits Announce.Upd into arch and version.
func ParseOffer(upd string) (arch, version string) {
	arch, version, _ = strings.Cut(upd, "@")
	return arch, version
}

// newest is the newest program known here: running, on disk, put there
// or waiting. Called with mu held.
func (s *Self) newest() string {
	v := s.version
	for _, o := range []string{s.disk.version, s.put} {
		if Newer(o, v) {
			v = o
		}
	}
	if s.staged != nil && Newer(s.staged.version, v) {
		v = s.staged.version
	}
	return v
}

// wants says whether version is worth fetching. Called with mu held.
func (s *Self) wants(version string) bool {
	return s.on && s.canWrite && !s.done && !s.failed[version] && Newer(version, s.newest())
}

// Heard is told what another player passes on (Announce.Upd) and its
// address. A newer program for this machine starts the fetch loop.
func (s *Self) Heard(upd, addr string) {
	arch, version := ParseOffer(upd)
	if arch != s.arch || !Stamped(version) {
		return
	}
	s.mu.Lock()
	s.heard[addr] = upd
	start := false
	if s.wants(version) {
		if s.fetching {
			s.kick = true
			select {
			case s.wake <- struct{}{}:
			default:
			}
		} else {
			s.fetching, start = true, true
		}
	}
	s.mu.Unlock()
	if start {
		s.log.Info("update: a newer program is on the network", "version", version, "from", addr)
		go s.loop()
	}
}

// loop fetches the newest program offered until it has it or nobody
// offers anything newer. Each round it asks the players offering that
// version in random order: so the ones waiting spread over all that have
// it, and those grow with every download. Every one busy, it pauses a
// few seconds and asks again; one that failed is left alone for a while.
func (s *Self) loop() {
	for s.ctx.Err() == nil {
		s.mu.Lock()
		s.kick = false
		s.mu.Unlock()
		list := s.sources()
		version, cands, again := s.pick(list)
		if again {
			continue
		}
		if version == "" {
			return // pick ended fetching
		}
		if s.rejected(version) {
			s.mu.Lock()
			s.failed[version] = true
			s.mu.Unlock()
			continue
		}
		busy, got := false, false
		for _, addr := range cands {
			st, err := s.fetch(version, addr)
			if err == nil {
				s.got(st, addr)
				got = true
				break
			}
			if errors.Is(err, errBusy) {
				busy = true
				continue
			}
			if errors.Is(err, errFinal) {
				s.log.Warn("update: the fetched program does not run here", "version", version, "error", err)
				s.mu.Lock()
				s.failed[version] = true
				s.mu.Unlock()
				got = true // look again: nothing more of this version
				break
			}
			s.log.Warn("update: cannot fetch the program", "version", version, "from", addr, "error", err)
			s.strike(addr)
		}
		if got {
			continue
		}
		// Every player tried was busy or failed. The busy ones are asked
		// again soon; the failed ones only once their pause is over.
		pause := jitter(busyWait)
		if !busy {
			pause = s.untilFree(list, version)
		}
		select {
		case <-s.ctx.Done():
		case <-s.wake: // a player offers something new
		case <-time.After(pause):
		}
	}
	s.mu.Lock()
	s.fetching = false
	s.mu.Unlock()
}

// pick chooses the newest version offered that is wanted here, and the
// players offering it that may be asked now, in random order. Nothing to
// fetch, it ends the loop, under the lock: a Heard just then either finds
// it running and kicks it (again: the list was older than what it heard),
// or starts a new one.
func (s *Self) pick(list []Source) (version string, cands []string, again bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, src := range list {
		if arch, v := ParseOffer(src.Upd); arch == s.arch && s.wants(v) && (version == "" || Newer(v, version)) {
			version = v
		}
	}
	if version == "" {
		if s.kick {
			return "", nil, true
		}
		s.fetching = false
		return "", nil, false
	}
	now := time.Now()
	for _, src := range list {
		if _, v := ParseOffer(src.Upd); v != version {
			continue
		}
		if b := s.bad[src.Addr]; b != nil && now.Before(b.until) {
			continue
		}
		cands = append(cands, src.Addr)
	}
	rand.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })
	return version, cands, false
}

// untilFree is how long until one of the players offering version that
// failed may be asked again.
func (s *Self) untilFree(list []Source, version string) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	wait, now := time.Hour, time.Now()
	for _, src := range list {
		if _, v := ParseOffer(src.Upd); v == version {
			if b := s.bad[src.Addr]; b != nil {
				wait = min(wait, max(b.until.Sub(now), 0))
			} else {
				wait = 0
			}
		}
	}
	return max(wait, 10*time.Millisecond)
}

func (s *Self) strike(addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.bad[addr]
	if b == nil {
		b = &strike{}
		s.bad[addr] = b
	}
	b.until = time.Now().Add(min(retryAfter<<b.n, time.Hour))
	b.n = min(b.n+1, 16)
}

// jitter is d give or take half.
func jitter(d time.Duration) time.Duration {
	return d/2 + time.Duration(rand.Int64N(int64(d)+1))
}

// got takes a program fetched and checked: a desktop installs it at once,
// a Pi offers it to the others at once and installs it once quiet.
func (s *Self) got(st *staged, from string) {
	s.mu.Lock()
	delete(s.bad, from)
	s.mu.Unlock()
	s.log.Info("update: fetched and checked", "version", st.version, "from", from)
	if !s.quiet {
		s.installed(s.install(st))
		return
	}
	s.mu.Lock()
	if s.staged != nil {
		os.Remove(s.staged.path)
	}
	s.staged = st
	watch := !s.waiting
	s.waiting = true
	s.mu.Unlock()
	s.log.Info("update: passed on from now, installed once nothing has played for a while",
		"version", st.version, "quiet", quietFor)
	if watch {
		go s.watch()
	}
}

// rejected says whether a version failed here before (xinitrc).
func (s *Self) rejected(version string) bool {
	f, err := os.Open(s.path(rejectFile))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == version {
			return true
		}
	}
	return false
}

// fetch downloads version from addr next to the program, checks it and
// tries whether it starts.
func (s *Self) fetch(version, addr string) (*staged, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
	defer cancel()
	var sig Sig
	data, err := s.getBytes(ctx, "http://"+addr+"/api/update.sig", 1<<16)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &sig); err != nil {
		return nil, fmt.Errorf("signature: %w", err)
	}
	if sig.Version != version || sig.Arch != s.arch {
		return nil, fmt.Errorf("it offers %s %s", sig.Version, sig.Arch)
	}
	// Next to the program, so that it can be renamed into place; unique,
	// as another player may use the same program file.
	f, err := os.CreateTemp(s.dir, s.newPattern())
	if err != nil {
		return nil, err
	}
	tmp := f.Name()
	err = s.download(ctx, "http://"+addr+"/api/update", f)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err == nil {
		err = Verify(s.pub, f, sig)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o755)
	}
	if err == nil {
		// A program built for another system (another loader, an older
		// glibc) is signed as well as any; it is tried before it replaces
		// one that runs.
		if rerr := s.tryRun(tmp, version); rerr != nil {
			err = fmt.Errorf("%w: %w", errFinal, rerr)
		}
	}
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	return &staged{path: tmp, version: version, sig: data}, nil
}

// run starts the program at path with -version and wants its version back.
func (s *Self) run(path, version string) error {
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	var out []byte
	var err error
	for range 10 {
		// Just written: a fork elsewhere in this process may still hold
		// the file open for writing until its exec, and Linux refuses to
		// run it meanwhile (ETXTBSY).
		cmd := exec.CommandContext(ctx, path, "-version")
		quietly(cmd)
		out, err = cmd.Output()
		if !errors.Is(err, syscall.ETXTBSY) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	if got := strings.TrimSpace(string(out)); got != version {
		return fmt.Errorf("it says it is %q", got)
	}
	return nil
}

func (s *Self) getBytes(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func (s *Self) download(ctx context.Context, url string, f *os.File) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return errBusy
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxProgram+1))
	if err == nil && n > maxProgram {
		err = errors.New("program too large")
	}
	if err == nil && resp.ContentLength > 0 && n != resp.ContentLength {
		err = fmt.Errorf("incomplete: %d of %d bytes", n, resp.ContentLength)
	}
	// On disk before it is renamed into place: a power cut must not leave
	// a half-written program where the old one was.
	if err == nil {
		err = f.Sync()
	}
	return err
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// watch installs the staged program once nothing has played for quietFor.
// It looks at the player itself, every quietCheck, and only while an
// update waits.
func (s *Self) watch() {
	t := time.NewTicker(quietCheck)
	defer t.Stop()
	since := time.Now()
	if s.busy() {
		s.log.Info("update: waiting until nothing has played for a while", "quiet", quietFor)
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
		if s.busy() || s.isFetching() {
			// A newer program being fetched is waited for: it would
			// replace this one right after.
			since = time.Now()
			continue
		}
		if time.Since(since) < quietFor || len(s.serving) > 0 {
			// Quitting would cut off the players fetching from here.
			continue
		}
		s.mu.Lock()
		st := s.staged
		s.staged, s.waiting = nil, false
		if st != nil {
			s.done = true // stops fetching
		}
		s.mu.Unlock()
		if st == nil {
			return
		}
		if err := s.install(st); err != nil {
			s.installed(err)
			s.mu.Lock()
			s.done = false
			s.mu.Unlock()
		}
		return
	}
}

// errStale is a program that is no longer the newest by the time it would
// be installed.
var errStale = errors.New("a newer program is in place already")

func (s *Self) installed(err error) {
	switch {
	case errors.Is(err, errStale):
		s.log.Info("update: not installed", "why", err)
	case err != nil:
		s.log.Warn("update: cannot install the program", "error", err)
	}
}

// install puts the fetched program in place of the own. On a Pi it keeps
// the old one for xinitrc to go back to and quits.
func (s *Self) install(st *staged) error {
	defer os.Remove(st.path) // gone by then when it worked
	// The same lock tools/deploy-pi and tools/install-dev.sh take: a
	// program put there by hand, or by another player using the same
	// file, is never swapped at the same time.
	unlock, err := lock(s.path(lockFile))
	if err != nil {
		return err
	}
	defer unlock()

	prog, sig := s.prog, s.prog+sigSuffix
	if cur, err := ReadSig(sig); err == nil && cur.Arch == s.arch && !Newer(st.version, cur.Version) {
		return fmt.Errorf("%w (%s, fetched %s)", errStale, cur.Version, st.version)
	}
	if s.quiet {
		// The old program is kept (a hard link, it is in use) for
		// xinitrc to go back to.
		os.Remove(prog + oldSuffix)
		if err := os.Link(prog, prog+oldSuffix); err != nil {
			return err
		}
		os.Remove(sig + oldSuffix)
		os.Link(sig, sig+oldSuffix) // there may be none
		if err := writeFile(s.path(trialFile), []byte(st.version+"\n"), 0o644); err != nil {
			return err
		}
	}
	sigTmp := st.path + sigSuffix
	if err := writeFile(sigTmp, st.sig, 0o644); err != nil {
		return err
	}
	defer os.Remove(sigTmp)
	if err := swap(st.path, prog); err != nil {
		if s.quiet {
			os.Remove(s.path(trialFile))
		}
		return err
	}
	if err := os.Rename(sigTmp, sig); err != nil {
		// The program is in place; without its signature it runs, but is
		// not passed on.
		s.log.Warn("update: cannot put the signature in place", "error", err)
	}
	s.mu.Lock()
	s.put = st.version
	s.mu.Unlock()
	if !s.quiet {
		s.log.Info("update: installed, used from the next start", "running", s.version, "installed", st.version, "file", prog)
		return nil
	}
	s.log.Info("update: installed, restarting", "from", s.version, "to", st.version)
	go s.quit()
	return nil
}

func (s *Self) isFetching() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetching
}
