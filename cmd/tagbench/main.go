// Command tagbench measures how the scanner's tag reading scales with the
// number of parallel readers, against a real source:
//
//	tagbench -url smb://nas/music -n 400 -levels 1,4,8,16,32,64
//
// It lists the source once, then gives every level its own disjoint random
// sample of n songs. Disjoint, because a server that has just read a file
// serves it again from memory, and a level measured second would look faster
// for no reason of its own. Each level opens a fresh connection and reads
// tags exactly as the scanner does (source.Open + scan.ReadTags).
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/scan"
	"multiplayer/internal/source"
)

func main() {
	var (
		url    = flag.String("url", "", "source URL, e.g. smb://nas/music")
		user   = flag.String("user", "", "share user (empty: guest)")
		pass   = flag.String("pass", "", "share password")
		n      = flag.Int("n", 400, "songs per level")
		levels = flag.String("levels", "1,4,8,16,32,64", "reader counts to measure")
		seed   = flag.Uint64("seed", 1, "sample seed, the same one picks the same songs")
	)
	flag.Parse()
	if *url == "" {
		fmt.Fprintln(os.Stderr, "usage: tagbench -url smb://host/share [-n 400] [-levels 1,4,8,16]")
		os.Exit(2)
	}
	var counts []int
	for _, s := range strings.Split(*levels, ",") {
		c, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || c < 1 {
			fail("bad level %q", s)
		}
		counts = append(counts, c)
	}

	loc, err := source.Parse(*url)
	if err != nil {
		fail("%v", err)
	}
	cred := source.Credentials{User: *user, Password: *pass}

	start := time.Now()
	songs := list(loc, cred)
	fmt.Printf("%d songs listed in %s\n", len(songs), time.Since(start).Round(time.Millisecond))
	if need := *n * len(counts); len(songs) < need {
		fail("need %d songs for disjoint samples, the source has %d - lower -n", need, len(songs))
	}
	rand.New(rand.NewPCG(*seed, *seed)).Shuffle(len(songs), func(i, j int) { songs[i], songs[j] = songs[j], songs[i] })

	fmt.Printf("\n%8s %10s %10s %8s %10s\n", "readers", "time", "songs/s", "speedup", "peak heap")
	var base float64
	for i, c := range counts {
		sample := songs[i**n : (i+1)**n]
		took, heap := measure(loc, cred, sample, c)
		rate := float64(len(sample)) / took.Seconds()
		if base == 0 {
			base = rate
		}
		fmt.Printf("%8d %10s %10.1f %7.1fx %8.1f MB\n", c, took.Round(time.Millisecond), rate, rate/base, float64(heap)/(1<<20))
	}
}

// list walks the whole source, one goroutine per folder level fan-out
// bounded by a semaphore, and returns the paths of all playable songs.
func list(loc source.Location, cred source.Credentials) []string {
	fs, err := source.Open(loc, cred)
	if err != nil {
		fail("%v", err)
	}
	defer fs.Close()

	var (
		mu    sync.Mutex
		songs []string
		wg    sync.WaitGroup
		sem   = make(chan struct{}, 16)
	)
	var walk func(dir string)
	walk = func(dir string) {
		defer wg.Done()
		sem <- struct{}{}
		entries, err := fs.ReadDir(dir)
		<-sem
		if err != nil {
			fmt.Fprintf(os.Stderr, "skipped %s: %v\n", dir, err)
			return
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name, ".") {
				continue
			}
			p := path.Join(dir, e.Name)
			switch {
			case e.Dir:
				wg.Add(1)
				go walk(p)
			case audio.Supported(e.Name):
				mu.Lock()
				songs = append(songs, p)
				mu.Unlock()
			}
		}
	}
	wg.Add(1)
	walk("")
	wg.Wait()
	return songs
}

// measure reads the tags of all songs with c readers on a fresh connection
// and reports the time taken and the highest heap use seen meanwhile.
func measure(loc source.Location, cred source.Credentials, songs []string, c int) (time.Duration, uint64) {
	fs, err := source.Open(loc, cred)
	if err != nil {
		fail("%v", err)
	}
	defer fs.Close()
	runtime.GC()

	var peak atomic.Uint64
	done := make(chan struct{})
	go func() {
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peak.Load() {
				peak.Store(m.HeapInuse)
			}
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()

	next := make(chan string)
	var wg sync.WaitGroup
	start := time.Now()
	for range c {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range next {
				f, err := fs.Open(p)
				if err != nil {
					continue
				}
				t := db.Track{Path: p}
				scan.ReadTags(f, &t)
				f.Close()
			}
		}()
	}
	for _, p := range songs {
		next <- p
	}
	close(next)
	wg.Wait()
	took := time.Since(start)
	close(done)
	return took, peak.Load()
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "tagbench: "+format+"\n", args...)
	os.Exit(1)
}
