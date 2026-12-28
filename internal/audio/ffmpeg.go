package audio

// M4A (AAC or ALAC in an MP4 container), Monkey's Audio, WMA, Musepack, AIFF,
// True Audio, Matroska and Ogg are decoded by FFmpeg through cgo. There is no
// pure-Go decoder for them that can seek, and seeking is not optional here
// (see opus.go). FFmpeg is built by deps/build.sh with nothing but those
// demuxers and decoders and the resampler, and linked statically: the binary
// does not need FFmpeg on the system.
//
// The song is read through a custom AVIOContext from the stream that fetches
// it from its source ahead of playing (package stream). All the per-packet work happens in the C
// helpers below; Go only asks for blocks of stereo float samples.

/*
#cgo pkg-config: libavformat libavcodec libswresample libavutil
// libavutil seeds its random numbers from BCryptGenRandom on Windows; pkg-config
// names that only under Libs.private, which cgo does not ask for.
#cgo windows LDFLAGS: -lbcrypt
#include <stdlib.h>
#include <string.h>
#include <libavformat/avformat.h>
#include <libavcodec/avcodec.h>
#include <libswresample/swresample.h>
#include <libavutil/opt.h>

// Everything is read through Go (cio.go), from an io.ReadSeeker behind a
// cgo.Handle: a song from the stream that reads it from its source as it
// plays (package stream), tags straight from the file.
extern int mpRead(uintptr_t h, uint8_t *buf, int n);
extern int64_t mpSeek(uintptr_t h, int64_t off, int whence);

static int mp_io_read(void *o, uint8_t *buf, int n) {
	int r = mpRead((uintptr_t)o, buf, n);
	return r > 0 ? r : r == 0 ? AVERROR_EOF : AVERROR(EIO);
}

static int64_t mp_io_seek(void *o, int64_t off, int whence) {
	return mpSeek((uintptr_t)o, off, whence & ~AVSEEK_FORCE);
}

typedef struct {
	AVIOContext *io;
	AVFormatContext *fmt;
	AVCodecContext *cc;
	SwrContext *swr;
	AVPacket *pkt;
	AVFrame *frame;
	int stream, rate, eof;
	// index is the stream whose index a seek goes by. It is the song's own,
	// but for the picture in a WebM: such a file has an index of the picture
	// alone, and a seek in the sound read all of the file up to the place.
	int index;
	int64_t length;
	// skip_to is the sample a seek asked for, -1 when none is pending:
	// frames before it are dropped, and the one containing it is cut.
	int64_t skip_to;
} mp_dec;

static void mp_close(mp_dec *d) {
	if (!d) return;
	av_frame_free(&d->frame);
	av_packet_free(&d->pkt);
	swr_free(&d->swr);
	avcodec_free_context(&d->cc);
	avformat_close_input(&d->fmt);
	if (d->io) {
		av_freep(&d->io->buffer);
		avio_context_free(&d->io);
	}
	free(d);
}

// mp_open reads through the reader behind h, which stays until mp_close.
//
// live is a stream from the radio: it cannot seek, and it never ends, so
// FFmpeg must not look for its size or read megabytes to make sense of it -
// at 128 kbit/s that would be minutes before the first sound. format names
// the demuxer when the server said what it sends; NULL lets FFmpeg guess.
static mp_dec *mp_open(uintptr_t h, int live, const char *format, int *err) {
	mp_dec *d = calloc(1, sizeof *d);
	d->skip_to = -1;
	int bufsize = live ? 4096 : 32768;
	uint8_t *buf = av_malloc(bufsize);
	d->io = avio_alloc_context(buf, bufsize, 0, (void *)h, mp_io_read, NULL, live ? NULL : mp_io_seek);
	d->fmt = avformat_alloc_context();
	d->fmt->pb = d->io;
	const AVInputFormat *in = NULL;
	if (live) {
		d->io->seekable = 0;
		d->fmt->format_probesize = 64 * 1024;
		d->fmt->probesize = 64 * 1024;
		d->fmt->max_analyze_duration = AV_TIME_BASE;
		if (format) in = av_find_input_format(format);
	}
	if ((*err = avformat_open_input(&d->fmt, NULL, in, NULL)) < 0) goto fail;
	if ((*err = avformat_find_stream_info(d->fmt, NULL)) < 0) goto fail;
	const AVCodec *codec = NULL;
	if ((*err = d->stream = av_find_best_stream(d->fmt, AVMEDIA_TYPE_AUDIO, -1, -1, &codec, 0)) < 0) goto fail;
	AVStream *st = d->fmt->streams[d->stream];
	d->index = d->stream;
	if (!strncmp(d->fmt->iformat->name, "matroska", 8)) {
		for (unsigned i = 0; i < d->fmt->nb_streams; i++) {
			AVStream *v = d->fmt->streams[i];
			if (v->codecpar->codec_type == AVMEDIA_TYPE_VIDEO && !(v->disposition & AV_DISPOSITION_ATTACHED_PIC)) {
				d->index = i;
				break;
			}
		}
	}
	d->cc = avcodec_alloc_context3(codec);
	if ((*err = avcodec_parameters_to_context(d->cc, st->codecpar)) < 0) goto fail;
	d->cc->pkt_timebase = st->time_base;
	if ((*err = avcodec_open2(d->cc, codec, NULL)) < 0) goto fail;
	d->rate = d->cc->sample_rate;
	AVChannelLayout stereo = AV_CHANNEL_LAYOUT_STEREO;
	if ((*err = swr_alloc_set_opts2(&d->swr, &stereo, AV_SAMPLE_FMT_FLT, d->rate,
			&d->cc->ch_layout, d->cc->sample_fmt, d->rate, 0, NULL)) < 0) goto fail;
	if ((*err = swr_init(d->swr)) < 0) goto fail;
	if (st->duration != AV_NOPTS_VALUE)
		d->length = av_rescale_q(st->duration, st->time_base, (AVRational){1, d->rate});
	else if (d->fmt->duration != AV_NOPTS_VALUE)
		d->length = av_rescale(d->fmt->duration, d->rate, AV_TIME_BASE);
	d->pkt = av_packet_alloc();
	d->frame = av_frame_alloc();
	return d;
fail:
	mp_close(d);
	return NULL;
}

// mp_frame gets the next decoded frame: 0 on success, AVERROR_EOF at the
// end, another negative number on an error.
static int mp_frame(mp_dec *d) {
	for (;;) {
		int r = avcodec_receive_frame(d->cc, d->frame);
		if (r != AVERROR(EAGAIN)) return r;
		if (d->eof) return AVERROR_EOF;
		r = av_read_frame(d->fmt, d->pkt);
		if (r == AVERROR_EOF) {
			d->eof = 1;
			avcodec_send_packet(d->cc, NULL); // drain
			continue;
		}
		if (r < 0) return r;
		if (d->pkt->stream_index == d->stream) {
			r = avcodec_send_packet(d->cc, d->pkt);
			av_packet_unref(d->pkt);
			// A broken packet is skipped, like a hole in an Opus file.
			if (r < 0 && r != AVERROR(EAGAIN) && r != AVERROR_INVALIDDATA) return r;
		} else {
			av_packet_unref(d->pkt);
		}
	}
}

// mp_read fills out with up to max stereo frames of interleaved floats and
// says how many it wrote: 0 at the end, negative on an error.
static int mp_read(mp_dec *d, float *out, int max) {
	uint8_t *o = (uint8_t *)out;
	// Whatever the resampler kept from the last frame comes first.
	int n = swr_convert(d->swr, &o, max, NULL, 0);
	if (n != 0) return n;
	for (;;) {
		int r = mp_frame(d);
		if (r == AVERROR_EOF) return 0;
		if (r < 0) return r;
		if (d->skip_to >= 0 && d->frame->pts != AV_NOPTS_VALUE) {
			int64_t start = av_rescale_q(d->frame->pts, d->fmt->streams[d->stream]->time_base, (AVRational){1, d->rate});
			int64_t end = start + d->frame->nb_samples;
			if (end <= d->skip_to) {
				av_frame_unref(d->frame);
				continue;
			}
			if (d->skip_to > start) swr_drop_output(d->swr, (int)(d->skip_to - start));
			d->skip_to = -1;
		}
		n = swr_convert(d->swr, &o, max, (const uint8_t **)d->frame->extended_data, d->frame->nb_samples);
		av_frame_unref(d->frame);
		if (n != 0) return n;
	}
}

// mp_codec names what a stream is coded in: "mp3", "aac", "vorbis", ...
static const char *mp_codec(mp_dec *d) { return avcodec_get_name(d->cc->codec_id); }

// mp_bitrate is the stream's bit rate in bit/s, 0 when FFmpeg cannot tell.
static int64_t mp_bitrate(mp_dec *d) {
	return d->cc->bit_rate > 0 ? d->cc->bit_rate : d->fmt->bit_rate > 0 ? d->fmt->bit_rate : 0;
}

static int mp_seek(mp_dec *d, int64_t sample) {
	int64_t ts = av_rescale_q(sample, (AVRational){1, d->rate}, d->fmt->streams[d->index]->time_base);
	int r = av_seek_frame(d->fmt, d->index, ts, AVSEEK_FLAG_BACKWARD);
	if (r < 0) return r;
	avcodec_flush_buffers(d->cc);
	// Throw away what the resampler still holds from before the seek.
	swr_close(d->swr);
	if ((r = swr_init(d->swr)) < 0) return r;
	d->eof = 0;
	d->skip_to = sample;
	return 0;
}

// Tags, read straight from the file: FFmpeg reads only the header and, for
// an APEv2 tag, the end of the file - never the audio in between.
static AVFormatContext *mp_tag_open(uintptr_t h) {
	int bufsize = 16384;
	uint8_t *buf = av_malloc(bufsize);
	AVIOContext *io = avio_alloc_context(buf, bufsize, 0, (void *)h, mp_io_read, NULL, mp_io_seek);
	AVFormatContext *fmt = avformat_alloc_context();
	fmt->pb = io;
	if (avformat_open_input(&fmt, NULL, NULL, NULL) < 0) {
		// fmt is freed by the failed open, the custom io is not.
		av_freep(&io->buffer);
		avio_context_free(&io);
		return NULL;
	}
	return fmt;
}

static void mp_tag_close(AVFormatContext *fmt) {
	AVIOContext *io = fmt->pb;
	avformat_close_input(&fmt);
	av_freep(&io->buffer);
	avio_context_free(&io);
}

// mp_tag is one tag, NULL when the file has none by that name. Names are
// matched ignoring case: APEv2 writes "Artist", FFmpeg's ASF reader "artist".
static const char *mp_tag(AVFormatContext *fmt, const char *key) {
	AVDictionaryEntry *e = av_dict_get(fmt->metadata, key, NULL, 0);
	for (unsigned i = 0; !e && i < fmt->nb_streams; i++)
		e = av_dict_get(fmt->streams[i]->metadata, key, NULL, 0);
	return e ? e->value : NULL;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"runtime/cgo"
	"strconv"
	"strings"
	"unsafe"

	"github.com/gopxl/beep/v2"
)

func init() {
	// Ogg too, though beep has a Vorbis decoder in Go: its Seek
	// (jfreymuth/oggvorbis SetPosition) goes back to the file's start and
	// reads every page header up to the place. A seek to 200 s of a
	// 7-minute song took 3 848 reads across 8.7 MB; FFmpeg searches by
	// bisection, 19 reads and 370 KB. The engine seeks under its lock with
	// 0.5 s of patience per block, from a share or another player: a
	// member of a virtual player joining mid-song froze the sound and the
	// window, gave up, and the leader paused (14.12.2026, an Ogg off SMB
	// on a Windows PC). FFmpeg also plays Opus or FLAC in an .ogg.
	//
	// WavPack is not here for the same reason: its demuxer has no seek of its
	// own (AVFMT_GENERIC_INDEX), and only finds places it has read past.
	for _, ext := range []string{".m4a", ".m4b", ".mp4", ".aac", ".ape", ".wma", ".mpc", ".ogg", ".oga",
		".aif", ".aiff", ".aifc", ".tta", ".webm", ".mka"} {
		decoders[ext] = decodeFFmpeg
	}
}

type ffmpegDecoder struct {
	d *C.mp_dec
	// r is what FFmpeg reads the song from, handed to C behind a handle.
	r   cgo.Handle
	buf []float32
	pos int
	err error
}

func decodeFFmpeg(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
	dec := &ffmpegDecoder{r: cgo.NewHandle(r)}
	var cerr C.int
	d := C.mp_open(C.uintptr_t(dec.r), 0, nil, &cerr)
	if d == nil {
		dec.r.Delete()
		return nil, beep.Format{}, fmt.Errorf("not a readable file (FFmpeg error %d)", int(cerr))
	}
	dec.d = d
	return dec, beep.Format{SampleRate: beep.SampleRate(d.rate), NumChannels: 2, Precision: 4}, nil
}

// decodeLive opens a radio stream, read from r as it arrives. format is the
// FFmpeg demuxer the server's Content-Type points to, "" to let FFmpeg tell
// from the data. The decoder cannot seek and has no length.
func decodeLive(r io.Reader, format string) (*ffmpegDecoder, beep.SampleRate, error) {
	dec := &ffmpegDecoder{r: cgo.NewHandle(r)}
	var cf *C.char
	if format != "" {
		cf = C.CString(format)
		defer C.free(unsafe.Pointer(cf))
	}
	var cerr C.int
	d := C.mp_open(C.uintptr_t(dec.r), 1, cf, &cerr)
	if d == nil {
		dec.r.Delete()
		return nil, 0, fmt.Errorf("not a stream that can be played (FFmpeg error %d)", int(cerr))
	}
	dec.d = d
	return dec, beep.SampleRate(d.rate), nil
}

// codec and bitrate describe an open stream, for the Sources tab.
func (f *ffmpegDecoder) codec() string { return C.GoString(C.mp_codec(f.d)) }
func (f *ffmpegDecoder) bitrate() int  { return int(C.mp_bitrate(f.d)) }

func (f *ffmpegDecoder) Stream(samples [][2]float64) (int, bool) {
	if f.d == nil || f.err != nil {
		return 0, false
	}
	if cap(f.buf) < 2*len(samples) {
		f.buf = make([]float32, 2*len(samples))
	}
	n := 0
	for n < len(samples) {
		buf := f.buf[:2*(len(samples)-n)]
		got := int(C.mp_read(f.d, (*C.float)(unsafe.Pointer(&buf[0])), C.int(len(samples)-n)))
		if got < 0 {
			f.err = fmt.Errorf("ffmpeg decode error %d", got)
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
		f.pos += got
	}
	return n, n > 0
}

func (f *ffmpegDecoder) Err() error { return f.err }

func (f *ffmpegDecoder) Len() int {
	if f.d == nil {
		return 0
	}
	return int(f.d.length)
}

func (f *ffmpegDecoder) Position() int { return f.pos }

func (f *ffmpegDecoder) Seek(p int) error {
	if f.d == nil {
		return errors.New("ffmpeg decoder closed")
	}
	if r := C.mp_seek(f.d, C.int64_t(p)); r < 0 {
		return fmt.Errorf("ffmpeg seek error %d", int(r))
	}
	f.pos = p
	return nil
}

func (f *ffmpegDecoder) Close() error {
	if f.d != nil {
		C.mp_close(f.d)
		f.r.Delete()
		f.d = nil
	}
	return nil
}

// Tags are the tags of a file as ReadTags finds them.
type Tags struct {
	Artist, AlbumArtist, Title, Album string
	Track                             int
}

// TagsByFFmpeg says whether a file's tags are for ReadTags rather than for
// dhowden/tag, which knows neither APEv2 tags (ape, mpc, tta) nor those of
// WMA, AIFF and Matroska.
func TagsByFFmpeg(name string) bool {
	switch Ext(name) {
	case ".ape", ".wma", ".mpc", ".tta", ".aif", ".aiff", ".aifc", ".webm", ".mka":
		return true
	}
	return false
}

// ReadTags reads a file's tags with FFmpeg, from r as it goes: only the
// header and the tag itself are read. ok is false when FFmpeg cannot make
// sense of the file.
func ReadTags(r io.ReadSeeker) (t Tags, ok bool) {
	h := cgo.NewHandle(r)
	defer h.Delete()
	ctx := C.mp_tag_open(C.uintptr_t(h))
	if ctx == nil {
		return t, false
	}
	defer C.mp_tag_close(ctx)
	get := func(key string) string {
		k := C.CString(key)
		defer C.free(unsafe.Pointer(k))
		if v := C.mp_tag(ctx, k); v != nil {
			return C.GoString(v)
		}
		return ""
	}
	t.Artist = get("artist")
	t.AlbumArtist = get("album_artist")
	if t.AlbumArtist == "" {
		t.AlbumArtist = get("album artist") // APEv2
	}
	t.Title = get("title")
	t.Album = get("album")
	// "3" or "3/12"
	n, _, _ := strings.Cut(get("track"), "/")
	t.Track, _ = strconv.Atoi(strings.TrimSpace(n))
	return t, true
}
