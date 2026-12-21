//go:build !android

package main

import (
	"os"
	"path/filepath"
	"runtime"
)

// defaultDB keeps the database with the user's other application data. The
// kitchen panel names its own place with -db. On Windows that is %APPDATA%,
// where a roaming profile carries it along like other settings.
func defaultDB() string {
	if runtime.GOOS == "windows" {
		if dir, err := os.UserConfigDir(); err == nil {
			return filepath.Join(dir, "multiplayer", "multiplayer.db")
		}
	}
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "multiplayer", "multiplayer.db")
}
