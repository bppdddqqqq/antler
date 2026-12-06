package state

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRecordPinIsIdempotentAndSorted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "pins.json")
	for _, dir := range []string{"/b/clone", "/a/clone", "/b/clone", "/a/clone/"} {
		if err := RecordPin(path, dir); err != nil {
			t.Fatalf("RecordPin(%q): %v", dir, err)
		}
	}
	var warn bytes.Buffer
	got := LoadPins(path, &warn)
	if want := []string{"/a/clone", "/b/clone"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pins = %q, want %q", got, want)
	}
	if warn.Len() > 0 {
		t.Fatalf("a file RecordPin wrote warned on load: %s", warn.String())
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("pins.json mode = %v, want 0600", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"version": 1`) || !strings.Contains(string(raw), `"clones"`) {
		t.Errorf("pins.json is not the documented shape:\n%s", raw)
	}
	if err := RecordPin(path, "relative/dir"); err == nil {
		t.Error("a relative directory was recorded")
	}
}

func TestForgetPinReportsWhetherItWasThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pins.json")
	if gone, err := ForgetPin(path, "/a/clone"); err != nil || gone {
		t.Fatalf("forgetting from no file: gone=%v err=%v", gone, err)
	}
	for _, d := range []string{"/a/clone", "/b/clone"} {
		if err := RecordPin(path, d); err != nil {
			t.Fatal(err)
		}
	}
	if gone, err := ForgetPin(path, "/a/clone"); err != nil || !gone {
		t.Fatalf("forgetting a recorded clone: gone=%v err=%v", gone, err)
	}
	if gone, err := ForgetPin(path, "/a/clone"); err != nil || gone {
		t.Fatalf("forgetting it twice: gone=%v err=%v", gone, err)
	}
	if got := LoadPins(path, nil); !reflect.DeepEqual(got, []string{"/b/clone"}) {
		t.Fatalf("pins = %q, want only /b/clone", got)
	}
}

func TestACorruptPinsFileReadsAsEmptyAndWarnsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pins.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var warn bytes.Buffer
	if got := LoadPins(path, &warn); len(got) != 0 {
		t.Fatalf("a corrupt file read as %q", got)
	}
	if n := strings.Count(warn.String(), "\n"); n != 1 || !strings.Contains(warn.String(), path) {
		t.Fatalf("want one warning naming %s, got:\n%s", path, warn.String())
	}
	// A record over a file it cannot read refuses rather than replacing it:
	// a hand edit with a typo would otherwise lose every other clone.
	if err := RecordPin(path, "/a/clone"); err == nil {
		t.Fatal("RecordPin overwrote a file it could not read")
	}
	if got := LoadPins(filepath.Join(t.TempDir(), "absent.json"), &warn); len(got) != 0 {
		t.Fatalf("an absent file read as %q", got)
	}
}

func TestPinsLiveBesideTheSeenFile(t *testing.T) {
	t.Setenv("ANTLER_STATE", "/x/seen.json")
	if got := PinsPath(); got != "/x/pins.json" {
		t.Fatalf("PinsPath() = %q, want /x/pins.json", got)
	}
}
