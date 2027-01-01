//go:build windows || darwin || android

package main

import (
	"io"
	"os"
	"path/filepath"
)

// logMax is how large the log may grow before a start sets it aside as
// multiplayer.log.old.
const logMax = 5 << 20

// logOutput is where the log goes on Windows, macOS and Android:
// multiplayer.log next to the database, and the platform's console as well -
// stderr, or logcat on Android (logConsole). The exe is built without a
// console (-H windowsgui), so stderr leads nowhere there; on 14.12.2026 a
// player froze on a Windows PC and left nothing to read. A build with
// -console shows it in its window too. A Mac app started from the Finder
// has no terminal either; started as MultiPlayer.app/Contents/MacOS/multiplayer
// from one, it shows the log there as well. An Android phone keeps its
// logcat for a few hours at most: on 30.12.2026 the music stopped on a
// train, and two days later the player's own lines were gone.
func logOutput(dbPath string) io.Writer {
	dir := filepath.Dir(dbPath)
	path := filepath.Join(dir, "multiplayer.log")
	if st, err := os.Stat(path); err == nil && st.Size() > logMax {
		os.Rename(path, path+".old")
	}
	os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return logConsole()
	}
	return both{f, logConsole()}
}

// both writes to the file and to the console; what counts is the file. Not
// io.MultiWriter: that stops at the first error, and stderr without a
// console always fails.
type both struct{ file, other io.Writer }

func (b both) Write(p []byte) (int, error) {
	b.other.Write(p)
	return b.file.Write(p)
}
