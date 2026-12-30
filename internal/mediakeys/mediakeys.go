// Package mediakeys lets the media keys of a keyboard - previous, play/pause,
// next - control the player, also while its window is in the background.
//
// The window cannot do this: Fyne has no names for these keys, and it hears
// only what is typed while it has the focus. So the keys come from the
// system, on each in its own way (mediakeys_linux.go, mediakeys_windows.go).
package mediakeys

import "time"

// Handlers is what the keys do. Each runs on a goroutine of its own, not on
// Fyne's, and none may be nil.
type Handlers struct {
	PlayPause func()
	// Play and Pause are not on every keyboard, but a desktop may ask for
	// them: a headset taken off pauses, and must not start a paused song.
	Play  func()
	Pause func()
	Next  func()
	Prev  func()
}

// State is what a desktop is told about the player. A Linux desktop needs it
// to choose which of several players gets the keys, and shows the song.
type State struct {
	Loaded  bool // a song is there, playing or paused
	Playing bool
	Title   string
	Artist  string
	Album   string
	Length  time.Duration // 0 when not known, and for a station
}

// Keys is the connection to the system. A nil one does nothing.
type Keys struct {
	states chan State // of size one: only the newest counts
	last   State
}

// Show tells the desktop what plays. It never blocks, and costs nothing
// while the state stays the same. Only one goroutine may call it.
func (k *Keys) Show(s State) {
	if k == nil || s == k.last {
		return
	}
	k.last = s
	select {
	case <-k.states: // not fetched yet, and out of date now
	default:
	}
	k.states <- s // there is room: nobody else puts anything in
}
