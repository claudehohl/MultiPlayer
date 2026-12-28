package scan

import (
	"errors"
	"io"
)

// A tag reader sees only the start and the end of a file: tags live there,
// and nowhere else. The tag libraries believe the sizes a file claims, and a
// broken ID3v2 header can claim 256 MB, which they then read into memory -
// sixteen readers at once did that to a Pi 3 until the kernel killed the
// player. A cover picture bigger than the head is lost with its tag; the
// song is still found, by its file name.
const (
	tagHead = 4 << 20 // ID3v2, FLAC and Ogg headers, MP4 atoms, APE and WMA headers
	tagTail = 1 << 20 // ID3v1, APEv2 and AIFF's ID3v2, which has the cover in it
)

var errTagWindow = errors.New("read past the tag window")

type tagWindow struct {
	r         io.ReadSeeker
	size, pos int64
}

// newTagWindow wraps r, which must be at its start. A file too small to have
// a middle worth hiding is returned as it is.
func newTagWindow(r io.ReadSeeker) io.ReadSeeker {
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return r
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil || size <= tagHead+tagTail {
		return r
	}
	return &tagWindow{r: r, size: size}
}

func (w *tagWindow) Read(p []byte) (int, error) {
	end := w.size
	switch {
	case w.pos >= w.size:
		return 0, io.EOF
	case w.pos < tagHead:
		end = tagHead
	case w.pos < w.size-tagTail:
		return 0, errTagWindow
	}
	if int64(len(p)) > end-w.pos {
		p = p[:end-w.pos]
	}
	n, err := w.r.Read(p)
	w.pos += int64(n)
	return n, err
}

func (w *tagWindow) Seek(off int64, whence int) (int64, error) {
	pos, err := w.r.Seek(off, whence)
	if err == nil {
		w.pos = pos
	}
	return pos, err
}
