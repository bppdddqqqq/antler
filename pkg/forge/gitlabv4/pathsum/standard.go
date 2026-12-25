//go:build !antler_carried

// Package pathsum names a file the way a GitLab line code does.
package pathsum

import "crypto/sha1"

// Of is how GitLab names a file inside a line code. It protects nothing.
func Of(path []byte) [20]byte { return sha1.Sum(path) }
