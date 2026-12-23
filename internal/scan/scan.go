// Package scan walks a source in the background and records every playable
// file in the database.
package scan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dhowden/tag"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/source"
)

// Progress is what a running scan reports.
type Progress struct {
	SourceID int64
	Running  bool
	Tracks   int // songs found so far, or in total once done
	Folder   string
	Skipped  map[string]int
	Err      error
}

// Scanner runs at most one scan per source. Starting one while another runs
// for the same source cancels the old one first.
type Scanner struct {
	db  *db.DB
	log *slog.Logger
	// OnProgress is called from the scanning goroutine, at most a few times
	// a second and once at the end. It must not block.
	OnProgress func(Progress)

	mu      sync.Mutex
	running map[int64]*run
	// readers holds a place for every file whose tags are being read, across
	// all scans at once: two sources scanned side by side share the
	// tagReaders between them rather than doubling the load on a Pi.
	readers chan struct{}
}

type run struct {
	cancel context.CancelFunc
	done   chan struct{}
	again  bool // Again was asked while it ran: one more when it ends
}

func New(d *db.DB, log *slog.Logger) *Scanner {
	return &Scanner{db: d, log: log, running: map[int64]*run{}, readers: make(chan struct{}, tagReaders)}
}

// Start scans a source in the background. A scan of it that runs is
// stopped first, which may take a moment (Stop).
func (s *Scanner) Start(ctx context.Context, src db.Source) {
	ctx, cancel := context.WithCancel(ctx)
	r := &run{cancel: cancel, done: make(chan struct{})}
	for {
		s.mu.Lock()
		if s.running[src.ID] == nil {
			s.running[src.ID] = r
			s.mu.Unlock()
			break
		}
		s.mu.Unlock()
		s.Stop(src.ID) // and look again: another Start may have been waiting too
	}

	go func() {
		defer close(r.done)
		defer cancel()
		// The own library's version holds still until the scan ends
		// (db.Scanning), cancelled or not.
		defer s.db.Scanning(src.ID)()
		for {
			s.scan(ctx, src)
			s.mu.Lock()
			if s.running[src.ID] != r {
				s.mu.Unlock()
				return
			}
			if !r.again || ctx.Err() != nil {
				delete(s.running, src.ID)
				s.mu.Unlock()
				return
			}
			r.again = false
			s.mu.Unlock()
		}
	}()
}

// Again scans a source once more, but lets a scan that runs finish first
// and then runs one more, however often it is asked meanwhile. For another
// player's library: it says it changed every few seconds while it scans
// its own share, and with Start every beacon cancelled the copy and began
// it anew - a large library was never copied to the end (14.12.2026, a
// player scanning 17 000 songs off SMB). The one more fetches what changed
// meanwhile; unchanged it ends at once on the ETag.
func (s *Scanner) Again(ctx context.Context, src db.Source) {
	s.mu.Lock()
	if r := s.running[src.ID]; r != nil {
		r.again = true
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.Start(ctx, src)
}

// Stop cancels a running scan of the source and waits for it to finish. It
// ends with the files whose tags are being read: usually at once, but a
// share that does not answer takes its time. Not for the interface's
// goroutine.
func (s *Scanner) Stop(id int64) {
	s.mu.Lock()
	r := s.running[id]
	s.mu.Unlock()
	if r != nil {
		r.cancel()
		<-r.done
	}
}

// Running says whether a source is being scanned.
func (s *Scanner) Running(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[id] != nil
}

type walker struct {
	s       *Scanner
	ctx     context.Context
	fs      source.FS
	src     db.Source
	gen     int64
	tracks  int
	skipped map[string]int
	last    time.Time
}

// maxDepth guards against a symlink that loops back up the tree.
const maxDepth = 40

func (s *Scanner) scan(ctx context.Context, src db.Source) {
	started := time.Now()
	w := &walker{s: s, ctx: ctx, src: src, gen: started.UnixNano(), skipped: map[string]int{}}
	w.report(true, "")

	err := w.run()
	switch {
	case errors.Is(err, errUnchanged):
		// Another player's library, as it was copied last time.
		err, w.tracks = nil, src.Tracks
	case err == nil:
		w.tracks, err = s.db.Sweep(src.ID, w.gen)
	}
	if ctx.Err() != nil && err != nil {
		// Cancelled: a newer scan or the removal of the source took over.
		// Neither wants this one's result recorded.
		s.log.Info("scan cancelled", "source", src.URL)
		return
	}
	if dbErr := s.db.ScanFinished(src.ID, w.tracks, w.skipped, err); dbErr != nil {
		s.log.Warn("cannot record scan result", "source", src.URL, "error", dbErr)
	}
	if err != nil {
		s.log.Warn("scan failed", "source", src.URL, "error", err)
	} else {
		s.log.Info("scan finished", "source", src.URL, "tracks", w.tracks, "skipped", w.skipped, "took", time.Since(started).Round(time.Millisecond))
	}
	if s.OnProgress != nil {
		s.OnProgress(Progress{SourceID: src.ID, Tracks: w.tracks, Skipped: w.skipped, Err: err})
	}
}

func (w *walker) run() error {
	if source.IsPeer(w.src.URL) {
		return w.peer()
	}
	if source.IsStream(w.src.URL) {
		return w.station()
	}
	loc, err := source.Parse(w.src.URL)
	if err != nil {
		return err
	}
	fs, err := source.Open(loc, source.Credentials{User: w.src.User, Password: w.src.Password})
	if err != nil {
		return err
	}
	defer fs.Close()
	w.fs = fs
	return w.folder(0, "", loc.Name(), 0)
}

// StationAlbum is what a radio station's song has for its album: the line
// under it in the lists, and a search for "radio" finds every station.
const StationAlbum = "Internet radio"

// station records an internet radio station: a top folder with its name and
// one song in it, the stream. Nothing goes over the network - a station is
// asked for its stream when it is played, not on every start.
func (w *walker) station() error {
	name := strings.TrimSpace(w.src.Name)
	if name == "" {
		name = w.src.URL
	}
	b, err := w.s.db.BeginFolder(w.src.ID, 0, "", name, w.gen)
	if err != nil {
		return err
	}
	t := db.Track{Path: w.src.URL, Filename: name, Title: name, Album: StationAlbum}
	if err := b.Put(t); err != nil {
		b.Rollback()
		return err
	}
	w.tracks = 1
	return b.Commit()
}

func (w *walker) report(running bool, folder string) {
	if w.s.OnProgress == nil {
		return
	}
	if running && folder != "" && time.Since(w.last) < 250*time.Millisecond {
		return
	}
	w.last = time.Now()
	skipped := make(map[string]int, len(w.skipped))
	for k, v := range w.skipped {
		skipped[k] = v
	}
	w.s.OnProgress(Progress{SourceID: w.src.ID, Running: running, Tracks: w.tracks, Folder: folder, Skipped: skipped})
}

// folder records one directory and descends into the ones below it. A folder
// that cannot be listed fails the whole scan rather than being skipped: a
// share that dropped out halfway would otherwise have the sweep delete
// everything that was not reached. The exceptions are a folder below the top
// whose name the source refuses (source.ErrBadName) or that this account may
// not read: that is about this one folder, not the share, and it would fail
// every scan the same way.
func (w *walker) folder(parent int64, dir, name string, depth int) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if depth > maxDepth {
		w.s.log.Warn("folder too deep, skipped", "source", w.src.URL, "path", dir)
		return nil
	}
	entries, err := w.fs.ReadDir(dir)
	if depth > 0 && (errors.Is(err, source.ErrBadName) || errors.Is(err, os.ErrPermission)) {
		w.s.log.Warn("folder not readable, skipped", "source", w.src.URL, "path", dir, "error", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}

	b, err := w.s.db.BeginFolder(w.src.ID, parent, dir, name, w.gen)
	if err != nil {
		return err
	}
	if err := w.files(b, dir, entries); err != nil {
		b.Rollback()
		return err
	}
	if err := b.Commit(); err != nil {
		return err
	}
	w.report(true, dir)

	for _, e := range entries {
		if !e.Dir || strings.HasPrefix(e.Name, ".") {
			continue
		}
		if err := w.folder(b.ID, path.Join(dir, e.Name), e.Name, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) files(b *db.FolderBatch, dir string, entries []source.Entry) error {
	known, err := b.Known()
	if err != nil {
		return err
	}
	var todo []db.Track
	for _, e := range entries {
		if e.Dir || strings.HasPrefix(e.Name, ".") {
			continue
		}
		if !audio.Supported(e.Name) {
			if audio.Unplayable(e.Name) {
				w.skipped[audio.Ext(e.Name)]++
			}
			continue
		}
		p := path.Join(dir, e.Name)
		if k, ok := known[p]; ok && k.Size == e.Size && k.MTime == e.ModTime.Unix() {
			if err := b.Touch(k.ID); err != nil {
				return err
			}
			w.tracks++
			continue
		}
		todo = append(todo, db.Track{Path: p, Filename: e.Name, Size: e.Size, MTime: e.ModTime.Unix()})
	}
	w.readAllTags(todo, dir)
	if err := w.ctx.Err(); err != nil {
		return err // most of them were not read
	}
	w.tracks += len(todo)
	for _, t := range todo {
		if err := b.Put(t); err != nil {
			return err
		}
	}
	return nil
}

// tagReaders is how many files have their tags read at once, by all scans
// together (Scanner.readers). Reading tags is a handful of small reads at the
// start and end of a file; over SMB nearly all of that is waiting for round
// trips, so several in flight make a first scan many times faster. Measured
// against a share of 70 000 songs, 4 readers were 4 times as fast as one,
// 16 nearly 10 times - but on a Pi 3 16 stalled the search, and even 4 made
// the music falter now and then. Playing and searching come first; 2 still
// halve a first scan, and it may take longer.
const tagReaders = 2

// readAllTags fills in the tags of all tracks, several files at a time. Only
// the reading is concurrent; the database batch is written in order after.
//
// Progress is reported while it runs: a flat folder of thousands of songs
// takes minutes on a Pi, and a count that stands still that long looks hung.
// The reports come from this goroutine, between hand-outs, so report and
// its throttle stay single-threaded; the readers only bump a counter.
func (w *walker) readAllTags(ts []db.Track, dir string) {
	next := make(chan int)
	var (
		wg   sync.WaitGroup
		read atomic.Int64
	)
	for range min(tagReaders, len(ts)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				w.s.readers <- struct{}{}
				w.readTags(&ts[i])
				<-w.s.readers
				read.Add(1)
			}
		}()
	}
	base := w.tracks
	for i := range ts {
		if w.ctx.Err() != nil {
			break // a flat folder of thousands would keep Stop waiting
		}
		next <- i
		w.tracks = base + int(read.Load())
		w.report(true, dir)
	}
	close(next)
	wg.Wait()
	w.tracks = base
}

// unread is the time stored for a song whose file could not be read for its
// tags: no file has it, so the next scan takes the file for changed and
// reads it again.
const unread = -1

// readTags fills in artist, title, album and track number where the file has
// them. A file without tags, or with broken ones, is still a song.
//
// So is one the source did not deliver - a share that dropped out for a
// moment - but that says nothing about its tags. Stored with its real time
// it counted as unchanged from then on, and stayed without a title for good.
func (w *walker) readTags(t *db.Track) {
	f, err := w.fs.Open(t.Path)
	if err != nil {
		// A file this account may not read fails every time; trying it
		// again would make every scan a change to the library.
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, source.ErrBadName) {
			t.MTime = unread
		}
		return
	}
	defer f.Close()
	r := &watchedReader{ReadSeeker: f}
	ReadTags(r, t)
	if r.failed {
		t.MTime = unread
	}
}

// watchedReader notes whether reading failed for another reason than the
// file's end: the tag readers do not tell that from a file without tags.
type watchedReader struct {
	io.ReadSeeker
	failed bool
}

func (r *watchedReader) Read(p []byte) (int, error) {
	n, err := r.ReadSeeker.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		r.failed = true
	}
	return n, err
}

// ReadTags reads the tags of one file into t. It is also how a file opened
// from outside the library gets its name on screen. t.Path says which reader:
// FFmpeg for the formats whose tags dhowden/tag does not know.
func ReadTags(r io.ReadSeeker, t *db.Track) {
	r = newTagWindow(r)
	if audio.TagsByFFmpeg(t.Path) {
		m, ok := audio.ReadTags(r)
		if !ok {
			return
		}
		t.Artist = clean(m.Artist)
		if t.Artist == "" {
			t.Artist = clean(m.AlbumArtist)
		}
		t.Title = clean(m.Title)
		t.Album = clean(m.Album)
		t.TrackNo = m.Track
		return
	}
	m, err := tag.ReadFrom(r)
	if err != nil {
		return
	}
	t.Artist = clean(m.Artist())
	if t.Artist == "" {
		t.Artist = clean(m.AlbumArtist())
	}
	t.Title = clean(m.Title())
	t.Album = clean(m.Album())
	t.TrackNo, _ = m.Track()
}

// clean drops the NUL padding and whitespace some taggers leave behind.
func clean(s string) string {
	return strings.TrimSpace(strings.Trim(s, "\x00"))
}
