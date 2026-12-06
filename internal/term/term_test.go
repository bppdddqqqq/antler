package term

import (
	"os"
	"testing"
)

// The bug this package exists for: /dev/null is a character device, so a
// stat-based check called it a terminal and prompted a caller that could not
// answer. Rail 9's refusal turns on this being right.
func TestDevNullIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Skipf("no %s here: %v", os.DevNull, err)
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice == 0 {
		t.Skip("this platform does not report /dev/null as a character device, " +
			"so it cannot reproduce the confusion")
	}
	if IsTerminal(f) {
		t.Fatal("/dev/null reported as a terminal")
	}
}

func TestAPipeIsNotATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if IsTerminal(r) {
		t.Fatal("a pipe reported as a terminal")
	}
}

func TestARegularFileIsNotATerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(f) {
		t.Fatal("a regular file reported as a terminal")
	}
}

func TestNilIsNotATerminal(t *testing.T) {
	if IsTerminal(nil) {
		t.Fatal("nil reported as a terminal")
	}
}
