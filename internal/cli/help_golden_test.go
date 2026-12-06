package cli

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

var update = flag.Bool("update", false, "rewrite the help goldens from the binary")

// fixtureProfileDir copies one profile out of tests/fixtures/profiles into a
// temp directory and returns it, for $ANTLER_PROFILE_PATH.
//
// The copy is not ceremony: the search path loads every .json in the directory
// it is given, so pointing it straight at tests/fixtures/profiles would load
// whatever else lands there later and make the caller depend on an unrelated
// fixture.
func fixtureProfileDir(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "profiles", name))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Every command's help, graded against the BINARY under the fixture profile.
//
// The corpus this replaced graded a frozen dump of the Python implementation's argparse parser
// against a frozen golden, with the Go binary out of the loop entirely -- so a
// command added, renamed or regrouped after the dump was taken changed nothing
// here, and six of the 52 had drifted by the time anybody looked. The list of
// cases comes from the registry instead, so a new command with no golden fails;
// _root.txt pins rootGroups' listing, and each group's golden the registry
// order its verbs are listed in.
//
// The environment is pinned for the same reasons the group goldens pinned it:
// COLUMNS reaches termWidth() before the terminal does, so a developer's
// $COLUMNS re-wraps every flag line; ANTLER_CONFIG points at a file that does not
// exist, so a config on the machine running the test cannot change what the
// help says; and $ANTLER_PROJECT selects the fixture organisation, without which
// the shipped profile and this one are two candidates and resolution refuses to
// guess. Under that profile the two values a golden would otherwise bake in --
// the acting organisation the root help names and the always-shown field label
// -- are the fixture's own, which is what keeps the corpus inside the
// company-value boundary.
//
// Regenerate with:  go test ./internal/cli/ -run TestEveryHelpMatchesItsGolden -update
// and read the diff before accepting it: a golden is a specification.
func TestEveryHelpMatchesItsGolden(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", fixtureProfileDir(t, "example.json"))
	t.Setenv("ANTLER_PROJECT", "example-project")

	cases := [][]string{{}} // the root
	for _, r := range registry(config.Builtin()) {
		var path []string
		if r.group != "" {
			path = append(path, r.group)
		}
		cases = append(cases, append(path, r.spec.Name))
	}

	// Two commands answering to the same golden name would silently grade one
	// of them twice and the other not at all, and -update would leave whichever
	// ran last. Nothing else in the tree would report it.
	seen := map[string]bool{}
	for _, path := range cases {
		name := goldenName(path)
		if seen[name] {
			t.Fatalf("two commands both want the golden %s.txt", name)
		}
		seen[name] = true
	}

	for _, path := range cases {
		name := goldenName(path)
		t.Run(name, func(t *testing.T) {
			out, errOut, code := runAntler(t, append(append([]string{}, path...), "--help")...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			golden := filepath.Join("..", "..", "tests", "fixtures", "help", name+".txt")
			if *update {
				if err := os.WriteFile(golden, []byte(out), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("no golden for %s; run with -update and review it", name)
			}
			if out != string(want) {
				t.Errorf("%s --help changed:\n--- got ---\n%s\n--- want ---\n%s", name, out, want)
			}
		})
	}
}

// goldenName is the file a command path is graded against: "_root" for the
// root, "<name>" for a top-level command, "<group>-<verb>" for a grouped one.
func goldenName(path []string) string {
	if len(path) == 0 {
		return "_root"
	}
	return strings.Join(path, "-")
}

// A parse failure is still argparse-shaped in the two ways that are contract
// rather than layout: exit code 2, and a last line naming the command and the
// problem. What changed is the usage block above it, which is cobra's now --
// so the assertion is on the parts an agent or a script reads, not on the
// column arithmetic that used to be graded byte for byte.
func TestUsageErrorsExitTwoWithTheCommandsUsage(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", fixtureProfileDir(t, "example.json"))
	t.Setenv("ANTLER_PROJECT", "example-project")

	out, errOut, code := runAntler(t, "pr", "approve")
	if code != 2 {
		t.Fatalf("exit %d, want 2; stdout %q stderr %q", code, out, errOut)
	}
	if out != "" {
		t.Errorf("a usage error must write nothing to stdout, got %q", out)
	}
	if !strings.HasPrefix(errOut, "Usage:") {
		t.Errorf("stderr must open with the command's usage, got %q", errOut)
	}
	want := "antler pr approve: error: the following arguments are required: id\n"
	if !strings.HasSuffix(errOut, want) {
		t.Errorf("stderr must end with %q, got %q", want, errOut)
	}
}
