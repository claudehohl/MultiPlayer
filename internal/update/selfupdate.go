package update

// The players update themselves from each other (self.go). A program is taken
// only with a signature made by tools/sign-update with the private key on
// the development machine: the HTTP API is open to the whole home network,
// and whoever is in the same WLAN could otherwise hand every player a
// program of their own.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
)

// PubKey is the public half of the signing key (base64), linked in by the
// build scripts (-X multiplayer/internal/update.PubKey=...), which read it
// from the private key with `sign-update -pub`. The private key is not in
// the repository: it lives with whoever builds (see tools/sign-update), so
// every builder's players take only that builder's programs. Empty - a
// plain go build, or a build without a key - means self-update is off:
// the player neither offers nor fetches programs. A lost key means putting
// every player's program on by hand once more.
var PubKey = ""

// Sig is what <program>.sig holds: which program it is, and the signature
// over all of it (message).
type Sig struct {
	Version string `json:"version"`
	Arch    string `json:"arch"`   // GOOS-GOARCH, Arch()
	SHA256  string `json:"sha256"` // hex, of the program file
	Sig     string `json:"sig"`    // base64, ed25519 over message
}

// message is what is signed. Version and arch are in it: an old program,
// or one for another machine, cannot be passed off with its genuine
// signature as something it is not.
func message(version, arch, sum string) []byte {
	return []byte("multiplayer-update1\n" + version + "\n" + arch + "\n" + sum)
}

// Arch is what this program runs on, as Sig names it.
func Arch() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Hash is the hex SHA-256 of r.
func Hash(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Sign signs the program read from bin.
func Sign(priv ed25519.PrivateKey, bin io.Reader, version, arch string) (Sig, error) {
	if !Stamped(version) {
		return Sig{}, fmt.Errorf("version %q is not a build stamp", version)
	}
	sum, err := Hash(bin)
	if err != nil {
		return Sig{}, err
	}
	s := ed25519.Sign(priv, message(version, arch, sum))
	return Sig{Version: version, Arch: arch, SHA256: sum, Sig: base64.StdEncoding.EncodeToString(s)}, nil
}

// Verify checks that bin is the program s names and that s was signed
// with pub.
func Verify(pub ed25519.PublicKey, bin io.Reader, s Sig) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("no public key built in")
	}
	raw, err := base64.StdEncoding.DecodeString(s.Sig)
	if err != nil {
		return fmt.Errorf("signature: %w", err)
	}
	if !ed25519.Verify(pub, message(s.Version, s.Arch, s.SHA256), raw) {
		return errors.New("signature does not match")
	}
	sum, err := Hash(bin)
	if err != nil {
		return err
	}
	if sum != s.SHA256 {
		return errors.New("program does not match its signature")
	}
	return nil
}

// PublicKey is PubKey decoded; nil when none was built in.
func PublicKey() ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(PubKey)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return b
}

// ReadSig reads a .sig file.
func ReadSig(path string) (Sig, error) {
	var s Sig
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// stamp is the version the build scripts stamp in: date and time of the
// build, so that newer sorts after older as plain text. tools/install-dev.sh
// adds the seconds (several builds a minute while working); a stamp with
// seconds sorts after the same minute without. "dev" (go build by hand)
// is none and never takes part in updates.
var stamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.\d{4}(\d{2})?$`)

// Stamped says whether v is a build stamp.
func Stamped(v string) bool { return stamp.MatchString(v) }

// Newer says whether build stamp a is newer than b.
func Newer(a, b string) bool { return Stamped(a) && Stamped(b) && a > b }
