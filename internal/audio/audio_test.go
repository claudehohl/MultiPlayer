package audio

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"
	"time"
)

// wavOf builds a 16-bit stereo WAV at the output rate from sections of
// constant level: {level, duration}. A constant level makes the gain of a
// fade directly readable from the output.
func wavOf(sections ...[2]float64) []byte {
	var pcm bytes.Buffer
	for _, s := range sections {
		n := SampleRate.N(time.Duration(s[1] * float64(time.Second)))
		v := int16(s[0] * 32767)
		for range n {
			binary.Write(&pcm, binary.LittleEndian, [2]int16{v, v})
		}
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+pcm.Len()))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(2), uint32(SampleRate), uint32(SampleRate) * 4, uint16(4), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(pcm.Len()))
	b.Write(pcm.Bytes())
	return b.Bytes()
}

func near(a, b, tol time.Duration) bool { return (a - b).Abs() <= tol }

// mem opens a song from memory, the way the player opens one from its source.
func mem(data []byte) Opener {
	return func() (io.ReadSeekCloser, error) { return noClose{bytes.NewReader(data)}, nil }
}

func TestAnalyzeFindsTheMusic(t *testing.T) {
	data := wavOf([2]float64{0, 1}, [2]float64{0.5, 1}, [2]float64{0, 0.5}, [2]float64{0.5, 1}, [2]float64{0.001, 2})
	b, err := Analyze("x.wav", mem(data))
	if err != nil {
		t.Fatal(err)
	}
	const tol = 15 * time.Millisecond
	if !near(b.Start, time.Second, tol) || !near(b.End, 3500*time.Millisecond, tol) || !near(b.Duration, 5500*time.Millisecond, tol) {
		t.Fatalf("bounds = %+v, want start 1s, end 3.5s, length 5.5s", b)
	}
	// The silent half second in the middle is part of the music.
	dec, format, err := decode("x.wav", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	start, err := findStart(dec, format.SampleRate)
	if err != nil || !near(SampleRate.D(start), time.Second, tol) {
		t.Fatalf("findStart = %v, %v", SampleRate.D(start), err)
	}
}

// The end of a long song is found from its last minute alone - and a song
// that ends in more silence than that is measured whole after all.
func TestAnalyzeReadsOnlyTheEnd(t *testing.T) {
	const tol = 15 * time.Millisecond
	for _, c := range []struct {
		sections [][2]float64
		end      time.Duration
	}{
		{[][2]float64{{0, 1}, {0.5, 70}, {0, 2}}, 71 * time.Second},
		{[][2]float64{{0, 1}, {0.5, 1}, {0, 65}}, 2 * time.Second},
	} {
		b, err := Analyze("x.wav", mem(wavOf(c.sections...)))
		if err != nil {
			t.Fatal(err)
		}
		if !near(b.Start, time.Second, tol) || !near(b.End, c.end, tol) {
			t.Fatalf("bounds = %+v, want start 1s, end %v", b, c.end)
		}
	}
}

func TestSilentSongKeepsEverything(t *testing.T) {
	b, err := Analyze("x.wav", mem(wavOf([2]float64{0, 1})))
	if err != nil || b.Start != 0 || !near(b.End, time.Second, time.Millisecond) {
		t.Fatalf("bounds = %+v, %v", b, err)
	}
}

func load(t *testing.T, id int64, data []byte, measured bool) *Song {
	t.Helper()
	var b *Bounds
	if measured {
		m, err := Analyze("x.wav", mem(data))
		if err != nil {
			t.Fatal(err)
		}
		b = &m
	}
	s, err := Load(id, "x.wav", mem(data), b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// run streams d of output and returns it.
func run(e *Engine, d time.Duration) [][2]float64 {
	out := make([][2]float64, SampleRate.N(d))
	for i := 0; i < len(out); i += 512 {
		e.Stream(out[i:min(i+512, len(out))])
	}
	return out
}

func level(x [2]float64) float64 { return math.Abs(x[0]) }

func TestNextSongFollowsWithoutGap(t *testing.T) {
	e := NewEngine()
	a := load(t, 1, wavOf([2]float64{0.5, 0.3}, [2]float64{0, 1}), true)
	b := load(t, 2, wavOf([2]float64{0, 1}, [2]float64{0.25, 0.3}), true)
	e.Play(a, Replace)
	e.SetNext(b)
	out := run(e, 800*time.Millisecond)

	// From the first sample of a to the last of b there is nothing silent
	// but the one 10 ms block kept on either side of the cut.
	first, gap, longest := -1, 0, 0
	for i, x := range out {
		if level(x) > 0.01 {
			if first < 0 {
				first = i
			}
			longest, gap = max(longest, gap), 0
		} else if first >= 0 {
			gap++
		}
	}
	if d := SampleRate.D(longest); d > 25*time.Millisecond {
		t.Fatalf("silence between songs = %v", d)
	}
	ev := <-e.Events()
	if ev.Kind != Advanced || ev.Ended != 1 || ev.Now != 2 {
		t.Fatalf("event = %+v", ev)
	}
}

func TestReplaceCrossfades(t *testing.T) {
	e := NewEngine()
	e.Play(load(t, 1, wavOf([2]float64{0.5, 5}), true), Replace)
	run(e, time.Second)

	// The new song is there with the very first sample, the old one still
	// underneath it; half a second later only the new one is left.
	e.Play(load(t, 2, wavOf([2]float64{0.25, 5}), true), Replace)
	fade := run(e, FadeSwitch)
	if l := level(fade[0]); l < 0.74 {
		t.Fatalf("first sample after the switch = %.3f, want both songs", l)
	}
	if st := e.Status(); st.Current != 2 {
		t.Fatalf("status = %+v", st)
	}
	if l := level(run(e, 10*time.Millisecond)[0]); math.Abs(l-0.25) > 0.001 {
		t.Fatalf("after the crossfade = %.3f, want the new song alone", l)
	}
	if len(e.outgoing) != 0 {
		t.Fatal("faded song still held")
	}
}

func TestInterruptCrossfadesAndResumes(t *testing.T) {
	e := NewEngine()
	a := load(t, 1, wavOf([2]float64{0.5, 10}), true)
	c := load(t, 2, wavOf([2]float64{0.25, 1}), true)
	e.Play(a, Replace)
	run(e, time.Second)

	e.Play(c, Interrupt)
	if l := level(run(e, 10*time.Millisecond)[0]); l < 0.74 {
		t.Fatalf("spontaneous song not there at once: %.3f", l)
	}
	run(e, FadeSwitch)
	if st := e.Status(); st.Current != 2 || st.Interrupted != 1 {
		t.Fatalf("status during interruption = %+v", st)
	}
	held := e.interrupted.song.Position()
	run(e, 200*time.Millisecond)
	if e.interrupted.song.Position() != held {
		t.Fatal("the interrupted song moved on while held")
	}

	run(e, 400*time.Millisecond) // the rest of the spontaneous song, and past its end
	ev := <-e.Events()
	if ev.Kind != Resumed || ev.Ended != 2 || ev.Now != 1 {
		t.Fatalf("event = %+v", ev)
	}
	// Back where it was, fading in over four seconds: halfway through it is
	// still clearly below its level, after it at its level.
	half := run(e, 2*time.Second-110*time.Millisecond)
	if l := level(half[len(half)-1]); l > 0.3 {
		t.Fatalf("level halfway through the fade in = %.3f", l)
	}
	run(e, 2*time.Second)
	if l := level(run(e, 10*time.Millisecond)[0]); l < 0.49 {
		t.Fatalf("level after the fade in = %.3f", l)
	}
	// It has played 110 ms after the spontaneous song's end, then 1.89 s,
	// 2 s and 10 ms more - and not one sample while it was held.
	if pos := e.cur.song.Position(); !near(pos, held+4010*time.Millisecond, 30*time.Millisecond) {
		t.Fatalf("resumed at %v, held at %v", pos, held)
	}
}

func TestFadeAllGoesQuietLikePause(t *testing.T) {
	e := NewEngine()
	e.Play(load(t, 1, wavOf([2]float64{0.5, 5}), true), Replace)
	run(e, 100*time.Millisecond)
	if !e.FadeAll() {
		t.Fatal("nothing audible reported while a song plays")
	}
	fade := run(e, FadePause)
	if level(fade[0]) < 0.45 || level(fade[len(fade)-1]) > 0.001 {
		t.Fatalf("fade runs from %.3f to %.3f", level(fade[0]), level(fade[len(fade)-1]))
	}
	run(e, 10*time.Millisecond) // the last sample of a ramp can round to a hair above 0
	if e.FadeAll() {
		t.Fatal("still audible after the fade")
	}
}

func TestVolume(t *testing.T) {
	e := NewEngine()
	e.Play(load(t, 1, wavOf([2]float64{0.5, 5}), true), Replace)
	e.SetVolume(0.5)
	run(e, 100*time.Millisecond) // past the glide
	if l := level(run(e, 10*time.Millisecond)[0]); math.Abs(l-0.125) > 0.001 {
		t.Fatalf("level at half volume = %.3f, want 0.125", l)
	}
	e.SetVolume(0)
	run(e, 100*time.Millisecond)
	if l := level(run(e, 10*time.Millisecond)[0]); l != 0 {
		t.Fatalf("level at zero volume = %.3f", l)
	}
}

func TestUnmeasuredSongSkipsLeadInAndLearnsItsEnd(t *testing.T) {
	e := NewEngine()
	data := wavOf([2]float64{0, 1}, [2]float64{0.5, 0.3}, [2]float64{0, 3})
	s := load(t, 1, data, false)
	if !near(s.Position(), time.Second, 15*time.Millisecond) {
		t.Fatalf("starts at %v", s.Position())
	}
	e.Play(s, Replace)
	run(e, 100*time.Millisecond)
	b, _ := Analyze("x.wav", mem(data))
	e.UpdateEnd(1, b.End)
	run(e, 400*time.Millisecond)
	select {
	case ev := <-e.Events():
		if ev.Kind != Ended {
			t.Fatalf("event = %+v", ev)
		}
	default:
		t.Fatal("song did not end where its music ends")
	}
}

func TestInterruptedWhilePausedComesBackPaused(t *testing.T) {
	e := NewEngine()
	e.Play(load(t, 1, wavOf([2]float64{0.5, 10}), true), Replace)
	run(e, time.Second)
	e.SetPaused(true)
	run(e, FadePause+10*time.Millisecond)
	held := e.cur.song.Position()

	e.Play(load(t, 2, wavOf([2]float64{0.25, 0.3}), true), Interrupt)
	run(e, 500*time.Millisecond) // the spontaneous song, and past its end
	if ev := <-e.Events(); ev.Kind != Resumed || ev.Now != 1 {
		t.Fatalf("event = %+v", ev)
	}
	for _, x := range run(e, time.Second) {
		if level(x) != 0 {
			t.Fatal("the paused song played after the spontaneous one")
		}
	}
	if st := e.Status(); !st.Paused || st.Current != 1 || e.cur.song.Position() != held {
		t.Fatalf("status = %+v, position %v, held at %v", st, e.cur.song.Position(), held)
	}
}

// A jump within a song crossfades: out of the music into silence, the music
// dies away over FadeSeek instead of stopping dead with a click.
func TestSeekCrossfades(t *testing.T) {
	e := NewEngine()
	e.Play(load(t, 1, wavOf([2]float64{0.5, 1}, [2]float64{0, 1}), false), Replace)
	run(e, 100*time.Millisecond)
	if err := e.Seek(1500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	out := run(e, 200*time.Millisecond)
	if l := level(out[SampleRate.N(FadeSeek/2)]); l < 0.05 || l > 0.3 {
		t.Fatalf("halfway through the crossfade the level is %.3f", l)
	}
	if l := level(out[SampleRate.N(FadeSeek+10*time.Millisecond)]); l > 0.001 {
		t.Fatalf("after the crossfade the level is %.3f", l)
	}
}

// A song at another rate goes through beep's Resampler, which takes a short
// read for the end of the song; the stream hands the decoder its file in
// blocks, and a read may end at one. A 60 s mono song at 22.05 kHz stopped
// after 6 s.
func TestResampledSongPlaysToTheEnd(t *testing.T) {
	const rate, secs = 22050, 60
	var pcm bytes.Buffer
	for i := range rate * secs {
		binary.Write(&pcm, binary.LittleEndian, int16(8000*math.Sin(float64(i)/7)))
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+pcm.Len()))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(pcm.Len()))
	b.Write(pcm.Bytes())

	s, err := Load(1, "x.wav", mem(b.Bytes()), &Bounds{Duration: secs * time.Second, End: secs * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	buf := make([][2]float64, 512)
	total := 0
	for {
		m := s.fill(buf)
		total += m
		if m < len(buf) {
			break
		}
	}
	if got := SampleRate.D(total); !near(got, secs*time.Second, 10*time.Millisecond) {
		t.Errorf("played %v of %d s", got, secs)
	}
}
