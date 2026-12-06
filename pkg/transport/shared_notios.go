//go:build !ios

package transport

// sharedFile is true everywhere but iOS: the machine-wide rate file is used
// when the caller passes a RateDir. Platforms with no flock still open it and
// fall back to the process's own bucket when the lock is refused, as they did
// before this constant existed. See shared_ios.go for why iOS does not.
const sharedFile = true
