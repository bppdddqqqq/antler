//go:build !unix

package transport

// oNoFollow is nothing where the flag does not exist; createPart's O_EXCL
// still refuses any name already in place, a link included.
const oNoFollow = 0
