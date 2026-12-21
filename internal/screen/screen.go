// Package screen drives the panel's backlight and notices when somebody
// touches it.
//
// The two are deliberately separate things. Switching the backlight off is not
// switching the display off: X keeps running, the touchscreen keeps reporting,
// and a tap still arrives in the interface as usual - it just happens in the
// dark. That is what makes "tap the dark panel to bring the light back" work
// at all.
//
// X's own blanking is switched off in xinitrc, on purpose. It would blank the
// display and also stop delivering input until it decides to wake, which is
// exactly the behaviour that has to be avoided here.
package screen

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Backlight is the panel's backlight as the kernel exposes it.
//
// It is driven through brightness rather than bl_power: on the official 7"
// display brightness belongs to the group "video", which the service is in,
// while bl_power belongs to root. Writing zero there is as dark as bl_power 1
// and needs no privileges and no udev rule.
type Backlight struct {
	path string // the brightness file
	full int    // what "on" means - whatever it was when we found it
	dark bool
}

// FindBacklight picks the first backlight the kernel offers. A machine without
// one - a development PC - gets a nil Backlight and no error worth acting on;
// the caller simply never blanks.
func FindBacklight() (*Backlight, error) {
	dirs, err := filepath.Glob("/sys/class/backlight/*")
	if err != nil || len(dirs) == 0 {
		return nil, fmt.Errorf("no backlight in /sys/class/backlight")
	}
	path := filepath.Join(dirs[0], "brightness")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	full, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || full <= 0 {
		// Found it dark, or unreadable. Fall back to the maximum, or the panel
		// could never be lit again.
		if max, err := os.ReadFile(filepath.Join(dirs[0], "max_brightness")); err == nil {
			full, _ = strconv.Atoi(strings.TrimSpace(string(max)))
		}
		if full <= 0 {
			full = 255
		}
	}
	return &Backlight{path: path, full: full}, nil
}

func (b *Backlight) Set(on bool) error {
	if b == nil {
		return nil
	}
	level := 0
	if on {
		level = b.full
	}
	if err := os.WriteFile(b.path, []byte(strconv.Itoa(level)), 0o644); err != nil {
		return err
	}
	b.dark = !on
	return nil
}

func (b *Backlight) Dark() bool { return b != nil && b.dark }

// WatchInput calls onInput whenever an input device reports anything.
//
// What was reported does not matter and is not decoded: a struct input_event
// is laid out differently on 32- and 64-bit kernels, and the only question
// being asked here is whether somebody is still there. Reading the bytes and
// throwing them away answers it on either.
//
// The devices are read to the end of the process's life. A blocking read does
// not come back when the context is cancelled - it comes back when the panel
// is next touched, sees the cancellation and stops. For a service that keeps
// the panel lit until it exits, that is enough.
func WatchInput(ctx context.Context, log *slog.Logger, onInput func()) {
	paths, _ := filepath.Glob("/dev/input/event*")
	opened := 0
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue // keyboards and the like may well be out of reach
		}
		opened++
		go func(f *os.File, name string) {
			defer f.Close()
			buf := make([]byte, 256)
			for {
				n, err := f.Read(buf)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					log.Warn("input device gone", "device", name, "error", err)
					return
				}
				if n > 0 {
					onInput()
				}
			}
		}(f, p)
	}
	if opened == 0 {
		log.Warn("no input device readable - the panel will not notice a touch")
	}
}
