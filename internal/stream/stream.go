// Package stream reads a file from its source as it is used, a stretch
// ahead: how a song is played from a share without holding all of it in
// memory, and without a dropout when the share stops answering for a while.
package stream

import (
	"errors"
	"io"
	"sync"
	"time"
)

// Opener opens a file for reading, from its start. Every call gives a reader
// of its own: playing a song and measuring its silence read it at different
// places at once.
type Opener func() (io.ReadSeekCloser, error)

// A song is read from its source as it plays, through a stream that keeps
// the next stretch of the file in memory - about 30 seconds of music, so a
// share that stops answering for a while (a server whose disks have gone to
// sleep take ten seconds to spin up) goes unheard. Once it answers again the
// stream catches up at network speed, a hundred times faster than a song
// uses it up.
//
// The file is fetched in blocks, by one goroutine per stream. Beside the
// blocks ahead of the reader it keeps a few behind it, and a few more
// anywhere else: decoders look at the end of a file when they open it, and
// jump back and forth near where they read.
const (
	blockSize  = 256 << 10
	keepBehind = 2 // blocks kept behind the reader
	keepSpare  = 4 // blocks kept elsewhere, the least recently used going first
	// aheadTime is how much music is read ahead, as far as the song's length
	// tells its bytes per second. Until then, and at least, minAhead; never
	// more than maxAhead, for a hi-res file with a huge bit rate.
	aheadTime = 30 * time.Second
	minAhead  = 1 << 20
	maxAhead  = 32 << 20
)

// How a stream deals with a source that fails. A block is tried again after
// retryAfter, the file opened anew in case the connection behind it is gone.
// A reader that waits for a block gives up after giveUpAfter: the song ends
// there, and the player goes on with the next one, rather than hanging.
// Variables, so the tests need not wait that long.
var (
	retryAfter  = time.Second
	giveUpAfter = 10 * time.Second
	// AudioPatience is how long a read waits once the song is being heard
	// (SetPatience): the engine reads under its lock, on the audio
	// goroutine, and every moment it waits the whole output is silent - a
	// virtual player's other speakers stuttered with it. Long enough for a
	// block of a local file the decoder jumped to.
	AudioPatience = 500 * time.Millisecond
)

// When a stream is starving: the source delivers more slowly than the song
// is played, and what is read ahead will run out. starveBelow is how much
// music must be left ahead before that counts, starveWindow how long the
// stretch ahead must have been shrinking. At the start of a song it grows,
// so a slow start is no alarm; a phone leaving the house lets it shrink
// over many seconds, and the player has those seconds to go back to another
// song before anything is heard missing (see Starving).
var (
	starveBelow  = 10 * time.Second
	starveWindow = 5 * time.Second
	// waitAlarm is how long the reader must wait for a block before that
	// alone counts as starving: a local file the decoder jumped in answers
	// within milliseconds.
	waitAlarm = 500 * time.Millisecond
	// Right after a jump (opening, or a seek to a place not in memory)
	// nothing lies ahead, and the first block comes over the network: a
	// PC joining a virtual player mid-song asked the owning phone, busy
	// serving five others over the WLAN, and waited over 0.5 s - starving
	// by waitAlarm, while the source was fine (14.12.2026). For settleAfter
	// from a jump only a wait over waitAlarmJump counts.
	settleAfter   = 5 * time.Second
	waitAlarmJump = 3 * time.Second
)

var errClosed = errors.New("stream closed")

type Stream struct {
	open Opener
	size int64
	// retryAfter and giveUpAfter, as they were when the stream was opened.
	retry, giveUp time.Duration

	mu     sync.Mutex
	cond   *sync.Cond
	blocks map[int64]*block
	tick   int64 // for the least recently used spare block
	pos    int64 // the reader's position
	cur    int64 // the block the reader is in
	want   int64 // the block the reader waits for, -1 for none
	ahead  int64 // blocks to keep ahead of cur
	err    error // the last failure fetching want
	closed bool
	done   chan struct{}

	// patience is how long a read waits for a block; 0 is giveUp.
	patience time.Duration
	// failed is set once a read gave up: the song ends there.
	failed bool
	// bps is the song's bytes per second, from ReadAhead; 0 unknown.
	bps float64
	// waitSince is when the reader began to wait for want.
	waitSince time.Time
	// hist is what lay ahead at the last calls of Starving.
	hist []sample
	// jumped is when the reader last landed where nothing was read yet.
	jumped time.Time

	// Only the fetching goroutine touches these.
	f    io.ReadSeekCloser
	fpos int64
}

type sample struct {
	at    time.Time
	ahead time.Duration
}

type block struct {
	data []byte
	used int64
}

// Open opens a song's file and starts reading ahead from its start.
func Open(open Opener) (*Stream, error) {
	f, err := open()
	if err != nil {
		return nil, err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	s := &Stream{open: open, size: size, retry: retryAfter, giveUp: giveUpAfter, f: f, blocks: map[int64]*block{},
		want: -1, ahead: minAhead / blockSize, done: make(chan struct{}), jumped: time.Now()}
	s.cond = sync.NewCond(&s.mu)
	go s.fetch()
	return s, nil
}

// ReadAhead sizes the stretch read ahead to aheadTime of a song that lasts
// length.
func (s *Stream) ReadAhead(length time.Duration) {
	bytes := int64(minAhead)
	if length > 0 {
		bytes = int64(float64(s.size) * aheadTime.Seconds() / length.Seconds())
	}
	bytes = min(max(bytes, minAhead), maxAhead)
	s.mu.Lock()
	if length > 0 {
		s.bps = float64(s.size) / length.Seconds()
	}
	s.ahead = (bytes + blockSize - 1) / blockSize
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *Stream) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var deadline *time.Timer
	defer func() {
		if deadline != nil {
			deadline.Stop()
		}
	}()
	gaveUp := false
	for {
		switch {
		case s.closed:
			return 0, errClosed
		case s.pos >= s.size:
			return 0, io.EOF
		}
		b := s.pos / blockSize
		if b != s.cur {
			s.cur = b
			s.cond.Broadcast() // there is more to read ahead now
		}
		if blk, ok := s.blocks[b]; ok {
			s.tick++
			blk.used = s.tick
			n := copy(p, blk.data[s.pos-b*blockSize:])
			s.pos += int64(n)
			return n, nil
		}
		if gaveUp {
			s.want = -1
			s.failed = true
			err := s.err
			if err == nil {
				err = errors.New("source not answering")
			}
			return 0, err
		}
		if s.want != b {
			s.want, s.err = b, nil
			s.waitSince = time.Now()
			s.cond.Broadcast()
		}
		if deadline == nil {
			wait := s.giveUp
			if s.patience > 0 {
				wait = s.patience
			}
			deadline = time.AfterFunc(wait, func() {
				s.mu.Lock()
				gaveUp = true
				s.cond.Broadcast()
				s.mu.Unlock()
			})
		}
		s.cond.Wait()
	}
}

func (s *Stream) Seek(off int64, whence int) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch whence {
	case io.SeekCurrent:
		off += s.pos
	case io.SeekEnd:
		off += s.size
	}
	if off < 0 {
		return 0, errors.New("seek before the start")
	}
	if _, ok := s.blocks[off/blockSize]; !ok && off < s.size {
		s.jumped = time.Now()
	}
	s.pos = off
	return off, nil
}

// SetPatience makes reads wait at most d for a block that is not there
// yet, instead of giveUpAfter. The engine sets AudioPatience for a song it
// plays (see there).
func (s *Stream) SetPatience(d time.Duration) {
	s.mu.Lock()
	s.patience = d
	s.mu.Unlock()
}

// Failed says whether a read gave up on the source: the song stopped
// short because the source did not deliver, not because it was over.
func (s *Stream) Failed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}

// Starving says whether the source has stopped keeping up: less than
// starveBelow of music lies read ahead and that stretch has been shrinking
// for starveWindow, or the reader has waited over waitAlarm for a block, or
// a read gave up already. It is meant to be asked every second or so, by
// someone who can switch to another song while there is music left (the
// player, a virtual player's member): each call is a measurement. A song
// whose rest is all in memory is never starving.
func (s *Stream) Starving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if s.failed {
		return true
	}
	bytes, all := s.aheadLocked()
	if all || s.bps <= 0 {
		return false
	}
	now := time.Now()
	alarm := waitAlarm
	if now.Sub(s.jumped) < settleAfter {
		alarm = waitAlarmJump
	}
	if s.want >= 0 && now.Sub(s.waitSince) > alarm {
		return true
	}
	ahead := time.Duration(float64(bytes) / s.bps * float64(time.Second))
	// Keep the samples of the last two windows, and the youngest one
	// older than that: the one to compare with.
	s.hist = append(s.hist, sample{now, ahead})
	old := -1
	for i, h := range s.hist {
		if now.Sub(h.at) >= starveWindow {
			old = i
		}
	}
	if old > 0 {
		s.hist = s.hist[old:]
		old = 0
	}
	if ahead >= starveBelow || old < 0 {
		return false
	}
	return ahead < s.hist[old].ahead
}

// aheadLocked is how many bytes from the reader on are in memory without a
// gap, and whether that reaches the end of the file. Under lock.
func (s *Stream) aheadLocked() (int64, bool) {
	end := s.pos
	for b := s.pos / blockSize; end < s.size; b++ {
		if _, ok := s.blocks[b]; !ok {
			break
		}
		end = min(s.size, (b+1)*blockSize)
	}
	return end - s.pos, end >= s.size
}

// Close stops reading ahead and lets go of the file. It may be called more
// than once.
func (s *Stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.done)
		s.cond.Broadcast()
	}
	return nil
}

// next is the block to fetch: the one the reader waits for, else the first
// one missing ahead of it. -1 when there is nothing to do. Under lock.
func (s *Stream) next() int64 {
	last := (s.size - 1) / blockSize
	if s.want >= 0 && s.want <= last && s.blocks[s.want] == nil {
		return s.want
	}
	for b := s.cur; b <= min(last, s.cur+s.ahead); b++ {
		if s.blocks[b] == nil {
			return b
		}
	}
	return -1
}

// fetch is the goroutine that reads the file, one block at a time.
func (s *Stream) fetch() {
	defer func() {
		if s.f != nil {
			s.f.Close()
		}
	}()
	for {
		s.mu.Lock()
		b := s.next()
		for !s.closed && b < 0 {
			s.cond.Wait()
			b = s.next()
		}
		if s.closed {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()

		data, err := s.readBlock(b)

		s.mu.Lock()
		if err != nil {
			if s.want == b {
				s.err = err
			}
			s.mu.Unlock()
			select {
			case <-s.done:
				return
			case <-time.After(s.retry):
			}
			continue
		}
		s.tick++
		s.blocks[b] = &block{data: data, used: s.tick}
		if s.want == b {
			s.want = -1
		}
		s.evict()
		s.cond.Broadcast()
		s.mu.Unlock()
	}
}

// readBlock reads one block from the file, opening it again if the last read
// failed: the connection behind it may be gone, and a new one is the way
// back.
func (s *Stream) readBlock(b int64) ([]byte, error) {
	if s.f == nil {
		f, err := s.open()
		if err != nil {
			return nil, err
		}
		s.f, s.fpos = f, 0
	}
	off := b * blockSize
	data := make([]byte, min(blockSize, s.size-off))
	if s.fpos != off {
		if _, err := s.f.Seek(off, io.SeekStart); err != nil {
			s.drop()
			return nil, err
		}
	}
	n, err := io.ReadFull(s.f, data)
	s.fpos = off + int64(n)
	if err != nil {
		s.drop()
		return nil, err
	}
	return data, nil
}

func (s *Stream) drop() {
	s.f.Close()
	s.f = nil
}

// evict keeps the blocks around the reader and a few spare ones, and lets go
// of the rest. Under lock.
func (s *Stream) evict() {
	var spare []int64
	for b := range s.blocks {
		if b < s.cur-keepBehind || b > s.cur+s.ahead {
			spare = append(spare, b)
		}
	}
	for len(spare) > keepSpare {
		oldest := 0
		for i, b := range spare {
			if s.blocks[b].used < s.blocks[spare[oldest]].used {
				oldest = i
			}
		}
		delete(s.blocks, spare[oldest])
		spare = append(spare[:oldest], spare[oldest+1:]...)
	}
}
