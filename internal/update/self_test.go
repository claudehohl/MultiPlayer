package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestSignVerify(t *testing.T) {
	pub, priv := testKey(t)
	prog := []byte("a program")
	sig, err := Sign(priv, bytes.NewReader(prog), "2026-12-12.1430", "linux-arm64")
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(pub, bytes.NewReader(prog), sig); err != nil {
		t.Fatalf("genuine program refused: %v", err)
	}
	if Verify(pub, bytes.NewReader([]byte("another program")), sig) == nil {
		t.Error("a changed program was taken")
	}
	// The signature of one version passed off as another.
	newer := sig
	newer.Version = "2026-12-13.0900"
	if Verify(pub, bytes.NewReader(prog), newer) == nil {
		t.Error("a signature was taken for another version")
	}
	other := sig
	other.Arch = "linux-amd64"
	if Verify(pub, bytes.NewReader(prog), other) == nil {
		t.Error("a signature was taken for another arch")
	}
	pub2, _ := testKey(t)
	if Verify(pub2, bytes.NewReader(prog), sig) == nil {
		t.Error("a signature by another key was taken")
	}
	if _, err := Sign(priv, bytes.NewReader(prog), "dev", "linux-arm64"); err == nil {
		t.Error("a dev build was signed")
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"2026-12-12.1431", "2026-12-12.1430", true},
		{"2026-12-13.0000", "2026-12-12.2359", true},
		{"2026-12-12.1430", "2026-12-12.1430", false},
		{"2026-12-12.1430", "2026-12-12.1431", false},
		{"2026-12-12.1430", "dev", false},
		{"dev", "2026-12-12.1430", false},
		{"2027-01-01.0000-evil", "2026-12-12.1430", false},
		// install-dev.sh's stamps carry the seconds.
		{"2026-12-12.143005", "2026-12-12.1430", true},
		{"2026-12-12.143005", "2026-12-12.143004", true},
		{"2026-12-12.1431", "2026-12-12.143059", true},
		{"2026-12-12.14300", "2026-12-12.1429", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// installed makes a program folder as on a Pi or ~/go/bin: the program
// and, when key is given, its signature. It returns the program's file.
func installed(t *testing.T, content, version string, key ed25519.PrivateKey) string {
	prog := filepath.Join(t.TempDir(), "multiplayer")
	put(t, prog, content, version, key)
	return prog
}

// put writes a program and its signature into prog's place, as
// install-dev.sh does: each through a new file renamed into place.
func put(t *testing.T, prog, content, version string, key ed25519.PrivateKey) {
	if err := os.WriteFile(prog+".tmp", []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(prog+".tmp", prog); err != nil {
		t.Fatal(err)
	}
	if key == nil {
		return
	}
	sig, err := Sign(key, strings.NewReader(content), version, Arch())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(sig)
	if err := os.WriteFile(prog+".tmp", data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(prog+".tmp", prog+sigSuffix); err != nil {
		t.Fatal(err)
	}
}

type testPlayer struct {
	self   *Self
	quit   chan struct{}
	busy   chan bool
	slow   time.Duration // each download served takes this long
	served atomic.Int64  // downloads served whole
}

// slowWriter makes a download take a while, holding the player's slot as
// a real one over the network does.
type slowWriter struct {
	http.ResponseWriter
	tp   *testPlayer
	code int
}

func (w *slowWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }
func (w *slowWriter) Write(b []byte) (int, error) {
	time.Sleep(w.tp.slow)
	return w.ResponseWriter.Write(b)
}

// start runs an updater for prog as a player with that version would, its
// API on a test server. It is busy while busy holds true. Trying a fetched
// program out succeeds unless runs says otherwise.
func start(t *testing.T, ctx context.Context, prog, version string, pub ed25519.PublicKey, quiet bool,
	runs func(path, version string) error) (*testPlayer, string) {
	tp := &testPlayer{quit: make(chan struct{}, 1), busy: make(chan bool, 1)}
	tp.busy <- false
	busy := func() bool {
		b := <-tp.busy
		tp.busy <- b
		return b
	}
	log := slog.New(slog.DiscardHandler)
	tp.self = NewSelf(ctx, prog, version, quiet, log, busy, func() { tp.quit <- struct{}{} })
	tp.self.pub = pub
	if runs == nil {
		runs = func(string, string) error { return nil }
	}
	tp.self.tryRun = runs
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/update", func(w http.ResponseWriter, r *http.Request) {
		sw := &slowWriter{ResponseWriter: w, tp: tp, code: http.StatusOK}
		tp.self.ServeProgram(sw, r)
		if sw.code == http.StatusOK {
			tp.served.Add(1)
		}
	})
	mux.HandleFunc("GET /api/update.sig", tp.self.ServeSig)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tp.self.Start()
	return tp, strings.TrimPrefix(srv.URL, "http://")
}

func (tp *testPlayer) setBusy(b bool) {
	<-tp.busy
	tp.busy <- b
}

func fast(t *testing.T) {
	q, c, r, st, bw := quietFor, quietCheck, retryAfter, statEvery, busyWait
	quietFor, quietCheck, retryAfter, statEvery, busyWait = 200*time.Millisecond, 10*time.Millisecond, 10*time.Millisecond, 0, 20*time.Millisecond
	t.Cleanup(func() { quietFor, quietCheck, retryAfter, statEvery, busyWait = q, c, r, st, bw })
}

func offer(v string) string { return Arch() + "@" + v }

// waitFor waits until cond holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitOffer(t *testing.T, s *Self, version string) {
	t.Helper()
	waitFor(t, "the signed program "+version+" is not offered", func() bool { return s.Offer() == offer(version) })
}

// settle waits for a download to end.
func settle(t *testing.T, s *Self) {
	t.Helper()
	waitFor(t, "still fetching", func() bool { return !s.isFetching() })
}

func read(t *testing.T, path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// leftovers are downloads not cleaned up.
func leftovers(prog string) []string {
	l, _ := filepath.Glob(filepath.Join(filepath.Dir(prog), "."+filepath.Base(prog)+newPrefix+"*"))
	return l
}

const vNew, vOld = "2026-12-12.2000", "2026-12-12.1000"

// A Pi: fetched at once, installed once quiet, then it restarts.
func TestSelfUpdateQuiet(t *testing.T) {
	fast(t)
	pub, priv := testKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a, addrA := start(t, ctx, installed(t, "new program", vNew, priv), vNew, pub, true, nil)
	waitOffer(t, a.self, vNew)
	progB := installed(t, "old program", vOld, priv)
	b, addrB := start(t, ctx, progB, vOld, pub, true, nil)
	b.setBusy(true)

	// Older, same, other arch, or nothing offered: nothing to fetch.
	b.self.Heard(offer(vOld), addrA)
	b.self.Heard(offer("2026-12-12.0900"), addrA)
	b.self.Heard("linux-riscv64@"+vNew, addrA)
	b.self.Heard("", addrA)
	b.self.Heard(Arch(), addrA)
	if b.self.isFetching() {
		t.Fatal("fetching what is not newer or not for this machine")
	}

	b.self.Heard(offer(vNew), addrA)
	// Fetched while busy, but not installed.
	waitFor(t, "not fetched", func() bool {
		b.self.mu.Lock()
		defer b.self.mu.Unlock()
		return b.self.staged != nil && b.self.staged.version == vNew
	})
	// Passed on at once, before it is installed here.
	if got := b.self.Offer(); got != offer(vNew) {
		t.Errorf("a Pi waiting for quiet offers %q", got)
	}
	progC := installed(t, "old program", vOld, priv)
	c, _ := start(t, ctx, progC, vOld, pub, false, nil)
	c.self.Heard(offer(vNew), addrB)
	waitFor(t, "not fetched from the Pi waiting for quiet", func() bool { return read(t, progC) == "new program" })
	select {
	case <-b.quit:
		t.Fatal("installed while playing")
	case <-time.After(3 * quietFor):
	}
	if read(t, progB) != "old program" {
		t.Fatal("program swapped while playing")
	}

	b.setBusy(false)
	select {
	case <-b.quit:
	case <-time.After(5 * time.Second):
		t.Fatal("not installed once quiet")
	}
	if got := read(t, progB); got != "new program" {
		t.Errorf("program = %q", got)
	}
	if got := read(t, progB+oldSuffix); got != "old program" {
		t.Errorf("old program = %q", got)
	}
	if got := read(t, filepath.Join(filepath.Dir(progB), trialFile)); got != vNew+"\n" {
		t.Errorf("trial = %q", got)
	}
	if sig, err := ReadSig(progB + sigSuffix); err != nil || sig.Version != vNew {
		t.Errorf("signature = %+v, %v", sig, err)
	}
	if l := leftovers(progB); len(l) > 0 {
		t.Errorf("left lying: %v", l)
	}
}

// A desktop: installed as soon as it is fetched, also while playing, and
// nothing restarts. The new program is passed on from then on.
func TestSelfUpdateDesktop(t *testing.T) {
	fast(t)
	pub, priv := testKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a, addrA := start(t, ctx, installed(t, "new program", vNew, priv), vNew, pub, false, nil)
	waitOffer(t, a.self, vNew)
	progB := installed(t, "old program", vOld, priv)
	var tried []string
	b, _ := start(t, ctx, progB, vOld, pub, false, func(path, version string) error {
		tried = append(tried, read(t, path)+" "+version)
		return nil
	})
	waitOffer(t, b.self, vOld)
	b.setBusy(true)

	b.self.Heard(offer(vNew), addrA)
	waitFor(t, "not installed", func() bool { return b.self.Offer() == offer(vNew) })
	settle(t, b.self)
	if got := read(t, progB); got != "new program" {
		t.Errorf("program = %q", got)
	}
	if len(tried) != 1 || tried[0] != "new program "+vNew {
		t.Errorf("tried out: %q", tried)
	}
	for _, f := range []string{progB + oldSuffix, filepath.Join(filepath.Dir(progB), trialFile)} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s made on a desktop", filepath.Base(f))
		}
	}
	if l := leftovers(progB); len(l) > 0 {
		t.Errorf("left lying: %v", l)
	}
	select {
	case <-b.quit:
		t.Error("a desktop player quit for an update")
	case <-time.After(3 * quietFor):
	}
	// What is on disk counts, not what runs: not fetched again.
	b.self.Heard(offer(vNew), addrA)
	if b.self.isFetching() {
		t.Error("fetching the program it already installed")
	}
}

// A program put into the file while the player runs (install-dev.sh) is
// offered from then on; a file that does not match its signature is not.
func TestOfferFollowsDisk(t *testing.T) {
	fast(t)
	pub, priv := testKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	prog := installed(t, "old program", vOld, priv)
	a, addrA := start(t, ctx, prog, vOld, pub, false, nil)
	waitOffer(t, a.self, vOld)

	put(t, prog, "new program", vNew, priv)
	waitOffer(t, a.self, vNew)
	resp, err := http.Get("http://" + addrA + "/api/update.sig")
	if err != nil {
		t.Fatal(err)
	}
	var sig Sig
	json.NewDecoder(resp.Body).Decode(&sig)
	resp.Body.Close()
	if sig.Version != vNew {
		t.Errorf("serves the signature of %q", sig.Version)
	}

	// The program alone replaced: its signature no longer fits.
	put(t, prog, "another program", vNew, nil)
	waitFor(t, "a program that does not match its signature is offered", func() bool { return a.self.Offer() == "" })
	resp, err = http.Get("http://" + addrA + "/api/update")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("serves a program it does not offer: %s", resp.Status)
	}
}

func TestSelfUpdateRefuses(t *testing.T) {
	fast(t)
	pub, priv := testKey(t)
	_, otherKey := testKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Signed with a key that is not the built-in one: the player offering
	// it does not even pass it on.
	a, addrA := start(t, ctx, installed(t, "evil program", vNew, otherKey), vNew, pub, false, nil)
	time.Sleep(50 * time.Millisecond)
	if a.self.Offer() != "" {
		t.Error("a program with a foreign signature is passed on")
	}

	// A player that lies: genuine signature, other program, served as if
	// it had checked nothing.
	progE := installed(t, "new program", vNew, priv)
	e, addrE := start(t, ctx, progE, vNew, pub, false, nil)
	waitOffer(t, e.self, vNew)
	os.WriteFile(progE, []byte("evil program"), 0o755)
	e.self.mu.Lock()
	e.self.disk.prog, _ = os.Stat(progE)
	e.self.mu.Unlock()

	bctx, bstop := context.WithCancel(ctx)
	progB := installed(t, "old program", vOld, priv)
	b, _ := start(t, bctx, progB, vOld, pub, false, nil)
	b.self.Heard(offer(vNew), addrA)
	b.self.Heard(offer(vNew), addrE)
	waitFor(t, "not even trying the lying player", func() bool { return b.self.struck(addrE) >= 2 })
	if read(t, progB) != "old program" {
		t.Error("program swapped")
	}
	if l := leftovers(progB); len(l) > 0 {
		t.Errorf("the refused program is left lying: %v", l)
	}
	// It keeps asking, but less and less often.
	b.self.mu.Lock()
	until := time.Until(b.self.bad[addrE].until)
	b.self.mu.Unlock()
	if until < retryAfter {
		t.Errorf("asked again in %v", until)
	}
	bstop()
	settle(t, b.self)

	// A version that failed here before (xinitrc wrote it) is not fetched.
	good, addrG := start(t, ctx, installed(t, "new program", vNew, priv), vNew, pub, false, nil)
	waitOffer(t, good.self, vNew)
	progR := installed(t, "old program", vOld, priv)
	os.WriteFile(filepath.Join(filepath.Dir(progR), rejectFile), []byte(vNew+"\n"), 0o644)
	r, _ := start(t, ctx, progR, vOld, pub, false, nil)
	r.self.Heard(offer(vNew), addrG)
	settle(t, r.self)
	if read(t, progR) != "old program" {
		t.Error("a rejected version was installed")
	}
}

func (s *Self) struck(addr string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.bad[addr]; b != nil {
		return b.n
	}
	return 0
}

// A player busy with others says so at once; the one asking does not give
// up, and takes another player offering the same if there is one.
func TestSelfUpdateBusy(t *testing.T) {
	fast(t)
	pub, priv := testKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a, addrA := start(t, ctx, installed(t, "new program", vNew, priv), vNew, pub, false, nil)
	waitOffer(t, a.self, vNew)
	for range serveMax {
		a.self.serving <- struct{}{}
	}
	progB := installed(t, "old program", vOld, priv)
	b, _ := start(t, ctx, progB, vOld, pub, false, nil)
	b.self.Heard(offer(vNew), addrA)
	time.Sleep(20 * busyWait)
	if !b.self.isFetching() || read(t, progB) != "old program" {
		t.Fatal("gave up, or fetched from a busy player")
	}
	if b.self.struck(addrA) != 0 {
		t.Error("a busy player is treated as a failed one")
	}

	// Another player offers it: taken from there.
	c, addrC := start(t, ctx, installed(t, "new program", vNew, priv), vNew, pub, false, nil)
	waitOffer(t, c.self, vNew)
	b.self.Heard(offer(vNew), addrC)
	waitFor(t, "not fetched from the free player", func() bool { return read(t, progB) == "new program" })

	// Only the busy one: fetched once it is free.
	progD := installed(t, "old program", vOld, priv)
	d, _ := start(t, ctx, progD, vOld, pub, false, nil)
	d.self.Heard(offer(vNew), addrA)
	time.Sleep(10 * busyWait)
	for range serveMax {
		<-a.self.serving
	}
	waitFor(t, "not fetched once the player was free", func() bool { return read(t, progD) == "new program" })
}

// Many players hearing each other at once: the update spreads over all
// that have it, not only from the first.
func TestSelfUpdateSpreads(t *testing.T) {
	fast(t)
	pub, priv := testKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const n = 12
	var mu sync.Mutex
	var players []*testPlayer
	var addrs []string
	all := func() []Source {
		mu.Lock()
		ps, as := players, addrs
		mu.Unlock()
		var out []Source
		for i, p := range ps {
			if u := p.self.Offer(); u != "" {
				out = append(out, Source{Upd: u, Addr: as[i]})
			}
		}
		return out
	}
	for i := range n + 1 {
		content, version := "old program", vOld
		if i == 0 {
			content, version = "new program", vNew
		}
		p, addr := start(t, ctx, installed(t, content, version, priv), version, pub, false, nil)
		p.self.SetSources(all)
		p.slow = 30 * time.Millisecond
		mu.Lock()
		players, addrs = append(players, p), append(addrs, addr)
		mu.Unlock()
	}
	waitOffer(t, players[0].self, vNew)
	for _, p := range players[1:] {
		p.self.Heard(offer(vNew), addrs[0])
	}
	waitFor(t, "not everyone has it", func() bool {
		for _, p := range players {
			if p.self.Offer() != offer(vNew) {
				return false
			}
		}
		return true
	})
	others := 0
	for _, p := range players[1:] {
		others += int(p.served.Load())
	}
	if first := players[0].served.Load(); others == 0 || first+int64(others) != n {
		t.Errorf("the first served %d, the others %d of %d", first, others, n)
	}
}

// A program that does not start here is not installed, and not fetched
// again.
func TestSelfUpdateDoesNotRun(t *testing.T) {
	fast(t)
	pub, priv := testKey(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a, addrA := start(t, ctx, installed(t, "new program", vNew, priv), vNew, pub, false, nil)
	waitOffer(t, a.self, vNew)
	progB := installed(t, "old program", vOld, priv)
	runs := 0
	b, _ := start(t, ctx, progB, vOld, pub, false, func(string, string) error {
		runs++
		return errors.New("exit status 127")
	})
	b.self.Heard(offer(vNew), addrA)
	settle(t, b.self)
	b.self.Heard(offer(vNew), addrA)
	settle(t, b.self)
	if runs != 1 {
		t.Errorf("tried %d times", runs)
	}
	if read(t, progB) != "old program" {
		t.Error("a program that does not run was installed")
	}
	if l := leftovers(progB); len(l) > 0 {
		t.Errorf("left lying: %v", l)
	}
}

// The real try: a program that prints its version.
func TestRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the program here is a shell script")
	}
	dir := t.TempDir()
	prog := filepath.Join(dir, "multiplayer")
	os.WriteFile(prog, []byte("#!/bin/sh\necho "+vNew+"\n"), 0o755)
	s := NewSelf(context.Background(), prog, vOld, false, slog.New(slog.DiscardHandler), nil, nil)
	if err := s.run(prog, vNew); errors.Is(err, os.ErrPermission) {
		// AppArmor on the development machine: nothing runs from /tmp.
		t.Skip("programs may not run from the temporary folder here:", err)
	} else if err != nil {
		t.Errorf("a program saying its version: %v", err)
	}
	if err := s.run(prog, "2026-12-12.2100"); err == nil {
		t.Error("a program saying another version was taken")
	}
	os.WriteFile(prog, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	if err := s.run(prog, vNew); err == nil {
		t.Error("a program that fails was taken")
	}
}
