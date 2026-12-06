package cli

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateExtendsGoldens = flag.Bool("update-extends-goldens", false, "write the missing extends goldens")

// compareExtendsGolden grades got against an extends golden at path. Under
// -update-extends-goldens it writes a golden that does not exist yet and never
// overwrites one that does: a changed golden is a changed specification,
// edited by hand and reviewed.
func compareExtendsGolden(t *testing.T, path, got string) {
	t.Helper()
	want, err := os.ReadFile(path)
	if os.IsNotExist(err) && *updateExtendsGoldens {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("drifted from %s\n--- want ---\n%s\n--- got ---\n%s", path, want, got)
	}
}

// A child organisation's `antler config` is the merged view: its own keys over
// its parent's, the parent's keys it never mentions kept, in the parent's
// section order and then the child's new sections.
func TestConfigForAChildPrintsTheMergedView(t *testing.T) {
	// Only the two extends fixtures: an empty config home, so the suite's
	// own profiles are absent, and no user file.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "extends"))
	t.Setenv("ANTLER_PROJECT", "backend")
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("ANTLER_CONFIG", cfgPath)

	for _, form := range []struct {
		args   []string
		golden string
	}{
		{[]string{"config"}, "config-backend.txt"},
		{[]string{"config", "--json"}, "config-backend.json"},
	} {
		out, errb, code := runAntler(t, form.args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, stderr: %s", form.args, code, errb)
		}
		// The golden cannot hold a temp path.
		got := strings.ReplaceAll(out+errb, cfgPath, "<CONFIG>")
		compareExtendsGolden(t, filepath.Join("..", "..", "tests", "fixtures", "extends", form.golden), got)
	}
}
