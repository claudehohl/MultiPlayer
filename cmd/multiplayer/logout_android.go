package main

/*
#cgo LDFLAGS: -llog
#include <android/log.h>
#include <stdlib.h>

static void mp_log(int prio, const char *line) {
	__android_log_write(prio, "multiplayer", line);
}
*/
import "C"

import (
	"bytes"
	"io"
	"unsafe"
)

// logConsole is where the log goes beside its file (logout_file.go). On
// Android stderr leads nowhere, so the lines go to the system log, where
// `adb logcat -s multiplayer` shows them.
func logConsole() io.Writer { return logcat{} }

type logcat struct{}

// Write takes what slog writes: one record, one line, at once.
func (logcat) Write(p []byte) (int, error) {
	prio := C.int(C.ANDROID_LOG_INFO)
	switch {
	case bytes.Contains(p, []byte("level=ERROR")):
		prio = C.ANDROID_LOG_ERROR
	case bytes.Contains(p, []byte("level=WARN")):
		prio = C.ANDROID_LOG_WARN
	case bytes.Contains(p, []byte("level=DEBUG")):
		prio = C.ANDROID_LOG_DEBUG
	}
	line := C.CString(string(bytes.TrimRight(p, "\n")))
	C.mp_log(prio, line)
	C.free(unsafe.Pointer(line))
	return len(p), nil
}
