package main

import (
	"path/filepath"

	"multiplayer/internal/ui"
)

// defaultDB puts the database into the app's own storage. An app may write
// nowhere else, and Go's idea of a home directory there is /sdcard, which is
// not the app's. The socket of internal/remote lands next to it, as Android
// has no XDG_RUNTIME_DIR.
func defaultDB() string {
	return filepath.Join(ui.App().Storage().RootURI().Path(), "multiplayer.db")
}
