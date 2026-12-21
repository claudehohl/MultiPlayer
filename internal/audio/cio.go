package audio

// The Go side of how the C decoders read: FFmpeg (ffmpeg.go) and libopusfile
// (opus.go) read a song, and FFmpeg a file's tags, through these two
// callbacks, from an io.ReadSeeker behind a cgo.Handle - or, for a radio
// stream, from a plain io.Reader that is never asked to seek. They live in a
// file of their own because cgo does not allow C definitions in the preamble
// of a file that exports to C.

// #include <stdint.h>
import "C"

import (
	"io"
	"runtime/cgo"
	"unsafe"
)

// avseekSize is FFmpeg's AVSEEK_SIZE: the seek callback is asked for the
// size of the file instead of to seek.
const avseekSize = 0x10000

//export mpRead
func mpRead(h C.uintptr_t, buf *C.uint8_t, n C.int) C.int {
	r := cgo.Handle(h).Value().(io.Reader)
	k, err := r.Read(unsafe.Slice((*byte)(buf), int(n)))
	switch {
	case k > 0:
		return C.int(k)
	case err == nil || err == io.EOF:
		return 0
	default:
		return -1
	}
}

//export mpSeek
func mpSeek(h C.uintptr_t, off C.int64_t, whence C.int) C.int64_t {
	r := cgo.Handle(h).Value().(io.ReadSeeker)
	if whence == avseekSize {
		cur, err := r.Seek(0, io.SeekCurrent)
		if err != nil {
			return -1
		}
		end, err := r.Seek(0, io.SeekEnd)
		if err != nil {
			return -1
		}
		if _, err := r.Seek(cur, io.SeekStart); err != nil {
			return -1
		}
		return C.int64_t(end)
	}
	pos, err := r.Seek(int64(off), int(whence))
	if err != nil {
		return -1
	}
	return C.int64_t(pos)
}
