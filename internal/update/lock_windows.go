package update

import (
	"os"

	"golang.org/x/sys/windows"
)

// lock takes an exclusive lock on path, as lock_unix.go does with flock.
// No script puts a program in place on Windows at the same time, but two
// players from one folder could both be installing.
//
// The file goes again once released: on Windows no script shares it, and
// it is clutter next to MultiPlayer.exe. Safe there: Go opens files
// without FILE_SHARE_DELETE, so while another player has it open, waiting
// for the lock or holding it, the removal fails and the file stays.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	ol := new(windows.Overlapped)
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, ol); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		windows.UnlockFileEx(h, 0, 1, 0, ol)
		f.Close()
		os.Remove(path)
	}, nil
}

// dropLock removes a lock file an older program left behind (it kept the
// file); one in use stays, see lock.
func dropLock(path string) { os.Remove(path) }
