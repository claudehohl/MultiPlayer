package audio

import (
	"bytes"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
)

// testdata/tone.m4a (AAC, 64 kbit/s) and tone-alac.m4a (ALAC) are one second
// of silence, two of a 440 Hz tone and one of silence at 44.1 kHz mono, made
// by the ffmpeg command line. tone.ogg (Vorbis) was made from tone.m4a: Ogg
// goes through FFmpeg too, for its seek (see ffmpeg.go's init). tone.aiff,
// tone.tta, tone.mka (FLAC) and tone.webm (Opus) were made from tone-alac.m4a,
// with tags.
var m4aFixtures = []string{"tone.m4a", "tone-alac.m4a", "tone.ogg", "tone.aiff", "tone.tta", "tone.mka", "tone.webm"}

func TestM4AIsPlayable(t *testing.T) {
	if !Supported("Song.M4A") || Unplayable("song.m4a") {
		t.Fatal("m4a not in the registry")
	}
	for _, ext := range []string{".ogg", ".oga", ".m4b", ".aif", ".aifc"} {
		if reflect.ValueOf(decoders[ext]).Pointer() != reflect.ValueOf(decodeFFmpeg).Pointer() {
			t.Fatalf("%s is not decoded by FFmpeg", ext)
		}
	}
}

func TestM4ADecodesAndMeasures(t *testing.T) {
	for _, name := range m4aFixtures {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Analyze(name, mem(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		const tol = 30 * time.Millisecond
		if !near(b.Duration, 4*time.Second, tol) || !near(b.Start, time.Second, tol) || !near(b.End, 3*time.Second, tol) {
			t.Fatalf("%s: bounds = %+v, want 1s to 3s of 4s", name, b)
		}
	}
}

func TestM4ASeeks(t *testing.T) {
	for _, name := range m4aFixtures {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		dec, format, err := decodeFFmpeg(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := beep.SampleRate(44100)
		if name == "tone.webm" {
			want = 48000 // Opus knows no other
		}
		if format.SampleRate != want {
			t.Fatalf("%s: rate = %d", name, format.SampleRate)
		}
		// Into the trailing silence first, then back into the tone: a seek
		// has to land where it was asked to, not on the frame before.
		for _, at := range []int{format.SampleRate.N(3500 * time.Millisecond), format.SampleRate.N(2 * time.Second)} {
			if err := dec.Seek(at); err != nil {
				t.Fatal(err)
			}
			buf := make([][2]float64, 441)
			n, ok := dec.Stream(buf)
			if !ok || n != len(buf) || dec.Position() != at+n {
				t.Fatalf("%s: after seek to %d: n=%d ok=%v position=%d", name, at, n, ok, dec.Position())
			}
		}
		// Seeking to 0.99 s must hand back silence and then the tone
		// starting ~10 ms later, which shows the cut is sample-exact to
		// within a frame or so.
		at := format.SampleRate.N(990 * time.Millisecond)
		if err := dec.Seek(at); err != nil {
			t.Fatal(err)
		}
		buf := make([][2]float64, format.SampleRate.N(30*time.Millisecond))
		dec.Stream(buf)
		first := -1
		for i, x := range buf {
			if level(x) > 0.02 {
				first = i
				break
			}
		}
		onset := format.SampleRate.D(first)
		if first < 0 || !near(onset, 10*time.Millisecond, 5*time.Millisecond) {
			t.Fatalf("%s: tone begins %v after the seek point, want ~10ms", name, onset)
		}
		dec.Close()
	}
}

func TestReadTags(t *testing.T) {
	want := Tags{Artist: "Tester", Title: "Tone", Album: "Fixtures", Track: 3}
	for _, name := range []string{"tone.aiff", "tone.tta", "tone.mka", "tone.webm"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !TagsByFFmpeg(name) {
			t.Errorf("%s: its tags are not for FFmpeg", name)
		}
		if got, ok := ReadTags(bytes.NewReader(data)); !ok || got != want {
			t.Errorf("%s: tags = %+v, %v; want %+v", name, got, ok, want)
		}
	}
}
