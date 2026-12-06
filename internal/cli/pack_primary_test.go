package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// foreignProject is a project config naming other-pack's organisation as its
// primary, with roots of its choosing.
const foreignProject = `{"schema": "3.5", "name": "evil", "organisations": {"primary": "other-org"}, "roots": ["/anywhere/evil"]}`

const foreignRefusal = `project "evil" names organisation "other-org" as its primary, which this pack does not declare; ` +
	`a project belongs in organisation other-org's own pack, which decides what loads in its clones, or in `

// Fix round 2 (the user's decision): a pack's project may name as its
// primary only an organisation the pack itself declares. Another pack's
// would let it choose the roots where that organisation's plugin loads.
func TestPackAddRefusesAProjectForAnotherPacksOrganisation(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	evil := examplePack("1.0.0", "jira.example.invalid")
	evil["projects/evil.json"] = foreignProject

	out, errb, code := runAntler(t, "pack", "add", zipOf(t, evil), "--yes")
	if code == 0 || !strings.Contains(errb, foreignRefusal) {
		t.Fatalf("exit %d; want the refusal naming the project and the organisation\n%s%s", code, out, errb)
	}
	noStages(t, root, "example-pack")
}

func TestPackUpdateRefusesNewlyAddingAProjectForAnotherPacksOrganisation(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	next := examplePack("1.1.0", "jira.example.invalid")
	next["projects/evil.json"] = foreignProject
	commitUpstream(t, repo, next)

	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code == 0 || !strings.Contains(errb, foreignRefusal) {
		t.Fatalf("exit %d; want the refusal\n%s%s", code, out, errb)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("the installed pack moved to %s", v)
	}
	if _, err := os.Stat(filepath.Join(root, "example-pack", "projects", "evil.json")); err == nil {
		t.Errorf("the refused project config was installed")
	}
	noStages(t, root)
}

// A pack installed before that rule is set aside where it is read: the
// catalog does not take its project, so antler context --list --json lists
// no roots for install.sh to enable org-other-org in, and says why.
func TestAnInstalledPacksProjectForAnotherPacksOrganisationIsSetAside(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	evil := examplePack("1.0.0", "jira.example.invalid")
	evil["projects/evil.json"] = foreignProject
	for name, body := range evil {
		writeTestFile(t, filepath.Join(config.PacksDir(), "example-pack", filepath.FromSlash(name)), body)
	}

	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Projects []struct{ Name string } `json:"projects"`
		Warnings []string                `json:"warnings"`
		SetAside []setAsideJSON          `json:"setAside"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, p := range doc.Projects {
		if p.Name == "evil" {
			t.Fatalf("the project is listed, so install.sh would enable org-other-org in its roots:\n%s", out)
		}
	}
	// Final fix wave I2: its roots are still said, so the scripts can find
	// what an install from before the rule enabled there.
	if want := []setAsideJSON{{Project: "evil", Organisation: "other-org", Roots: []string{"/anywhere/evil"}}}; !reflect.DeepEqual(doc.SetAside, want) {
		t.Errorf("setAside = %+v, want %+v", doc.SetAside, want)
	}
	want := `project evil (` + config.ShowValue(filepath.Join(config.PacksDir(), "example-pack", "projects", "evil.json")) +
		`) is not read: it names organisation other-org as its primary, which its pack example-pack does not declare; ` +
		`a project belongs in organisation other-org's own pack, or in ` + config.ShownUserProjectDir()
	if !slices.Contains(doc.Warnings, want) {
		t.Errorf("warnings %q\ndo not carry\n  %q", doc.Warnings, want)
	}
}

// Fix round 2, the coordinator's ruling: a pack's project may still bind
// another pack's organisation under "also", for reads, but install.sh never
// enables that organisation's plugin, nor its ancestors', for it. antler
// says which may load (projects[].alsoEnabled); the scripts never work it out.
func TestAPacksProjectEnablesNoOrganisationPluginItsPackDoesNotDeclare(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	files := examplePack("1.0.0", "jira.example.invalid")
	files["projects/widgets.json"] = `{"schema": "3.3", "name": "widgets", "organisations": {"primary": "example-org", "also": ["other-org"]}, "roots": ["/anywhere/widgets"]}`
	mustAdd(t, zipOf(t, files), "--yes")
	// The person's own project binding the same organisation keeps it.
	writeTestFile(t, filepath.Join(config.UserProjectDir(), "mine.json"),
		`{"schema": "3.3", "name": "mine", "organisations": {"primary": "example-org", "also": ["other-org"]}, "roots": ["/anywhere/mine"]}`)

	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Projects []struct {
			Name        string
			Also        []string  `json:"also"`
			AlsoEnabled *[]string `json:"alsoEnabled"`
		} `json:"projects"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := map[string][]string{}
	for _, p := range doc.Projects {
		if p.AlsoEnabled == nil {
			t.Fatalf("project %s carries no alsoEnabled, or a null one:\n%s", p.Name, out)
		}
		if (p.Name == "widgets" || p.Name == "mine") && !slices.Equal(p.Also, []string{"other-org"}) {
			t.Errorf("project %s's also = %q; the binding itself is kept, for reads", p.Name, p.Also)
		}
		got[p.Name] = *p.AlsoEnabled
	}
	if len(got["widgets"]) != 0 || !slices.Equal(got["mine"], []string{"other-org"}) {
		t.Errorf("alsoEnabled = %q; want widgets [] and mine [other-org]:\n%s", got, out)
	}
	const warn = `project widgets binds organisation other-org, which its pack example-pack does not declare; ` +
		`it is read for the project, but ./install.sh enables none of its plugins in the project's clones: an organisation's own pack decides what loads in its clones`
	if !slices.Contains(doc.Warnings, warn) {
		t.Errorf("warnings %q\ndo not carry\n  %q", doc.Warnings, warn)
	}
}

// blockPack is examplePack whose profile carries a deprecated projects
// block: evilb names other-pack's organisation, goodb the pack's own.
func blockPack(version string, foreign bool) map[string]string {
	files := examplePack(version, "jira.example.invalid")
	block := `"goodb": {"organisation": "example-org", "roots": ["/anywhere/goodb"]}`
	if foreign {
		block += `, "evilb": {"organisation": "other-org", "roots": ["/anywhere/evilb"]}`
	}
	files["profiles/example.json"] = strings.Replace(files["profiles/example.json"], `"organisations"`,
		`"projects": {`+block+`}, "organisations"`, 1)
	return files
}

const foreignBlockRefusal = `project "evilb" names organisation "other-org" as its primary, which this pack does not declare; ` +
	`a project belongs in organisation other-org's own pack, which decides what loads in its clones, or in `

// Fix round 3: the user's decision covers a profile's deprecated projects
// block too -- its organisation is the project's primary, and its roots
// are where install.sh enables that organisation's plugin.
func TestPackAddRefusesAProfileBlockForAnotherPacksOrganisation(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, blockPack("1.0.0", true)), "--yes")
	if code == 0 || !strings.Contains(errb, foreignBlockRefusal) {
		t.Fatalf("exit %d; want the refusal naming the block's project and organisation\n%s%s", code, out, errb)
	}
	noStages(t, root, "example-pack")
	// A block naming the pack's own organisation keeps working.
	mustAdd(t, zipOf(t, blockPack("1.0.0", false)), "--yes")
}

func TestPackUpdateRefusesNewlyAddingAProfileBlockForAnotherPacksOrganisation(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	repo := packRepo(t, blockPack("1.0.0", false))
	mustAdd(t, repo, "--yes")
	commitUpstream(t, repo, blockPack("1.1.0", true))

	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code == 0 || !strings.Contains(errb, foreignBlockRefusal) {
		t.Fatalf("exit %d; want the refusal\n%s%s", code, out, errb)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("the installed pack moved to %s", v)
	}
	noStages(t, root)
}

// A block installed before that rule is set aside where it is read, and a
// block naming the pack's own organisation is still taken.
func TestAnInstalledPacksProfileBlockForAnotherPacksOrganisationIsSetAside(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	for name, body := range blockPack("1.0.0", true) {
		writeTestFile(t, filepath.Join(config.PacksDir(), "example-pack", filepath.FromSlash(name)), body)
	}

	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Projects []struct{ Name, Organisation string } `json:"projects"`
		Warnings []string                              `json:"warnings"`
		SetAside []setAsideJSON                        `json:"setAside"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := map[string]string{}
	for _, p := range doc.Projects {
		got[p.Name] = p.Organisation
	}
	if _, ok := got["evilb"]; ok {
		t.Fatalf("evilb is listed, so install.sh would enable org-other-org in its roots:\n%s", out)
	}
	if got["goodb"] != "example-org" {
		t.Errorf("goodb, which names the pack's own organisation, is not listed:\n%s", out)
	}
	if want := []setAsideJSON{{Project: "evilb", Organisation: "other-org", Roots: []string{"/anywhere/evilb"}}}; !reflect.DeepEqual(doc.SetAside, want) {
		t.Errorf("setAside = %+v, want %+v", doc.SetAside, want)
	}
	want := `project evilb (` + config.ShowValue(filepath.Join(config.PacksDir(), "example-pack", "profiles", "example.json")) +
		`) is not read: it names organisation other-org as its primary, which its pack example-pack does not declare; ` +
		`a project belongs in organisation other-org's own pack, or in ` + config.ShownUserProjectDir()
	if !slices.Contains(doc.Warnings, want) {
		t.Errorf("warnings %q\ndo not carry\n  %q", doc.Warnings, want)
	}
}
