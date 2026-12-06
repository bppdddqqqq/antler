//go:build !unix

package jira

import "os"

// checkOwnerAndMode has nothing to check where a file carries no owner uid
// and its mode bits are not its permissions; the folder is still refused
// when it is a link or not a folder at all.
func checkOwnerAndMode(string, os.FileInfo, int, string) error { return nil }
