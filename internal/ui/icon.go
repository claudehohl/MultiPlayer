package ui

import (
	_ "embed"

	"fyne.io/fyne/v2"
)

// iconPNG is the record with the play button (assets/logo/platte-1.svg at
// 256 px). Windows shows it in the title bar and the taskbar; the exe itself
// carries the same picture as a resource (cmd/multiplayer/multiplayer.ico).
//
//go:embed icon.png
var iconPNG []byte

var appIcon = fyne.NewStaticResource("icon.png", iconPNG)
