//go:build !unix && !windows

package update

// lock does nothing where there is neither flock nor LockFileEx: no system
// the player is built for.
func lock(string) (func(), error) { return func() {}, nil }

func dropLock(string) {}
