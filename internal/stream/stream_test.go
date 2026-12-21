package stream

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"sync/atomic"
	"testing"
	"time"
)

// share is a file on a source that can be made to fail, and counts how often
// it was opened and closed.
type share struct {
	data          []byte
	fail          atomic.Int32 // reads that fail before they work again
	opens, closes atomic.Int32
}

func (s *share) open() (io.ReadSeekCloser, error) {
	s.opens.Add(1)
	return &shareFile{Reader: bytes.NewReader(s.data), s: s}, nil
}

type shareFile struct {
	*bytes.Reader
	s *share
}

func (f *shareFile) Read(p []byte) (int, error) {
	if f.s.fail.Load() > 0 {
		f.s.fail.Add(-1)
		return 0, errors.New("share not answering")
	}
	return f.Reader.Read(p)
}

func (f *shareFile) Close() error { f.s.closes.Add(1); return nil }

func randomData(n int) []byte {
	b := make([]byte, n)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// fast makes a failing source give up and retry in milliseconds.
func fast(t *testing.T) {
	r, g := retryAfter, giveUpAfter
	retryAfter, giveUpAfter = 5*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { retryAfter, giveUpAfter = r, g })
}

// What a decoder reads is the file, wherever it jumps - and the stream never
// holds much more of it than it reads ahead.
func TestStreamReadsTheFileAndHoldsLittle(t *testing.T) {
	sh := &share{data: randomData(5*blockSize + 1234)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.mu.Lock()
	s.ahead = 1
	s.mu.Unlock()

	r := rand.New(rand.NewPCG(3, 4))
	buf := make([]byte, 70000)
	for range 200 {
		at := r.Int64N(int64(len(sh.data)))
		if _, err := s.Seek(at, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		n, err := io.ReadFull(s, buf[:r.IntN(len(buf))+1])
		if err != nil && err != io.ErrUnexpectedEOF {
			t.Fatal(err)
		}
		if !bytes.Equal(buf[:n], sh.data[at:at+int64(n)]) {
			t.Fatalf("read at %d differs from the file", at)
		}
		s.mu.Lock()
		held := len(s.blocks)
		s.mu.Unlock()
		if held > 1+keepBehind+1+keepSpare+1 {
			t.Fatalf("holds %d blocks", held)
		}
	}
	// And to the end, where it says so.
	s.Seek(-10, io.SeekEnd)
	if b, err := io.ReadAll(s); err != nil || !bytes.Equal(b, sh.data[len(sh.data)-10:]) {
		t.Fatalf("tail: %v", err)
	}
}

// A source that stops answering for a moment costs nothing but the moment:
// the stream opens the file again and carries on.
func TestStreamRidesOutAFailingSource(t *testing.T) {
	fast(t)
	sh := &share{data: randomData(3 * blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sh.fail.Store(5)
	b, err := io.ReadAll(s)
	if err != nil || !bytes.Equal(b, sh.data) {
		t.Fatalf("read %d bytes, %v", len(b), err)
	}
	if sh.opens.Load() < 2 {
		t.Fatal("the file was not opened again after it failed")
	}
}

// A source that is gone ends the song, rather than leaving the reader - and
// with it the engine - waiting forever.
func TestStreamGivesUpOnADeadSource(t *testing.T) {
	fast(t)
	sh := &share{data: randomData(3 * blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sh.fail.Store(1 << 30)
	started := time.Now()
	if _, err := io.ReadAll(s); err == nil {
		t.Fatal("read a dead source without an error")
	}
	if waited := time.Since(started); waited > time.Second {
		t.Fatalf("gave up after %v", waited)
	}
}

func TestStreamClosesTheFile(t *testing.T) {
	sh := &share{data: randomData(blockSize)}
	s, err := Open(sh.open)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s.Close()
	if _, err := s.Read(make([]byte, 10)); err == nil {
		t.Fatal("read after close")
	}
	deadline := time.Now().Add(time.Second)
	for sh.closes.Load() != sh.opens.Load() {
		if time.Now().After(deadline) {
			t.Fatalf("opened %d times, closed %d", sh.opens.Load(), sh.closes.Load())
		}
		time.Sleep(time.Millisecond)
	}
}
