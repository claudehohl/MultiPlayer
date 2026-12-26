package audio

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/gopxl/beep/v2"

	"multiplayer/internal/stream"
)

// WavePoints is how many points the waveform of a song has, whatever its
// length: more than there are columns in the Playing tab's bar, and few
// enough to keep one for every song played.
const WavePoints = 400

const (
	// waveSample is how much of one point's stretch is decoded when the
	// stretch is long, and waveSkip from when on that is done. A point of a
	// song of 4 minutes covers 0.6 s, one of a mix of 3 hours 27 s: decoding
	// all of the mix takes a Pi minutes, and three seconds tell as much.
	// Below waveSkip a jump would save nothing: the stream reads on ahead
	// after each.
	waveSample = 3 * time.Second
	waveSkip   = 6 * time.Second
	// waveBlock is what a loudness is taken of while a song is read; the
	// points are put together from these at the end.
	waveBlock = 20 * time.Millisecond
)

// waveBreath is how long the work rests, as a share of the time worked. A Pi 3
// decodes the song playing at the same time; one core half busy is what it
// can spare without the music noticing.
const waveBreath = 1.0

// Wave reads a whole song and returns its waveform: WavePoints values over
// the length of the file, silence at its ends included, so that a point lies
// where the position of the song has it. Each is the loudness (RMS) of its
// stretch, 255 for the loudest of the song.
//
// RMS and not the peak: the peaks of most music of today touch full scale
// all the way through, and the picture would be a solid block.
//
// It is slow on purpose (waveBreath) and gives up once ctx is cancelled.
func Wave(ctx context.Context, name string, open Opener) ([]byte, error) {
	src, err := stream.Open(open)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	var (
		dec    beep.StreamSeekCloser
		format beep.Format
		total  int
	)
	if Ext(name) == ".mp3" {
		// FFmpeg, 21 times as fast here as the decoder in Go that plays MP3
		// (0.17 s against 3.5 s for 3 minutes on a PC). It only guesses the
		// length of a file without a header that says it, so no length is
		// given: all of it is read, and counted.
		dec, format, err = decodeFFmpeg(src)
	} else if dec, format, err = decode(name, src); err == nil {
		// The length the position of the song is shown against. For raw AAC it
		// is a guess as well, but the same one.
		if total = dec.Len(); total <= 0 {
			dec.Close()
			return nil, errors.New("the length of the song is not known")
		}
	}
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	src.ReadAhead(format.SampleRate.D(dec.Len()))
	out, err := wave(ctx, dec, format.SampleRate, total)
	if err == nil && src.Failed() {
		// A decoder may take a source that stops answering for the end of the
		// song. Half a waveform would be kept for good.
		err = errors.New("the source of the song does not answer")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// wave is the waveform of what dec reads, over total samples; 0 is as many
// as there turn out to be.
func wave(ctx context.Context, dec beep.StreamSeeker, rate beep.SampleRate, total int) ([]byte, error) {
	var power []float64
	var err error
	if total/WavePoints > rate.N(waveSkip) {
		power, err = samplePower(ctx, dec, rate, total)
	} else {
		power, err = wholePower(ctx, dec, rate, total)
	}
	if err != nil {
		return nil, err
	}
	if err := dec.Err(); err != nil {
		return nil, err
	}
	out := make([]byte, WavePoints)
	loudest := slices.Max(power)
	if loudest <= silenceRMS2 {
		return out, nil // silent throughout; its hiss is no waveform
	}
	for i, p := range power {
		out[i] = byte(math.Round(255 * math.Sqrt(p/loudest)))
	}
	return out, nil
}

// samplePower is the mean square of each point of a long song, from the
// first waveSample of its stretch.
func samplePower(ctx context.Context, dec beep.StreamSeeker, rate beep.SampleRate, total int) ([]float64, error) {
	power := make([]float64, WavePoints)
	buf := make([][2]float64, rate.N(waveSample))
	worked := time.Now()
	for i := range power {
		if err := dec.Seek(pointAt(i, total)); err != nil {
			return nil, err
		}
		n, _ := fillBlock(dec, buf)
		power[i] = meanSquare(buf[:n])
		if err := breathe(ctx, &worked); err != nil {
			return nil, err
		}
	}
	return power, nil
}

// wholePower is the mean square of each point of a song read from its start
// to its end. What a file has less than total is silent.
func wholePower(ctx context.Context, dec beep.Streamer, rate beep.SampleRate, total int) ([]float64, error) {
	var blocks []float64
	buf := make([][2]float64, max(1, rate.N(waveBlock)))
	read := 0
	worked := time.Now()
	for ok := true; ok; {
		var n int
		n, ok = fillBlock(dec, buf)
		if n > 0 {
			blocks = append(blocks, meanSquare(buf[:n]))
			read += n
		}
		if err := breathe(ctx, &worked); err != nil {
			return nil, err
		}
	}
	if read == 0 {
		return nil, errors.New("there is no sound in the file")
	}
	if total == 0 {
		total = read
	}
	power := make([]float64, WavePoints)
	for i := range power {
		// A point of a short song is less than a block: it takes the one it
		// lies in.
		from := pointAt(i, total) / len(buf)
		to := max(from+1, pointAt(i+1, total)/len(buf))
		if to = min(to, len(blocks)); from >= to {
			break
		}
		var sum float64
		for _, b := range blocks[from:to] {
			sum += b
		}
		power[i] = sum / float64(to-from)
	}
	return power, nil
}

// pointAt is the sample point i begins at. Hours of samples times the points
// do not fit into 32 bits.
func pointAt(i, total int) int { return int(int64(total) * int64(i) / WavePoints) }

func meanSquare(buf [][2]float64) float64 {
	if len(buf) == 0 {
		return 0
	}
	var sum float64
	for _, x := range buf {
		sum += x[0]*x[0] + x[1]*x[1]
	}
	return sum / float64(2*len(buf))
}

// breathe rests for as long as was worked since the last rest, once that is
// worth it.
func breathe(ctx context.Context, since *time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	worked := time.Since(*since)
	if worked < 20*time.Millisecond {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(float64(worked) * waveBreath)):
	}
	*since = time.Now()
	return nil
}
