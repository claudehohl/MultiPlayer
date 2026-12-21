//go:build !android

package audio

import (
	"log/slog"

	"github.com/gopxl/beep/v2"
)

// startNative: only Android has an output of its own (output_android.go);
// everywhere else beep's speaker plays.
func startNative(*Engine, beep.Streamer, *slog.Logger) bool { return false }
