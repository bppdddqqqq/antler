//go:build darwin || linux

package secret

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// lockPath takes an exclusive advisory lock on path, creating it, trying for
// up to wait. It never blocks outright: a process wedged holding the lock
// must not wedge every other antler with it. The same shape as transport's
// shared rate bucket, for the same reason.
func lockPath(path string, wait time.Duration) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			f.Close()
			return nil, err
		}
		time.Sleep(time.Millisecond)
	}
}
