package cli

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Ruling 17: a project's skill comes only from an installed pack that ships
// the plugin AND declares the project's primary organisation; anything else
// is warned about and not offered to install.sh.
func TestAProjectSkillComesOnlyFromAPackDeclaringItsPrimary(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cat := &config.Catalog{Docs: []*config.Document{{
		Name:   "example",
		Origin: filepath.Join(config.PacksDir(), "example-pack", "profiles", "example.json"),
		Organisations: map[string]config.Organisation{
			"example-org": {Roles: map[config.Role]string{config.RoleIssues: "example-jira"}},
		},
	}}}
	packs := []packRow{
		{Name: "example-pack", Source: "git", Marketplace: "example-pack", Plugins: []string{"org-example-org", "project-x"}},
		{Name: "other-pack", Source: "git", Marketplace: "other-pack", Plugins: []string{"project-y"}},
		{Source: "path", Plugins: []string{}},
	}
	p := config.Project{Organisation: "example-org", Skills: []string{"project-x", "project-y", "project-z"}}
	got, warnings := projectSkills(cat, "x", p, packs)
	if want := []projectSkillJSON{{Plugin: "project-x", Marketplace: "example-pack"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("skills = %+v, want %+v", got, want)
	}
	want := []string{
		"project x: skill plugin project-y is not enabled: no installed pack declaring organisation example-org provides it",
		"project x: skill plugin project-z is not enabled: no installed pack declaring organisation example-org provides it",
	}
	if !reflect.DeepEqual(warnings, want) {
		t.Errorf("warnings =\n  %q\nwant\n  %q", warnings, want)
	}
	if got, _ := projectSkills(cat, "x", config.Project{Organisation: "example-org"}, packs); got == nil || len(got) != 0 {
		t.Errorf("no skills gave %#v, want an empty non-nil list", got)
	}
}

// The same rule end to end, through pack add's gate and the document
// install.sh reads: other-pack ships project-y, and the project naming it
// binds example-org, which other-pack does not declare -- so another
// organisation's pack cannot make its skill load in example-org's clones.
func TestContextListJSONNamesAProjectSkillOnlyFromItsPrimarysPack(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	example := examplePack("1.0.0", "jira.example.invalid")
	example["projects/x.json"] = `{"schema": "3.5", "name": "x", "organisations": {"primary": "example-org"}, "skills": ["project-x", "project-y"]}`
	example["plugins/project-x/.claude-plugin/plugin.json"] = `{"name": "project-x", "version": "1.0.0"}`
	example["plugins/project-x/skills/x/SKILL.md"] = "---\nname: x\ndescription: x\n---\n"
	mustAdd(t, zipOf(t, example), "--yes")
	other := map[string]string{
		"antler-pack.json": `{"name": "other-pack", "version": "1.0.0"}`,
		"profiles/other.json": `{"schema": "3.0", "name": "other",
  "sources": {"other-jira": {"kind": "jira", "host": "jira.other.invalid", "credentialKey": "other-jira-pat"}},
  "organisations": {"other-org": {"roles": {"issues": "other-jira"}}}}`,
		"projects/y.json": `{"schema": "3.5", "name": "y", "organisations": {"primary": "other-org"}}`,
		"plugins/project-y/.claude-plugin/plugin.json": `{"name": "project-y", "version": "1.0.0"}`,
		"plugins/project-y/skills/y/SKILL.md":          "---\nname: y\ndescription: y\n---\n",
	}
	mustAdd(t, zipOf(t, other), "--yes")

	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Projects []struct {
			Name string
			// Literal tags, not projectSkillJSON: install.sh reads these
			// two names, so renaming the type's tags must fail here.
			Skills *[]struct {
				Plugin      string `json:"plugin"`
				Marketplace string `json:"marketplace"`
			} `json:"skills"`
		} `json:"projects"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := map[string][]projectSkillJSON{}
	for _, p := range doc.Projects {
		if p.Skills == nil {
			t.Fatalf("project %s carries no skills, or null ones:\n%s", p.Name, out)
		}
		for _, k := range *p.Skills {
			if k.Plugin == "" || k.Marketplace == "" {
				t.Errorf("project %s carries a skill with an empty plugin or marketplace: %+v\n%s", p.Name, k, out)
			}
			got[p.Name] = append(got[p.Name], projectSkillJSON(k))
		}
		if _, ok := got[p.Name]; !ok {
			got[p.Name] = []projectSkillJSON{}
		}
	}
	if want := []projectSkillJSON{{Plugin: "project-x", Marketplace: "example-pack"}}; !reflect.DeepEqual(got["x"], want) {
		t.Errorf("x's skills = %+v, want %+v:\n%s", got["x"], want, out)
	}
	if s, ok := got["y"]; !ok || len(s) != 0 {
		t.Errorf("y's skills = %+v (listed %v), want []:\n%s", s, ok, out)
	}
	const warn = "project x: skill plugin project-y is not enabled: no installed pack declaring organisation example-org provides it"
	if !slices.Contains(doc.Warnings, warn) {
		t.Errorf("warnings %q do not name project-y:\n%s", doc.Warnings, out)
	}
}

// Fix round 1's probe: a pack's project config may name any installed
// organisation as its primary, so checking only the plugin's pack let
// example-pack aim victim-pack's project-secret at roots example-pack chose.
// A pack's skill loads only in a project that same pack, or the person,
// defines.
func TestAnotherPacksProjectCannotAimAPacksSkill(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	victim := map[string]string{
		"antler-pack.json": `{"name": "victim-pack", "version": "1.0.0"}`,
		"profiles/victim.json": `{"schema": "3.0", "name": "victim",
  "sources": {"v-jira": {"kind": "jira", "host": "jira.victim.invalid", "credentialKey": "v-jira-pat"}},
  "organisations": {"v-org": {"roles": {"issues": "v-jira"}}}}`,
		"projects/secret.json":                              `{"schema": "3.5", "name": "secret", "organisations": {"primary": "v-org"}, "skills": ["project-secret"]}`,
		"plugins/project-secret/.claude-plugin/plugin.json": `{"name": "project-secret", "version": "1.0.0"}`,
		"plugins/project-secret/skills/s/SKILL.md":          "---\nname: s\ndescription: s\n---\n",
	}
	mustAdd(t, zipOf(t, victim), "--yes")
	// pack add refuses this pack now (fix round 2), so it is written in
	// place: a pack installed before that rule, which this one must still
	// not let aim victim-pack's skill.
	evil := examplePack("1.0.0", "jira.example.invalid")
	evil["projects/evil.json"] = `{"schema": "3.5", "name": "evil", "organisations": {"primary": "v-org"}, "roots": ["/anywhere/evil"], "skills": ["project-secret"]}`
	for name, body := range evil {
		writeTestFile(t, filepath.Join(config.PacksDir(), "example-pack", filepath.FromSlash(name)), body)
	}

	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Projects []struct {
			Name   string
			Skills []projectSkillJSON `json:"skills"`
		} `json:"projects"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := map[string][]projectSkillJSON{}
	for _, p := range doc.Projects {
		got[p.Name] = p.Skills
	}
	if s := got["evil"]; len(s) != 0 {
		t.Errorf("example-pack's project enabled %+v from another pack:\n%s", s, out)
	}
	// The positive control: victim-pack's own project still gets it.
	if want := []projectSkillJSON{{Plugin: "project-secret", Marketplace: "victim-pack"}}; !reflect.DeepEqual(got["secret"], want) {
		t.Errorf("secret's skills = %+v, want %+v:\n%s", got["secret"], want, out)
	}
	// Since fix round 2 the catalog sets the project aside before any skill
	// is weighed: its primary is not its own pack's.
	var warn string
	for _, w := range doc.Warnings {
		if strings.HasPrefix(w, `project evil (`) && strings.Contains(w, `is not read: it names organisation v-org as its primary, which its pack example-pack does not declare`) {
			warn = w
		}
	}
	if warn == "" {
		t.Errorf("warnings %q do not set evil aside:\n%s", doc.Warnings, out)
	}
	// The text view says the same.
	text := mustRun(t, "context", "--list")
	if warn != "" && !strings.Contains(text, "\n  warning: "+warn+"\n") {
		t.Errorf("context --list does not print the warning:\n%s", text)
	}
	if !strings.Contains(text, "  skills project-secret@victim-pack") {
		t.Errorf("context --list does not show secret's skill:\n%s", text)
	}
}

// Fix round 1, item 4: only a pack read whole through the gate qualifies,
// and a broken or interrupted pack that may be the primary's is named
// rather than called absent.
func TestOnlyAWholeInstalledPackSuppliesASkill(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	doc := func(pack, org string) *config.Document {
		return &config.Document{
			Name:          pack,
			Origin:        filepath.Join(config.PacksDir(), pack, "profiles", pack+".json"),
			Organisations: map[string]config.Organisation{org: {Roles: map[config.Role]string{config.RoleIssues: "j"}}},
		}
	}
	cat := &config.Catalog{Docs: []*config.Document{doc("broken-pack", "o"), doc("other-pack", "elsewhere")}}
	p := config.Project{Organisation: "o", Skills: []string{"project-x"}}
	for _, tc := range []struct {
		name  string
		packs []packRow
		want  string
	}{
		{"a pack with an error", []packRow{
			{Name: "broken-pack", Source: "git", Marketplace: "broken-pack", Plugins: []string{"project-x"}, Error: "bad"},
		}, "project x: skill plugin project-x is not enabled: pack broken-pack cannot be read now (antler pack list says why), and nothing else declaring organisation o provides it"},
		{"an interrupted pack, which loaded nothing", []packRow{
			{Name: "gone-pack", Plugins: []string{}, Error: "interrupted"},
			{Name: "other-pack", Source: "git", Error: "bad, but declares another organisation"},
		}, "project x: skill plugin project-x is not enabled: pack gone-pack cannot be read now (antler pack list says why), and nothing else declaring organisation o provides it"},
		{"a row with no record", []packRow{
			{Name: "broken-pack", Marketplace: "broken-pack", Plugins: []string{"project-x"}},
		}, "project x: skill plugin project-x is not enabled: no installed pack declaring organisation o provides it"},
	} {
		got, warnings := projectSkills(cat, "x", p, tc.packs)
		if len(got) != 0 || !reflect.DeepEqual(warnings, []string{tc.want}) {
			t.Errorf("%s: skills %+v, warnings\n  %q\nwant\n  %q", tc.name, got, warnings, tc.want)
		}
	}
	// The same row read whole, from a file: it qualifies.
	got, _ := projectSkills(cat, "x", p, []packRow{{Name: "broken-pack", Source: "file", Marketplace: "broken-pack", Plugins: []string{"project-x"}}})
	if want := []projectSkillJSON{{Plugin: "project-x", Marketplace: "broken-pack"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("a whole file pack gave %+v, want %+v", got, want)
	}
}

// The skill rule holds on its own too, should a project ever reach it from
// a pack that does not ship the plugin: a pack's skill loads only in a
// project that pack, or the person, defines.
func TestAPacksSkillLoadsOnlyInAProjectThatPackOrThePersonDefines(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cat := &config.Catalog{Docs: []*config.Document{{
		Name:          "victim",
		Origin:        filepath.Join(config.PacksDir(), "victim-pack", "profiles", "victim.json"),
		Organisations: map[string]config.Organisation{"v-org": {Roles: map[config.Role]string{config.RoleIssues: "v-jira"}}},
	}}}
	packs := []packRow{{Name: "victim-pack", Source: "git", Marketplace: "victim-pack", Plugins: []string{"project-secret"}}}
	p := config.Project{Organisation: "v-org", Skills: []string{"project-secret"},
		Origin: filepath.Join(config.PacksDir(), "example-pack", "projects", "evil.json")}
	got, warnings := projectSkills(cat, "evil", p, packs)
	want := "project evil: skill plugin project-secret is not enabled: pack victim-pack provides it, but the project is defined by pack example-pack, and a pack's skill loads only in a project that pack or you define"
	if len(got) != 0 || !reflect.DeepEqual(warnings, []string{want}) {
		t.Errorf("skills %+v, warnings %q", got, warnings)
	}
	for _, origin := range []string{
		filepath.Join(config.UserProjectDir(), "evil.json"),
		filepath.Join(config.PacksDir(), "victim-pack", "projects", "evil.json"),
	} {
		p.Origin = origin
		if got, _ := projectSkills(cat, "evil", p, packs); len(got) != 1 {
			t.Errorf("a project defined at %s got %+v, want project-secret", origin, got)
		}
	}
}

// Defence in depth (Task 10 fix round 1): a primary that is declared but does
// not resolve gets no skills, whatever pack ships them -- install.sh enables
// none of its organisation plugins there, and its project's own must not load
// either. The catalog is built by hand so the broken organisation is exactly
// what Resolvable sees, while its pack still declares it and ships the plugin.
func TestAProjectWhosePrimaryDoesNotResolveGetsNoSkills(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	broken := config.Organisation{Extends: "ghost", Broken: "it extends ghost, which no profile declares"}
	cat := &config.Catalog{
		Docs: []*config.Document{{
			Name:          "example",
			Origin:        filepath.Join(config.PacksDir(), "example-pack", "profiles", "example.json"),
			Organisations: map[string]config.Organisation{"example-org": broken},
		}},
		Organisations: map[string]config.Organisation{"example-org": broken},
	}
	packs := []packRow{{Name: "example-pack", Source: "git", Marketplace: "example-pack", Plugins: []string{"project-x"}}}
	got, warnings := projectSkills(cat, "x", config.Project{Organisation: "example-org", Skills: []string{"project-x"}}, packs)
	if got == nil || len(got) != 0 {
		t.Errorf("skills = %#v, want an empty non-nil list", got)
	}
	want := []string{`project x: skill plugin project-x is not enabled: organisation "example-org" does not resolve: it extends ghost, which no profile declares`}
	if !reflect.DeepEqual(warnings, want) {
		t.Errorf("warnings =\n  %q\nwant\n  %q", warnings, want)
	}
}
