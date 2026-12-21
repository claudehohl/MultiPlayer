package audio

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

// cutOff reads a file up to a point and then fails, like a phone that
// left the WLAN.
type cutOff struct {
	*bytes.Reader
	at int64
}

func (c cutOff) Read(p []byte) (int, error) {
	pos, _ := c.Seek(0, io.SeekCurrent)
	if pos >= c.at {
		return 0, errors.New("gone")
	}
	if left := c.at - pos; int64(len(p)) > left {
		p = p[:left]
	}
	return c.Reader.Read(p)
}

func (cutOff) Close() error { return nil }

// A song whose source fails while it plays stops as Starved, after a short
// wait at most, and the next song does not take over by itself: the player
// decides where to go back to.
func TestStarvedSongStopsQuickly(t *testing.T) {
	data := wavOf([2]float64{0.5, 20})
	open := func() (io.ReadSeekCloser, error) { return cutOff{bytes.NewReader(data), 300 << 10}, nil }
	s, err := Load(1, "x.wav", open, &Bounds{Duration: 20 * time.Second, End: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	next, _ := Load(2, "y.wav", mem(data), &Bounds{Duration: 20 * time.Second, End: 20 * time.Second})
	e := NewEngine()
	e.Play(s, Replace)
	e.SetNext(next)
	buf := make([][2]float64, 1024)
	start := time.Now()
	for i := 0; ; i++ {
		begin := time.Now()
		e.Stream(buf)
		if d := time.Since(begin); d > 2*time.Second {
			t.Fatalf("one buffer took %v", d)
		}
		select {
		case ev := <-e.Events():
			if ev.Kind != Starved || ev.Ended != 1 {
				t.Fatalf("event %+v, want song 1 starved", ev)
			}
			if st := e.Status(); st.Current != 0 || st.Next != 2 {
				t.Errorf("status %+v, want nothing current and song 2 still next", st)
			}
			return
		default:
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("the song never stopped")
		}
	}
}
