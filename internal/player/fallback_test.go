package player

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"multiplayer/internal/audio"
	"multiplayer/internal/db"
	"multiplayer/internal/source"
)

// tone is a WAV of a constant level, at the output rate.
func tone(d time.Duration) []byte {
	var pcm bytes.Buffer
	for range audio.SampleRate.N(d) {
		binary.Write(&pcm, binary.LittleEndian, [2]int16{16000, 16000})
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+pcm.Len()))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(2), uint32(audio.SampleRate), uint32(audio.SampleRate) * 4, uint16(4), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(pcm.Len()))
	b.Write(pcm.Bytes())
	return b.Bytes()
}

// memFS serves every name as the same song, from memory.
type memFS struct{ data []byte }

type memFile struct{ *bytes.Reader }

func (memFile) Close() error { return nil }

func (memFS) ReadDir(string) ([]source.Entry, error) { return nil, errors.New("no") }
func (f memFS) Open(string) (io.ReadSeekCloser, error) {
	return memFile{bytes.NewReader(f.data)}, nil
}
func (memFS) Close() error { return nil }

// fallbackRig is a player with songs 1 and 2 on a "home" share and songs on
// a "guest" share, both served from memory.
type fallbackRig struct {
	*Player
	t             *testing.T
	eng           *audio.Engine
	home, guest   []int64
	homeS, guestS int64
}

func newFallbackRig(t *testing.T) *fallbackRig {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	r := &fallbackRig{t: t, eng: audio.NewEngine()}
	song := tone(20 * time.Second)
	b := &db.Bounds{Duration: 20 * time.Second, End: 20 * time.Second}
	add := func(url string, names ...string) (int64, []int64) {
		src, err := d.AddSource(url, "", "")
		if err != nil {
			t.Fatal(err)
		}
		fb, err := d.BeginFolder(src, 0, "", url, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if err := fb.Put(db.Track{Path: n, Filename: n + ".wav", Size: int64(len(song)), Bounds: b}); err != nil {
				t.Fatal(err)
			}
		}
		if err := fb.Commit(); err != nil {
			t.Fatal(err)
		}
		tracks, _ := d.FolderTracks(fb.ID)
		var ids []int64
		for _, tr := range tracks {
			ids = append(ids, tr.ID)
		}
		return src, ids
	}
	r.homeS, r.home = add("smb://nas/home", "a", "b")
	r.guestS, r.guest = add("smb://phone/guest", "x", "y")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r.Player = New(ctx, d, r.eng, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.fs[r.homeS] = memFS{song}
	r.fs[r.guestS] = memFS{song}
	t.Cleanup(func() { source.ForgetUnreliable("src:" + itoa(r.guestS)) })
	return r
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// play lets the engine play d, as a sound card would ask for it.
func (r *fallbackRig) play(d time.Duration) {
	buf := make([][2]float64, 512)
	for n := audio.SampleRate.N(d); n > 0; n -= len(buf) {
		r.eng.Stream(buf)
	}
}

func (r *fallbackRig) playing(id int64) {
	r.t.Helper()
	waitFor(r.t, "the song to play", func() bool { return r.eng.Status().Current == id })
}

func (r *fallbackRig) fallBack(id int64) {
	r.do(func() { r.Player.fallBack(id, false) })
}

// A guest's song chosen in place of one playing; its source fails: the one
// before comes back where it was, and the guest's other song is skipped.
func TestFallBackToTheSongBefore(t *testing.T) {
	r := newFallbackRig(t)
	r.Append([]int64{r.home[0], r.guest[0], r.guest[1], r.home[1]})
	r.JumpTo(0)
	r.playing(r.home[0])
	r.play(3 * time.Second)
	r.JumpTo(1)
	r.playing(r.guest[0])
	r.play(2 * time.Second)
	r.fallBack(r.guest[0])
	r.playing(r.home[0])
	if st := r.eng.Status(); st.Position < 2900*time.Millisecond || st.Position > 3200*time.Millisecond {
		t.Errorf("back at %v, want about 3 s", st.Position)
	}
	if v := r.View(); v.Playing != 0 {
		t.Errorf("row %d heard, want 0", v.Playing)
	}
	if !r.Unreliable(r.guest[1]) || r.Unreliable(r.home[1]) {
		t.Error("the guest's share is not marked, or the home share is")
	}
	// The next button passes over the guest's songs to the next home song.
	r.Next()
	r.playing(r.home[1])
	if v := r.View(); v.Playing != 3 {
		t.Errorf("row %d heard, want 3", v.Playing)
	}
}

// A song of a marked source tapped on is tried all the same, and takes the
// mark off when it loads.
func TestTappedSongTriesAMarkedSource(t *testing.T) {
	r := newFallbackRig(t)
	r.Append([]int64{r.home[0], r.guest[0], r.guest[1]})
	r.JumpTo(0)
	r.playing(r.home[0])
	r.MarkUnreliable(r.guest[0])
	r.JumpTo(2)
	r.playing(r.guest[1])
	if r.Unreliable(r.guest[0]) {
		t.Error("the mark stayed on a source whose song was tapped on and plays")
	}
	r.MarkUnreliable(r.guest[0])
	r.PlayNow(r.guest[0])
	r.playing(r.guest[0])
	if r.Unreliable(r.guest[0]) {
		t.Error("the mark stayed after a song of the source was played now")
	}
}

// A spontaneous song of a guest fails: the interrupted one comes back.
func TestFallBackFromASpontaneousSong(t *testing.T) {
	r := newFallbackRig(t)
	r.Append([]int64{r.home[0], r.home[1]})
	r.JumpTo(0)
	r.playing(r.home[0])
	r.play(2 * time.Second)
	r.PlayNow(r.guest[0])
	r.playing(r.guest[0])
	r.fallBack(r.guest[0])
	r.playing(r.home[0])
	if r.View().Playing != 1 || r.eng.Status().Paused { // the spontaneous song sits above it
		t.Error("the interrupted song did not come back playing")
	}
}

// Nothing played before the guest's song: it pauses.
func TestFallBackPauses(t *testing.T) {
	r := newFallbackRig(t)
	r.Append([]int64{r.guest[0], r.home[0]})
	r.JumpTo(0)
	r.playing(r.guest[0])
	r.fallBack(r.guest[0])
	if st := r.eng.Status(); !st.Paused || st.Current != r.guest[0] {
		t.Errorf("status %+v, want the guest's song paused", st)
	}
}

// After Close nothing is written: a save the fade asked for comes after
// the database is closed, and must not try.
func TestNoSaveAfterClose(t *testing.T) {
	r := newFallbackRig(t)
	r.Append([]int64{r.home[0]})
	r.Save()
	r.Close()
	r.Append([]int64{r.home[1]})
	r.Save()
	if w, _ := r.db.Walze(); len(w) != 1 {
		t.Errorf("walze in the database %v, want the one song saved before Close", w)
	}
	r.db.Close()
	r.Save() // would log "database is closed"; must return quietly
}
