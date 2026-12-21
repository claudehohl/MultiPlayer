package audio

import (
	"bytes"
	"os"
	"testing"
	"time"
)

// testdata/tone.opus is one second of silence, two of a 440 Hz tone and one
// of silence, encoded by ffmpeg with libopus at 24 kbit/s.
func opusFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/tone.opus")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOpusIsPlayable(t *testing.T) {
	if !Supported("Song.OPUS") || Unplayable("song.opus") {
		t.Fatal("opus not in the registry")
	}
}

func TestOpusDecodesAndMeasures(t *testing.T) {
	b, err := Analyze("tone.opus", mem(opusFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	// A lossy codec smears the edges of the tone a little.
	const tol = 30 * time.Millisecond
	if !near(b.Duration, 4*time.Second, tol) || !near(b.Start, time.Second, tol) || !near(b.End, 3*time.Second, tol) {
		t.Fatalf("bounds = %+v, want 1s to 3s of 4s", b)
	}
}

func TestOpusSeeks(t *testing.T) {
	dec, format, err := decodeOpus(bytes.NewReader(opusFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	if format.SampleRate != 48000 {
		t.Fatalf("rate = %d", format.SampleRate)
	}
	at := format.SampleRate.N(2 * time.Second) // in the middle of the tone
	if err := dec.Seek(at); err != nil {
		t.Fatal(err)
	}
	buf := make([][2]float64, 480)
	n, ok := dec.Stream(buf)
	if !ok || n != len(buf) || dec.Position() != at+n {
		t.Fatalf("after seek: n=%d ok=%v position=%d, want %d", n, ok, dec.Position(), at+n)
	}
	var peak float64
	for _, x := range buf {
		peak = max(peak, level(x))
	}
	// ffmpeg's sine is at 1/8 of full scale, and the codec takes a little off.
	if peak < 0.05 {
		t.Fatalf("no tone after seeking into it: peak %.3f", peak)
	}
}

// An Opus song is loaded through the same path as any other,
// resampled to the output rate and cut to its music.
func TestOpusPlaysThroughTheEngine(t *testing.T) {
	data := opusFixture(t)
	s, err := Load(1, "tone.opus", mem(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !near(s.Position(), time.Second, 30*time.Millisecond) {
		t.Fatalf("starts at %v, want after the silence", s.Position())
	}
	e := NewEngine()
	e.Play(s, Replace)
	out := run(e, 100*time.Millisecond)
	if level(out[len(out)-1]) == 0 && level(out[len(out)-2]) == 0 {
		t.Fatal("silent")
	}
}
