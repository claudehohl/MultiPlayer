//go:build windows || darwin

package main

import (
	"io"
	"os"
)

// logConsole is where the log goes beside its file (logout_file.go).
func logConsole() io.Writer { return os.Stderr }
