// Package remote keeps the player to one instance per user. "Open with" in a
// file manager starts the program a second time; that second process hands
// its files to the one already running over a Unix socket and exits, so two
// players never play at once or share a database.
package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SocketPath is where the player on a database listens: in the user's
// runtime directory, or next to the database where there is none. The name
// carries the database, so a second player on another one - a test copy -
// runs on its own rather than handing over to the first.
func SocketPath(dbPath string) string {
	if abs, err := filepath.Abs(dbPath); err == nil {
		dbPath = abs
	}
	h := fnv.New32a()
	h.Write([]byte(dbPath))
	name := fmt.Sprintf("multiplayer-%08x.sock", h.Sum32())
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, name)
	}
	return filepath.Join(filepath.Dir(dbPath), name)
}

// Send hands paths to a running player. It reports false when none is
// listening, and the caller becomes the player.
func Send(sock string, paths []string) bool {
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	for _, p := range paths {
		if _, err := c.Write([]byte(p + "\n")); err != nil {
			break
		}
	}
	return true
}

// Listen takes over the socket and calls open for every path sent to it,
// until ctx ends. A socket file left behind by a player that crashed is
// removed: Send has just found nobody answering on it.
func Listen(ctx context.Context, sock string, open func(path string)) (func(), error) {
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		l.Close()
	}()
	go func() {
		for {
			c, err := l.Accept()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				continue
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					if p := strings.TrimSpace(sc.Text()); p != "" {
						open(p)
					}
				}
			}()
		}
	}()
	return func() { l.Close(); os.Remove(sock) }, nil
}
