//go:build unix

package guard

import "golang.org/x/sys/unix"

// executable is os.access(path, X_OK): whether this process may run it,
// which the mode bits alone cannot say.
func executable(path string) bool {
	return unix.Access(path, unix.X_OK) == nil
}
