//go:build !darwin && !linux

package term

import (
	"fmt"
	"io"
	"os"
)

// ReadSecret is unavailable where the echo-off path has not been written.
// It refuses rather than falling back to an echoing read: a token on screen is
// a token in a scrollback buffer.
func ReadSecret(_ *os.File, _ io.Writer, _ string) (string, error) {
	return "", fmt.Errorf("reading a secret without echo is not implemented on this platform")
}
