//go:build !darwin && !linux && !windows

package term

import "os"

// IsTerminal is false on a platform this has not been taught. Rail 9 fails
// closed: an unknown platform refuses to write without --yes rather than
// prompting somebody who may not be there.
func IsTerminal(f *os.File) bool { return false }
