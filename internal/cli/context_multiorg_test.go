package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// cliMainlineClone is pkg/config's mainlineClone for this package: a
// home of its own holding the multiorg fixture profiles and the central
// project config mainline -- primary inhouse, also public -- rooted at a
// fresh directory, which it returns. Resolution is the subject, so it clears
// $ANTLER_PROJECT, which TestMain sets to house.
func cliMainlineClone(t *testing.T) string {
	t.Helper()
	return cliProjectClone(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public"]},`+
		`"settings":{"gitlab":{"repos":["inhouse/app","inhouse/lib"]},"github":{"repos":["public/antler","public/site"]}}}`)
}

// cliProjectClone is cliMainlineClone for any central project config: doc is
// the project's document less its roots, which are set to a fresh directory
// that is returned. Every extra is one more profile document installed beside
// the multiorg fixtures.
func cliProjectClone(t *testing.T, doc string, extra ...string) string {
	t.Helper()
	installMultiorg(t, extra...)
	var project map[string]any
	if err := json.Unmarshal([]byte(doc), &project); err != nil {
		t.Fatalf("project document: %v", err)
	}
	root := t.TempDir()
	project["roots"] = []string{root}
	raw, err := json.Marshal(project)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(config.UserProjectDir(), project["name"].(string)+".json"), string(raw))
	return root
}

// cliRepoFileClone is cliProjectClone for a project declared by the clone
// itself: doc is written to a fresh git repository's .antler/project.json,
// with no central declaration, and the repository is returned.
func cliRepoFileClone(t *testing.T, doc string, extra ...string) string {
	t.Helper()
	installMultiorg(t, extra...)
	root := realTempDir(t)
	if _, err := exec.LookPath("git"); err == nil {
		markerGit(t, root, "init", "-q")
	}
	writeTestFile(t, filepath.Join(root, config.RepoProjectDir, config.RepoProjectFile), doc)
	return root
}

// installMultiorg is a home of its own holding the multiorg fixture profiles
// and every extra profile document, with nothing selecting. Resolution is the
// subject, so it clears $ANTLER_PROJECT, which TestMain sets to house.
func installMultiorg(t *testing.T, extra ...string) {
	t.Helper()
	fixtures, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "profiles", "multiorg"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	paths, err := filepath.Glob(filepath.Join(fixtures, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no multiorg fixtures: %v", err)
	}
	for _, p := range paths {
		copyFixture(t, p, filepath.Join(config.UserProfileDir(), filepath.Base(p)))
	}
	for i, d := range extra {
		writeTestFile(t, filepath.Join(config.UserProfileDir(), fmt.Sprintf("extra-%d.json", i)), d)
	}
}

func TestContextInitRefusesToSaveANarrowing(t *testing.T) {
	root := cliMainlineClone(t)
	t.Chdir(root)
	_, stderr, code := runAntler(t, "--for", "public", "context", "--init")
	if code != 1 || !strings.Contains(stderr, `cannot save --for narrowing to "public" within project "mainline"`) {
		t.Fatalf("code %d stderr %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, config.MarkerName)); !os.IsNotExist(err) {
		t.Fatalf("a refused --init wrote a marker: %v", err)
	}
}

func TestContextNamesEveryBoundOrganisationAndItsRoles(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	out := mustRun(t, "context")
	for _, want := range []string{
		"  organisation  inhouse\n  bound         inhouse (primary), public\n",
		"\n  public -- read only unless a ref or --for names it\n",
		"public-github", "api.github.public.example",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in:\n%s", want, out)
		}
	}
	// The acting organisation's rows come before the read-only one's.
	if i, j := strings.Index(out, "gitlab.inhouse.example"), strings.Index(out, "api.github.public.example"); i < 0 || j < i {
		t.Fatalf("the bound organisation's roles are not after the acting one's:\n%s", out)
	}
}

func TestContextShowsANarrowingInItsReason(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	out := mustRun(t, "--for", "public", "context")
	if !strings.Contains(out, "  organisation  public\n") || !strings.Contains(out, `  because       --for flag, within project "mainline" (roots match`) ||
		!strings.Contains(out, "\n  inhouse -- read only unless a ref or --for names it\n") {
		t.Fatalf("got:\n%s", out)
	}
	if !strings.Contains(out, "  bound         inhouse (primary), public\n") {
		t.Fatalf("a narrowing does not keep the bound line:\n%s", out)
	}
}

// An organisation the project binds that does not resolve is named, with
// why, rather than left out of the listing as though it were never bound.
func TestContextNamesABoundOrganisationThatDoesNotResolve(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"ghostly","organisations":{"primary":"inhouse","also":["public","ghost"]}}`))
	out := mustRun(t, "context")
	for _, want := range []string{
		"  bound         inhouse (primary), public, ghost (does not resolve)\n",
		"\n  ghost -- read only unless a ref or --for names it\n  (does not resolve: no organisation named \"ghost\")\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in:\n%s", want, out)
		}
	}
}

func TestContextListJSONCarriesAlsoAndTheStrictestTrace(t *testing.T) {
	cliMainlineClone(t)
	var doc contextJSON
	mustJSON(t, mustRun(t, "context", "--list", "--json"), &doc)
	p := findProject(t, doc, "mainline")
	if !reflect.DeepEqual(p.Also, []string{"public"}) || p.Trace != "tracked" {
		t.Fatalf("got %+v", p)
	}
	for _, q := range doc.Projects {
		if q.Also == nil {
			t.Fatalf("project %s: also is null, want []", q.Name)
		}
	}
}

func TestContextListTextNamesAProjectsOtherOrganisations(t *testing.T) {
	cliMainlineClone(t)
	out := mustRun(t, "context", "--list")
	var row string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "    mainline ") {
			row = l
		}
	}
	if !strings.HasSuffix(row, "  also public") {
		t.Fatalf("the mainline row does not end with its also: %q\n%s", row, out)
	}
}

func mustJSON(t *testing.T, out string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Fatalf("%v in:\n%s", err, out)
	}
}

func findProject(t *testing.T, doc contextJSON, name string) projectJSON {
	t.Helper()
	for _, p := range doc.Projects {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no project %q in %+v", name, doc.Projects)
	return projectJSON{}
}
