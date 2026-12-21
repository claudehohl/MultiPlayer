package audio

/*
#cgo LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdint.h>
#include <stddef.h>

// AAudio is loaded at run time: the package is compiled against API 21,
// whose NDK has no libaaudio (it came with Android 8, API 26). An older
// phone finds no library and plays through oto as before.

typedef struct AAudioStreamStruct AAudioStream;
typedef struct AAudioStreamBuilderStruct AAudioStreamBuilder;
typedef int32_t aaudio_result_t;

static aaudio_result_t (*p_create)(AAudioStreamBuilder **);
static void (*p_direction)(AAudioStreamBuilder *, int32_t);
static void (*p_sharing)(AAudioStreamBuilder *, int32_t);
static void (*p_rate)(AAudioStreamBuilder *, int32_t);
static void (*p_channels)(AAudioStreamBuilder *, int32_t);
static void (*p_format)(AAudioStreamBuilder *, int32_t);
static void (*p_performance)(AAudioStreamBuilder *, int32_t);
static void (*p_capacity)(AAudioStreamBuilder *, int32_t);
static aaudio_result_t (*p_open)(AAudioStreamBuilder *, AAudioStream **);
static aaudio_result_t (*p_builder_delete)(AAudioStreamBuilder *);
static aaudio_result_t (*p_start)(AAudioStream *);
static aaudio_result_t (*p_close)(AAudioStream *);
static aaudio_result_t (*p_write)(AAudioStream *, const void *, int32_t, int64_t);
static int32_t (*p_get_rate)(AAudioStream *);
static int32_t (*p_get_burst)(AAudioStream *);
static aaudio_result_t (*p_set_size)(AAudioStream *, int32_t);
static int32_t (*p_xruns)(AAudioStream *);
static const char *(*p_text)(aaudio_result_t);

static int mp_aaudio_load(void) {
	void *h = dlopen("libaaudio.so", RTLD_NOW);
	if (h == NULL) return -1;
#define LOAD(v, name) if ((*(void **)&v = dlsym(h, name)) == NULL) return -2;
	LOAD(p_create, "AAudio_createStreamBuilder")
	LOAD(p_direction, "AAudioStreamBuilder_setDirection")
	LOAD(p_sharing, "AAudioStreamBuilder_setSharingMode")
	LOAD(p_rate, "AAudioStreamBuilder_setSampleRate")
	LOAD(p_channels, "AAudioStreamBuilder_setChannelCount")
	LOAD(p_format, "AAudioStreamBuilder_setFormat")
	LOAD(p_performance, "AAudioStreamBuilder_setPerformanceMode")
	LOAD(p_capacity, "AAudioStreamBuilder_setBufferCapacityInFrames")
	LOAD(p_open, "AAudioStreamBuilder_openStream")
	LOAD(p_builder_delete, "AAudioStreamBuilder_delete")
	LOAD(p_start, "AAudioStream_requestStart")
	LOAD(p_close, "AAudioStream_close")
	LOAD(p_write, "AAudioStream_write")
	LOAD(p_get_rate, "AAudioStream_getSampleRate")
	LOAD(p_get_burst, "AAudioStream_getFramesPerBurst")
	LOAD(p_set_size, "AAudioStream_setBufferSizeInFrames")
	LOAD(p_xruns, "AAudioStream_getXRunCount")
	LOAD(p_text, "AAudio_convertResultToText")
#undef LOAD
	return 0;
}

// Values from aaudio/AAudio.h.
enum {
	DIRECTION_OUTPUT = 0,
	SHARING_SHARED = 1,
	FORMAT_FLOAT = 2,
	PERFORMANCE_NONE = 10,
};

static aaudio_result_t mp_aaudio_open(AAudioStream **s, int32_t rate, int32_t capacity) {
	AAudioStreamBuilder *b;
	aaudio_result_t r = p_create(&b);
	if (r < 0) return r;
	p_direction(b, DIRECTION_OUTPUT);
	p_sharing(b, SHARING_SHARED);
	p_rate(b, rate);
	p_channels(b, 2);
	p_format(b, FORMAT_FLOAT);
	p_performance(b, PERFORMANCE_NONE);
	p_capacity(b, capacity);
	r = p_open(b, s);
	p_builder_delete(b);
	if (r < 0) return r;
	r = p_start(*s);
	if (r < 0) {
		p_close(*s);
		*s = NULL;
	}
	return r;
}

static int32_t mp_aaudio_rate(AAudioStream *s) { return p_get_rate(s); }
static int32_t mp_aaudio_burst(AAudioStream *s) { return p_get_burst(s); }
static int32_t mp_aaudio_size(AAudioStream *s, int32_t n) { return p_set_size(s, n); }
static int32_t mp_aaudio_xruns(AAudioStream *s) { return p_xruns(s); }
static void mp_aaudio_close(AAudioStream *s) { p_close(s); }
static const char *mp_aaudio_text(aaudio_result_t r) { return p_text(r); }

static aaudio_result_t mp_aaudio_write(AAudioStream *s, const float *buf, int32_t frames, int64_t timeout) {
	return p_write(s, buf, frames, timeout);
}
*/
import "C"

import (
	"fmt"
	"log/slog"
	"time"
	"unsafe"

	"github.com/gopxl/beep/v2"
)

// On Android the engine is written to AAudio directly, not through beep's
// speaker. oto, under the speaker, fetches several device buffers' worth at
// once from a player that beep gives only half of the output buffer; what
// is missing is filled with silence, unnoticed. On a phone with a large
// device buffer that was a gap of tens of milliseconds every tenth of a
// second (measured 06.12.2026: AudioFlinger counted no underruns while the
// music stuttered throughout, and the CPU idled).
//
// Writing is blocking, as with ALSA: the goroutine hands the engine's
// buffers to the stream, and AAudio holds it back while its buffer is full.
// No callback from AAudio's audio thread into Go, no second buffer.
func startNative(e *Engine, s beep.Streamer, log *slog.Logger) bool {
	if r := C.mp_aaudio_load(); r != 0 {
		log.Info("no AAudio, playing through oto", "result", int(r))
		return false
	}
	o := &aaudioOut{e: e, log: log}
	if err := o.open(); err != nil {
		log.Warn("cannot open AAudio, playing through oto", "error", err)
		return false
	}
	go o.run(s)
	return true
}

type aaudioOut struct {
	e       *Engine
	log     *slog.Logger
	s       *C.AAudioStream
	chunk   int // frames per write
	latency time.Duration
	xruns   int32
}

func (o *aaudioOut) open() error {
	want := SampleRate.N(outputBuffer)
	var s *C.AAudioStream
	if r := C.mp_aaudio_open(&s, C.int32_t(SampleRate), C.int32_t(2*want)); r < 0 {
		return fmt.Errorf("open: %s", C.GoString(C.mp_aaudio_text(r)))
	}
	// AAudio keeps a rate it was asked for, resampling if the device runs
	// at another; checked all the same, as a wrong one would play every
	// song at the wrong pitch.
	if rate := int(C.mp_aaudio_rate(s)); rate != int(SampleRate) {
		C.mp_aaudio_close(s)
		return fmt.Errorf("stream runs at %d Hz, not %d", rate, int(SampleRate))
	}
	// The stream's buffer is the output buffer: the engine is asked for
	// another chunk once that much is left to play. Writes come in whole
	// bursts of at least 10 ms, so a write never waits for a part of one.
	size := int(C.mp_aaudio_size(s, C.int32_t(want)))
	if size <= 0 {
		size = want
	}
	burst := max(int(C.mp_aaudio_burst(s)), 1)
	o.chunk = (SampleRate.N(10*time.Millisecond) + burst - 1) / burst * burst
	o.s, o.xruns = s, 0
	o.latency = SampleRate.D(size + o.chunk)
	o.e.SetOutputLatency(o.latency)
	o.log.Info("audio output open (AAudio)", "rate", int(SampleRate), "buffer", SampleRate.D(size).Round(time.Millisecond), "burst", burst, "chunk", o.chunk)
	return nil
}

// run feeds the stream for as long as the player lives. A stream that fails
// - most often disconnected because the output moved to headphones or
// Bluetooth - is opened anew, on the device that is now the default.
//
// The buffers follow the chunk of the stream open now. A stream opened anew
// has the new device's burst, and so its own chunk: the speaker's burst on
// the test phone is 4410 frames, a Bluetooth headset's 6615. With the
// buffers kept at the first size, every write after switching to the
// headset had AAudio read 2205 frames past the end of f - whatever memory
// lay there, a pulsing noise until the player was restarted. A smaller
// burst would have dropped part of every buffer instead.
func (o *aaudioOut) run(src beep.Streamer) {
	var buf [][2]float64
	var f []float32
	lastCheck := time.Now()
	for {
		if len(buf) != o.chunk {
			buf = make([][2]float64, o.chunk)
			f = make([]float32, 2*o.chunk)
		}
		src.Stream(buf)
		for i, s := range buf {
			f[2*i], f[2*i+1] = float32(s[0]), float32(s[1])
		}
		for off := 0; off < o.chunk; {
			n := C.mp_aaudio_write(o.s, (*C.float)(unsafe.Pointer(&f[2*off])), C.int32_t(o.chunk-off), C.int64_t(time.Second))
			if n < 0 {
				o.log.Warn("audio output failed, opening it again", "error", C.GoString(C.mp_aaudio_text(n)))
				C.mp_aaudio_close(o.s)
				for o.open() != nil {
					time.Sleep(time.Second)
				}
				break
			}
			off += int(n)
		}
		if time.Since(lastCheck) > 5*time.Second {
			lastCheck = time.Now()
			if x := int32(C.mp_aaudio_xruns(o.s)); x != o.xruns {
				o.log.Warn("audio output ran dry", "times", x-o.xruns)
				o.xruns = x
			}
		}
	}
}
