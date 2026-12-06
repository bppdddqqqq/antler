package state

import (
	"os"
	"path/filepath"
	"testing"
)

// The seen file is under antler/ whatever else the state base holds: an atl
// directory -- the tool's name before it was antler -- is not read.
func TestTheSeenFileIsUnderAntlerWhateverElseIsThere(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	t.Setenv("ANTLER_STATE", "")
	if err := os.MkdirAll(filepath.Join(base, "atl"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, want := Path(), filepath.Join(base, "antler", "seen.json"); got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}
