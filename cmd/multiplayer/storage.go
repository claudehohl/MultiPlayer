//go:build !android

package main

import (
	"context"
	"log/slog"

	"multiplayer/internal/db"
	"multiplayer/internal/scan"
)

// askForStorage: only Android makes an app ask before reading shared
// folders (storage_android.go).
func askForStorage(context.Context, *db.DB, *scan.Scanner, *slog.Logger) {}
