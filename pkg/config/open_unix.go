//go:build unix

package config

import (
	"os"
	"syscall"
)

// openNoFollow opens a repository file without following a final symlink
// and without blocking on a FIFO, so a path swapped after the Lstat can
// neither redirect the read nor hang every command run in the clone.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// createNoFollow opens a marker for writing -- created at mode, or opened
// as it is, not yet truncated, so the caller can look at what it opened
// first -- without following a final symlink, so a link swapped in after
// the Lstat cannot redirect the write. O_NONBLOCK makes a FIFO in its place
// fail rather than wait for a reader.
func createNoFollow(path string, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, mode)
}

// linkCount is how many names the file fi describes has; 1 when the
// platform cannot say.
func linkCount(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
