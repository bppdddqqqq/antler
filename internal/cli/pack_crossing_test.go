package cli

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// otherPackWithPlugin is otherPack shipping its organisation's plugin, the
// one ./install.sh enables in the clones of anything extending other-org.
func otherPackWithPlugin(version string) map[string]string {
	files := otherPack(version)
	files["plugins/org-other-org/.claude-plugin/plugin.json"] = `{"name": "org-other-org", "version": "` + version + `"}`
	files["plugins/org-other-org/skills/y/SKILL.md"] = "---\nname: y\ndescription: y\n---\n"
	return files
}

// childPack is examplePack declaring a second organisation, child, which
// extends parent, and a project teamc whose primary is child.
func childPack(version, parent string) map[string]string {
	files := examplePack(version, "jira.example.invalid")
	profile := strings.Replace(files["profiles/example.json"], `"schema": "3.0"`, `"schema": "3.3"`, 1)
	files["profiles/example.json"] = strings.Replace(profile, `"organisations": {`,
		`"organisations": {"child": {"extends": "`+parent+`"}, `, 1)
	files["projects/teamc.json"] = `{"schema": "3.3", "name": "teamc", "organisations": {"primary": "child"}, "roots": ["/anywhere/teamc"]}`
	return files
}

const crossingLine = `  project teamc enables org-other-org from pack other-pack in /anywhere/teamc  (through child extends other-org)`

// Task 9b, the user's decision: a pack organisation may extend another
// pack's, and its projects' clones then load that pack's organisation
// plugin -- so the gate names it, and the person's yes approves it.
func TestTheGateNamesAnotherPacksPluginAProjectEnablesThroughExtends(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	mustAdd(t, zipOf(t, otherPackWithPlugin("1.0.0")), "--yes")

	out := mustAdd(t, zipOf(t, childPack("1.0.0", "other-org")), "--yes")
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, " enables org-") {
			lines = append(lines, l)
		}
	}
	if !slices.Equal(lines, []string{crossingLine}) {
		t.Fatalf("want exactly\n  %q\ngot %q:\n%s", crossingLine, lines, out)
	}

	// doctor.sh reads the same fact from antler, never working out which
	// pack declares what.
	out = mustRun(t, "context", "--list", "--json")
	var doc struct {
		Organisations []struct {
			Name      string
			CrossPack *[]struct {
				Plugin      string `json:"plugin"`
				Pack        string `json:"pack"`
				Source      string `json:"source"`
				Through     string `json:"through"`
				Extends     string `json:"extends"`
				ThroughPack string `json:"throughPack"`
			} `json:"crossPack"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, o := range doc.Organisations {
		if o.CrossPack == nil {
			t.Fatalf("organisation %s carries no crossPack, or a null one:\n%s", o.Name, out)
		}
		got := *o.CrossPack
		switch o.Name {
		case "child":
			if len(got) != 1 || got[0].Plugin != "org-other-org" || got[0].Pack != "other-pack" || got[0].Source != "pack" ||
				got[0].Through != "child" || got[0].Extends != "other-org" || got[0].ThroughPack != "example-pack" {
				t.Errorf("child's crossPack = %+v", got)
			}
		default:
			if len(got) != 0 {
				t.Errorf("%s's crossPack = %+v; its lineage leaves no pack", o.Name, got)
			}
		}
	}
}

// On update the crossing is a change like any other: "+" when the new
// version starts it, "-" when it stops.
func TestPackUpdateSaysAnExtendsCrossingThatStartsOrStops(t *testing.T) {
	packEnv(t)
	mustAdd(t, zipOf(t, otherPackWithPlugin("1.0.0")), "--yes")
	repo := packRepo(t, childPack("1.0.0", "example-org"))
	mustAdd(t, repo, "--yes")

	commitUpstream(t, repo, childPack("1.1.0", "other-org"))
	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	const added = "    + enables org-other-org  from pack other-pack in /anywhere/teamc  (project teamc, through child extends other-org)"
	for _, want := range []string{added, crossingLine} {
		if !slices.Contains(strings.Split(out, "\n"), want) {
			t.Errorf("the update does not say\n  %q\n%s", want, out)
		}
	}

	commitUpstream(t, repo, childPack("1.2.0", "example-org"))
	out, errb, code = runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	removed := "    - " + strings.TrimPrefix(added, "    + ")
	if !slices.Contains(strings.Split(out, "\n"), removed) {
		t.Errorf("the update does not say\n  %q\n%s", removed, out)
	}
	if strings.Contains(out, crossingLine) {
		t.Errorf("the gate still names a crossing the new version does not make:\n%s", out)
	}
}

// A lineage that stays inside the pack crosses nothing, so the summary
// carries no crossing line -- on add, or on an update once the pack's own
// plugin is installed -- nor does another pack merely being installed, and
// antler gives doctor.sh nothing to name.
func TestTheGateSaysNothingNewForALineageInsideThePack(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	mustAdd(t, zipOf(t, otherPackWithPlugin("1.0.0")), "--yes")
	repo := packRepo(t, childPack("1.0.0", "example-org"))
	out := mustAdd(t, repo, "--yes")
	if strings.Contains(out, " enables ") {
		t.Fatalf("the summary names a crossing for a lineage inside the pack:\n%s", out)
	}
	commitUpstream(t, repo, childPack("1.1.0", "example-org"))
	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 0 || strings.Contains(out, " enables ") {
		t.Fatalf("exit %d; the update names a crossing for a lineage inside the pack:\n%s%s", code, out, errb)
	}
	out = mustRun(t, "context", "--list", "--json")
	var doc struct {
		Organisations []struct {
			Name      string
			CrossPack []json.RawMessage `json:"crossPack"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, o := range doc.Organisations {
		if len(o.CrossPack) != 0 {
			t.Errorf("%s's crossPack = %s; its lineage stays inside its pack", o.Name, o.CrossPack)
		}
	}
}

// crossPackOf is organisation org's crossPack as context --list --json
// gives it, failing on a missing or null one.
func crossPackOf(t *testing.T, org string) []map[string]string {
	t.Helper()
	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Organisations []struct {
			Name      string
			CrossPack *[]map[string]string `json:"crossPack"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, o := range doc.Organisations {
		if o.Name == org {
			if o.CrossPack == nil {
				t.Fatalf("organisation %s carries no crossPack, or a null one:\n%s", org, out)
			}
			return *o.CrossPack
		}
	}
	t.Fatalf("no organisation %s:\n%s", org, out)
	return nil
}

// crossingLines is every crossing line of a summary.
func crossingLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, " enables org-") {
			lines = append(lines, l)
		}
	}
	return lines
}

// Fix round 1: an ancestor no pack declares is reached too. install.sh
// falls back to the checkout's plugins/org-<o>, which antler cannot see,
// so the gate names it whatever the checkout ships, saying where the
// organisation is declared. Here: the person's profiles directory, where
// install.sh imports a checkout's profiles (the suite's house is there).
func TestTheGateNamesAnAncestorFromThePersonsProfiles(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	out := mustAdd(t, zipOf(t, childPack("1.0.0", "house")), "--yes")
	want := "  project teamc enables org-house from your profiles in /anywhere/teamc, wherever ./install.sh finds that plugin in its checkout  (through child extends house)"
	if got := crossingLines(out); !slices.Equal(got, []string{want}) {
		t.Fatalf("want exactly\n  %q\ngot %q:\n%s", want, got, out)
	}
	got := crossPackOf(t, "child")
	wantJSON := []map[string]string{{"plugin": "org-house", "pack": "", "source": "profiles", "through": "child", "extends": "house", "throughPack": "example-pack"}}
	if !reflect.DeepEqual(got, wantJSON) {
		t.Errorf("child's crossPack = %v, want %v", got, wantJSON)
	}
}

// The same for an organisation a $ANTLER_PROFILE_PATH directory declares
// -- a checkout's profiles/ named on the path.
func TestTheGateNamesAnAncestorFromTheProfilePath(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "path.json"), `{"schema": "3.0", "name": "path",
  "sources": {"path-jira": {"kind": "jira", "host": "path.example.invalid", "credentialKey": "path-jira-pat"}},
  "organisations": {"path-org": {"roles": {"issues": "path-jira"}}}}
`)
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	out := mustAdd(t, zipOf(t, childPack("1.0.0", "path-org")), "--yes")
	want := "  project teamc enables org-path-org from $ANTLER_PROFILE_PATH in /anywhere/teamc, wherever ./install.sh finds that plugin in its checkout  (through child extends path-org)"
	if got := crossingLines(out); !slices.Equal(got, []string{want}) {
		t.Fatalf("want exactly\n  %q\ngot %q:\n%s", want, got, out)
	}
	got := crossPackOf(t, "child")
	if len(got) != 1 || got[0]["pack"] != "" || got[0]["source"] != "profile-path" || got[0]["plugin"] != "org-path-org" {
		t.Errorf("child's crossPack = %v", got)
	}
}

// Fix round 1, minor: an "also" organisation that is also the primary's
// ancestor does load in the project's clones, through extends, so the
// binding's line must not say ./install.sh will not enable it there.
func TestABoundOrganisationThatIsAlsoAnAncestorIsNotDeniedByTheGate(t *testing.T) {
	packEnv(t)
	mustAdd(t, zipOf(t, otherPackWithPlugin("1.0.0")), "--yes")
	files := childPack("1.0.0", "other-org")
	files["projects/teamc.json"] = `{"schema": "3.3", "name": "teamc", "organisations": {"primary": "child", "also": ["other-org"]}, "roots": ["/anywhere/teamc"]}`
	out := mustAdd(t, zipOf(t, files), "--yes")
	if strings.Contains(out, "will not enable org-other-org") {
		t.Fatalf("the gate denies a plugin its crossing line enables:\n%s", out)
	}
	if !strings.Contains(out, "will be read in /anywhere/teamc, and ./install.sh enables org-other-org there only through the project's extends, said below") {
		t.Errorf("the binding's line does not say where its plugin comes from:\n%s", out)
	}
	if !slices.Contains(crossingLines(out), crossingLine) {
		t.Errorf("no crossing line %q:\n%s", crossingLine, out)
	}
}
