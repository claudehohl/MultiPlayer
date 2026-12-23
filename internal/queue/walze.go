// Package queue is the Abspielwalze: the list of songs, which of them is
// playing, and what comes next. It is plain data with no audio and no
// interface, so its rules can be tested on their own.
//
// The Walze keeps what has been played. Played songs sit above the current
// one, what is still to come below it; the interface centres the current
// song and greys out what is above.
package queue

import "time"

// RestartAfter is how far into a song the back button goes to its start
// rather than to the song before.
const RestartAfter = 3 * time.Second

// Kind is how a row relates to what is playing.
type Kind int

const (
	Played Kind = iota
	// Current is the song playing, or the one that will when play is pressed.
	Current
	// Interrupted is the current song while a spontaneous one plays instead.
	Interrupted
	// Spont is the spontaneous song playing in place of the current one.
	Spont
	Upcoming
)

type Walze struct {
	tracks []int64
	// current indexes the current song. len(tracks) means there is none: the
	// Walze ran out, or is empty.
	current int
	// spont indexes the spontaneous song while it plays, directly above
	// current. -1 otherwise.
	spont  int
	repeat bool
}

// New restores a Walze. A current index out of range means none.
func New(tracks []int64, current int, repeat bool) *Walze {
	w := &Walze{tracks: append([]int64(nil), tracks...), current: current, spont: -1, repeat: repeat}
	if w.current < 0 || w.current > len(w.tracks) {
		w.current = len(w.tracks)
	}
	return w
}

// Restore is New with a spontaneous song at spont, which must be directly
// above current; -1 for none.
func Restore(tracks []int64, current, spont int, repeat bool) *Walze {
	w := New(tracks, current, repeat)
	if spont >= 0 && spont == w.current-1 {
		w.spont = spont
	}
	return w
}

func (w *Walze) Len() int          { return len(w.tracks) }
func (w *Walze) Track(i int) int64 { return w.tracks[i] }
func (w *Walze) Tracks() []int64   { return append([]int64(nil), w.tracks...) }
func (w *Walze) Current() int      { return w.current }
func (w *Walze) Spont() int        { return w.spont }
func (w *Walze) Repeat() bool      { return w.repeat }
func (w *Walze) SetRepeat(on bool) { w.repeat = on }
func (w *Walze) HasCurrent() bool  { return w.current < len(w.tracks) }
func (w *Walze) SpontActive() bool { return w.spont >= 0 }
func (w *Walze) CurrentTrack() int64 {
	if !w.HasCurrent() {
		return 0
	}
	return w.tracks[w.current]
}

// Playing is the index of the song actually heard: the spontaneous one while
// it plays, else the current one. -1 when there is none.
func (w *Walze) Playing() int {
	if w.spont >= 0 {
		return w.spont
	}
	if w.HasCurrent() {
		return w.current
	}
	return -1
}

// Nearest is the row of a song nearest to row near, where it was once: the
// Walze may have changed since, and may hold the song more than once. -1
// when it is gone.
func (w *Walze) Nearest(id int64, near int) int {
	best := -1
	for i, t := range w.tracks {
		if t == id && (best < 0 || abs(i-near) < abs(best-near)) {
			best = i
		}
	}
	return best
}

func abs(n int) int { return max(n, -n) }

func (w *Walze) Kind(i int) Kind {
	switch {
	case i == w.spont:
		return Spont
	case i == w.current && w.spont >= 0:
		return Interrupted
	case i == w.current:
		return Current
	case i < w.current:
		return Played
	}
	return Upcoming
}

func (w *Walze) insert(at int, ids []int64) {
	w.tracks = append(w.tracks[:at], append(append([]int64(nil), ids...), w.tracks[at:]...)...)
}

// InsertNext puts songs directly after the current one: they play next. With
// no current song they go to the end, which makes the first of them current.
func (w *Walze) InsertNext(ids []int64) {
	at := min(w.current+1, len(w.tracks))
	w.insert(at, ids)
}

// Append puts songs at the end.
func (w *Walze) Append(ids []int64) {
	w.insert(len(w.tracks), ids)
}

// Move takes the song at from and puts it at index to, counted after it has
// been taken out. The current and the spontaneous song keep their marks
// wherever they are moved to.
func (w *Walze) Move(from, to int) {
	if from < 0 || from >= len(w.tracks) || to < 0 || to >= len(w.tracks) || from == to {
		return
	}
	id := w.tracks[from]
	w.tracks = append(w.tracks[:from], w.tracks[from+1:]...)
	w.insert(to, []int64{id})
	adjust := func(i int) int {
		switch {
		case i == from:
			return to
		case from < i && to >= i:
			return i - 1
		case from > i && to <= i:
			return i + 1
		}
		return i
	}
	if w.HasCurrent() {
		w.current = adjust(w.current)
	}
	if w.spont >= 0 {
		w.spont = adjust(w.spont)
	}
}

// Remove takes a song off the Walze. What is playing cannot be removed; it
// reports whether anything was.
func (w *Walze) Remove(i int) bool {
	if i < 0 || i >= len(w.tracks) || i == w.current || i == w.spont {
		return false
	}
	w.tracks = append(w.tracks[:i], w.tracks[i+1:]...)
	if i < w.current {
		w.current--
	}
	if w.spont > i {
		w.spont--
	}
	return true
}

// ClearPlayed takes every played song off the Walze: all above the current
// one, except a spontaneous song still playing. With no current song left,
// that is everything. It returns how many went.
func (w *Walze) ClearPlayed() int {
	keep := w.tracks[:0:0]
	gone := 0
	for i, id := range w.tracks {
		if i < w.current && i != w.spont {
			gone++
			continue
		}
		keep = append(keep, id)
	}
	if w.spont >= 0 {
		w.spont = 0
	}
	w.current -= gone
	w.tracks = keep
	return gone
}

// JumpTo makes a song current. An interruption ends with it: the jump is the
// new plan.
func (w *Walze) JumpTo(i int) {
	if i < 0 || i >= len(w.tracks) {
		return
	}
	w.current, w.spont = i, -1
}

// StartSpont puts a song played at once onto the Walze, one row above the
// current song, which it interrupts. Without a current song there is nothing
// to interrupt: the song goes to the end and becomes current instead. It
// returns whether it interrupts.
func (w *Walze) StartSpont(id int64) bool {
	if !w.HasCurrent() {
		w.Append([]int64{id})
		w.current, w.spont = len(w.tracks)-1, -1
		return false
	}
	w.insert(w.current, []int64{id})
	w.spont = w.current
	w.current++
	return true
}

// Finish leaves the Walze without a current song, as if it had run out.
func (w *Walze) Finish() {
	w.spont = -1
	w.current = len(w.tracks)
}

// EndSpont hands back to the interrupted song. The spontaneous one stays
// above it, as played.
func (w *Walze) EndSpont() { w.spont = -1 }

// NextIndex is the song that follows the current one: the next row, the first
// one again when repeating, or -1 when the Walze stops.
func (w *Walze) NextIndex() int {
	switch {
	case !w.HasCurrent():
		return -1
	case w.current+1 < len(w.tracks):
		return w.current + 1
	case w.repeat:
		return 0
	}
	return -1
}

// Advance moves on to the next song. It reports false when there is none,
// which leaves the Walze without a current song.
func (w *Walze) Advance() bool {
	w.spont = -1
	n := w.NextIndex()
	if n < 0 {
		w.current = len(w.tracks)
		return false
	}
	w.current = n
	return true
}

// Back moves to the previous song, or to the last one from the top when
// repeating. From the top without repeating it stays where it is.
func (w *Walze) Back() {
	w.spont = -1
	switch {
	case w.current > 0:
		w.current--
	case w.repeat && len(w.tracks) > 0:
		w.current = len(w.tracks) - 1
	}
}
