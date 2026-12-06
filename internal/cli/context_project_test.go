package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// traceProfile declares two organisations over one source: open, whose
// profile declares trace: tracked, and shut, which declares nothing and so
// reads as none.
const traceProfile = `{
  "schema": "3.1", "name": "tp",
  "sources": { "tp-jira": { "kind": "jira", "host": "jira.tp.example", "credentialKey": "tp-jira-pat" } },
  "organisations": {
    "open": { "roles": { "issues": "tp-jira" }, "trace": "tracked" },
    "shut": { "roles": { "issues": "tp-jira" } }
  }
}`

// legacyProfile still carries a projects block, which 3.1 deprecates. It is
// read from $ANTLER_PROFILE_PATH, where a block may place only its own
// organisations' projects, so it declares the one it names.
const legacyProfile = `{
  "schema": "3.1", "name": "old",
  "organisations": { "old-org": { "roles": { "issues": "tp-jira" } } },
  "projects": { "legacy": { "organisation": "old-org", "roots": ["/nowhere/legacy"] } }
}`

// projectEnv is a home of its own -- no installed profiles, no packs, no
// central project configs -- with traceProfile on the search path, an
// absent user config, its own pin registry, and nothing selecting. It
// answers the profile directory, for a test that adds another.
func projectEnv(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	profiles := t.TempDir()
	writeTestFile(t, filepath.Join(profiles, "tp.json"), traceProfile)
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	awayFromAnyMarker(t)
	return profiles
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func projectBody(name, org string) string {
	return `{"schema": "3.1", "name": "` + name + `", "organisations": {"primary": "` + org + `"}}`
}

// putCentral writes the person's own central project config and answers its
// path.
func putCentral(t *testing.T, name, org string) string {
	t.Helper()
	path := filepath.Join(config.UserProjectDir(), name+".json")
	writeTestFile(t, path, projectBody(name, org))
	return path
}

// putRepoFile writes clone/.antler/project.json and answers its path.
func putRepoFile(t *testing.T, clone, name, org string) string {
	t.Helper()
	path := filepath.Join(clone, ".antler", "project.json")
	writeTestFile(t, path, projectBody(name, org))
	return path
}

// realTempDir is t.TempDir() with its symlinks resolved, the way git and
// os.Getwd name it on macOS.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, errb, code := runAntler(t, args...)
	if code != 0 {
		t.Fatalf("antler %v: exit %d, stderr: %s", args, code, errb)
	}
	return out
}

func TestContextNamesTheCentralProjectConfigInUse(t *testing.T) {
	projectEnv(t)
	path := putCentral(t, "svc", "shut")
	out := mustRun(t, "--for", "svc", "context")
	want := "  config        " + render.Tilde(path) + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("does not name the file in play; want %q in:\n%s", want, out)
	}
	if i, j := strings.Index(out, "  because"), strings.Index(out, want); i < 0 || j < i {
		t.Fatalf("the config line is not after because:\n%s", out)
	}
	if strings.Contains(out, "trace") || strings.Contains(out, "  settings ") {
		t.Fatalf("a none project with no override printed more than its file:\n%s", out)
	}
}

// The person's projects.<n>.settings is merged key by key, so nothing in
// what resolved would show it was there.
func TestContextNamesThePersonsSettingsOverride(t *testing.T) {
	projectEnv(t)
	putCentral(t, "svc", "shut")
	cfg := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfg, `{"projects": {"svc": {"settings": {"jira": {"project": "X"}}}}}`)
	t.Setenv("ANTLER_CONFIG", cfg)
	out := mustRun(t, "--for", "svc", "context")
	want := "  settings      projects.svc.settings in " + render.Tilde(cfg) + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("want %q in:\n%s", want, out)
	}
	// Not for another project, and not for a bare organisation.
	if out := mustRun(t, "--for", "org:shut", "context"); strings.Contains(out, "  settings ") {
		t.Fatalf("an organisation run named the override:\n%s", out)
	}
}

func TestContextNamesTheRepositoryFileAndWarnsAboutTheCentralOne(t *testing.T) {
	projectEnv(t)
	central := putCentral(t, "svc", "open")
	clone := realTempDir(t)
	repo := putRepoFile(t, clone, "svc", "open")
	t.Chdir(clone)
	out := mustRun(t, "context")
	for _, want := range []string{
		"  config        " + render.Tilde(repo) + "\n",
		"  trace         tracked\n",
		"warning: the central project config for svc (" + central + ") is not used; " + repo + " in this repository wins",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("want %q in:\n%s", want, out)
		}
	}
}

func TestContextSaysTrackedAndOnlyTracked(t *testing.T) {
	projectEnv(t)
	out := mustRun(t, "--for", "org:open", "context")
	if !strings.Contains(out, "  because       --for flag\n  trace         tracked\n") {
		t.Fatalf("a tracked organisation does not say so after because:\n%s", out)
	}
	if out := mustRun(t, "--for", "org:shut", "context"); strings.Contains(out, "trace") {
		t.Fatalf("a none organisation printed a trace line:\n%s", out)
	}
}

// The suite's own house default -- a profile with neither a trace nor a
// project config -- prints neither line, which is what keeps every golden
// pinned before this byte-identical.
func TestTheHouseDefaultPrintsNoConfigOrTraceLine(t *testing.T) {
	awayFromAnyMarker(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	out := mustRun(t, "context")
	if strings.Contains(out, "  config ") || strings.Contains(out, "  trace ") || strings.Contains(out, "  settings ") {
		t.Fatalf("the house default gained a line:\n%s", out)
	}
}

func TestContextListMarksTrackedOrganisationsAndListsDeprecations(t *testing.T) {
	profiles := projectEnv(t)
	writeTestFile(t, filepath.Join(profiles, "old.json"), legacyProfile)
	out := mustRun(t, "context", "--list")
	var open, shut string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "    open "):
			open = line
		case strings.HasPrefix(line, "    shut "):
			shut = line
		}
	}
	if !strings.HasSuffix(open, "  trace tracked") {
		t.Fatalf("the tracked organisation's row does not say so: %q\n%s", open, out)
	}
	if shut == "" || strings.Contains(shut, "trace") {
		t.Fatalf("the none organisation's row: %q\n%s", shut, out)
	}
	want := "\n  deprecated: profile old declares projects legacy in its projects block, which is deprecated"
	if !strings.Contains(out, want) {
		t.Fatalf("want %q in:\n%s", want, out)
	}
	if strings.Contains(out, "warning: profile old") {
		t.Fatalf("the deprecation also printed as a warning:\n%s", out)
	}
	// Said where the catalog is listed, and nowhere else.
	if out := mustRun(t, "--for", "org:shut", "context"); strings.Contains(out, "deprecated") {
		t.Fatalf("antler context printed a deprecation:\n%s", out)
	}
	raw := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	for _, w := range doc.Warnings {
		if strings.Contains(w, "deprecated") {
			t.Fatalf("a deprecation reached the warnings doctor.sh reports: %q", w)
		}
	}
}

func TestContextListJSONCarriesTraceLocationAndDeprecations(t *testing.T) {
	profiles := projectEnv(t)
	raw := mustRun(t, "context", "--list", "--json")
	if !strings.Contains(raw, `"deprecations": []`) {
		t.Fatalf("no deprecations must be [], not null or absent:\n%s", raw)
	}

	writeTestFile(t, filepath.Join(profiles, "old.json"), legacyProfile)
	putCentral(t, "svc", "open")
	// Two pinned clones: one resolving to the tracked organisation, one
	// naming nothing installed.
	good, bad := realTempDir(t), realTempDir(t)
	writeTestFile(t, filepath.Join(good, config.MarkerName), `{"for": "org:open"}`)
	writeTestFile(t, filepath.Join(bad, config.MarkerName), `{"for": "nope"}`)
	for _, dir := range []string{good, bad} {
		if err := state.RecordPin(state.PinsPath(), dir); err != nil {
			t.Fatal(err)
		}
	}
	var doc struct {
		Organisations []struct{ Name, Trace string }           `json:"organisations"`
		Projects      []struct{ Name, Trace, Location string } `json:"projects"`
		Markers       []struct {
			Dir   string `json:"dir"`
			Trace string `json:"trace"`
		} `json:"markers"`
		Deprecations []string `json:"deprecations"`
	}
	raw = mustRun(t, "context", "--list", "--json")
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	orgs := map[string]string{}
	for _, o := range doc.Organisations {
		orgs[o.Name] = o.Trace
	}
	if orgs["open"] != "tracked" || orgs["shut"] != "none" {
		t.Fatalf("organisation traces %v, want open=tracked shut=none", orgs)
	}
	projects := map[string]string{}
	for _, p := range doc.Projects {
		projects[p.Name] = p.Location + "/" + p.Trace
	}
	if projects["legacy"] != "profile/none" || projects["svc"] != "central/tracked" {
		t.Fatalf("project location/trace %v, want legacy=profile/none svc=central/tracked", projects)
	}
	markers := map[string]string{}
	for _, m := range doc.Markers {
		markers[m.Dir] = m.Trace
	}
	if markers[good] != "tracked" || markers[bad] != "" {
		t.Fatalf("marker traces %v, want %s=tracked %s=\"\"", markers, good, bad)
	}
	if !strings.Contains(raw, `"trace": ""`) {
		t.Fatalf("an unresolved marker's trace must be present and empty:\n%s", raw)
	}
	if len(doc.Deprecations) != 1 || !strings.HasPrefix(doc.Deprecations[0], "profile old declares projects legacy") {
		t.Fatalf("deprecations = %q", doc.Deprecations)
	}
}

// The listing is the catalog, not a resolution (ruling 7): a repository file
// in the working directory changes nothing in it.
func TestContextListIsTheSameFromInsideAClone(t *testing.T) {
	projectEnv(t)
	putCentral(t, "svc", "open")
	outside := mustRun(t, "context", "--list", "--json")
	clone := realTempDir(t)
	putRepoFile(t, clone, "svc", "open")
	t.Chdir(clone)
	if out := mustRun(t, "context"); !strings.Contains(out, "project.json") {
		t.Fatalf("the clone's file is not in play, so this compares nothing:\n%s", out)
	}
	if inside := mustRun(t, "context", "--list", "--json"); inside != outside {
		t.Fatalf("--list --json changed inside a clone\n--- outside ---\n%s\n--- inside ---\n%s", outside, inside)
	}
}

// trackedRepo is a git repository under projectEnv, the working directory,
// answered resolved the way git names it.
func trackedRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	projectEnv(t)
	root := realTempDir(t)
	markerGit(t, root, "init", "-q")
	markerGit(t, root, "commit", "-q", "--allow-empty", "-m", "root")
	t.Chdir(root)
	return root
}

func gitStatus(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git status: %v", err)
	}
	return string(out)
}

func readExclude(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

func TestInitTrackedWritesACommittableMarker(t *testing.T) {
	root := trackedRepo(t)
	before := readExclude(t, root)
	out := mustRun(t, "--for", "org:open", "context", "--init", "--tracked")
	path := filepath.Join(root, config.MarkerName)
	want := "\nwrote " + path + "  (org:open, because --for flag) -- meant to be committed, since open is trace: tracked\n"
	if out != want {
		t.Fatalf("output\n%q\nwant\n%q", out, want)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v, want 0644", st.Mode().Perm())
	}
	if got := readExclude(t, root); got != before {
		t.Fatalf("the exclude file changed:\n%s", got)
	}
	if got := gitStatus(t, root); got != "?? "+config.MarkerName+"\n" {
		t.Fatalf("git status --porcelain = %q, want the marker untracked and visible", got)
	}
	if got := readMarkerFor(t, path); got != "org:open" {
		t.Fatalf("marker records %q", got)
	}
	// It is a pin like any other, so install.sh learns of it.
	if !strings.Contains(mustRun(t, "context", "--list"), "org:open") {
		t.Fatal("the clone was not recorded as pinned")
	}
	// And under tracked, a committed marker draws no "tracked by git" warning.
	markerGit(t, root, "add", config.MarkerName)
	markerGit(t, root, "commit", "-q", "-m", "pin")
	if out := mustRun(t, "context"); strings.Contains(out, "is tracked by git") {
		t.Fatalf("a committed marker under tracked was warned about:\n%s", out)
	}
}

// --force over a marker plain --init wrote at 0600 makes it committable too.
func TestInitTrackedForceRewritesAtTheCommittableMode(t *testing.T) {
	root := trackedRepo(t)
	path := filepath.Join(root, config.MarkerName)
	writeTestFile(t, path, `{"for": "org:shut"}`)
	mustRun(t, "--for", "org:open", "context", "--init", "--tracked", "--force")
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("stat %v, err %v; want mode 0644", st, err)
	}
}

func TestInitTrackedSaysWhenAnExcludeLineHidesIt(t *testing.T) {
	root := trackedRepo(t)
	exclude := filepath.Join(root, ".git", "info", "exclude")
	writeTestFile(t, exclude, "# mine\n/"+config.MarkerName+"\n")
	out := mustRun(t, "--for", "org:open", "context", "--init", "--tracked")
	want := "  " + exclude + " already lists .antler.json, so git will not show it; commit it with git add -f .antler.json, or remove that line\n"
	if !strings.HasSuffix(out, want) {
		t.Fatalf("want the output to end with\n%q\ngot\n%q", want, out)
	}
	if got := readExclude(t, root); got != "# mine\n/"+config.MarkerName+"\n" {
		t.Fatalf("the exclude file was edited:\n%s", got)
	}
	// The same selection already pinned: nothing rewritten, still nothing
	// excluded, and the hidden line said again.
	out = mustRun(t, "--for", "org:open", "context", "--init", "--tracked")
	if !strings.Contains(out, "already pinned to org:open") || !strings.HasSuffix(out, want) {
		t.Fatalf("the re-run did not say the marker is hidden:\n%s", out)
	}
}

// The same selection already pinned, with no exclude line: --tracked adds
// none, where plain --init would.
func TestInitTrackedOverTheSamePinAddsNoExcludeLine(t *testing.T) {
	root := trackedRepo(t)
	writeTestFile(t, filepath.Join(root, config.MarkerName), `{"for": "org:open"}`)
	before := readExclude(t, root)
	out := mustRun(t, "--for", "org:open", "context", "--init", "--tracked")
	if !strings.Contains(out, "already pinned to org:open") {
		t.Fatalf("output:\n%s", out)
	}
	if got := readExclude(t, root); got != before {
		t.Fatalf("an exclude line was written:\n%s", got)
	}
}

func TestInitTrackedIsRefusedUnderNone(t *testing.T) {
	root := trackedRepo(t)
	before := readExclude(t, root)
	_, errb, code := runAntler(t, "--for", "org:shut", "context", "--init", "--tracked")
	if code == 0 {
		t.Fatal("--tracked was accepted under trace: none")
	}
	want := "--tracked writes a marker meant to be committed, and shut is trace: none -- its repositories carry no trace of antler; run antler context --init without --tracked"
	if !strings.Contains(errb, want) {
		t.Fatalf("want %q in stderr:\n%s", want, errb)
	}
	if _, err := os.Stat(filepath.Join(root, config.MarkerName)); err == nil {
		t.Fatal("a marker was written")
	}
	if got := readExclude(t, root); got != before {
		t.Fatalf("the exclude file changed:\n%s", got)
	}
	if got := gitStatus(t, root); got != "" {
		t.Fatalf("the clone changed: %q", got)
	}
}

func TestTrackedNeedsInit(t *testing.T) {
	root := trackedRepo(t)
	for _, args := range [][]string{
		{"--for", "org:open", "context", "--tracked"},
		{"--for", "org:open", "context", "--list", "--tracked"},
	} {
		_, errb, code := runAntler(t, args...)
		if code == 0 || !strings.Contains(errb, "--tracked only goes with --init") {
			t.Fatalf("%v: exit %d, stderr: %s", args, code, errb)
		}
	}
	if _, err := os.Stat(filepath.Join(root, config.MarkerName)); err == nil {
		t.Fatal("a marker was written")
	}
}

// Every value --init echoes is shown through config.ShowValue: a clone whose
// directory name carries a line break (or U+2028) must not split the
// "wrote" line, or forge one of antler's own after it.
func TestInitShowsAPathThatCouldBreakTheLineEscaped(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	for _, odd := range []string{"a\nwarning: forged", "a b"} {
		for _, args := range [][]string{
			{"context", "--init", "--force"},
			{"context", "--init", "--tracked", "--force"},
		} {
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				projectEnv(t)
				root := filepath.Join(realTempDir(t), odd)
				if err := os.Mkdir(root, 0o755); err != nil {
					t.Fatal(err)
				}
				markerGit(t, root, "init", "-q")
				// The marker already in place makes the reason echo the
				// directory: ".antler.json at <root>".
				writeTestFile(t, filepath.Join(root, config.MarkerName), `{"for": "org:open"}`)
				t.Chdir(root)
				out := mustRun(t, args...)
				path := filepath.Join(root, config.MarkerName)
				if strings.Contains(out, odd) {
					t.Fatalf("the directory reached the output raw:\n%s", out)
				}
				for _, want := range []string{
					"\nwrote " + config.ShowValue(path) + "  (org:open, because .antler.json at " + config.ShowValue(root) + ")",
				} {
					if !strings.Contains(out, want) {
						t.Fatalf("want %q in:\n%s", want, out)
					}
				}
			})
		}
	}
}
