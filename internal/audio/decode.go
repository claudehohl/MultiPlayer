// Package audio plays songs.
//
// A song is read from its source as it plays, through a stream that keeps
// about 30 seconds of it ahead in memory (package stream): a share that stops
// answering for a moment - a server spinning up its disks - goes unheard,
// and a mix of a gigabyte costs no more memory than a pop song.
package audio

import (
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/flac"
	"github.com/gopxl/beep/v2/mp3"
	"github.com/gopxl/beep/v2/wav"

	"multiplayer/internal/stream"
)

// noClose is a song's reader as the decoders want it. mp3 and vorbis ask for
// an io.ReadCloser, and io.NopCloser would hide the Seek without which they
// cannot seek at all. The decoders do not close it: the song does.
type noClose struct{ io.ReadSeeker }

func (noClose) Close() error { return nil }

// Opener opens a song's file, to be read as it plays (see package stream).
type Opener = stream.Opener

type decodeFunc func(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error)

// decoders is every format that can be played, by lower-case extension. A
// new format is one entry here - opus.go adds its own - and the scanner picks
// it up from Supported.
var decoders = map[string]decodeFunc{
	".mp3": func(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
		return mp3.Decode(noClose{r})
	},
	".flac": func(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
		return flac.Decode(noClose{r})
	},
	".wav": func(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
		return wav.Decode(noClose{r})
	},
}

// otherAudio are audio formats that cannot be played yet. The scanner counts
// them, so the Sources tab can say what was left out instead of leaving
// someone to wonder where their music went.
var otherAudio = map[string]bool{
	".alac": true, ".aif": true, ".aiff": true, ".wv": true, ".dsf": true,
}

// Ext is a file name's extension as the registry knows it.
func Ext(name string) string { return strings.ToLower(path.Ext(name)) }

// Supported says whether a file can be played.
func Supported(name string) bool { _, ok := decoders[Ext(name)]; return ok }

// Unplayable says whether a file is audio that cannot be played.
func Unplayable(name string) bool { return otherAudio[Ext(name)] }

// decode opens a song for playing from r.
func decode(name string, r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
	d, ok := decoders[Ext(name)]
	if !ok {
		return nil, beep.Format{}, fmt.Errorf("%s: format not supported", name)
	}
	s, f, err := d(r)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("%s: %w", name, err)
	}
	return s, f, nil
}
