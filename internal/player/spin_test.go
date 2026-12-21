package player

import (
	"log/slog"
	"testing"
	"time"

	"multiplayer/internal/audio"
)

// A speed asked for lapses unless asked for again: a phone that lost the
// network while it held the next button must not leave the player at 10x.
func TestSpinLapsesUnlessRenewed(t *testing.T) {
	eng := audio.NewEngine()
	p := &Player{eng: eng, log: slog.Default()}
	p.Spin(3)
	time.Sleep(spinExpiry * 6 / 10)
	p.Spin(3) // renewed
	time.Sleep(spinExpiry * 6 / 10)
	if !eng.Spinning() {
		t.Fatal("a renewed speed lapsed")
	}
	time.Sleep(spinExpiry * 6 / 10)
	if eng.Spinning() {
		t.Fatal("a speed not renewed still holds")
	}
	p.Spin(3)
	p.Spin(0)
	if eng.Spinning() {
		t.Fatal("letting go did not end it")
	}
}
