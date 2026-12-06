//go:build !darwin && !linux

package secret

import "time"

// Without flock, writes are serialised within the process only -- which is
// what the vault did before a read path could write it.
func lockPath(string, time.Duration) (func(), error) { return func() {}, nil }
