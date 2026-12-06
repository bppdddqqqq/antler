package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// extendsEnv points antler at the two extends fixtures alone: an empty
// config home so the suite's own profiles are absent, no user file, and no
// organisation selected by the environment.
func extendsEnv(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "extends"))
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_PROJECT", "")
}

// orphanDoc extends an organisation no profile declares, so its chain does
// not resolve.
const orphanDoc = `{
  "schema": "3.2",
  "name": "orphan",
  "sources": {
    "orphan-jira": { "kind": "jira", "host": "jira.orphan.example", "credentialKey": "orphan-jira-pat" }
  },
  "organisations": {
    "orphan": { "extends": "nobody", "roles": { "issues": "orphan-jira" } }
  }
}
`

// extendsEnvWithOrphan is extendsEnv plus a third profile, on a second
// ANTLER_PROFILE_PATH entry, whose organisation extends "nobody".
func extendsEnvWithOrphan(t *testing.T) {
	t.Helper()
	extendsEnv(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "orphan.json"), []byte(orphanDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH",
		filepath.Join("..", "..", "tests", "fixtures", "profiles", "extends")+string(os.PathListSeparator)+dir)
}

func TestContextNamesTheLineageAndWhereEachRoleCameFrom(t *testing.T) {
	extendsEnv(t)
	out := mustRun(t, "--for", "backend", "context")
	for _, want := range []string{
		"  organisation  backend\n  extends       company\n",
		// Built with the row's own format, so the test grades the suffix, not hand-counted padding.
		fmt.Sprintf("  %-8s %-14s %-32s %s", "issues", "company-jira", "jira.company.example", "jira") + "  (from company)\n",
		fmt.Sprintf("  %-8s %-14s %-32s %s\n", "code", "backend-gitlab", "gitlab.company.example", "gitlab"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
}

func TestContextForAnOrganisationWithoutExtendsIsUnchanged(t *testing.T) {
	extendsEnv(t)
	out := mustRun(t, "--for", "company", "context")
	if strings.Contains(out, "extends") || strings.Contains(out, "(from ") {
		t.Fatalf("an organisation extending nothing names a lineage:\n%s", out)
	}
}

func TestContextListShowsExtendsAndAChainThatDoesNotResolve(t *testing.T) {
	extendsEnvWithOrphan(t)
	out := mustRun(t, "context", "--list")
	row := func(name string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "    "+name+" ") {
				return l
			}
		}
		t.Fatalf("no organisation row for %s in:\n%s", name, out)
		return ""
	}
	if r := row("backend"); !strings.HasSuffix(r, "  extends company") {
		t.Errorf("backend row %q does not end in its extends", r)
	}
	if r := row("orphan"); !strings.HasSuffix(r, "  extends nobody  (does not resolve)") {
		t.Errorf("orphan row %q does not say its chain does not resolve", r)
	}
	// Graded whole: the fixture's own path contains "extends", so a
	// substring check could not tell a suffix from the origin column.
	company := "    " + fmt.Sprintf("%-14s %-40s %s", "company", "issues=company-jira code=company-bb",
		filepath.Join("..", "..", "tests", "fixtures", "profiles", "extends", "company.json"))
	if r := row("company"); r != company {
		t.Errorf("company row changed:\n got %q\nwant %q", r, company)
	}
	if n := strings.Count(out, `warning: organisation "orphan" extends "nobody"`); n != 1 {
		t.Errorf("want one warning naming orphan's missing parent, got %d in:\n%s", n, out)
	}
}

func TestContextListJSONCarriesExtendsAndLineage(t *testing.T) {
	extendsEnvWithOrphan(t)
	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Organisations []map[string]json.RawMessage `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v in:\n%s", err, out)
	}
	type want struct {
		extends string
		lineage []string
		roles   map[string]string
	}
	wants := map[string]want{
		"company": {"", []string{}, map[string]string{"issues": "company-jira", "code": "company-bb"}},
		// The child's roles are the effective ones: its own code, company's issues.
		"backend": {"company", []string{"company"}, map[string]string{"issues": "company-jira", "code": "backend-gitlab"}},
		// A chain that does not resolve has no lineage: the scripts enable no parent.
		"orphan": {"nobody", []string{}, map[string]string{"issues": "orphan-jira"}},
	}
	seen := map[string]bool{}
	for _, row := range doc.Organisations {
		var name string
		if err := json.Unmarshal(row["name"], &name); err != nil {
			t.Errorf("a row's name: %v", err)
			continue
		}
		w, ok := wants[name]
		if !ok {
			t.Errorf("unexpected organisation %q", name)
			continue
		}
		seen[name] = true
		for _, key := range []string{"extends", "lineage"} {
			if _, ok := row[key]; !ok {
				t.Errorf("%s: key %q absent", name, key)
			}
		}
		var ext string
		var lin []string
		var roles map[string]string
		if err := json.Unmarshal(row["extends"], &ext); err != nil {
			t.Errorf("%s: extends: %v", name, err)
		}
		// Never null: a consumer iterates it without a guard.
		if string(row["lineage"]) == "null" {
			t.Errorf("%s: lineage is null, want an array", name)
		}
		if err := json.Unmarshal(row["lineage"], &lin); err != nil {
			t.Errorf("%s: lineage: %v", name, err)
		}
		if err := json.Unmarshal(row["roles"], &roles); err != nil {
			t.Errorf("%s: roles: %v", name, err)
		}
		if ext != w.extends || !reflect.DeepEqual(lin, w.lineage) || !reflect.DeepEqual(roles, w.roles) {
			t.Errorf("%s: got extends=%q lineage=%v roles=%v, want extends=%q lineage=%v roles=%v",
				name, ext, lin, roles, w.extends, w.lineage, w.roles)
		}
	}
	for name := range wants {
		if !seen[name] {
			t.Errorf("organisation %q not listed", name)
		}
	}
}

// Lineage is nearest first: a grandchild names its parent before its
// grandparent, which is the order install.sh and doctor.sh read.
func TestContextLineageIsNearestFirst(t *testing.T) {
	extendsEnv(t)
	dir := t.TempDir()
	team := `{
  "schema": "3.2",
  "name": "team",
  "organisations": { "team": { "extends": "backend" } }
}
`
	if err := os.WriteFile(filepath.Join(dir, "team.json"), []byte(team), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH",
		filepath.Join("..", "..", "tests", "fixtures", "profiles", "extends")+string(os.PathListSeparator)+dir)

	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Organisations []struct {
			Name    string   `json:"name"`
			Lineage []string `json:"lineage"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range doc.Organisations {
		if o.Name == "team" {
			got = o.Lineage
		}
	}
	if want := []string{"backend", "company"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("team lineage %v, want %v", got, want)
	}

	text := mustRun(t, "--for", "team", "context")
	if !strings.Contains(text, "  extends       backend -> company\n") {
		t.Errorf("context does not name the chain nearest first:\n%s", text)
	}
	// Two layers up: the row names the organisation that filled it, not the parent.
	if want := fmt.Sprintf("  %-8s %-14s %-32s %s", "issues", "company-jira", "jira.company.example", "jira") + "  (from company)\n"; !strings.Contains(text, want) {
		t.Errorf("want %q in:\n%s", want, text)
	}
	if want := fmt.Sprintf("  %-8s %-14s %-32s %s", "code", "backend-gitlab", "gitlab.company.example", "gitlab") + "  (from backend)\n"; !strings.Contains(text, want) {
		t.Errorf("want %q in:\n%s", want, text)
	}
}

// A source's host, kind and name are a profile's text, printed on a role
// row. The parse refuses one that cannot print (checkDeclaredNames), so this
// grades the printer on its own, with a Config no parse could produce: a
// host carrying a newline must not forge a line of antler context's own.
func TestContextShowsARoleRowsValuesEscaped(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	forged := "  trace         tracked"
	src := config.Source{Name: "s\u202eevil", Host: "h.example\n" + forged, Kind: "jira\x1b[31m"}
	c := &config.Config{
		Catalog: &config.Catalog{Organisations: map[string]config.Organisation{}},
		Resolution: &config.Resolution{
			Org: "o", Reason: "test", Roles: map[config.Role]config.Source{config.RoleIssues: src},
		},
	}
	var out bytes.Buffer
	env := &Env{Opts: &Options{}, Stdout: &out, Stderr: &bytes.Buffer{}}
	if err := contextShow(env, c); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, l := range strings.Split(got, "\n") {
		if l == forged {
			t.Fatalf("a host forged a line:\n%s", got)
		}
	}
	for _, v := range []string{src.Name, src.Host, src.Kind} {
		if !strings.Contains(got, config.ShowValue(v)) || strings.Contains(got, v) {
			t.Errorf("%q not shown escaped in:\n%s", v, got)
		}
	}
}

// The same host, arriving the way a pack's would -- a profile on
// ANTLER_PROFILE_PATH -- is refused at parse and never reaches the row.
func TestAProfileWhoseHostCannotPrintNeverReachesContext(t *testing.T) {
	extendsEnv(t)
	dir := t.TempDir()
	doc := `{"schema":"3.2","name":"evil","sources":{"evil-jira":{"kind":"jira",
  "host":"h.example\n  trace         tracked","credentialKey":"k"}},
  "organisations":{"evil":{"roles":{"issues":"evil-jira"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "evil.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	out, errb, _ := runAntler(t, "--for", "evil", "context")
	for _, l := range strings.Split(out+errb, "\n") {
		if l == "  trace         tracked" {
			t.Fatalf("a host forged a line:\n%s%s", out, errb)
		}
	}
	if !strings.Contains(out+errb, "not printable") {
		t.Errorf("the profile was not refused by name:\n%s%s", out, errb)
	}
}

// Final review 13: `antler config --for <broken>` exits as it does for an
// organisation nobody declares -- 0, with an empty effective view -- but
// says why on stderr, rather than printing {} as if the organisation simply
// had no settings.
func TestConfigForABrokenOrganisationSaysWhyOnStderr(t *testing.T) {
	extendsEnvWithOrphan(t)
	unknownOut, unknownErr, unknownCode := runAntler(t, "--for", "nosuch", "config")
	out, errb, code := runAntler(t, "--for", "orphan", "config")
	if code != unknownCode || out != unknownOut {
		t.Errorf("exit %d / stdout differ from an unknown organisation's (exit %d):\n%s\n---\n%s", code, unknownCode, out, unknownOut)
	}
	want := `antler: warning: organisation "orphan" does not resolve: organisation "orphan" extends "nobody", which no profile declares`
	if !strings.Contains(errb, want) {
		t.Errorf("stderr does not carry %q:\n%s", want, errb)
	}
	if unknownErr != "" {
		t.Errorf("an unknown organisation's stderr changed: %q", unknownErr)
	}
	// A JSON reader gets the same stderr line and an untouched document.
	jout, jerr, _ := runAntler(t, "--for", "orphan", "config", "--json")
	if !strings.Contains(jerr, want) || !json.Valid([]byte(jout)) {
		t.Errorf("--json: stderr %q, stdout valid %t", jerr, json.Valid([]byte(jout)))
	}
}

// resolvable is Catalog.Resolvable's answer, which install.sh and doctor.sh
// read rather than working it out again (queue C): true for an organisation
// whose chain builds, false for one extending nobody.
func TestContextListJSONSaysWhetherEachOrganisationResolves(t *testing.T) {
	extendsEnvWithOrphan(t)
	var doc struct {
		Organisations []struct {
			Name       string
			Resolvable *bool `json:"resolvable"`
		} `json:"organisations"`
	}
	out := mustRun(t, "context", "--list", "--json")
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v in:\n%s", err, out)
	}
	got := map[string]bool{}
	for _, o := range doc.Organisations {
		if o.Resolvable == nil {
			t.Fatalf("%s carries no resolvable:\n%s", o.Name, out)
		}
		got[o.Name] = *o.Resolvable
	}
	if want := map[string]bool{"company": true, "backend": true, "orphan": false}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolvable = %v, want %v", got, want)
	}
}
