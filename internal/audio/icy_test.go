package audio

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
)

// icyBlock is one metadata block as a station sends it: a length byte, then
// the text padded with zeros to a multiple of 16. "" is the empty block.
func icyBlock(title string) []byte {
	if title == "" {
		return []byte{0}
	}
	text := []byte("StreamTitle='" + title + "';StreamUrl='';")
	n := (len(text) + 15) / 16
	out := append([]byte{byte(n)}, text...)
	return append(out, make([]byte, n*16-len(text))...)
}

// withICY puts a metadata block after every `every` bytes of audio: the
// title in the first, and empty ones after.
func withICY(audio []byte, every int, titles ...string) []byte {
	var b bytes.Buffer
	for i := 0; len(audio) >= every; i++ {
		b.Write(audio[:every])
		audio = audio[every:]
		t := ""
		if i < len(titles) {
			t = titles[i]
		}
		b.Write(icyBlock(t))
	}
	b.Write(audio)
	return b.Bytes()
}

func TestICYReaderTakesOutTheMetadata(t *testing.T) {
	audio := bytes.Repeat([]byte("0123456789"), 100)
	stream := withICY(audio, 64, "First", "", "Second")
	var titles []string
	// One byte at a time: every block boundary falls in the middle of a read.
	r := newICYReader(iotest.OneByteReader(bytes.NewReader(stream)), 64, func(s string) { titles = append(titles, s) })
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, audio) {
		t.Fatalf("audio came out changed: %d bytes, want %d", len(got), len(audio))
	}
	if strings.Join(titles, "|") != "First|Second" {
		t.Fatalf("titles = %q", titles)
	}
}

func TestICYReaderWithoutMetadata(t *testing.T) {
	r := newICYReader(strings.NewReader("plain"), 0, nil)
	got, _ := io.ReadAll(r)
	if string(got) != "plain" {
		t.Fatalf("got %q", got)
	}
}

func TestStreamTitle(t *testing.T) {
	for _, c := range []struct{ meta, want string }{
		{"StreamTitle='Artist - Title';StreamUrl='';", "Artist - Title"},
		{"StreamTitle='Don't Stop Me Now';", "Don't Stop Me Now"},
		{"StreamTitle='Grüezi';", "Grüezi"},
		{"StreamTitle='Gr\xfcezi mitenand';", "Grüezi mitenand"}, // Latin-1
		{"StreamTitle='';", ""},
	} {
		got, ok := streamTitle(c.meta)
		if !ok || got != c.want {
			t.Errorf("streamTitle(%q) = %q, %v; want %q", c.meta, got, ok, c.want)
		}
	}
	if _, ok := streamTitle("StreamUrl='x';"); ok {
		t.Error("a block without a title has one")
	}
}

func TestICYConnSpeaksHTTP(t *testing.T) {
	server, client := net.Pipe()
	go func() {
		io.WriteString(server, "ICY 200 OK\r\nicy-name: Old Server\r\nContent-Type: audio/mpeg\r\n\r\naudio")
		server.Close()
	}()
	resp, err := http.ReadResponse(bufio.NewReader(newICYConn(client)), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || resp.Header.Get("icy-name") != "Old Server" || string(body) != "audio" {
		t.Fatalf("status %d, name %q, body %q", resp.StatusCode, resp.Header.Get("icy-name"), body)
	}
}

func TestICYConnLeavesHTTPAlone(t *testing.T) {
	server, client := net.Pipe()
	go func() {
		io.WriteString(server, "HTTP/1.0 200 OK\r\nContent-Type: audio/mpeg\r\n\r\nx")
		server.Close()
	}()
	resp, err := http.ReadResponse(bufio.NewReader(newICYConn(client)), nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("resp %v, err %v", resp, err)
	}
}

func TestFromPlaylist(t *testing.T) {
	base, _ := url.Parse("http://radio.example/listen/list.pls")
	for _, c := range []struct{ list, want string }{
		{"[playlist]\nNumberOfEntries=2\nFile1=http://a.example/stream\nTitle1=A\nFile2=http://b.example/stream\n", "http://a.example/stream"},
		{"#EXTM3U\n#EXTINF:-1,Radio\nhttps://a.example/live.mp3?type=http&nocache=1\n", "https://a.example/live.mp3?type=http&nocache=1"},
		{"\r\n# comment\r\nstream.mp3\r\n", "http://radio.example/listen/stream.mp3"},
	} {
		got, err := fromPlaylist(strings.NewReader(c.list), base)
		if err != nil || got != c.want {
			t.Errorf("fromPlaylist(%q) = %q, %v; want %q", c.list, got, err, c.want)
		}
	}
	if _, err := fromPlaylist(strings.NewReader("#EXTM3U\n#EXT-X-VERSION:3\nchunk.ts\n"), base); err == nil {
		t.Error("an HLS playlist was taken")
	}
	if _, err := fromPlaylist(strings.NewReader("[playlist]\nNumberOfEntries=0\n"), base); err == nil {
		t.Error("an empty playlist named a stream")
	}
}

func TestDemuxerFor(t *testing.T) {
	for ct, want := range map[string]string{
		"audio/mpeg": "mp3", "audio/aacp": "aac", "application/ogg": "ogg", "audio/ogg": "ogg",
		"application/octet-stream": "", "": "",
	} {
		if got := demuxerFor(mediaType(ct)); got != want {
			t.Errorf("demuxerFor(%q) = %q, want %q", ct, got, want)
		}
	}
	if mediaType("Audio/MPEG; charset=x") != "audio/mpeg" {
		t.Error("mediaType keeps the parameters or the case")
	}
}
