package scan

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"multiplayer/internal/db"
	"multiplayer/internal/source"
)

// tagged is an MP3 with the title "Hello" in an ID3v2.3 tag.
func tagged() []byte {
	text := append([]byte{0}, "Hello"...)
	frame := append([]byte{'T', 'I', 'T', '2', 0, 0, 0, byte(len(text)), 0, 0}, text...)
	head := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, byte(len(frame))}
	return append(append(head, frame...), make([]byte, 2000)...)
}

// shakyFS is a share with one song that can stop delivering, at the opening
// of the file or while it is read.
type shakyFS struct{ openErr, readErr error }

func (f *shakyFS) ReadDir(string) ([]source.Entry, error) {
	return []source.Entry{{Name: "a.mp3", Size: 2000, ModTime: time.Unix(1000, 0)}}, nil
}

func (f *shakyFS) Open(string) (io.ReadSeekCloser, error) {
	if f.openErr != nil {
		return nil, f.openErr
	}
	return &shakyFile{Reader: bytes.NewReader(tagged()), err: f.readErr}, nil
}

func (f *shakyFS) Close() error { return nil }

type shakyFile struct {
	*bytes.Reader
	err error
}

func (f *shakyFile) Read(p []byte) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	return f.Reader.Read(p)
}

func (f *shakyFile) Close() error { return nil }

// A share that drops out while tags are read must not leave its songs
// without a title for good: the next scan reads them again.
func TestTagsReadAgainAfterAFailure(t *testing.T) {
	gone := errors.New("connection reset")
	for name, fs := range map[string]*shakyFS{"open": {openErr: gone}, "read": {readErr: gone}} {
		t.Run(name, func(t *testing.T) {
			d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			id, _ := d.AddSource("smb://nas/music", "", "")
			src, _ := d.Source(id)
			s := New(d, slog.New(slog.NewTextHandler(io.Discard, nil)))
			title := func(gen int64) string {
				w := &walker{s: s, ctx: context.Background(), fs: fs, src: src, gen: gen, skipped: map[string]int{}}
				if err := w.folder(0, "", "music", 0); err != nil {
					t.Fatal(err)
				}
				tr, err := d.OwnTrack(id, "a.mp3")
				if err != nil {
					t.Fatal(err)
				}
				return tr.Title
			}
			if got := title(1); got != "" {
				t.Fatalf("title %q from a file that could not be read", got)
			}
			fs.openErr, fs.readErr = nil, nil
			if got := title(2); got != "Hello" {
				t.Errorf("title %q once the share is back, want Hello", got)
			}
			// Read once, the song is left alone.
			fs.openErr = gone
			if got := title(3); got != "Hello" {
				t.Errorf("title %q after a scan that found nothing new, want Hello", got)
			}
		})
	}
}

// bigFS is a flat folder of many songs, each slow to open.
type bigFS struct {
	shakyFS
	opened atomic.Int32
}

func (f *bigFS) ReadDir(string) ([]source.Entry, error) {
	out := make([]source.Entry, 1000)
	for i := range out {
		out[i] = source.Entry{Name: strconv.Itoa(i) + ".mp3", Size: 2000, ModTime: time.Unix(1000, 0)}
	}
	return out, nil
}

func (f *bigFS) Open(name string) (io.ReadSeekCloser, error) {
	f.opened.Add(1)
	time.Sleep(5 * time.Millisecond)
	return f.shakyFS.Open(name)
}

// A scan stopped in a big folder ends with the files it is reading, and
// leaves the folder as it was: not a thousand songs without a title.
func TestStopInABigFolder(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	id, _ := d.AddSource("smb://nas/music", "", "")
	src, _ := d.Source(id)
	s := New(d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	fs := &bigFS{}
	w := &walker{s: s, ctx: ctx, fs: fs, src: src, gen: 1, skipped: map[string]int{}}
	time.AfterFunc(50*time.Millisecond, cancel)
	if err := w.folder(0, "", "music", 0); !errors.Is(err, context.Canceled) {
		t.Errorf("the scan ended with %v, want cancelled", err)
	}
	if n := fs.opened.Load(); n > 200 {
		t.Errorf("%d files read after the scan was stopped", n)
	}
	if _, err := d.OwnTrack(id, "0.mp3"); err == nil {
		t.Error("songs of a folder not read to its end were stored")
	}
}
