//go:build unix

package transport

import "syscall"

// oNoFollow makes an open refuse a link at the final name rather than follow
// it. createPart's O_EXCL already refuses one; this says so in the request.
const oNoFollow = syscall.O_NOFOLLOW
