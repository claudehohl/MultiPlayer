// sign-update signs a program for the players' self-update
// (internal/update, self.go): a player takes a program from another only
// with a signature made with the private key, which stays with whoever
// builds and is never in the repository.
//
//	sign-update -genkey                    once: make the key, print the public half
//	sign-update -pub                       print the public half (for -X update.PubKey)
//	sign-update [-arch A] PROGRAM VERSION  write PROGRAM.sig
//
// The key is read from -key, else from $MP_UPDATE_KEY, else from
// multiplayer/update.key in the user's config folder (os.UserConfigDir:
// ~/.config on Linux, %AppData% on Windows). The build scripts link its
// public half into the program as update.PubKey and then sign it; a
// program built without the key is not signed, has self-update off and
// is not passed on, but tools/deploy-pi still installs it.
//
// The arch is read from the file name (multiplayer-linux-arm64), or given
// with -arch.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"multiplayer/internal/update"
)

func main() {
	var (
		genkey  = flag.Bool("genkey", false, "make the signing key (once)")
		pub     = flag.Bool("pub", false, "print the public key")
		keyPath = flag.String("key", defaultKey(), "the private key")
		arch    = flag.String("arch", "", "GOOS-GOARCH the program is for (default: from its file name)")
	)
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: sign-update [-key FILE] [-arch A] PROGRAM VERSION\n       sign-update -genkey | -pub\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(*genkey, *pub, *keyPath, *arch, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "sign-update:", err)
		os.Exit(1)
	}
}

// defaultKey is $MP_UPDATE_KEY, else multiplayer/update.key in the user's
// config folder.
func defaultKey() string {
	if k := os.Getenv("MP_UPDATE_KEY"); k != "" {
		return k
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "update.key"
	}
	return filepath.Join(dir, "multiplayer", "update.key")
}

func run(genkey, pub bool, keyPath, arch string, args []string) error {
	switch {
	case genkey:
		if _, err := os.Stat(keyPath); err == nil {
			return fmt.Errorf("%s exists already: a new key would make every player refuse the programs signed with it", keyPath)
		}
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
			return err
		}
		fmt.Println("key written to", keyPath)
		fmt.Println("public key (linked in as update.PubKey by the build scripts):", publicOf(priv))
		return nil
	case pub:
		priv, err := readKey(keyPath)
		if err != nil {
			return err
		}
		fmt.Println(publicOf(priv))
		return nil
	}
	if len(args) != 2 {
		flag.Usage()
		os.Exit(2)
	}
	prog, version := args[0], args[1]
	if arch == "" {
		base := filepath.Base(prog)
		if !strings.HasPrefix(base, "multiplayer-") {
			return errors.New("cannot tell the arch from the file name, give -arch")
		}
		arch = strings.TrimPrefix(base, "multiplayer-")
	}
	priv, err := readKey(keyPath)
	if err != nil {
		return err
	}
	f, err := os.Open(prog)
	if err != nil {
		return err
	}
	defer f.Close()
	sig, err := update.Sign(priv, f, version, arch)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(sig, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(prog+".sig", append(data, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("signed %s (%s, %s)\n", prog+".sig", version, arch)
	return nil
}

func readKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s is not a signing key", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func publicOf(priv ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
}
