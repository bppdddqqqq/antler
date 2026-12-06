//go:build !unix

package guard

// executable has no access(2) to ask here; a file that exists counts, and on
// Windows a file is run by its extension, not a mode bit.
func executable(string) bool { return true }
