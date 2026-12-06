package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Phase 4's exit, the design's sentence: "a child organisation resolves with
// its parent's roles and loads its parent's skills". The first half is graded
// through the binary's own `antler context`. The second through
// `context --list --json`, the document install.sh and doctor.sh read to
// enable a clone's plugins; tests/test_install_extends.py is its script-side
// twin.

// copyFixture copies a committed fixture to dest, creating dest's directory.
func copyFixture(t *testing.T, src, dest string) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dest, string(raw))
}

// phase4ExitEnv is a home of its own -- no suite profiles -- with the parent
// in an installed pack and the child in the person's own profiles: the
// crossing ruling 8 allows. It answers where the child's profile lives.
func phase4ExitEnv(t *testing.T) string {
	t.Helper()
	// Absolute before the working directory moves away from any marker.
	fixtures, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "profiles", "extends"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	awayFromAnyMarker(t)

	pack := filepath.Join(config.PacksDir(), "company-pack")
	writeTestFile(t, filepath.Join(pack, config.PackManifestName), `{"name": "company-pack", "version": "1.0.0"}`)
	copyFixture(t, filepath.Join(fixtures, "company.json"), filepath.Join(pack, "profiles", "company.json"))
	child := filepath.Join(config.UserProfileDir(), "backend.json")
	copyFixture(t, filepath.Join(fixtures, "backend.json"), child)
	return child
}

func TestExitAChildOrganisationResolvesWithItsParentsRoles(t *testing.T) {
	phase4ExitEnv(t)
	out := mustRun(t, "--for", "backend", "context")
	for _, want := range []string{
		"  organisation  backend\n  extends       company\n",
		// The parent's issues role, said to be the parent's.
		"jira.company.example", "(from company)",
		// The child's own code role.
		"gitlab.company.example",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "bitbucket.company.example") {
		t.Fatalf("the child's own code role did not override the parent's:\n%s", out)
	}
	// Exactly one inherited row: the child's own code row is not marked.
	if n := strings.Count(out, "(from "); n != 1 {
		t.Fatalf("want one inherited role row, got %d in:\n%s", n, out)
	}
}

func TestExitAChildOrganisationLoadsItsParentsSkills(t *testing.T) {
	phase4ExitEnv(t)
	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Organisations []struct {
			Name    string   `json:"name"`
			Extends string   `json:"extends"`
			Lineage []string `json:"lineage"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v in:\n%s", err, out)
	}
	got := map[string][]string{}
	for _, o := range doc.Organisations {
		got[o.Name] = o.Lineage
	}
	// The lineage is the field install.sh expands each clone by: a clone of
	// backend is enabled for org-backend and then org-company.
	want := map[string][]string{"backend": {"company"}, "company": {}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lineages %v, want %v in:\n%s", got, want, out)
	}
}

func TestExitACycleOrAMissingParentIsRefusedByName(t *testing.T) {
	child := phase4ExitEnv(t)
	raw, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(raw), `"extends": "company"`, `"extends": "nobody"`, 1)
	if broken == string(raw) {
		t.Fatal("the fixture no longer extends company; this test edits nothing")
	}
	writeTestFile(t, child, broken)

	out, errb, code := runAntler(t, "--for", "backend", "context")
	if code != 1 {
		t.Fatalf("a child extending nothing installed: exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, out, errb)
	}
	for _, want := range []string{`"nobody"`, "does not resolve"} {
		if !strings.Contains(errb, want) {
			t.Fatalf("want %q in stderr:\n%s", want, errb)
		}
	}
	// The refusal is the organisation's, not the machine's: the parent
	// that has nothing to do with it still resolves.
	if _, errb, code := runAntler(t, "--for", "company", "context"); code != 0 {
		t.Fatalf("an unrelated organisation stopped resolving: exit %d, stderr:\n%s", code, errb)
	}

	// A cycle is refused the same way, naming the chain.
	writeTestFile(t, child, strings.Replace(string(raw), `"extends": "company"`, `"extends": "backend-two"`, 1)+"\n")
	writeTestFile(t, filepath.Join(config.UserProfileDir(), "backend-two.json"), `{
  "schema": "3.2", "name": "backend-two",
  "organisations": {"backend-two": {"extends": "backend"}}
}`)
	_, errb, code = runAntler(t, "--for", "backend", "context")
	if code != 1 || !strings.Contains(errb, "backend -> backend-two -> backend") || !strings.Contains(errb, "does not resolve") {
		t.Fatalf("a cycle: exit %d, stderr:\n%s", code, errb)
	}
	if _, errb, code := runAntler(t, "--for", "company", "context"); code != 0 {
		t.Fatalf("a cycle elsewhere stopped company resolving: exit %d, stderr:\n%s", code, errb)
	}
}
