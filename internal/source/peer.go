package source

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strings"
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

func (p peerFS) Close() error { return nil }

// FileURL is where a player hands out a song: name is its path here,
// "<source id>/<path>", which is the owner's source id and its path there.
func FileURL(addr, name string) string {
	src, rest, _ := strings.Cut(name, "/")
	return "http://" + addr + "/api/file?" + url.Values{"s": {src}, "p": {rest}}.Encode()
}
