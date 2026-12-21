//go:build unix

package update

import (
	"os"
	"syscall"
)

// lock takes an exclusive flock on path, as flock(1) in tools/deploy-pi
// does, and returns what releases it.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// dropLock leaves the lock file alone: tools/deploy-pi and install-dev.sh
// lock the same file with flock(1), and a file removed under a holder
// would let a second one lock another file of the same name.
func dropLock(string) {}
