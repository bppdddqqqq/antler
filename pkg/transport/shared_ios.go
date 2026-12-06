//go:build ios

package transport

// sharedFile is false on iOS, so the machine-wide rate file is never created
// or opened there, even when a caller passes a RateDir. An app is one process,
// and its sandboxed cache is not where any other antler lives, so a file meant
// to be shared between processes would be shared with nobody. lockFile
// refusing (shared_other.go) is not enough on its own: withShared creates the
// directory and opens the file before it asks for the lock. The limiter keeps
// its own in-process bucket instead, the degrade shared_other.go already
// describes for a platform with no flock.
const sharedFile = false
