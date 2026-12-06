//go:build darwin

package term

import "golang.org/x/sys/unix"

// The request number differs per platform; x/sys names both.
const ioctlReadTermios = unix.TIOCGETA

const ioctlWriteTermios = unix.TIOCSETA
