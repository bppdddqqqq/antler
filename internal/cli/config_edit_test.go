package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// antler config set, get and unset edit the person's own config.json by key,
// and set/unset refuse any result antler would not load. Each test points
// ANTLER_CONFIG at a file of its own and runs the real command tree.

// editEnv points the config at path under a fixture profile, so resolution
// has an organisation and the tree builds the same way every run.
func editEnv(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("ANTLER_CONFIG", path)
	t.Setenv("ANTLER_PROFILE_PATH", fixtureProfileDir(t, "example.json"))
	t.Setenv("ANTLER_PROJECT", "example-project")
	return path
}

func runEdit(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Execute(args, &out, &errb)
	return out.String(), errb.String(), code
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSetWritesTheKeyAndAntlerLoadsIt(t *testing.T) {
	path := editEnv(t)
	out, errb, code := runEdit(t, "config", "set", "tui.refetchMinutes", "15")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if !strings.HasPrefix(out, "set tui.refetchMinutes = 15 in ") {
		t.Fatalf("stdout = %q", out)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.TUI.RefetchMinutes != 15 {
		t.Fatalf("loaded refetchMinutes %d, want 15", c.TUI.RefetchMinutes)
	}
}

func TestSetKeepsTheRestOfTheFileAndItsOrder(t *testing.T) {
	path := editEnv(t)
	writeFile(t, path, `{
  "tui": {"mouse": true},
  "defaultOrganisation": "example",
  "projects": {"example-project": {"roots": ["~/src"]}}
}
`)
	if _, errb, code := runEdit(t, "config", "set", "tui.refetchMinutes", "15"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	want := `{
  "tui": {
    "mouse": true,
    "refetchMinutes": 15
  },
  "defaultOrganisation": "example",
  "projects": {
    "example-project": {
      "roots": [
        "~/src"
      ]
    }
  }
}
`
	if got := readFile(t, path); got != want {
		t.Fatalf("file is\n%s\nwant\n%s", got, want)
	}
}

func TestSetRefusesAnUnknownTopLevelKeyAndWritesNothing(t *testing.T) {
	path := editEnv(t)
	before := "{\n  \"defaultOrganisation\": \"example\"\n}\n"
	writeFile(t, path, before)
	_, errb, code := runEdit(t, "config", "set", "defaultOrganisaton", "x")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	if !strings.Contains(errb, `"defaultOrganisaton" is not a key antler reads`) ||
		!strings.Contains(errb, "defaultOrganisation") {
		t.Fatalf("stderr = %q", errb)
	}
	if got := readFile(t, path); got != before {
		t.Fatalf("the file changed:\n%s", got)
	}
}

func TestSetRefusesAKeyTheTUIBlockDoesNotHave(t *testing.T) {
	path := editEnv(t)
	_, errb, code := runEdit(t, "config", "set", "tui.sectons", "[]")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	if !strings.Contains(errb, "config set: refused -- ") || !strings.Contains(errb, "The keys it takes are") {
		t.Fatalf("stderr = %q", errb)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused set created the file: %v", err)
	}
}

func TestSetRefusesAValueTheDecoderRejectsAndSaysHowToQuoteIt(t *testing.T) {
	editEnv(t)
	_, errb, code := runEdit(t, "config", "set", "defaultOrganisation", "true")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	for _, want := range []string{"would not load", "quote it:", `antler config set defaultOrganisation '"true"'`} {
		if !strings.Contains(errb, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, errb)
		}
	}
}

// A text value that the decoder refuses for another reason gets no quoting
// hint: it was already stored as text, so quoting it would change nothing.
func TestSetOffersNoQuotingHintForAValueThatWasAlreadyText(t *testing.T) {
	editEnv(t)
	_, errb, code := runEdit(t, "config", "set", "tui.refetchMinutes", "soon")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	if strings.Contains(errb, "quote it") {
		t.Fatalf("stderr offers a quoting hint for text:\n%s", errb)
	}
}

func TestSetRefusesARefetchAntlerTUIWouldRefuse(t *testing.T) {
	path := editEnv(t)
	_, errb, code := runEdit(t, "config", "set", "tui.refetchMinutes", "1")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	if !strings.Contains(errb, "config set: refused -- antler tui would refuse it: tui.refetchMinutes is 1") {
		t.Fatalf("stderr = %q", errb)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused set created the file: %v", err)
	}
}

// The theme is checked by internal/tui, which pkg/config cannot import,
// so CheckStartup alone would let a bad colour through to `antler tui`.
func TestSetRefusesAThemeAntlerTUIWouldRefuse(t *testing.T) {
	path := editEnv(t)

	// Bare 99 is a number, and a colour is a string: the decoder refuses it
	// and says how to quote it.
	_, errb, code := runEdit(t, "config", "set", "tui.theme.error.colour", "99")
	if code != 1 || !strings.Contains(errb, `antler config set tui.theme.error.colour '"99"'`) {
		t.Fatalf("exit %d, stderr = %q", code, errb)
	}
	// Quoted, it decodes -- and ResolveTheme refuses a colour outside 0-15.
	_, errb, code = runEdit(t, "config", "set", "tui.theme.error.colour", `"99"`)
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	if !strings.Contains(errb, "antler tui would refuse it: tui.theme \"error\" has colour \"99\"") {
		t.Fatalf("stderr = %q", errb)
	}
	// A style the browser does not draw is refused the same way.
	_, errb, code = runEdit(t, "config", "set", "tui.theme.nosuchstyle.bold", "true")
	if code != 1 || !strings.Contains(errb, `tui.theme "nosuchstyle" is not a style antler tui draws`) {
		t.Fatalf("exit %d, stderr = %q", code, errb)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused set created the file: %v", err)
	}
	// And a good one goes through.
	if _, errb, code := runEdit(t, "config", "set", "tui.theme.error.colour", `"3"`); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
}

// Unset is checked the same way, so removing one key cannot leave a theme
// entry drawing as nothing.
func TestUnsetRefusesLeavingAThemeAntlerTUIWouldRefuse(t *testing.T) {
	path := editEnv(t)
	before := "{\n  \"tui\": {\n    \"theme\": {\n      \"dim\": {\n        \"faint\": false,\n        \"colour\": \"8\"\n      }\n    }\n  }\n}\n"
	writeFile(t, path, before)
	_, errb, code := runEdit(t, "config", "unset", "tui.theme.dim.colour")
	if code != 1 || !strings.Contains(errb, "config unset: refused -- antler tui would refuse it: ") {
		t.Fatalf("exit %d, stderr = %q", code, errb)
	}
	if got := readFile(t, path); got != before {
		t.Fatalf("the file changed:\n%s", got)
	}
}

func TestSetIsNotBlockedByAProblemTheFileAlreadyHad(t *testing.T) {
	path := editEnv(t)
	writeFile(t, path, "{\n  \"tui\": {\n    \"refetchMinutes\": 1\n  }\n}\n")
	out, errb, code := runEdit(t, "config", "set", "defaultOrganisation", "acme")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, `set defaultOrganisation = "acme" in `) {
		t.Fatalf("stdout = %q", out)
	}
	if !strings.Contains(errb, "antler: warning: tui.refetchMinutes is 1") {
		t.Fatalf("stderr does not warn about the existing problem: %q", errb)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultOrganisation != "acme" || c.TUI.RefetchMinutes != 1 {
		t.Fatalf("loaded %q / %d", c.DefaultOrganisation, c.TUI.RefetchMinutes)
	}
}

func TestSetCreatesTheFileAndItsDirectoryWithPrivateModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "antler")
	path := filepath.Join(dir, "config.json")
	editEnv(t)
	t.Setenv("ANTLER_CONFIG", path)
	if _, errb, code := runEdit(t, "config", "set", "defaultOrganisation", "example"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %o, want 600", st.Mode().Perm())
	}
	dst, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dst.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %o, want 700", dst.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("the directory holds %d entries, want only config.json (a temp file left behind?)", len(entries))
	}
}

func TestGetPrintsTheUsersValueNotTheEffectiveOne(t *testing.T) {
	path := editEnv(t)
	writeFile(t, path, "{\n  \"tui\": {\"refetchMinutes\": 30, \"mouse\": true}\n}\n")
	out, errb, code := runEdit(t, "config", "get", "tui.refetchMinutes")
	if code != 0 || out != "  30\n" {
		t.Fatalf("exit %d, stdout %q, stderr %s", code, out, errb)
	}
	out, _, code = runEdit(t, "config", "get", "tui")
	if code != 0 || out != "  {\n    \"refetchMinutes\": 30,\n    \"mouse\": true\n  }\n" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
	// --json, which is what the MCP tool asks for, is the value as a document.
	out, _, code = runEdit(t, "config", "get", "tui", "--json")
	if code != 0 || out != "{\n  \"refetchMinutes\": 30,\n  \"mouse\": true\n}\n" {
		t.Fatalf("exit %d, --json stdout %q", code, out)
	}
}

func TestGetOfAnAbsentKeyExitsOneAndPointsAtAntlerConfig(t *testing.T) {
	path := editEnv(t)
	// No file at all.
	_, errb, code := runEdit(t, "config", "get", "defaultOrganisation")
	if code != 1 || !strings.Contains(errb, "defaultOrganisation is not set in ") ||
		!strings.Contains(errb, "; antler config shows the effective value") {
		t.Fatalf("exit %d, stderr %q", code, errb)
	}
	// A file without the key.
	writeFile(t, path, "{\n  \"tui\": {}\n}\n")
	_, errb, code = runEdit(t, "config", "get", "tui.mouse")
	if code != 1 || !strings.Contains(errb, "tui.mouse is not set in ") {
		t.Fatalf("exit %d, stderr %q", code, errb)
	}
}

func TestUnsetRemovesTheKeyAndRefusesAnAbsentOne(t *testing.T) {
	path := editEnv(t)
	writeFile(t, path, "{\n  \"defaultOrganisation\": \"example\",\n  \"tui\": {\"refetchMinutes\": 30}\n}\n")
	out, errb, code := runEdit(t, "config", "unset", "tui.refetchMinutes")
	if code != 0 || !strings.HasPrefix(out, "removed tui.refetchMinutes from ") {
		t.Fatalf("exit %d, stdout %q, stderr %s", code, out, errb)
	}
	want := "{\n  \"defaultOrganisation\": \"example\",\n  \"tui\": {}\n}\n"
	if got := readFile(t, path); got != want {
		t.Fatalf("file is\n%s\nwant\n%s", got, want)
	}
	_, errb, code = runEdit(t, "config", "unset", "tui.refetchMinutes")
	if code != 1 || !strings.Contains(errb, "tui.refetchMinutes is not set in ") {
		t.Fatalf("exit %d, stderr %q", code, errb)
	}
	if got := readFile(t, path); got != want {
		t.Fatalf("a refused unset changed the file:\n%s", got)
	}
}

func TestConfigSetAndUnsetAreConfigWritesAndGetIsARead(t *testing.T) {
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	var doc writeCommandsDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	scopes := map[string]string{}
	for _, c := range doc.Commands {
		scopes[strings.Join(c.Path, " ")] = c.Scope
	}
	for _, p := range []string{"config set", "config unset"} {
		if scopes[p] != "config" {
			t.Errorf("%s has scope %q, want config", p, scopes[p])
		}
	}
	if s, ok := scopes["config get"]; ok {
		t.Errorf("config get is in the write set with scope %q; it reads", s)
	}
}

func TestTheBareConfigCommandIsUnchanged(t *testing.T) {
	editEnv(t)
	out, errb, code := runEdit(t, "config", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("config --json is not JSON: %v\n%s", err, out)
	}
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"effective", "exists", "path"}) {
		t.Fatalf("config --json keys %v", keys)
	}
	// With verbs beneath it, a stray word after `config` is still refused
	// rather than silently printing the effective view.
	if _, _, code := runEdit(t, "config", "sett"); code != 2 {
		t.Fatalf("config sett exited %d, want 2", code)
	}
}

func TestEveryContractKindIsASettableSection(t *testing.T) {
	settable := settableTopLevel()
	for _, c := range pkgclient.Contracts() {
		if !slices.Contains(settable, c.Kind) {
			t.Errorf("contract %s has kind %q, which config set refuses", c.ID, c.Kind)
		}
	}
	for _, notMine := range []string{"targets", "maxChars"} {
		if slices.Contains(settable, notMine) {
			t.Errorf("%q is settable; it is not the person's to set", notMine)
		}
	}
}

// A dotfiles setup keeps config.json as a symlink into a repository. The edit
// has to land in that repository's file and leave the link a link.
func TestSetWritesThroughASymlinkedConfigAndKeepsTheLink(t *testing.T) {
	link := editEnv(t)
	target := filepath.Join(t.TempDir(), "dotfiles", "config.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, target, "{\n  \"defaultOrganisation\": \"example\"\n}\n")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, errb, code := runEdit(t, "config", "set", "tui.refetchMinutes", "15"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	st, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config.json is no longer a symlink (mode %v)", st.Mode())
	}
	c, err := config.Load(target)
	if err != nil {
		t.Fatal(err)
	}
	if c.TUI.RefetchMinutes != 15 || c.DefaultOrganisation != "example" {
		t.Fatalf("the target holds %d / %q", c.TUI.RefetchMinutes, c.DefaultOrganisation)
	}
	// unset goes through the same writer.
	if _, errb, code := runEdit(t, "config", "unset", "tui.refetchMinutes"); code != 0 {
		t.Fatalf("unset: exit %d, stderr: %s", code, errb)
	}
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("unset replaced the symlink with a regular file")
	}
}

// A projects entry takes only roots, settings and tui: any other key decodes, is
// set aside and warned about by context --list, so writing one would exit 0
// and do nothing.
func TestSetRefusesAProjectKeyTheEntryWouldIgnore(t *testing.T) {
	path := editEnv(t)
	_, errb, code := runEdit(t, "config", "set", "projects.acme.root", `["~/x"]`)
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	for _, want := range []string{"config set: refused -- ", "projects.acme.root", `takes only "roots", "settings" and "tui"`} {
		if !strings.Contains(errb, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, errb)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused set created the file: %v", err)
	}
	if _, errb, code := runEdit(t, "config", "set", "projects.acme.roots", `["~/x"]`); code != 0 {
		t.Fatalf("roots refused: exit %d, stderr: %s", code, errb)
	}
}

// settings is the second key a projects entry takes: the person's own
// override of a project's settings, key by key.
func TestConfigSetAcceptsAProjectsSettingsKey(t *testing.T) {
	path := editEnv(t)
	if _, errb, code := runEdit(t, "config", "set", "projects.acme.settings.jira.project", `"X"`); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.IgnoredProjectKeys(); len(got) != 0 {
		t.Fatalf("the written key is ignored on load: %q", got)
	}
	if !strings.Contains(readFile(t, path), `"project": "X"`) {
		t.Fatalf("the value was not written:\n%s", readFile(t, path))
	}
	_, errb, code := runEdit(t, "config", "set", "projects.acme.settings.jira", `"X"`)
	if code != 1 || !strings.Contains(errb, "projects.acme.settings.jira is not an object") {
		t.Fatalf("a section that is not an object: exit %d, stderr: %s", code, errb)
	}
}

// An ignored project key the file already had is warned about and does not
// block an unrelated edit, the rule every other startup problem follows.
func TestSetIsNotBlockedByAnIgnoredProjectKeyTheFileAlreadyHad(t *testing.T) {
	path := editEnv(t)
	writeFile(t, path, "{\n  \"projects\": {\n    \"acme\": {\n      \"root\": [\"~/x\"]\n    }\n  }\n}\n")
	_, errb, code := runEdit(t, "config", "set", "defaultOrganisation", "acme")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(errb, "antler: warning: ") || !strings.Contains(errb, "projects.acme.root") {
		t.Fatalf("stderr does not warn about the existing ignored key: %q", errb)
	}
}

// A type error deeper than the key typed is not the value's: tui.sections.0
// on a file without tui makes sections an object, and quoting the value would
// be refused just the same, so no quoting hint is offered.
func TestSetOffersNoQuotingHintWhenTheTypeErrorIsNotTheValues(t *testing.T) {
	editEnv(t)
	_, errb, code := runEdit(t, "config", "set", "tui.sections.0", "1")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr: %s", code, errb)
	}
	if strings.Contains(errb, "quote it") {
		t.Fatalf("stderr offers a quoting hint that would be refused too:\n%s", errb)
	}
}

// Final review, finding 3: a malformed projects.<n>.settings is warned about
// rather than failing every load, so `antler config unset` -- the fix --
// runs, and so does an unrelated set. Writing a malformed one is still
// refused, as every ignored key an edit would introduce is.
func TestAMalformedProjectSettingsDoesNotBlockItsOwnFix(t *testing.T) {
	path := editEnv(t)
	writeFile(t, path, "{\n  \"projects\": {\n    \"acme\": {\n      \"settings\": {\"jira\": \"X\"}\n    }\n  }\n}\n")
	_, errb, code := runEdit(t, "config", "set", "defaultOrganisation", "acme")
	if code != 0 || !strings.Contains(errb, "projects.acme.settings is ignored, because projects.acme.settings.jira is not an object") {
		t.Fatalf("unrelated set: exit %d, stderr: %s", code, errb)
	}
	if _, errb, code := runEdit(t, "config", "unset", "projects.acme.settings"); code != 0 {
		t.Fatalf("unset: exit %d, stderr: %s", code, errb)
	}
	if strings.Contains(readFile(t, path), "settings") {
		t.Fatalf("settings still there:\n%s", readFile(t, path))
	}
	_, errb, code = runEdit(t, "config", "set", "projects.acme.settings.tui", `{"sections": []}`)
	if code != 1 || !strings.Contains(errb, "projects.acme.settings.tui is ignored, because") {
		t.Fatalf("settings.tui: exit %d, stderr: %s", code, errb)
	}
}

func TestSetAcceptsAProjectBoardAndRefusesOneAntlerTUIWouldRefuse(t *testing.T) {
	path := editEnv(t)
	if _, stderr, code := runEdit(t, "config", "set", "projects.acme.tui.refetchMinutes", "15"); code != 0 {
		t.Fatalf("a valid board was refused (%d):\n%s", code, stderr)
	}
	_, stderr, code := runEdit(t, "config", "set", "projects.acme.tui.refetchMinutes", "2")
	if code == 0 || !strings.Contains(stderr, "config set: refused -- antler tui would refuse it: projects.acme.tui.refetchMinutes is 2; ") {
		t.Fatalf("an out-of-bounds refetch was written (%d):\n%s", code, stderr)
	}
	_, stderr, code = runEdit(t, "config", "set", "projects.acme.tui", `{"theme":{}}`)
	if code == 0 || !strings.Contains(stderr, `config set: refused -- projects.acme.tui is ignored, because tui: unknown field "theme". A project's tui takes`) {
		t.Fatalf("a theme in a project board was written (%d):\n%s", code, stderr)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `"refetchMinutes": 15`) || strings.Contains(string(raw), "theme") {
		t.Fatalf("the file holds (%v):\n%s", err, raw)
	}
}

// approvalLog is the switch hooks/antler-approval-log reads, straight from this
// file, to decide whether it records anything at all. It is off unless set, so
// a person turns it on with one command and off with another, and a value the
// hook would not read as true is refused rather than written: the hook's test
// is the JSON literal true, and "yes" in the file would read as off while
// looking on.
func TestTheApprovalLogIsSwitchedOnAndOffByConfigSet(t *testing.T) {
	path := editEnv(t)
	if _, errb, code := runEdit(t, "config", "set", "approvalLog", "true"); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.ApprovalLog {
		t.Fatalf("config set approvalLog true left ApprovalLog off:\n%s", readFile(t, path))
	}
	if out, errb, code := runEdit(t, "config", "get", "approvalLog"); code != 0 || strings.TrimSpace(out) != "true" {
		t.Fatalf("config get approvalLog: exit %d, %q, stderr: %s", code, out, errb)
	}
	before := readFile(t, path)
	if _, errb, code := runEdit(t, "config", "set", "approvalLog", "yes"); code != 1 || !strings.Contains(errb, "would not load") {
		t.Fatalf("approvalLog yes: exit %d, want 1 and a refusal; stderr: %s", code, errb)
	}
	if got := readFile(t, path); got != before {
		t.Fatalf("a refused set changed the file:\n%s", got)
	}
	if _, errb, code := runEdit(t, "config", "unset", "approvalLog"); code != 0 {
		t.Fatalf("unset: exit %d, stderr: %s", code, errb)
	}
	if c, err := config.Load(path); err != nil || c.ApprovalLog {
		t.Fatalf("after unset: %v, ApprovalLog %v", err, c != nil && c.ApprovalLog)
	}
}
