//go:build !android

package update

import (
	"context"
	"errors"
)

// Supported says whether Install can work on this platform. The desktop
// is built from source and never updates itself.
const Supported = false

func Install(context.Context, Info, string, func(done, total int64)) error {
	return errors.New("installing updates works on Android only")
}

func Cleanup() error { return nil }
