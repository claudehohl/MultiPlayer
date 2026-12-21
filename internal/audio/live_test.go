package audio

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The stations below serve the tone fixtures: one second of silence, two of
// a 440 Hz tone, one of silence (see ffmpeg_test.go). tone.mp3, tone.aac
// (ADTS) and tone.ogg (Vorbis) were made from tone.m4a by the ffmpeg command
// line; tone.opus is Ogg too.
var stations = []struct {
	file, contentType, codec string
}{
	{"tone.mp3", "audio/mpeg", "mp3"},
	{"tone.aac", "audio/aacp", "aac"},
	{"tone.ogg", "application/ogg", "vorbis"},
	{"tone.opus", "audio/ogg", "opus"},
	// A server that does not say what it sends: FFmpeg has to tell.
	{"tone.mp3", "application/octet-stream", "mp3"},
}

const testMetaint = 1000

// radio serves a file the way an Icecast server does: with ICY metadata when
// asked for it, the title in the first block. It sends the file once and
// hangs up. conns counts the connections.
func radio(t *testing.T, file, contentType string) (url string, conns *atomic.Int32) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	conns = new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conns.Add(1)
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("icy-name", "Test Radio")
		w.Header().Set("icy-br", "64")
		body := data
		if r.Header.Get("Icy-MetaData") == "1" {
			w.Header().Set("icy-metaint", "1000")
			body = withICY(data, testMetaint, "Tester - Tone")
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/stream", conns
}

func TestProbeStream(t *testing.T) {
	for _, st := range stations {
		url, _ := radio(t, st.file, st.contentType)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		info, err := ProbeStream(ctx, url)
		cancel()
		if err != nil {
			t.Errorf("%s as %s: %v", st.file, st.contentType, err)
			continue
		}
		if info.Codec != st.codec || info.Name != "Test Radio" || info.Bitrate != 64 || info.Title != "Tester - Tone" {
			t.Errorf("%s as %s: info = %+v", st.file, st.contentType, info)
		}
	}
}

func TestProbeStreamThroughAPlaylist(t *testing.T) {
	stream, _ := radio(t, "tone.mp3", "audio/mpeg")
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/x-scpls")
		w.Write([]byte("[playlist]\nNumberOfEntries=1\nFile1=" + stream + "\n"))
	}))
	defer list.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if info, err := ProbeStream(ctx, list.URL+"/radio.pls"); err != nil || info.Codec != "mp3" {
		t.Fatalf("info %+v, err %v", info, err)
	}
}

func TestProbeStreamSaysWhatIsWrong(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := ProbeStream(ctx, srv.URL+"/gone")
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v, want the 404", err)
	}
}

// listen plays a station the way the engine does - small blocks, many times
// a second - until until says stop or the time is up. It returns the loudest
// level heard.
func listen(s *Song, d time.Duration, until func(level float64) bool) float64 {
	buf := make([][2]float64, 441)
	loudest := 0.0
	for end := time.Now().Add(d); time.Now().Before(end); {
		if n := s.fill(buf); n != len(buf) {
			panic("a station ran out")
		}
		for _, x := range buf {
			loudest = max(loudest, level(x))
		}
		if until != nil && until(loudest) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return loudest
}

func status(s *Song) Status {
	var st Status
	s.live.status(&st)
	return st
}

func TestLiveBuffersThenPlays(t *testing.T) {
	url, conns := radio(t, "tone.mp3", "audio/mpeg")
	s := LoadLive(1, "Test", url)
	defer s.close()
	if conns.Load() != 0 {
		t.Fatal("a station connects before it is played")
	}
	if !s.Live() || s.Length() != 0 {
		t.Fatal("not a live song")
	}
	// The first read only starts it: there is nothing yet, so silence. (The
	// test server is so quick that a moment later the prebuffer is full.)
	buf := make([][2]float64, 441)
	s.fill(buf)
	for _, x := range buf {
		if level(x) != 0 {
			t.Fatal("sound before the prebuffer")
		}
	}
	if !status(s).Buffering {
		t.Fatal("not buffering at the start")
	}
	if l := listen(s, 8*time.Second, func(l float64) bool { return l > 0.02 }); l <= 0.02 {
		t.Fatalf("the tone never came, loudest %v", l)
	}
	// No StreamErr check: the test station hangs up after its file, which
	// the song notes while it still plays what it has.
	st := status(s)
	if st.Buffering || st.StreamTitle != "Tester - Tone" || st.BufferTarget != liveAhead {
		t.Fatalf("status = %+v", st)
	}
	if s.seek(0) != nil {
		t.Fatal("seeking a station fails rather than doing nothing")
	}
}

func TestLiveConnectsAgain(t *testing.T) {
	// The station hangs up after four seconds; the song goes on and calls
	// again.
	url, conns := radio(t, "tone.mp3", "audio/mpeg")
	s := LoadLive(1, "Test", url)
	defer s.close()
	listen(s, 8*time.Second, func(float64) bool { return conns.Load() >= 2 })
	if conns.Load() < 2 {
		t.Fatalf("%d connections, want a second one", conns.Load())
	}
}

func TestLiveStartsOverAfterAPause(t *testing.T) {
	url, conns := radio(t, "tone.mp3", "audio/mpeg")
	s := LoadLive(1, "Test", url)
	defer s.close()
	listen(s, 8*time.Second, func(float64) bool { return !status(s).Buffering })
	before := conns.Load()
	// Nobody reads: paused.
	time.Sleep(liveIdle + 500*time.Millisecond)
	buf := make([][2]float64, 441)
	s.fill(buf)
	if st := status(s); !st.Buffering || st.Buffered != 0 {
		t.Fatalf("after a pause the old buffer plays on: %+v", st)
	}
	listen(s, 5*time.Second, func(float64) bool { return conns.Load() > before })
	if conns.Load() <= before {
		t.Fatal("no new connection after the pause")
	}
}

func TestLiveSaysWhyItIsSilent(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL + "/gone"
	srv.Close()
	s := LoadLive(1, "Test", url)
	defer s.close()
	listen(s, 5*time.Second, func(float64) bool { return status(s).StreamErr != "" })
	if st := status(s); st.StreamErr == "" || !st.Buffering {
		t.Fatalf("status = %+v", st)
	}
}

func TestLiveInTheEngine(t *testing.T) {
	url, _ := radio(t, "tone.mp3", "audio/mpeg")
	e := NewEngine()
	s := LoadLive(7, "Test", url)
	e.Play(s, Replace)
	out := make([][2]float64, 441)
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		e.Stream(out)
		if st := e.Status(); !st.Buffering {
			break
		}
	}
	st := e.Status()
	if st.Current != 7 || !st.Live || st.Buffering {
		t.Fatalf("status = %+v", st)
	}
	// Seek and Restart leave a station alone.
	if err := e.Seek(time.Second); err != nil {
		t.Fatal(err)
	}
	e.Restart()
	select {
	case ev := <-e.Events():
		t.Fatalf("a station ended: %+v", ev)
	default:
	}
	e.Stop()
}
