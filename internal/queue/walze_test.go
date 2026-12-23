package queue

import (
	"reflect"
	"testing"
)

func check(t *testing.T, w *Walze, tracks []int64, current, spont int) {
	t.Helper()
	if got := w.Tracks(); !reflect.DeepEqual(got, tracks) {
		t.Fatalf("tracks = %v, want %v", got, tracks)
	}
	if w.Current() != current || w.Spont() != spont {
		t.Fatalf("current, spont = %d, %d, want %d, %d", w.Current(), w.Spont(), current, spont)
	}
}

func TestInsertNextGoesAfterCurrent(t *testing.T) {
	w := New([]int64{1, 2, 3}, 1, false)
	w.InsertNext([]int64{8, 9})
	check(t, w, []int64{1, 2, 8, 9, 3}, 1, -1)
	w.Append([]int64{7})
	check(t, w, []int64{1, 2, 8, 9, 3, 7}, 1, -1)
}

func TestInsertNextWithoutCurrentBecomesCurrent(t *testing.T) {
	w := New(nil, -1, false)
	w.InsertNext([]int64{5, 6})
	check(t, w, []int64{5, 6}, 0, -1)
	if w.CurrentTrack() != 5 {
		t.Fatalf("current track = %d, want 5", w.CurrentTrack())
	}
}

func TestInsertNextDuringSpontGoesAfterInterrupted(t *testing.T) {
	w := New([]int64{1, 2, 3}, 1, false)
	w.StartSpont(9)
	w.InsertNext([]int64{8})
	check(t, w, []int64{1, 9, 2, 8, 3}, 2, 1)
}

func TestMoveKeepsMarks(t *testing.T) {
	w := New([]int64{1, 2, 3, 4}, 2, false)
	w.Move(2, 0) // the current song itself
	check(t, w, []int64{3, 1, 2, 4}, 0, -1)
	w.Move(3, 0) // across it, from below
	check(t, w, []int64{4, 3, 1, 2}, 1, -1)
	w.Move(0, 3) // across it, from above
	check(t, w, []int64{3, 1, 2, 4}, 0, -1)
}

func TestRemoveRefusesWhatPlays(t *testing.T) {
	w := New([]int64{1, 2, 3}, 1, false)
	w.StartSpont(9) // 1 9 2 3, spont 1, current 2
	if w.Remove(1) || w.Remove(2) {
		t.Fatal("removed a song that is playing")
	}
	if !w.Remove(0) {
		t.Fatal("could not remove a played song")
	}
	check(t, w, []int64{9, 2, 3}, 1, 0)
}

func TestClearPlayed(t *testing.T) {
	w := New([]int64{1, 2, 3, 4}, 2, false)
	if n := w.ClearPlayed(); n != 2 {
		t.Fatalf("cleared %d", n)
	}
	check(t, w, []int64{3, 4}, 0, -1)

	// A spontaneous song still playing stays, above its interrupted one.
	w = New([]int64{1, 2, 3}, 2, false)
	w.StartSpont(9) // 1 2 9 3, spont 2, current 3
	w.ClearPlayed()
	check(t, w, []int64{9, 3}, 1, 0)

	// A Walze that has run out is cleared completely.
	w = New([]int64{1, 2}, 2, false)
	w.ClearPlayed()
	check(t, w, nil, 0, -1)
}

func TestSpontSitsAboveCurrentAndHandsBack(t *testing.T) {
	w := New([]int64{1, 2, 3}, 1, false)
	if !w.StartSpont(9) {
		t.Fatal("did not interrupt")
	}
	check(t, w, []int64{1, 9, 2, 3}, 2, 1)
	if w.Kind(1) != Spont || w.Kind(2) != Interrupted || w.Kind(0) != Played || w.Kind(3) != Upcoming {
		t.Fatal("wrong kinds")
	}
	// A second spontaneous song goes between the first and the interrupted.
	w.StartSpont(8)
	check(t, w, []int64{1, 9, 8, 2, 3}, 3, 2)
	w.EndSpont()
	check(t, w, []int64{1, 9, 8, 2, 3}, 3, -1)
	if w.Kind(2) != Played || w.Kind(3) != Current {
		t.Fatal("spontaneous song not played afterwards")
	}
}

func TestSpontWithoutCurrentJustPlays(t *testing.T) {
	w := New([]int64{1}, 1, false) // ran out
	if w.StartSpont(9) {
		t.Fatal("interrupted nothing")
	}
	check(t, w, []int64{1, 9}, 1, -1)
}

func TestAdvanceStopsOrRepeats(t *testing.T) {
	w := New([]int64{1, 2}, 1, false)
	if w.NextIndex() != -1 || w.Advance() {
		t.Fatal("went past the end without repeat")
	}
	check(t, w, []int64{1, 2}, 2, -1)

	w = New([]int64{1, 2}, 1, true)
	if w.NextIndex() != 0 || !w.Advance() {
		t.Fatal("did not start over with repeat")
	}
	check(t, w, []int64{1, 2}, 0, -1)
}

func TestBack(t *testing.T) {
	w := New([]int64{1, 2}, 0, false)
	w.Back()
	check(t, w, []int64{1, 2}, 0, -1)
	w.SetRepeat(true)
	w.Back()
	check(t, w, []int64{1, 2}, 1, -1)
}

func TestFinish(t *testing.T) {
	w := New([]int64{1, 2}, 0, true)
	w.Finish()
	if w.HasCurrent() || w.NextIndex() != -1 {
		t.Fatal("still going after Finish")
	}
}

func TestNearest(t *testing.T) {
	w := New([]int64{7, 1, 7, 2, 7}, 0, false)
	for _, c := range []struct {
		id         int64
		near, want int
	}{
		{7, 0, 0}, {7, 2, 2}, {7, 1, 0}, // as near on both sides: the first
		{7, 9, 4}, // rows were removed since
		{2, 0, 3}, {3, 0, -1},
	} {
		if got := w.Nearest(c.id, c.near); got != c.want {
			t.Errorf("song %d near row %d: row %d, want %d", c.id, c.near, got, c.want)
		}
	}
}
