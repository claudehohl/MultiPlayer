// Package sysmem tells how much memory the machine has, so the player can
// size what it holds to fit - which on a Pi 3 is not much.
package sysmem

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// Total is the machine's RAM in bytes, from /proc/meminfo. It is 0 where
// that cannot be read - on Windows, which has memory enough for any song.
func Total() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		// MemTotal:         926832 kB
		if rest, ok := strings.CutPrefix(s.Text(), "MemTotal:"); ok {
			kb, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
			if err != nil {
				return 0
			}
			return kb << 10
		}
	}
	return 0
}
