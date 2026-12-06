//go:build ios || (!darwin && !linux)

package transport

import (
	"errors"
	"os"
	"time"
)

// Without flock the shared bucket is not attempted, and each process keeps
// its own -- the budget still holds per process, which is what it did before
// the file existed.
func lockFile(*os.File, time.Duration) error {
	return errors.New("no advisory file lock on this platform")
}

func unlockFile(*os.File) {}
