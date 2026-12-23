package player

import (
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// slowFS is memFS that counts what is opened and closed, and holds back the
// opening of one song until its gate is closed.
type slowFS struct {
	memFS
	slow          string
	gate          chan struct{}
	opens, closes atomic.Int64
	waiting       atomic.Int64 // opens held at the gate now
}

type countedFile struct {
	io.ReadSeekCloser
	fs *slowFS
}

func (f countedFile) Close() error { f.fs.closes.Add(1); return f.ReadSeekCloser.Close() }

func (f *slowFS) Open(name string) (io.ReadSeekCloser, error) {
	if f.gate != nil && name == f.slow {
		f.waiting.Add(1)
		<-f.gate
		f.waiting.Add(-1)
	}
	r, err := f.memFS.Open(name)
	if err != nil {
		return nil, err
	}
	f.opens.Add(1)
	return countedFile{r, f}, nil
}

// A song that finished loading after another was asked for is closed: its
// stream would otherwise keep the file and what it read ahead for good.
func TestSkippedSongsAreClosed(t *testing.T) {
	r := newFallbackRig(t)
	fs := &slowFS{memFS: r.fs[r.homeS].(memFS)}
	r.fs[r.homeS], r.fs[r.guestS] = fs, fs
	r.Append([]int64{r.home[0], r.guest[0], r.home[1], r.guest[1]})
	for i := range 40 {
		r.JumpTo(i % 4)
	}
	r.JumpTo(0)
	r.playing(r.home[0])
	waitFor(t, "the skipped songs to be closed", func() bool {
		r.play(100 * time.Millisecond) // what fades out is closed once silent
		return fs.opens.Load() > 2 && fs.opens.Load()-fs.closes.Load() <= 2
	})
}
