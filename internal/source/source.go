// Package source reads music from where it lives: a directory on this machine
// or a Windows share.
//
// Both look the same from outside. Paths inside a source are slash-separated
// and relative to its root, with "" meaning the root itself, so the scanner and
// the player never need to know which kind they are talking to.
//
// An internet radio station is a source too, but not one to read files from:
// its URL is an http:// or https:// stream (IsStream), which is neither
// parsed nor opened here. The scanner makes it one song, and the player plays
// that from the network (audio.LoadLive).
package source

import (
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ErrBadName is a name the source listed but cannot open. It says nothing
// about the rest of the source, unlike a connection that dropped.
var ErrBadName = errors.New("name not usable on this source")

// Entry is one item of a directory listing.
type Entry struct {
	Name    string
	Dir     bool
	Size    int64
	ModTime time.Time
}

// FS is an opened source.
type FS interface {
	ReadDir(dir string) ([]Entry, error)
	// Open is how a file is read: a song a stretch ahead of playing it, tags
	// from its start and end. The reader holds on to a connection until it
	// is closed.
	Open(name string) (io.ReadSeekCloser, error)
	Close() error
}

// Location is a parsed source URL.
type Location struct {
	Scheme string // "file", "smb" or "multiplayer"
	Host   string // smb: may carry a ":port"; multiplayer: the player's instance id
	Share  string // smb only
	Path   string // file: absolute directory; smb: directory in the share, no leading slash
}

// Parse reads a source URL: file:///home/me/Music or smb://host/share/dir.
//
// It deliberately does not go through net/url. The URL is what the Sources
// tab shows, written the way people read paths - with spaces and umlauts as
// they are, not percent-encoded - and it has to parse back exactly as shown.
func Parse(raw string) (Location, error) {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(raw, "file://"):
		p := strings.ReplaceAll(strings.TrimPrefix(raw, "file://"), `\`, "/")
		// Windows: file://C:\Music or file:///C:/Music. The drive stays at the
		// front - "/C:/Music" is no path there. VolumeName is empty elsewhere.
		if d := strings.TrimPrefix(p, "/"); len(filepath.VolumeName(d)) == 2 {
			// "C:" alone would mean the current directory on that drive.
			return Location{Scheme: "file", Path: d[:2] + path.Clean("/"+d[2:])}, nil
		}
		return Location{Scheme: "file", Path: path.Clean("/" + p)}, nil
	case strings.HasPrefix(raw, "smb://"):
		rest := strings.Trim(strings.ReplaceAll(strings.TrimPrefix(raw, "smb://"), `\`, "/"), "/")
		parts := strings.SplitN(rest, "/", 3)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return Location{}, fmt.Errorf("%q: a share URL needs a host and a share, smb://host/share", raw)
		}
		loc := Location{Scheme: "smb", Host: parts[0], Share: parts[1]}
		if len(parts) == 3 {
			loc.Path = strings.Trim(path.Clean("/"+parts[2]), "/")
		}
		return loc, nil
	case IsPeer(raw):
		id := strings.Trim(strings.TrimPrefix(raw, PeerScheme), "/")
		if id == "" {
			return Location{}, fmt.Errorf("%q: no player named", raw)
		}
		return Location{Scheme: "multiplayer", Host: id}, nil
	}
	return Location{}, fmt.Errorf("%q: not a file:// or smb:// URL", raw)
}

func (l Location) String() string {
	if l.Scheme == "multiplayer" {
		return PeerScheme + l.Host
	}
	if l.Scheme == "smb" {
		s := "smb://" + l.Host + "/" + l.Share
		if l.Path != "" {
			s += "/" + l.Path
		}
		return s
	}
	return "file://" + l.Path
}

// Name is what the source's top folder is called in the browser: the last
// element of its path, or the share's name.
func (l Location) Name() string {
	if l.Scheme == "multiplayer" {
		return l.Host // the scanner names it after the player instead
	}
	if l.Scheme == "smb" {
		if l.Path != "" {
			return path.Base(l.Path)
		}
		return l.Share
	}
	if l.Path == "/" {
		return "/"
	}
	return path.Base(l.Path)
}

// IsStream says whether a source URL is an internet radio station. The
// station's one song has the same URL as its path, which no file in a folder
// or share can have.
func IsStream(raw string) bool {
	raw = strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

// Credentials are only used by shares.
type Credentials struct {
	User     string // "user" or "DOMAIN\user"
	Password string
}

// Open connects to a source.
func Open(loc Location, cred Credentials) (FS, error) {
	switch loc.Scheme {
	case "file":
		return openLocal(loc.Path)
	case "smb":
		return openSMB(loc, cred)
	case "multiplayer":
		return peerFS{id: loc.Host}, nil
	}
	return nil, errors.New("unknown source scheme " + loc.Scheme)
}
