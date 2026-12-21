package audio

import (
	"context"
	"time"

	"github.com/gopxl/beep/v2"

	"multiplayer/internal/stream"
)

// Silence at either end of a song is cut, so one song follows the other with
// no pause in between.
//
// Whether a stretch counts as silent is decided in blocks of 10 ms by their
// RMS level, not sample by sample: a single click in otherwise silent lead-in
// should not count as the music starting, and a block is short enough that
// nothing audible is lost at the edge. -50 dBFS is well below anything meant
// to be heard and above the hiss and dither of most recordings.
const (
	silenceDBFS  = -50.0
	silenceBlock = 10 * time.Millisecond
)

// silenceRMS2 is the threshold as a mean square, so no block needs a sqrt.
// 10^(-50/10) = 1e-5.
const silenceRMS2 = 1e-5

// Bounds is where the audible part of a song lies, in its own time.
type Bounds struct {
	Duration, Start, End time.Duration
}

// measure reads a decoder from where it stands to the end, or only until the
// first audible block when firstOnly is set. It returns where the audible
// part begins and ends, in samples from where it started - -1 for both when
// nothing is audible, and -1 for last when firstOnly stopped early - and how
// many samples it read.
//
// One block is kept on either side of the audible part. Ten milliseconds are
// inaudible, and they spare the attack of the first note and the tail of the
// last one from being clipped.
//
// A cancelled ctx stops it within a second of audio and returns ctx.Err():
// a song skipped past is not worth the rest of the work.
func measure(ctx context.Context, s beep.Streamer, rate beep.SampleRate, firstOnly bool) (first, last, total int, err error) {
	block := rate.N(silenceBlock)
	if block < 1 {
		block = 1
	}
	buf := make([][2]float64, block)
	first, last = -1, -1
	for blocks := 0; ; blocks++ {
		if blocks%100 == 0 && ctx.Err() != nil {
			return 0, 0, 0, ctx.Err()
		}
		n, ok := fillBlock(s, buf)
		if n > 0 {
			var sum float64
			for _, x := range buf[:n] {
				sum += x[0]*x[0] + x[1]*x[1]
			}
			if sum/float64(2*n) > silenceRMS2 {
				if first < 0 {
					first = total
					if firstOnly {
						return max(0, first-block), -1, total + n, nil
					}
				}
				last = total + n
			}
			total += n
		}
		if !ok || n < len(buf) {
			break
		}
	}
	if first < 0 {
		return -1, -1, total, nil
	}
	return max(0, first-block), min(total, last+block), total, nil
}

// fillBlock reads until buf is full or the stream ends. A decoder may hand
// out fewer samples than asked for without being finished.
func fillBlock(s beep.Streamer, buf [][2]float64) (int, bool) {
	n := 0
	for n < len(buf) {
		m, ok := s.Stream(buf[n:])
		n += m
		if !ok || m == 0 {
			return n, false
		}
	}
	return n, true
}

// tailWindow is how much of the end of a song is decoded to find where its
// music ends. Songs hardly end in more silence than that; one that does is
// measured whole after all.
const tailWindow = time.Minute

// Analyze finds the audible part of a song. It decodes only the start, up to
// the first audible block, and the last minute: a gigabyte mix costs a few
// megabytes read, not all of it. It runs when a song is about to be played,
// and its result is kept.
func Analyze(name string, open Opener) (Bounds, error) {
	return AnalyzeContext(context.Background(), name, open)
}

// AnalyzeContext is Analyze that gives up once ctx is cancelled.
func AnalyzeContext(ctx context.Context, name string, open Opener) (Bounds, error) {
	src, err := stream.Open(open)
	if err != nil {
		return Bounds{}, err
	}
	defer src.Close()
	dec, format, err := decode(name, src)
	if err != nil {
		return Bounds{}, err
	}
	defer dec.Close()
	b, err := bounds(ctx, dec, format.SampleRate)
	if err != nil {
		return Bounds{}, err
	}
	if err := dec.Err(); err != nil {
		return Bounds{}, err
	}
	return b, nil
}

func bounds(ctx context.Context, dec beep.StreamSeeker, r beep.SampleRate) (Bounds, error) {
	first, _, read, err := measure(ctx, dec, r, true)
	if err != nil {
		return Bounds{}, err
	}
	if first < 0 {
		// Silent throughout. It keeps all of it: cutting it to nothing
		// would only make it vanish from the Walze unheard.
		return Bounds{Duration: r.D(read), End: r.D(read)}, nil
	}
	from := max(first, dec.Len()-r.N(tailWindow))
	if err := dec.Seek(from); err != nil {
		return Bounds{}, err
	}
	_, last, n, err := measure(ctx, dec, r, false)
	if err != nil {
		return Bounds{}, err
	}
	if last < 0 && from > first {
		// A last minute of silence: the music ends further back.
		from = first
		if err := dec.Seek(from); err != nil {
			return Bounds{}, err
		}
		if _, last, n, err = measure(ctx, dec, r, false); err != nil {
			return Bounds{}, err
		}
	}
	if last < 0 {
		last = n
	}
	return Bounds{Duration: r.D(from + n), Start: r.D(first), End: r.D(from + last)}, nil
}

// findStart finds only where the music begins, which is quick: it reads dec
// from its start to the first audible block, and leaves it wherever it
// stopped. It is what a song played at once, and never measured, begins
// with; its end is measured while it plays.
func findStart(dec beep.Streamer, r beep.SampleRate) (int, error) {
	first, _, _, err := measure(context.Background(), dec, r, true)
	if first < 0 { // nothing audible anywhere: play it from the top
		return 0, err
	}
	return first, err
}
