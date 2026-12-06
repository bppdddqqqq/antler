package cli

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var updateWiki = flag.Bool("update-wiki", false, "rewrite the wiki goldens")

// The three Confluence commands were graded by dev/parity.py and by nothing
// else, so deleting it in phase 0b left them ungraded in both directions --
// the one Atlassian surface with no Go test is the one phase 1 rewrites.
//
// These goldens are captured from the implementation BEFORE the wiki
// abstraction touches it, which is the only reason the refactor can claim it
// changed nothing. A golden that changes during this phase is a behaviour
// change and is reviewed as one; see tests/fixtures/README.md.
//
// The argv matches the recorded query strings exactly. tests/fixtures/replay
// keys on the request, so `cql` needs -n 5 to reach the fixture recorded at
// limit=5 -- a mismatch here does not fail loudly, it serves nothing and pins
// an error path, which is the defect issue #41 was about.
func runConfluenceGolden(t *testing.T, name string, argv []string, replay string) {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	// A fixture profile, not the shipped one. These goldens render a page URL,
	// which carries the wiki's host -- under the shipped profile that is a real
	// hostname, and a golden is exactly where TestNoCompanySpecificValueInGoSource
	// says a company value must not sit. The behaviour under test is the
	// rendering, so the organisation is incidental and is neutralised rather
	// than exempted: CLAUDE.md's own remedy for a golden that only HAPPENS to
	// render under the shipped profile.
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "wiki"))
	t.Setenv("ANTLER_PROJECT", "wiki-example")
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))

	var out, errOut bytes.Buffer
	if code := Execute(argv, &out, &errOut); code != 0 {
		t.Fatalf("%v exited %d\nstdout: %s\nstderr: %s", argv, code, out.String(), errOut.String())
	}
	got := out.String() + dropSeamNotice(errOut.String())

	path := filepath.Join("..", "..", "tests", "fixtures", "wiki", name+".txt")
	if *updateWiki {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v -- capture with: go test ./internal/cli/ -run TestConfluence -update-wiki", err)
	}
	if got != string(want) {
		t.Errorf("%v output differs\n--- want ---\n%s\n--- got ---\n%s", argv, want, got)
	}
}

func TestConfluenceCommandsPrintWhatTheyAlwaysPrinted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		argv   []string
		replay string
	}{
		{"page", []string{"page", "1312097146"}, "page"},
		{"page-json", []string{"page", "1312097146", "--json"}, "page"},
		{"page-json-raw", []string{"page", "1312097146", "--json-raw"}, "page"},
		{"cql", []string{"cql", "release notes", "-n", "5"}, "cql"},
		{"cql-json", []string{"cql", "release notes", "-n", "5", "--json"}, "cql"},
		{"spaces", []string{"spaces"}, "spaces"},
		{"spaces-json", []string{"spaces", "--json"}, "spaces"},
	} {
		t.Run(tc.name, func(t *testing.T) { runConfluenceGolden(t, tc.name, tc.argv, tc.replay) })
	}
}
