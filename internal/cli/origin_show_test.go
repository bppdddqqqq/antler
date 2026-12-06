package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Phase 3 Task 2, fix round 3: an origin is a file path, and a directory a
// profile is read from may be named with a newline or a U+2028. The text
// listings print it on a row of their own format, so it is shown escaped
// there -- --json carries it as JSON, which is escaped already.
func TestAnOriginCannotForgeARowOfAListing(t *testing.T) {
	for name, r := range map[string]string{"newline": "\n", "U+2028": "\u2028"} {
		profileHome(t)
		dir := filepath.Join(t.TempDir(), "p"+r+"FORGED")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "acme.json"), []byte(acmeProfile), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ANTLER_PROFILE_PATH", dir)
		for _, args := range [][]string{{"context", "--list"}, {"profile", "list"}, {"pack", "list"}} {
			out, errb, code := runAntler(t, args...)
			if code != 0 {
				t.Fatalf("%s %v: exit %d\n%s%s", name, args, code, out, errb)
			}
			if strings.Contains(out, "\u2028") {
				t.Errorf("%s %v: a raw U+2028 was printed:\n%q", name, args, out)
			}
			for _, l := range strings.Split(out, "\n") {
				if strings.HasPrefix(l, "FORGED") {
					t.Errorf("%s %v: an origin printed a row of its own:\n%s", name, args, out)
				}
			}
			if want := `FORGED/acme.json"`; args[0] == "pack" && !strings.Contains(out, `FORGED"`) ||
				args[0] != "pack" && !strings.Contains(out, want) {
				t.Errorf("%s %v: the origin is not shown quoted:\n%s", name, args, out)
			}
		}
	}
}
