//go:build !linux

package mouse

import (
	"context"
	"log/slog"
)

// Watch does nothing off Linux: there is no kernel input device to read. On a
// desktop the mouse works the interface like any other program.
func Watch(_ context.Context, log *slog.Logger, _ Handlers) {
	log.Info("mouse control is Linux only")
}
