package main

import (
	"bufio"
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	rtdebug "runtime/debug"
)

// keepCrashes makes the runtime write a crash - panic or fatal error, with
// every goroutine's stack - into crash.txt next to the database, and logs the
// one the last run left behind.
//
// On Android the runtime's own output goes to logcat line by line, and of a
// crash at start only the first line arrived ("panic: runtime error: index
// out of range [34] with length 1"), without a stack. The phone keeps its log
// for a few minutes anyway. A file is there at the next start.
//
// Called only once this process is the player: a second start that hands its
// file over must not empty the running player's crash file.
func keepCrashes(dbPath string, log *slog.Logger) {
	path := filepath.Join(filepath.Dir(dbPath), "crash.txt")
	if b, err := os.ReadFile(path); err == nil && len(bytes.TrimSpace(b)) > 0 {
		log.Error("the last run crashed", "file", path+".last")
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			log.Error("crash: " + sc.Text())
		}
		// Kept under another name, to be fetched later: the next crash
		// would otherwise overwrite it.
		os.Rename(path, path+".last")
	}
	f, err := os.Create(path)
	if err != nil {
		log.Warn("cannot keep crashes in a file", "error", err)
		return
	}
	defer f.Close() // the runtime keeps its own copy of the descriptor
	rtdebug.SetTraceback("all")
	if err := rtdebug.SetCrashOutput(f, rtdebug.CrashOptions{}); err != nil {
		log.Warn("cannot keep crashes in a file", "error", err)
	}
}
