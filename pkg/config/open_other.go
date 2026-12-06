//go:build !unix

package config

import "os"

// openNoFollow is os.Open where the flags do not exist; the Lstat before it
// and the SameFile check after it still refuse a swapped path.
func openNoFollow(path string) (*os.File, error) { return os.Open(path) }

// createNoFollow is a plain create, not yet truncated, where the flags do
// not exist; the Lstat before it still refuses a link already in place.
func createNoFollow(path string, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE, mode)
}

// linkCount is 1 where os.FileInfo carries no link count.
func linkCount(os.FileInfo) uint64 { return 1 }
