package mouse

import (
	"context"
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Event codes from <linux/input-event-codes.h>.
const (
	evKey = 0x01
	evRel = 0x02

	relX     = 0x00
	relY     = 0x01
	relWheel = 0x08

	btnLeft  = 0x110
	btnRight = 0x111
)

// ioctl request numbers from <linux/input.h>, the same on arm64, arm and
// amd64: EVIOCGBIT(ev, len) reads the codes a device has for an event type,
// EVIOCGRAB(1) takes the device away from everybody else.
func eviocgbit(ev, length uintptr) uintptr {
	const read = 2
	return read<<30 | length<<16 | 'E'<<8 | (0x20 + ev)
}

const eviocgrab = 1<<30 | 4<<16 | 'E'<<8 | 0x90

// rescan is how often /dev/input is looked at for a mouse plugged in later.
const rescan = 3 * time.Second

// Watch finds the mice and acts on them until the process ends. A mouse
// plugged in later is picked up within a few seconds.
//
// A read that is blocked does not come back when the context ends, only with
// the device's next event. As with screen.WatchInput that is enough for a
// service that runs until it exits; the kernel lets go of the grab then.
func Watch(ctx context.Context, log *slog.Logger, h Handlers) {
	var (
		mu   sync.Mutex
		open = map[string]bool{}
	)
	scan := func() {
		paths, _ := filepath.Glob("/dev/input/event*")
		for _, p := range paths {
			mu.Lock()
			have := open[p]
			mu.Unlock()
			if have {
				continue
			}
			f, err := os.Open(p)
			if err != nil {
				continue // not readable: not ours to look at
			}
			if !isMouse(f) {
				f.Close()
				continue
			}
			// If the grab fails the mouse still works the player, but X hears
			// it too, and a click lands wherever its pointer happens to be.
			if err := ioctl(f.Fd(), eviocgrab, 1); err != nil {
				log.Warn("cannot take the mouse away from X", "device", p, "error", err)
			}
			mu.Lock()
			open[p] = true
			mu.Unlock()
			log.Info("mouse found", "device", p)
			go func() {
				defer f.Close()
				read(ctx, f, h)
				mu.Lock()
				delete(open, p)
				mu.Unlock()
				log.Info("mouse gone", "device", p)
			}()
		}
	}

	go func() {
		scan()
		t := time.NewTicker(rescan)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				scan()
			}
		}
	}()
}

// isMouse says whether the device has a left button and a relative X and Y.
// A touchscreen has absolute axes, a keyboard has no BTN_LEFT, so neither
// qualifies - the panel's own touch must never be taken away.
func isMouse(f *os.File) bool {
	return hasCode(f, evKey, btnLeft) && hasCode(f, evRel, relX) && hasCode(f, evRel, relY)
}

// hasCode asks the kernel whether the device can report event type ev with
// the given code.
func hasCode(f *os.File, ev, code uintptr) bool {
	var bits [96]byte // KEY_MAX is 0x2ff: 96 bytes hold all its bits
	if err := ioctlBuf(f.Fd(), eviocgbit(ev, uintptr(len(bits))), &bits[0]); err != nil {
		return false
	}
	i := code / 8
	return int(i) < len(bits) && bits[i]&(1<<(code%8)) != 0
}

func ioctl(fd, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

func ioctlBuf(fd, req uintptr, buf *byte) error {
	return ioctl(fd, req, uintptr(unsafe.Pointer(buf)))
}

// read turns the device's events into calls until it fails or goes away.
func read(ctx context.Context, f *os.File, h Handlers) {
	// struct input_event: a timeval (16 bytes on a 64-bit kernel, 8 on a
	// 32-bit one), then type and code as uint16 and value as int32.
	tv := int(unsafe.Sizeof(syscall.Timeval{}))
	buf := make([]byte, tv+8)
	for {
		if _, err := readFull(f, buf); err != nil || ctx.Err() != nil {
			return
		}
		typ := binary.NativeEndian.Uint16(buf[tv:])
		code := binary.NativeEndian.Uint16(buf[tv+2:])
		val := int32(binary.NativeEndian.Uint32(buf[tv+4:]))

		switch {
		case typ == evKey && val == 1 && code == btnLeft:
			act(h.Activity)
			act(h.Left)
		case typ == evKey && val == 1 && code == btnRight:
			act(h.Activity)
			act(h.Right)
		case typ == evRel && code == relWheel && val != 0:
			act(h.Activity)
			if h.Wheel != nil {
				h.Wheel(int(val))
			}
		}
	}
}

func act(f func()) {
	if f != nil {
		f()
	}
}

// readFull reads exactly one event: a device hands them over whole, but a
// short read is not worth guessing about.
func readFull(f *os.File, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		m, err := f.Read(buf[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
