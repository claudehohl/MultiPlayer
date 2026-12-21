//go:build !android && !windows

package main

import (
	"io"
	"os"
)

// logOutput is where the log goes: stderr, which systemd keeps on the Pi.
// Android and Windows have their own (logout_android.go, logout_windows.go).
func logOutput(string) io.Writer { return os.Stderr }
