package mediakeys

import (
	"context"
	"log/slog"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32         = windows.NewLazySystemDLL("user32.dll")
	registerHotKey = user32.NewProc("RegisterHotKey")
	getMessage     = user32.NewProc("GetMessageW")
)

// From winuser.h.
const (
	vkMediaNext      = 0xB0
	vkMediaPrev      = 0xB1
	vkMediaPlayPause = 0xB3
	modNoRepeat      = 0x4000
	wmHotkey         = 0x0312
)

// msg is winuser.h's MSG.
type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
}

// Watch takes the media keys as hot keys of the whole system. Other programs
// do not get them while the player runs. A key that another program has taken
// already stays with that one. Windows gives them back when the process ends.
//
// The desktop is told nothing of the song: hot keys have no use for it.
func Watch(_ context.Context, log *slog.Logger, h Handlers) *Keys {
	keys := []struct {
		name string
		vk   uintptr
		do   func()
	}{
		{"play/pause", vkMediaPlayPause, h.PlayPause},
		{"next", vkMediaNext, h.Next},
		{"previous", vkMediaPrev, h.Prev},
	}
	go func() {
		// Windows sends a hot key to the thread that registered it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		taken := false
		for i, k := range keys {
			if ok, _, err := registerHotKey.Call(0, uintptr(i), modNoRepeat, k.vk); ok == 0 {
				log.Warn("media keys: cannot take a key, another program may have it", "key", k.name, "error", err)
				continue
			}
			taken = true
		}
		if !taken {
			return
		}
		for {
			var m msg
			// 0 is the end of the thread's messages, -1 an error.
			if r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			if m.message == wmHotkey && m.wParam < uintptr(len(keys)) {
				keys[m.wParam].do()
			}
		}
	}()
	return nil
}
