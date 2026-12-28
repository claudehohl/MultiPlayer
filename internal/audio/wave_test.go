package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

// The waveform lies over the whole file, silence at the ends included, and
// its loudest stretch is 255.
func TestWave(t *testing.T) {
	data := wavOf([2]float64{0, 1}, [2]float64{0.25, 1}, [2]float64{0.5, 1}, [2]float64{0, 1})
	w, err := Wave(t.Context(), "x.wav", mem(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(w) != WavePoints {
		t.Fatalf("%d points, want %d", len(w), WavePoints)
	}
	for i, want := range map[int]byte{50: 0, 150: 128, 250: 255, 350: 0} {
		if d := int(w[i]) - int(want); d < -2 || d > 2 {
			t.Errorf("point %d is %d, want %d", i, w[i], want)
		}
	}
}

func TestWaveOfSilenceIsFlat(t *testing.T) {
	w, err := Wave(t.Context(), "x.wav", mem(wavOf([2]float64{0.0005, 2})))
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range w {
		if v != 0 {
			t.Fatalf("point %d is %d", i, v)
		}
	}
}

// Every decoder: the fixtures are a tone between two silences. Not tone.aac,
// a radio stream without a header: FFmpeg guesses its length, at twice what
// it is.
func TestWaveOfEveryFormat(t *testing.T) {
	for _, name := range []string{"tone.mp3", "tone.m4a", "tone-alac.m4a", "tone.ogg", "tone.opus",
		"tone.aiff", "tone.tta", "tone.mka", "tone.webm"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		w, err := Wave(t.Context(), name, mem(data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if w[WavePoints/2] < 200 || w[WavePoints/20] > 20 || w[WavePoints*19/20] > 20 {
			t.Errorf("%s: start %d, middle %d, end %d; want a tone between silences",
				name, w[WavePoints/20], w[WavePoints/2], w[WavePoints*19/20])
		}
	}
}

// longTone counts what is decoded of a song that is loud in its second half.
type longTone struct{ pos, total, read int }

func (l *longTone) Stream(buf [][2]float64) (int, bool) {
	n := min(len(buf), l.total-l.pos)
	for i := range buf[:n] {
		buf[i] = [2]float64{}
		if l.pos+i >= l.total/2 {
			buf[i] = [2]float64{0.5, 0.5}
		}
	}
	l.pos += n
	l.read += n
	return n, n > 0
}
func (l *longTone) Err() error       { return nil }
func (l *longTone) Len() int         { return l.total }
func (l *longTone) Position() int    { return l.pos }
func (l *longTone) Seek(p int) error { l.pos = p; return nil }

// Of a mix of hours only a part is decoded, spread over all of it.
func TestWaveOfALongMix(t *testing.T) {
	const rate = 1000 // the test needs no more
	l := &longTone{total: 3 * 3600 * rate}
	w, err := wave(t.Context(), l, rate, l.total)
	if err != nil {
		t.Fatal(err)
	}
	if w[190] != 0 || w[210] != 255 {
		t.Errorf("before the middle %d, after it %d; want 0 and 255", w[190], w[210])
	}
	if want := WavePoints * rate * 3; l.read > want {
		t.Errorf("%d samples decoded, want at most %d", l.read, want)
	}
}

func TestWaveStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Wave(ctx, "x.wav", mem(wavOf([2]float64{0.5, 2}))); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want canceled", err)
	}
}

// dies is a file whose source goes away after a part of it.
type dies struct {
	io.ReadSeekCloser
	pos, at int64
}

func (d *dies) Seek(off int64, whence int) (int64, error) {
	p, err := d.ReadSeekCloser.Seek(off, whence)
	d.pos = p
	return p, err
}

func (d *dies) Read(p []byte) (int, error) {
	if d.pos >= d.at {
		return 0, errors.New("gone")
	}
	n, err := d.ReadSeekCloser.Read(p[:min(int64(len(p)), d.at-d.pos)])
	d.pos += int64(n)
	return n, err
}

// Half a waveform would be kept for good: a source that fails gives none.
func TestWaveOfADyingSource(t *testing.T) {
	t.Parallel() // waits 10 s for the stream to give up
	open := mem(wavOf([2]float64{0.5, 20}))
	started := time.Now()
	_, err := Wave(t.Context(), "x.wav", func() (io.ReadSeekCloser, error) {
		f, err := open()
		return &dies{ReadSeekCloser: f, at: 1 << 20}, err
	})
	if err == nil {
		t.Fatalf("a waveform of a part of the song, after %v", time.Since(started))
	}
}
