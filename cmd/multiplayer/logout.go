//go:build !android && !windows && !darwin

package main

import (
	"io"
	"os"
)

// logOutput is where the log goes: stderr, which systemd keeps on the Pi.
// Android, Windows and macOS have their own (logout_android.go,
// logout_file.go).
func logOutput(string) io.Writer { return os.Stderr }
