package audio

import (
	"encoding/binary"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/speaker"
)

// outputBuffer is the audio output's buffer. Long enough that a busy moment
// on a Pi 3 - a song being analysed, the interface redrawing - does not empty
// it; short enough that pause and a tap on a song answer without a noticeable
// delay.
const outputBuffer = 150 * time.Millisecond

// Start connects the engine to the sound card, ALSA's default device. Which
// device that is is ALSA's business: /etc/asound.conf on the Pi.
//
// Without a sound card the engine still runs, against a clock instead: the
// interface, the Walze and the song changes all behave as usual, just
// silently. That is what a development machine without audio gets, and it is
// better than a player that cannot be tried at all.
//
// silent asks for exactly that on purpose: for trying the interface without
// the test songs coming out of the speakers. record, when set, is a WAV file
// that what would have been heard is written to, silent or not - for
// comparing what several players sounded, and when (see tools/synccheck).
func Start(e *Engine, log *slog.Logger, silent bool, record string) {
	var rec *recorder
	if record != "" {
		var err error
		if rec, err = newRecorder(record); err != nil {
			log.Warn("cannot record the output", "file", record, "error", err)
		} else {
			log.Info("recording the output", "file", record)
			// Recorded, the output is the file, in real time: the sound
			// card stays closed.
			silent = true
		}
	}
	if silent {
		log.Info("audio output off, playing silently")
		go discard(e, rec)
		return
	}
	if startNative(e, &timedOutput{s: e, log: log}, log) {
		return
	}
	if err := speaker.Init(SampleRate, SampleRate.N(outputBuffer)); err != nil {
		log.Warn("no audio output, playing silently", "error", err)
		go discard(e, nil)
		return
	}
	// beep splits its buffer between oto's player and the driver: a sample
	// handed out now is heard after about the whole of it. What the driver
	// and the system add beyond that is not known here; a player's latency
	// setting makes up for it (package virtual).
	e.SetOutputLatency(outputBuffer)
	speaker.Play(&timedOutput{s: e, log: log})
	log.Info("audio output open", "rate", int(SampleRate), "buffer", outputBuffer)
}

// timedOutput passes the engine to the sound card and reports when it was slow
// to hand out a buffer: a call that takes a good part of the output buffer
// leaves the card little to play meanwhile, and one longer than it is a
// dropout. Slow means the engine waited - for a decoder that waits for its
// stream, which waits for the network or a disk - or did not get the CPU.
// Without such a report a dropout happened behind the engine, in the
// output's own buffers (oto, the driver). Reported at most every 5 s, with
// the worst call and how many were slow since the last report.
type timedOutput struct {
	s     beep.Streamer
	log   *slog.Logger
	slow  int
	worst time.Duration
	last  time.Time
}

func (w *timedOutput) Stream(out [][2]float64) (int, bool) {
	start := time.Now()
	n, ok := w.s.Stream(out)
	d := time.Since(start)
	if d > outputBuffer/4 {
		w.slow++
		w.worst = max(w.worst, d)
		if time.Since(w.last) > 5*time.Second {
			w.log.Warn("audio output waited for the engine", "slow calls", w.slow, "worst", w.worst.Round(time.Millisecond), "buffer", outputBuffer)
			w.slow, w.worst, w.last = 0, 0, time.Now()
		}
	}
	return n, ok
}

func (w *timedOutput) Err() error { return w.s.Err() }

// Quiet fades the engine out like the pause button and waits until the sound
// card has played the fade, so quitting never cuts a song off mid-note.
func Quiet(e *Engine) {
	if e.FadeAll() {
		time.Sleep(FadePause + outputBuffer + 50*time.Millisecond)
	}
}

// discard plays the engine into nothing, or into a recording, in real time:
// as many samples as the time gone by asks for, so a late tick is made up
// for rather than lost.
func discard(s beep.Streamer, rec *recorder) {
	const tick = 20 * time.Millisecond
	buf := make([][2]float64, SampleRate.N(tick)*4)
	start := RealNow()
	var done int64
	silence := make([][2]float64, len(buf))
	for range time.Tick(tick) {
		due := int64(SampleRate.N(time.Duration(RealNow() - start)))
		if gap := due - done; done > 0 && gap > int64(SampleRate.N(time.Second)) {
			// The process was stopped (SIGSTOP, to test a frozen phone). A
			// sound card would not play the time missed afterwards either;
			// made up for, it rushed the engine through seconds of a plan
			// at once. The recording gets silence for it, so it stays on
			// time.
			skip := gap - int64(SampleRate.N(tick))
			for left := skip; rec != nil && left > 0; {
				n := int(min(left, int64(len(silence))))
				rec.write(silence[:n])
				left -= int64(n)
			}
			done += skip
		}
		for done < due {
			n := int(min(due-done, int64(len(buf))))
			if rec != nil && done == 0 {
				rec.started(start)
			}
			s.Stream(buf[:n])
			if rec != nil {
				rec.write(buf[:n])
			}
			done += int64(n)
		}
	}
}

// recorder writes a 16-bit stereo WAV file, kept valid after every write: a
// player killed in the middle leaves a file that can be read.
type recorder struct {
	f     *os.File
	bytes uint32
	tmp   []byte
}

func newRecorder(path string) (*recorder, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	r := &recorder{f: f}
	r.header()
	return r, nil
}

// started notes beside the file when its first sample was heard: the time
// of day in nanoseconds, the same on every player of one machine.
func (r *recorder) started(local int64) {
	wall := time.Now().Add(-time.Duration(RealNow() - local))
	os.WriteFile(r.f.Name()+".start", []byte(strconv.FormatInt(wall.UnixNano(), 10)+"\n"), 0o644)
}

func (r *recorder) header() {
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], 36+r.bytes)
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1) // PCM
	binary.LittleEndian.PutUint16(h[22:], 2)
	binary.LittleEndian.PutUint32(h[24:], uint32(SampleRate))
	binary.LittleEndian.PutUint32(h[28:], uint32(SampleRate)*4)
	binary.LittleEndian.PutUint16(h[32:], 4)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], r.bytes)
	r.f.WriteAt(h, 0)
}

func (r *recorder) write(buf [][2]float64) {
	if cap(r.tmp) < len(buf)*4 {
		r.tmp = make([]byte, len(buf)*4)
	}
	b := r.tmp[:len(buf)*4]
	for i, s := range buf {
		for c := range 2 {
			v := max(-1, min(1, s[c]))
			binary.LittleEndian.PutUint16(b[i*4+c*2:], uint16(int16(v*32767)))
		}
	}
	r.f.WriteAt(b, int64(44+r.bytes))
	r.bytes += uint32(len(b))
	r.header()
}
