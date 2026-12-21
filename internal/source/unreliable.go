package source

import (
	"errors"
	"sync"
	"time"
)

// A source that stopped delivering while a song of it played - a phone
// leaving the house with its owner, a share going down - is not tried again
// for a while: its other songs on the Walze are skipped instead of each one
// starting, starving and being switched away from again. The key names the
// source as the player sees it: another player by its instance id, a share
// by its source id (package player makes them).
//
// The mark is per machine and kept in memory only: after a restart a
// source gets its chance again.

// UnreliableFor is how long a source stays marked after it last failed.
// Long enough that the Walze does not run into the same source song after
// song; short, because the mark is on the whole source, and a library on
// one share is then all skipped. It was 2 minutes until 14.12.2026. A song
// tapped on is tried all the same, and takes the mark off when it loads
// (player.PlayNow, JumpTo; the virtual leader's playNow, jumpTo).
var UnreliableFor = 30 * time.Second

// ErrUnreliable is a song not opened because its source failed lately.
var ErrUnreliable = errors.New("the song's source failed a moment ago and is left alone for a while")

var unreliable struct {
	sync.Mutex
	until map[string]time.Time
}

// MarkUnreliable marks a source for UnreliableFor from now.
func MarkUnreliable(key string) {
	if key == "" {
		return
	}
	unreliable.Lock()
	defer unreliable.Unlock()
	if unreliable.until == nil {
		unreliable.until = map[string]time.Time{}
	}
	unreliable.until[key] = time.Now().Add(UnreliableFor)
}

// Unreliable says whether a source is marked.
func Unreliable(key string) bool {
	unreliable.Lock()
	defer unreliable.Unlock()
	t, ok := unreliable.until[key]
	if ok && time.Now().After(t) {
		delete(unreliable.until, key)
		return false
	}
	return ok
}

// ForgetUnreliable takes the mark off: the source is back for sure (a
// player that just answered, say), or a test is over.
func ForgetUnreliable(key string) {
	unreliable.Lock()
	defer unreliable.Unlock()
	delete(unreliable.until, key)
}
