//go:build android || (!linux && !windows)

package mediakeys

import (
	"context"
	"log/slog"
)

// Watch does nothing on macOS and Android. Both hand the keys only to a
// player that takes part in their own media controls.
func Watch(context.Context, *slog.Logger, Handlers) *Keys { return nil }
