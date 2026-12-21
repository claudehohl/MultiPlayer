//go:build !windows

package update

import (
	"os"
	"os/exec"
)

// exeSuffix ends the name of a download. Nothing here: Linux runs a file
// by its mode, not its name.
const exeSuffix = ""

// swap renames the fetched program over the own. Linux lets a running
// program's file be replaced: the running one keeps its inode.
func swap(fetched, prog string) error { return os.Rename(fetched, prog) }

// quietly lets the try run (-version) start as it is.
func quietly(*exec.Cmd) {}
