package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// exeSuffix ends the name of a download, so that the try with -version can
// start it: CreateProcess wants an executable's name to say so, and Go's
// exec looks names up by the endings in PATHEXT.
const exeSuffix = ".exe"

// swap puts the fetched program in place of the own. Windows neither
// overwrites nor deletes a program that runs (MoveFileEx with
// MOVEFILE_REPLACE_EXISTING fails on it), but it does rename one. So the
// own goes aside first as ".MultiPlayer.exe.old", which the next start
// deletes (clean); the running player goes on from it until it quits.
// Tried between two Windows PCs on 14.12.2026.
func swap(fetched, prog string) error {
	aside := asideName(prog)
	// One left from the last update, whose program may still run (a second
	// player from the same folder): then a name of its own.
	if err := os.Remove(aside); err != nil && !errors.Is(err, os.ErrNotExist) {
		aside = fmt.Sprintf("%s-%d", aside, time.Now().UnixNano())
	}
	if err := os.Rename(prog, aside); err != nil {
		return fmt.Errorf("cannot move the running program aside: %w", err)
	}
	if err := os.Rename(fetched, prog); err != nil {
		if berr := os.Rename(aside, prog); berr != nil {
			return fmt.Errorf("%w; and cannot put the old one back: %w", err, berr)
		}
		return err
	}
	return nil
}

// quietly keeps the try with -version from opening a console window: an
// exe built with -console would flash one up from the windowless player.
func quietly(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// asideName is where swap moves the running program: hidden by its dot
// only by convention, like the downloads next to it.
func asideName(prog string) string {
	return filepath.Join(filepath.Dir(prog), "."+filepath.Base(prog)+oldSuffix)
}
