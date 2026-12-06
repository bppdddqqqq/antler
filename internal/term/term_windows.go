//go:build windows

package term

import (
	"os"

	"golang.org/x/sys/windows"
)

// IsTerminal reports whether f is attached to a console. GetConsoleMode fails
// for anything that is not one, which is the same test isatty makes.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
