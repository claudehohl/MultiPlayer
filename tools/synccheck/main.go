// Command synccheck compares what several players recorded with -record:
// how far each one's sound is from the first one's, every few seconds.
//
//	synccheck A.wav B.wav C.wav
//
// Each recording has a file beside it, <name>.start, with the time of day
// its first sample was heard; on one machine that time is the same clock
// for all, so two recordings can be laid over each other. Over a stretch
// of half a second the second one is slid against the first, up to 50 ms
// either way, and the shift where they match best is how far it is off.
// Quiet stretches are skipped. Positive: it sounds later than the first.
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const rate = 44100

type rec struct {
	name  string
	start int64     // ns, time of day of the first sample
	mono  []float32 // left and right, mixed
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: synccheck A.wav B.wav [C.wav ...]")
		os.Exit(2)
	}
	var recs []rec
	for _, path := range os.Args[1:] {
		r, err := load(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, path+":", err)
			os.Exit(1)
		}
		recs = append(recs, r)
	}
	ref := recs[0]
	for _, r := range recs[1:] {
		compare(ref, r)
	}
}

func load(path string) (rec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return rec{}, err
	}
	if len(data) < 44 || string(data[:4]) != "RIFF" || string(data[36:40]) != "data" {
		return rec{}, errors.New("not a WAV file written by -record")
	}
	n := int(binary.LittleEndian.Uint32(data[40:]))
	n = min(n, len(data)-44) / 4
	r := rec{name: path, mono: make([]float32, n)}
	for i := range n {
		l := int16(binary.LittleEndian.Uint16(data[44+i*4:]))
		rr := int16(binary.LittleEndian.Uint16(data[46+i*4:]))
		r.mono[i] = (float32(l) + float32(rr)) / 65536
	}
	start, err := os.ReadFile(path + ".start")
	if err != nil {
		return rec{}, err
	}
	r.start, err = strconv.ParseInt(strings.TrimSpace(string(start)), 10, 64)
	return r, err
}

// compare prints how far b is from a, every 5 s of their overlap.
func compare(a, b rec) {
	const (
		win   = rate / 2  // half a second compared
		lag   = rate / 20 // 50 ms either way
		every = 5 * rate
	)
	// Sample i of a is heard at the same moment as sample i+shift of b.
	shift := int(math.Round(float64(a.start-b.start) / 1e9 * rate))
	fmt.Printf("%s against %s:\n", b.name, a.name)
	var offs []float64
	for i := lag; i+win+lag < len(a.mono); i += every {
		j := i + shift
		if j-lag < 0 || j+win+lag >= len(b.mono) {
			continue
		}
		if energy(a.mono[i:i+win]) < 1e-5 {
			continue // quiet: nothing to match
		}
		best, bestLag := math.Inf(-1), 0
		for d := -lag; d <= lag; d++ {
			var sum float64
			x := a.mono[i : i+win]
			y := b.mono[j+d : j+d+win]
			for k := range x {
				sum += float64(x[k]) * float64(y[k])
			}
			if sum > best {
				best, bestLag = sum, d
			}
		}
		ms := float64(bestLag) / rate * 1000
		offs = append(offs, ms)
		fmt.Printf("  at %8s  %+7.2f ms\n", (time.Duration(i) * time.Second / rate).Round(time.Second), ms)
	}
	if len(offs) == 0 {
		fmt.Println("  no sound in common")
		return
	}
	worst := 0.0
	for _, o := range offs {
		worst = max(worst, math.Abs(o))
	}
	fmt.Printf("  worst %.2f ms over %d stretches\n", worst, len(offs))
}

func energy(x []float32) float64 {
	var e float64
	for _, v := range x {
		e += float64(v) * float64(v)
	}
	return e / float64(len(x))
}
