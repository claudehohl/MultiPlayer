package source

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// PeerScheme starts the URL of a source that is another MultiPlayer on the
// network: multiplayer://<its instance id>. Its songs are copied into the
// library by the scanner from what that player exports, each with the path
// "<the owner's source id>/<path there>"; this file reads them from the
// owner over HTTP.
const PeerScheme = "multiplayer://"

// IsPeer says whether a source URL is another player.
func IsPeer(raw string) bool { return strings.HasPrefix(strings.TrimSpace(raw), PeerScheme) }

// PeerAddr tells where another player answers now, host:port, by its
// instance id, and what it is called. It is set by the program once the
// network runs (package peer keeps the list); until then, and for a player
// not heard from lately, there is none.
var PeerAddr = func(id string) (addr, name string, ok bool) { return "", "", false }

// ErrOffline is another player that cannot be reached now.
type ErrOffline struct{ Name string }

func (e ErrOffline) Error() string { return "the player " + e.Name + " is offline" }

type peerFS struct{ id string }

func (p peerFS) ReadDir(string) ([]Entry, error) {
	return nil, errors.New("another player is not read folder by folder")
}

// Open fetches a song from its owner. The address is looked up every time:
// a player that came back may have a new one.
func (p peerFS) Open(name string) (io.ReadSeekCloser, error) {
	addr, who, ok := PeerAddr(p.id)
	if !ok {
		if who == "" {
			who = p.id
		}
		return nil, ErrOffline{Name: who}
	}
	return OpenHTTP(context.Background(), FileURL(addr, name), nil)
}

// maxWave bounds what is taken for a waveform (audio.WavePoints is far less).
const maxWave = 64 << 10

// PeerWave asks a song's owner for its waveform (audio.Wave). name is the
// song's path here. The owner may have to make it first, which can take a
// minute, so only ctx limits the wait for the answer. A player of an older
// version has none to give.
func PeerWave(ctx context.Context, id, name string) ([]byte, error) {
	addr, who, ok := PeerAddr(id)
	if !ok {
		return nil, ErrOffline{Name: who}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerURL(addr, "wave", name), nil)
	if err != nil {
		return nil, err
	}
	resp, err := waveClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := status(resp); err != nil {
		return nil, err
	}
	points, err := io.ReadAll(io.LimitReader(resp.Body, maxWave))
	if err == nil && len(points) == 0 {
		err = errors.New("the player sent an empty waveform")
	}
	return points, err
}

// waveClient is httpClient without its limit on the wait for an answer.
var waveClient = &http.Client{Transport: &http.Transport{
	DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}).DialContext,
}}

func (p peerFS) Close() error { return nil }

// FileURL is where a player hands out a song: name is its path here,
// "<source id>/<path>", which is the owner's source id and its path there.
func FileURL(addr, name string) string { return peerURL(addr, "file", name) }

func peerURL(addr, what, name string) string {
	src, rest, _ := strings.Cut(name, "/")
	return "http://" + addr + "/api/" + what + "?" + url.Values{"s": {src}, "p": {rest}}.Encode()
}
