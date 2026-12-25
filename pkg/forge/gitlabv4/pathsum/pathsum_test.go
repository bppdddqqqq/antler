package pathsum

import (
	"bytes"
	"crypto/sha1"
	"testing"
)

// In either build. The lengths cross each edge of the padding.
func TestThePathSumIsSHA1(t *testing.T) {
	for n := range 200 {
		path := bytes.Repeat([]byte("é/"), n)[:n]
		if Of(path) != sha1.Sum(path) {
			t.Fatalf("the sum of %d bytes is wrong", n)
		}
	}
}
