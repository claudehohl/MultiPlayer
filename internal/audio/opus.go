package audio

// Opus is decoded by libopusfile, xiph.org's reference library for .opus
// files, through cgo. There is a pure-Go Opus decoder (pion/opus), but it is
// young and cannot seek, and seeking is not optional here: it is how a song
// starts after its silence, how the position bar works and how a song comes
// back after a restart. libopusfile does all of it, and the app needs cgo for
// Fyne anyway.

/*
#cgo pkg-config: opusfile
#include <stdint.h>
#include <stdio.h>
#include <opusfile.h>

// The song is read through Go (cio.go), from the stream that fetches it
// from its source ahead of playing (package stream).
extern int mpRead(uintptr_t h, uint8_t *buf, int n);
extern int64_t mpSeek(uintptr_t h, int64_t off, int whence);

static int mp_op_read(void *o, unsigned char *buf, int n) {
	int r = mpRead((uintptr_t)o, (uint8_t *)buf, n);
	return r < 0 ? OP_EREAD : r;
}

static int mp_op_seek(void *o, opus_int64 off, int whence) {
	return mpSeek((uintptr_t)o, off, whence) < 0 ? -1 : 0;
}

static opus_int64 mp_op_tell(void *o) {
	return mpSeek((uintptr_t)o, 0, SEEK_CUR);
}

// libopusfile copies the callbacks, so they need not outlive the call.
static OggOpusFile *mp_op_open(uintptr_t h, int *err) {
	OpusFileCallbacks cb = {mp_op_read, mp_op_seek, mp_op_tell, NULL};
	return op_open_callbacks((void *)h, &cb, NULL, 0, err);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"runtime/cgo"
	"unsafe"

	"github.com/gopxl/beep/v2"
)

// opusRate is the rate libopusfile always decodes at, whatever the file was
// made from. The engine resamples it like any other.
const opusRate beep.SampleRate = 48000

func init() {
	decoders[".opus"] = decodeOpus
}

type opusDecoder struct {
	f *C.OggOpusFile
	// r is what libopusfile reads the song from, handed to C behind a
	// handle.
	r      cgo.Handle
	buf    []float32
	pos    int
	length int
	err    error
}

func decodeOpus(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
	d := &opusDecoder{r: cgo.NewHandle(r)}
	var cerr C.int
	f := C.mp_op_open(C.uintptr_t(d.r), &cerr)
	if f == nil {
		d.r.Delete()
		return nil, beep.Format{}, fmt.Errorf("not a readable Opus file (libopusfile error %d)", int(cerr))
	}
	d.f, d.length = f, int(C.op_pcm_total(f, -1))
	if d.length < 0 {
		// Unseekable streams report no length. From ours that should not
		// happen, but a length of zero is a better answer than a negative one.
		d.length = 0
	}
	return d, beep.Format{SampleRate: opusRate, NumChannels: 2, Precision: 4}, nil
}

func (d *opusDecoder) Stream(samples [][2]float64) (int, bool) {
	if d.f == nil || d.err != nil {
		return 0, false
	}
	if cap(d.buf) < 2*len(samples) {
		d.buf = make([]float32, 2*len(samples))
	}
	n := 0
	for n < len(samples) {
		want := len(samples) - n
		buf := d.buf[:2*want]
		got := int(C.op_read_float_stereo(d.f, (*C.float)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
		if got == C.OP_HOLE {
			continue // a gap in the data; libopusfile carries on after it
		}
		if got < 0 {
			d.err = fmt.Errorf("opus decode error %d", got)
			break
		}
		if got == 0 {
			break // end of the song
		}
		for i := 0; i < got; i++ {
			samples[n+i][0] = float64(buf[2*i])
			samples[n+i][1] = float64(buf[2*i+1])
		}
		n += got
		d.pos += got
	}
	return n, n > 0
}

func (d *opusDecoder) Err() error { return d.err }

func (d *opusDecoder) Len() int { return d.length }

func (d *opusDecoder) Position() int { return d.pos }

func (d *opusDecoder) Seek(p int) error {
	if d.f == nil {
		return errors.New("opus decoder closed")
	}
	if r := C.op_pcm_seek(d.f, C.ogg_int64_t(p)); r != 0 {
		return fmt.Errorf("opus seek error %d", int(r))
	}
	d.pos = p
	return nil
}

func (d *opusDecoder) Close() error {
	if d.f != nil {
		C.op_free(d.f)
		d.r.Delete()
		d.f = nil
	}
	return nil
}
