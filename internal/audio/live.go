package audio

// Internet radio. A station is a song without an end: it is played from a
// connection that stays open, and it never runs out by itself.
//
// Nothing the network does may reach the audio goroutine: a goroutine of the
// station's own connects, decodes with FFmpeg and fills a buffer of samples
// some seconds ahead, and Engine.Stream only takes from that buffer. When it
// runs dry - the network stalls, the station is reconnected - the song plays
// silence until there is enough again, and the Walze does not move on.
//
// Listening is live. A station that has not been read for a moment, because
// it was paused or a song interrupted it, drops what it had buffered and
// hangs up; when it is read again it connects anew and plays what the station
// sends now, not what it sent before the pause.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gopxl/beep/v2"
)

const (
	// liveAhead is how much of a station is kept decoded ahead: enough to
	// ride out a wobbly WLAN.
	liveAhead = 10 * time.Second
	// livePrebuffer is how much there has to be before it is played, at the
	// start and after the buffer ran dry.
	livePrebuffer = 2 * time.Second
	// liveIdle is how long a station may go unread before it counts as
	// paused: its buffer is old by then, and it starts over live.
	liveIdle = time.Second
	// liveRamp fades the sound in after a stretch of silence, so it does not
	// start with a click.
	liveRamp = 50 * time.Millisecond
	// liveStall ends a connection that has sent nothing for this long: a
	// station that stops sending without hanging up would hold it forever.
	liveStall = 15 * time.Second
	// liveRetryMax is the longest wait between two tries to reach a station.
	liveRetryMax = 30 * time.Second
	// liveChunk is how much is decoded at a time.
	liveChunk = 2048
)

// liveClient fetches the stations. No overall timeout: the answer never ends.
var liveClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return newICYConn(c), nil
		},
		TLSClientConfig:       &tls.Config{CipherSuites: radioCipherSuites()},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	},
}

// radioCipherSuites are Go's own cipher suites and, after them, the ones with
// plain RSA key exchange. Go no longer offers those by itself, but radio
// servers are often old: stream.rabe.ch speaks nothing else and refuses the
// handshake without them. A public radio stream has no secret that forward
// secrecy would protect, and a server that knows better still picks one of
// the good suites first.
func radioCipherSuites() []uint16 {
	var ids []uint16
	for _, s := range tls.CipherSuites() {
		ids = append(ids, s.ID)
	}
	return append(ids,
		tls.TLS_RSA_WITH_AES_256_GCM_SHA384, tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_RSA_WITH_AES_256_CBC_SHA, tls.TLS_RSA_WITH_AES_128_CBC_SHA)
}

// StreamInfo describes a radio station as it sends.
type StreamInfo struct {
	Codec   string // "mp3", "aac", "vorbis", "opus", "flac"
	Bitrate int    // kbit/s, 0 when the station does not say
	Name    string // what the station calls itself, "" when it does not say
	Title   string // what it plays now, "" when it does not say
}

// LoadLive makes a song of a radio station. Nothing connects yet: that
// happens when it is first played, so a station cued on start stays quiet on
// the network too.
func LoadLive(id int64, name, url string) *Song {
	return &Song{ID: id, name: name, live: newLive(url), rate: SampleRate, Measured: true}
}

// ProbeStream connects to a station and decodes a second of it: the Sources
// tab's Test. It says what the station sends.
func ProbeStream(ctx context.Context, url string) (StreamInfo, error) {
	var mu sync.Mutex
	var title string
	st, dec, rate, err := openStation(ctx, url, func(t string) {
		mu.Lock()
		title = t
		mu.Unlock()
	})
	if err != nil {
		return StreamInfo{}, err
	}
	defer st.close()
	defer dec.Close()
	buf := make([][2]float64, 4096)
	for got := 0; got < rate.N(time.Second); {
		n, ok := dec.Stream(buf)
		if !ok {
			if ctx.Err() != nil {
				return StreamInfo{}, ctx.Err()
			}
			if err := dec.Err(); err != nil {
				return StreamInfo{}, err
			}
			return StreamInfo{}, errors.New("the station stopped sending")
		}
		got += n
	}
	info := st.info
	mu.Lock()
	info.Title = title
	mu.Unlock()
	return info, nil
}

// --- the connection ------------------------------------------------------

// station is one connection to a station, ready to decode.
type station struct {
	audio  io.Reader // the answer without its ICY metadata
	format string    // the FFmpeg demuxer the Content-Type names, "" to guess
	info   StreamInfo
	close  func()
}

// openStation connects and opens the decoder. onTitle hears every new title
// the station announces, from the goroutine that reads.
func openStation(ctx context.Context, url string, onTitle func(string)) (*station, *ffmpegDecoder, beep.SampleRate, error) {
	st, err := dial(ctx, url, onTitle)
	if err != nil {
		return nil, nil, 0, err
	}
	dec, rate, err := decodeLive(st.audio, st.format)
	if err != nil {
		st.close()
		return nil, nil, 0, err
	}
	st.info.Codec = dec.codec()
	if st.info.Bitrate == 0 {
		st.info.Bitrate = dec.bitrate() / 1000
	}
	return st, dec, rate, nil
}

// dial asks the station for its stream. A URL that leads to a playlist
// (.m3u, .pls) is followed to the first stream in it.
func dial(ctx context.Context, u string, onTitle func(string)) (*station, error) {
	for hops := 0; ; hops++ {
		ctx, hangUp := context.WithCancel(ctx)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			hangUp()
			return nil, err
		}
		req.Header.Set("Icy-MetaData", "1")
		req.Header.Set("User-Agent", "MultiPlayer")
		resp, err := liveClient.Do(req)
		if err != nil {
			hangUp()
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			hangUp()
			return nil, fmt.Errorf("the station answers %q", resp.Status)
		}
		ct := mediaType(resp.Header.Get("Content-Type"))
		if isPlaylist(ct, resp.Request.URL.Path) {
			next, err := fromPlaylist(resp.Body, resp.Request.URL)
			resp.Body.Close()
			hangUp()
			if err != nil {
				return nil, err
			}
			if hops == 3 {
				return nil, errors.New("one playlist leads to the next, without end")
			}
			u = next
			continue
		}
		stall := time.AfterFunc(liveStall, hangUp)
		body := &watched{r: resp.Body, stall: stall}
		metaint, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("icy-metaint")))
		st := &station{
			audio:  newICYReader(body, metaint, onTitle),
			format: demuxerFor(ct),
			close: func() {
				stall.Stop()
				hangUp()
				resp.Body.Close()
			},
		}
		st.info.Name = text(resp.Header.Get("icy-name"))
		// "128", or "128,128" from some servers.
		br, _, _ := strings.Cut(resp.Header.Get("icy-br"), ",")
		st.info.Bitrate, _ = strconv.Atoi(strings.TrimSpace(br))
		return st, nil
	}
}

// watched is a station's answer that has to keep coming: every read that
// brings something puts off the hang-up a little longer.
type watched struct {
	r     io.Reader
	stall *time.Timer
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if n > 0 {
		w.stall.Reset(liveStall)
	}
	return n, err
}

// mediaType is a Content-Type without its parameters, in lower case.
func mediaType(ct string) string {
	if t, _, err := mime.ParseMediaType(ct); err == nil {
		return t
	}
	t, _, _ := strings.Cut(ct, ";")
	return strings.ToLower(strings.TrimSpace(t))
}

// demuxerFor is the FFmpeg demuxer for what a station says it sends, "" when
// FFmpeg has to tell from the data.
func demuxerFor(ct string) string {
	switch ct {
	case "audio/mpeg", "audio/mp3", "audio/mpeg3", "audio/x-mpeg":
		return "mp3"
	case "audio/aac", "audio/aacp", "audio/x-aac", "audio/x-aacp":
		return "aac"
	case "application/ogg", "audio/ogg", "audio/x-ogg", "audio/opus", "audio/vorbis", "audio/x-vorbis":
		return "ogg"
	}
	return ""
}

func isPlaylist(ct, path string) bool {
	switch ct {
	case "audio/x-mpegurl", "audio/mpegurl", "application/x-mpegurl", "application/vnd.apple.mpegurl",
		"audio/x-scpls", "application/pls+xml":
		return true
	case "", "text/plain", "application/octet-stream":
		switch Ext(path) {
		case ".m3u", ".m3u8", ".pls":
			return true
		}
	}
	return false
}

// fromPlaylist finds the first stream in an M3U or PLS playlist.
func fromPlaylist(r io.Reader, base *url.URL) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return "", err
	}
	if strings.Contains(string(data), "#EXT-X-") {
		return "", errors.New("this is an HLS stream, which cannot be played")
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '[' {
			continue
		}
		// PLS: File1=http://..., beside Title1=, Length1=, NumberOfEntries=.
		if k, v, ok := strings.Cut(line, "="); ok && !strings.Contains(k, "/") {
			if !strings.HasPrefix(strings.ToLower(k), "file") {
				continue
			}
			line = strings.TrimSpace(v)
		}
		if u, err := base.Parse(line); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			return u.String(), nil
		}
	}
	return "", errors.New("the playlist names no stream")
}

// text is a header from an ICY server, which may be Latin-1.
func text(s string) string {
	if !utf8.ValidString(s) {
		s = latin1(s)
	}
	return strings.TrimSpace(s)
}

// --- the song ------------------------------------------------------------

// live is a station being played: the buffer between the goroutine that
// receives it and the engine that plays it.
type live struct {
	url string

	mu        sync.Mutex
	ring      [][2]float32 // decoded audio at SampleRate
	head, n   int          // where the oldest frame is, and how many there are
	buffering bool         // waiting for the prebuffer, playing silence meanwhile
	ramp      int          // frames of the fade in still to go
	lastRead  time.Time
	gen       int  // goes up when the buffer is dropped: older audio is not wanted
	waiting   bool // the receiver waits for room in the buffer
	running   bool // the receiver is
	closed    bool
	hangUp    context.CancelFunc // ends the connection there is, nil without one
	played    int                // frames handed out, silence included
	info      StreamInfo
	err       string // why the station cannot be reached, "" while it can

	kick chan struct{} // wakes the receiver: there is room, or the song is closed
	done chan struct{} // closed with the song
}

func newLive(url string) *live {
	return &live{url: url, buffering: true, kick: make(chan struct{}, 1), done: make(chan struct{})}
}

// read fills out from the buffer, silence where there is nothing. It runs on
// the audio goroutine and never waits for anything.
func (l *live) read(out [][2]float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if !l.lastRead.IsZero() && now.Sub(l.lastRead) > liveIdle {
		// Not heard for a while: what is buffered is old. Start over, live.
		l.drop()
	}
	l.lastRead = now
	l.played += len(out)
	if !l.running && !l.closed {
		l.running = true
		go l.run()
	}
	if l.buffering {
		if l.n < SampleRate.N(livePrebuffer) {
			clear(out)
			return
		}
		l.buffering = false
		l.ramp = SampleRate.N(liveRamp)
	}
	ramp := SampleRate.N(liveRamp)
	k := min(l.n, len(out))
	for i := range out[:k] {
		f := l.ring[l.head]
		g := 1.0
		if l.ramp > 0 {
			g = 1 - float64(l.ramp)/float64(ramp)
			l.ramp--
		}
		out[i] = [2]float64{float64(f[0]) * g, float64(f[1]) * g}
		if l.head++; l.head == len(l.ring) {
			l.head = 0
		}
	}
	l.n -= k
	if k < len(out) {
		// Ran dry: silence until there is enough again.
		clear(out[k:])
		l.buffering = true
	}
	if l.waiting && len(l.ring)-l.n >= liveChunk {
		l.waiting = false
		l.poke()
	}
}

func (l *live) poke() {
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// drop throws the buffer away and hangs up, so the receiver connects anew.
// Under l.mu.
func (l *live) drop() {
	l.head, l.n = 0, 0
	l.buffering = true
	l.gen++
	if l.hangUp != nil {
		l.hangUp()
	}
	l.poke()
}

func (l *live) idle() bool { return time.Since(l.lastRead) > liveIdle }

func (l *live) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	if l.hangUp != nil {
		l.hangUp()
	}
	close(l.done)
}

func (l *live) setTitle(t string) {
	l.mu.Lock()
	l.info.Title = t
	l.mu.Unlock()
}

func (l *live) position() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return SampleRate.D(l.played)
}

func (l *live) status(st *Status) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st.Live = true
	st.Position = SampleRate.D(l.played)
	st.Length = 0
	st.Buffered = SampleRate.D(l.n)
	st.BufferTarget = liveAhead
	st.Buffering = l.buffering
	st.StreamTitle = l.info.Title
	st.StreamErr = l.err
}

// run receives the station for as long as it is listened to: it connects,
// and connects again when the connection is lost, waiting longer each time
// the station cannot be reached. Once nobody reads, it ends; read starts it
// again.
func (l *live) run() {
	l.mu.Lock()
	if l.ring == nil {
		l.ring = make([][2]float32, SampleRate.N(liveAhead))
	}
	l.mu.Unlock()
	retry := time.Second
	for {
		l.mu.Lock()
		if l.closed || l.idle() {
			l.running = false
			l.mu.Unlock()
			return
		}
		gen := l.gen
		ctx, hangUp := context.WithCancel(context.Background())
		l.hangUp = hangUp
		l.mu.Unlock()

		heard, err := l.receive(ctx, gen)
		hangUp()

		l.mu.Lock()
		l.hangUp = nil
		// Hung up on purpose - dropped, paused, closed: no reason to wait.
		again := l.gen != gen || l.closed || l.idle()
		if !again && err != nil {
			l.err = err.Error()
		}
		l.mu.Unlock()
		if heard {
			retry = time.Second
		}
		if again {
			continue
		}
		select {
		case <-time.After(retry):
		case <-l.done:
		}
		retry = min(2*retry, liveRetryMax)
	}
}

// receive connects once and fills the buffer until the connection ends. It
// says whether any audio came, and why it ended.
func (l *live) receive(ctx context.Context, gen int) (heard bool, err error) {
	st, dec, rate, err := openStation(ctx, l.url, l.setTitle)
	if err != nil {
		return false, err
	}
	defer st.close()
	defer dec.Close()
	l.mu.Lock()
	// The title is kept until the station announces a new one: a reconnect
	// should not blank it.
	st.info.Title = l.info.Title
	l.info = st.info
	l.err = ""
	l.mu.Unlock()

	var src beep.Streamer = dec
	if rate != SampleRate {
		src = beep.Resample(resampleQuality, rate, SampleRate, dec)
	}
	buf := make([][2]float64, liveChunk)
	for {
		if !l.waitForRoom(ctx, gen) {
			return heard, nil
		}
		n, ok := src.Stream(buf)
		if n > 0 {
			heard = true
			l.push(gen, buf[:n])
		}
		if !ok || n == 0 {
			if err := dec.Err(); err != nil {
				return heard, err
			}
			return heard, errors.New("the station stopped sending")
		}
	}
}

// waitForRoom waits until a chunk fits into the buffer. It says false when
// this connection is no longer wanted.
func (l *live) waitForRoom(ctx context.Context, gen int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for len(l.ring)-l.n < liveChunk {
		if l.gen != gen || l.closed || l.idle() {
			return false
		}
		l.waiting = true
		l.mu.Unlock()
		select {
		case <-l.kick:
		case <-ctx.Done():
		case <-l.done:
		case <-time.After(liveIdle):
		}
		l.mu.Lock()
		if ctx.Err() != nil {
			return false
		}
	}
	return l.gen == gen && !l.closed
}

// push appends decoded audio. waitForRoom made room for it; audio of a
// connection that was dropped meanwhile is thrown away.
func (l *live) push(gen int, buf [][2]float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.gen != gen || l.closed {
		return
	}
	tail := (l.head + l.n) % len(l.ring)
	for _, f := range buf {
		l.ring[tail] = [2]float32{float32(f[0]), float32(f[1])}
		if tail++; tail == len(l.ring) {
			tail = 0
		}
	}
	l.n += len(buf)
}
