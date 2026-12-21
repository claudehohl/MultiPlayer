package ui

import (
	"math"
	"testing"
)

func TestSpinSpeed(t *testing.T) {
	for _, c := range []struct {
		x    float32
		want float64
	}{
		{500, 2},             // at the button
		{100, 2},             // left of it: never slower
		{800, 10},            // the window's edge
		{900, 10},            // beyond it
		{650, math.Sqrt(20)}, // halfway: halfway in pitch
	} {
		if got := spinSpeed(c.x, 500, 800); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("spinSpeed(%v) = %v, want %v", c.x, got, c.want)
		}
	}
}
