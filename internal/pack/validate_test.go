package pack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// packTree writes files (slash-separated paths under the root) into a fresh
// directory and returns it.
func packTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const goodProfile = `{"schema": "3.0", "name": "example",
  "sources": {"example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "example-jira"}}}}
`

// good is a pack that validates: one profile, one organisation plugin, both
// at the pack's version.
func good() map[string]string {
	return map[string]string{
		"antler-pack.json":      `{"name": "example-pack", "version": "1.0.0"}`,
		"profiles/example.json": goodProfile,
		"plugins/org-example-org/.claude-plugin/plugin.json": `{"name": "org-example-org", "version": "1.0.0"}`,
		"plugins/org-example-org/skills/x/SKILL.md":          "---\nname: x\ndescription: x\n---\n",
	}
}

func with(files map[string]string, kv ...string) map[string]string {
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			delete(files, kv[i])
			continue
		}
		files[kv[i]] = kv[i+1]
	}
	return files
}

// otherDoc is an installed document from somewhere else, read from origin.
func otherDoc(t *testing.T, origin, raw string) *config.Document {
	t.Helper()
	d, err := config.ParseProfile([]byte(raw), origin)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func wantRefusal(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("validated; want a refusal naming %q", parts)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("refusal does not name %q:\n%v", p, err)
		}
	}
}

func TestAGoodPackValidates(t *testing.T) {
	c, err := Validate(packTree(t, good()), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Manifest.Name != "example-pack" || len(c.Docs) != 1 || c.Docs[0].Name != "example" {
		t.Fatalf("contents = %+v", c)
	}
	want := Plugin{Dir: "org-example-org", Kind: "org", Target: "example-org"}
	if len(c.Plugins) != 1 || c.Plugins[0] != want {
		t.Fatalf("plugins = %+v, want [%+v]", c.Plugins, want)
	}
	if len(c.Warnings) != 0 {
		t.Fatalf("a good pack warns: %q", c.Warnings)
	}
}

func TestValidateNamesTheBrokenFile(t *testing.T) {
	broken := strings.Replace(goodProfile, `"name": "example",`, `"name": "example", "sorces": {},`, 1)
	_, err := Validate(packTree(t, with(good(), "profiles/example.json", broken)), nil, nil)
	wantRefusal(t, err, "profiles/example.json", "sorces")
}

func TestAPackWithoutAManifestIsRefused(t *testing.T) {
	_, err := Validate(packTree(t, with(good(), "antler-pack.json", "")), nil, nil)
	wantRefusal(t, err, "has no antler-pack.json at its root; is this a pack?")
}

func TestAPackShippingItsOwnInstallRecordIsRefused(t *testing.T) {
	_, err := Validate(packTree(t, with(good(), RecordName, `{"source":"git"}`)), nil, nil)
	wantRefusal(t, err, "ships "+RecordName+", which antler writes itself")
}

func TestAPluginWhoseVersionLagsThePackIsRefused(t *testing.T) {
	files := with(good(), "plugins/org-example-org/.claude-plugin/plugin.json", `{"name": "org-example-org", "version": "0.9.0"}`)
	_, err := Validate(packTree(t, files), nil, nil)
	wantRefusal(t, err, `plugins/org-example-org/.claude-plugin/plugin.json: version "0.9.0" differs from the pack's "1.0.0"`, "bump both")
}

func TestAPluginForAnOrganisationThePackDoesNotDeclareIsRefused(t *testing.T) {
	files := with(good(),
		"plugins/org-elsewhere/.claude-plugin/plugin.json", `{"name": "org-elsewhere", "version": "1.0.0"}`)
	_, err := Validate(packTree(t, files), nil, nil)
	wantRefusal(t, err, "plugins/org-elsewhere", `"elsewhere"`)
}

func TestAPluginDirectoryThatIsNeitherOrgNorProjectIsRefused(t *testing.T) {
	files := with(good(), "plugins/tools/.claude-plugin/plugin.json", `{"name": "tools", "version": "1.0.0"}`)
	_, err := Validate(packTree(t, files), nil, nil)
	wantRefusal(t, err, "plugins/tools: a plugin directory is org-<organisation> or project-<project>")
}

func TestAShippedMarketplaceMustBeNamedForThePack(t *testing.T) {
	wrong := `{"name": "something-else", "owner": {"name": "x"}, "plugins": [{"name": "org-example-org", "source": "./plugins/org-example-org"}]}`
	_, err := Validate(packTree(t, with(good(), ".claude-plugin/marketplace.json", wrong)), nil, nil)
	wantRefusal(t, err, ".claude-plugin/marketplace.json", "something-else", "example-pack")

	missing := `{"name": "example-pack", "owner": {"name": "x"}, "plugins": []}`
	_, err = Validate(packTree(t, with(good(), ".claude-plugin/marketplace.json", missing)), nil, nil)
	wantRefusal(t, err, ".claude-plugin/marketplace.json", "./plugins/org-example-org")

	right := `{"name": "example-pack", "owner": {"name": "x"}, "plugins": [{"name": "org-example-org", "source": "./plugins/org-example-org"}]}`
	if _, err := Validate(packTree(t, with(good(), ".claude-plugin/marketplace.json", right)), nil, nil); err != nil {
		t.Fatalf("a marketplace listing exactly the plugins was refused: %v", err)
	}
}

// projectFile is a project config named name, bound to primary.
func projectFile(name, primary string) string {
	return `{"schema": "3.1", "name": "` + name + `", "organisations": {"primary": "` + primary + `"}, "roots": ["~/src/` + name + `"]}`
}

// otherProject is an installed central project config read from origin.
func otherProject(t *testing.T, origin, raw string) *config.ProjectConfig {
	t.Helper()
	p, err := config.ParseProjectConfig([]byte(raw), origin, config.LocationCentral)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Ruling 15: a pack's projects/*.json is read with the parser discovery
// uses, so what installs is what loads -- and the Phase 2 warning that it
// was not read is gone.
func TestAPacksProjectConfigsAreValidated(t *testing.T) {
	c, err := Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "example-org"))), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 0 {
		t.Fatalf("a good project config warns: %q", c.Warnings)
	}
	if len(c.Projects) != 1 || c.Projects[0].Name != "widgets" || c.Projects[0].Organisations.Primary != "example-org" ||
		c.Projects[0].Origin != "projects/widgets.json" {
		t.Fatalf("projects = %+v", c.Projects)
	}

	_, err = Validate(packTree(t, with(good(), "projects/widgets.json", `{`)), nil, nil)
	wantRefusal(t, err, "projects/widgets.json")
	_, err = Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("gadgets", "example-org"))), nil, nil)
	wantRefusal(t, err, "projects/widgets.json", "gadgets")
	sources := strings.Replace(projectFile("widgets", "example-org"), `"roots"`, `"sources": {}, "roots"`, 1)
	_, err = Validate(packTree(t, with(good(), "projects/widgets.json", sources)), nil, nil)
	wantRefusal(t, err, "projects/widgets.json", `"sources" may not appear in a project config`)
}

// A project-<p> plugin may belong to a project config, as it may to a
// profile's projects block.
func TestAProjectPluginMayBelongToAProjectConfig(t *testing.T) {
	files := with(good(),
		"projects/widgets.json", projectFile("widgets", "example-org"),
		"plugins/project-widgets/.claude-plugin/plugin.json", `{"name": "project-widgets", "version": "1.0.0"}`)
	if _, err := Validate(packTree(t, files), nil, nil); err != nil {
		t.Fatal(err)
	}
	files = with(good(), "plugins/project-widgets/.claude-plugin/plugin.json", `{"name": "project-widgets", "version": "1.0.0"}`)
	_, err := Validate(packTree(t, files), nil, nil)
	wantRefusal(t, err, "plugins/project-widgets", "there is no projects/widgets.json")
}

func TestAPacksProjectMustNameAKnownOrganisation(t *testing.T) {
	// Its own profile declares it.
	if _, err := Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "example-org"))), nil, nil); err != nil {
		t.Fatalf("an organisation the pack declares: %v", err)
	}
	// Something installed declares it: refused all the same (fix round 2).
	// An organisation's own pack decides what loads in its clones, and a
	// project's roots are where its primary's plugin loads -- so another
	// pack may not choose them.
	installed := otherDoc(t, "/elsewhere/other.json", `{"schema": "3.0", "name": "other",
  "sources": {"other-jira": {"kind": "jira", "host": "jira.other.invalid", "credentialKey": "other-pat"}},
  "organisations": {"house": {"roles": {"issues": "other-jira"}}}}`)
	_, err := Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "house"))),
		[]*config.Document{installed}, nil)
	wantRefusal(t, err, `projects/widgets.json: project "widgets" names organisation "house" as its primary, which this pack does not declare`,
		"belongs in organisation house's own pack", "or in "+config.ShownUserProjectDir())
	// Nothing does.
	_, err = Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "house"))), nil, nil)
	wantRefusal(t, err, `projects/widgets.json: project "widgets" names organisation "house" as its primary, which this pack does not declare`)
	// A skipped pack's claims resolve nothing, as for a profile's project.
	claim := &config.Document{Origin: "/elsewhere/claims.json", Unloaded: true,
		Organisations: map[string]config.Organisation{"house": {Name: "house", Roles: map[config.Role]string{"issues": ""}}}}
	_, err = Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "house"))), []*config.Document{claim}, nil)
	wantRefusal(t, err, `project "widgets" names organisation "house" as its primary, which this pack does not declare`)
}

func TestAPackDeclaresAProjectOnce(t *testing.T) {
	block := strings.Replace(goodProfile, `"organisations"`,
		`"projects": {"widgets": {"organisation": "example-org"}}, "organisations"`, 1)
	files := with(good(), "profiles/example.json", block, "projects/widgets.json", projectFile("widgets", "example-org"))
	_, err := Validate(packTree(t, files), nil, nil)
	wantRefusal(t, err, `projects/widgets.json: project "widgets" is also declared by profiles/example.json in this pack; a pack declares a project once`)
}

// Ruling 5, for project configs: a name one pack's file declares is no
// other pack's, whether the other declares it by file or by a profile's
// projects block, and whether or not that pack loaded.
func TestTwoPacksMayNotDeclareOneProjectConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	staged := with(good(), "projects/widgets.json", projectFile("widgets", "example-org"))

	theirFile := otherProject(t, filepath.Join(config.PacksDir(), "other-pack", "projects", "widgets.json"), projectFile("widgets", "example-org"))
	_, err := Validate(packTree(t, staged), nil, []*config.ProjectConfig{theirFile})
	wantRefusal(t, err, `project "widgets" is already declared by pack other-pack`, "two packs may not declare one name")

	theirBlock := otherDoc(t, filepath.Join(config.PacksDir(), "other-pack", "profiles", "other.json"), `{"schema": "3.0", "name": "other",
  "projects": {"widgets": {"organisation": "example-org"}}}`)
	_, err = Validate(packTree(t, staged), []*config.Document{theirBlock}, nil)
	wantRefusal(t, err, `project "widgets" is already declared by pack other-pack`, "two packs may not declare one name")

	// A skipped pack's claim on a projects/ file name.
	claim := &config.Document{Origin: filepath.Join(config.PacksDir(), "other-pack", "projects", "widgets.json"), Unloaded: true,
		Projects: map[string]config.Project{"widgets": {Name: "widgets"}}}
	_, err = Validate(packTree(t, staged), []*config.Document{claim}, nil)
	wantRefusal(t, err, `project "widgets" is already declared by pack other-pack`)

	// The other way round: this pack's profile block against their file.
	block := strings.Replace(goodProfile, `"organisations"`,
		`"projects": {"widgets": {"organisation": "example-org"}}, "organisations"`, 1)
	_, err = Validate(packTree(t, with(good(), "profiles/example.json", block)), nil, []*config.ProjectConfig{theirFile})
	wantRefusal(t, err, `project "widgets" is already declared by pack other-pack`)

	// The pack's own installed copy is what an update replaces.
	mine := otherProject(t, filepath.Join(config.PacksDir(), "example-pack", "projects", "widgets.json"), projectFile("widgets", "example-org"))
	if _, err := Validate(packTree(t, staged), nil, []*config.ProjectConfig{mine}); err != nil {
		t.Fatalf("an update over its own project config was refused: %v", err)
	}
}

// The controller's ruling: the person's own ~/.config/antler/projects/<p>.json
// always wins over a pack's. A pack shipping the same project installs --
// the person's file keeps answering -- and the gate says so, naming both
// files and, when they differ, both organisations.
func TestThePersonsOwnProjectConfigOverridesAPacksAtTheGate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	installed := otherDoc(t, "/elsewhere/other.json", `{"schema": "3.0", "name": "other",
  "sources": {"other-jira": {"kind": "jira", "host": "jira.other.invalid", "credentialKey": "other-pat"}},
  "organisations": {"house": {"roles": {"issues": "other-jira"}}}}`)
	userFile := filepath.Join(config.UserProjectDir(), "widgets.json")
	staged := with(good(), "projects/widgets.json", projectFile("widgets", "example-org"))

	same := otherProject(t, userFile, projectFile("widgets", "example-org"))
	c, err := Validate(packTree(t, staged), []*config.Document{installed}, []*config.ProjectConfig{same})
	if err != nil {
		t.Fatal(err)
	}
	want := `project "widgets": your own ` + userFile + ` wins over this pack's projects/widgets.json, as the person's file always does`
	if len(c.Warnings) != 1 || c.Warnings[0] != want {
		t.Fatalf("warnings = %q, want [%q]", c.Warnings, want)
	}

	moved := otherProject(t, userFile, projectFile("widgets", "house"))
	c, err = Validate(packTree(t, staged), []*config.Document{installed}, []*config.ProjectConfig{moved})
	if err != nil {
		t.Fatal(err)
	}
	want = `project "widgets": projects/widgets.json binds it to organisation example-org, ` + userFile +
		` to organisation house; ` + userFile + ` wins, as the person's file always does`
	if len(c.Warnings) != 1 || c.Warnings[0] != want {
		t.Fatalf("warnings = %q, want [%q]", c.Warnings, want)
	}

	// A profile block of the pack's against the person's file: the same.
	block := strings.Replace(goodProfile, `"organisations"`,
		`"projects": {"widgets": {"organisation": "example-org"}}, "organisations"`, 1)
	c, err = Validate(packTree(t, with(good(), "profiles/example.json", block)), []*config.Document{installed}, []*config.ProjectConfig{moved})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "profiles/example.json binds it to organisation example-org, "+userFile+" to organisation house") {
		t.Fatalf("warnings = %q", c.Warnings)
	}
}

// Ruling 6: a project config beats a profile's projects block whatever the
// order, so a pack's file over a profile outside any pack -- the migration
// of a shipped profile's projects into a pack -- installs and says so.
func TestAPacksProjectConfigOverAProfilesBlockIsAWarning(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	origin := filepath.Join(config.UserProfileDir(), "mine.json")
	mine := otherDoc(t, origin, `{"schema": "3.0", "name": "mine",
  "projects": {"widgets": {"organisation": "example-org"}}}`)
	c, err := Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "example-org"))),
		[]*config.Document{mine}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `project "widgets" is also declared by your profile "mine" (` + origin +
		`); this pack's projects/widgets.json wins over a profile's projects block, and antler profile remove mine retires yours`
	if len(c.Warnings) != 1 || c.Warnings[0] != want {
		t.Fatalf("warnings = %q, want [%q]", c.Warnings, want)
	}

	// The block binds another organisation: the project, and its writes,
	// move to the pack's, so both organisations are said.
	moved := otherDoc(t, origin, `{"schema": "3.0", "name": "mine",
  "projects": {"widgets": {"organisation": "house"}}}`)
	c, err = Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "example-org"))),
		[]*config.Document{moved}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = `project "widgets": projects/widgets.json binds it to organisation example-org, profile "mine" (` + origin +
		`) to organisation house; projects/widgets.json wins over a profile's projects block, and antler profile remove mine retires yours`
	if len(c.Warnings) != 1 || c.Warnings[0] != want {
		t.Fatalf("warnings = %q, want [%q]", c.Warnings, want)
	}
}

// The same, for a profile on $ANTLER_PROFILE_PATH rather than the person's
// own directory: the file still wins (ruling 6), and there is no profile
// remove to point at.
func TestAPacksProjectConfigOverAPathProfilesBlockIsAWarning(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	origin := "/elsewhere/path.json"
	for _, tc := range []struct{ org, want string }{
		{"example-org", `project "widgets" is also declared by profile "path" (` + origin +
			`); this pack's projects/widgets.json wins over a profile's projects block`},
		{"house", `project "widgets": projects/widgets.json binds it to organisation example-org, profile "path" (` + origin +
			`) to organisation house; projects/widgets.json wins over a profile's projects block`},
	} {
		block := otherDoc(t, origin, `{"schema": "3.0", "name": "path",
  "projects": {"widgets": {"organisation": "`+tc.org+`"}}}`)
		c, err := Validate(packTree(t, with(good(), "projects/widgets.json", projectFile("widgets", "example-org"))),
			[]*config.Document{block}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Warnings) != 1 || c.Warnings[0] != tc.want {
			t.Fatalf("block in %s: warnings = %q, want [%q]", tc.org, c.Warnings, tc.want)
		}
	}
}

func TestAPackReusingAnInstalledCredentialKeyOnAnotherHostIsRefused(t *testing.T) {
	installed := otherDoc(t, "/elsewhere/other.json", `{"schema": "3.0", "name": "other",
  "sources": {"other-jira": {"kind": "jira", "host": "other.invalid", "credentialKey": "example-jira-pat"}}}`)
	_, err := Validate(packTree(t, good()), []*config.Document{installed}, nil)
	wantRefusal(t, err, "example-jira-pat", "other.invalid", "jira.example.invalid")
}

// Ruling 5: shadowing between two distributed artefacts is never deliberate.
func TestTwoPacksMayNotDeclareOneOrganisation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	origin := filepath.Join(config.PacksDir(), "other-pack", "profiles", "other.json")
	installed := otherDoc(t, origin, `{"schema": "3.0", "name": "other",
  "sources": {"other-jira": {"kind": "jira", "host": "jira.other.invalid", "credentialKey": "other-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "other-jira"}}}}`)
	_, err := Validate(packTree(t, good()), []*config.Document{installed}, nil)
	wantRefusal(t, err, `organisation "example-org" is already declared by pack other-pack`, "two packs may not declare one name")
}

// Ruling 5's other half: the person's own profile is theirs to retire, so a
// pack replacing it is the expected migration and only warns.
func TestShadowingTheUsersOwnProfileIsAWarningNotARefusal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	origin := filepath.Join(config.UserProfileDir(), "mine.json")
	installed := otherDoc(t, origin, `{"schema": "3.0", "name": "mine",
  "sources": {"mine-jira": {"kind": "jira", "host": "jira.mine.invalid", "credentialKey": "mine-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "mine-jira"}}}}`)
	c, err := Validate(packTree(t, good()), []*config.Document{installed}, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(c.Warnings, "\n")
	if !strings.Contains(joined, `organisation "example-org"`) || !strings.Contains(joined, "antler profile remove mine") {
		t.Fatalf("warnings = %q, want the shadow named with antler profile remove mine", c.Warnings)
	}
}

func TestWriteMarketplaceListsEveryPluginUnderThePacksName(t *testing.T) {
	dir := packTree(t, good())
	c, err := Validate(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteMarketplace(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "marketplace.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "name": "example-pack",
  "owner": {
    "name": "example-pack"
  },
  "description": "antler pack example-pack 1.0.0",
  "plugins": [
    {
      "name": "org-example-org",
      "source": "./plugins/org-example-org"
    }
  ]
}
`
	if string(got) != want {
		t.Fatalf("marketplace.json =\n%s\nwant\n%s", got, want)
	}
	// What it wrote is what Validate accepts on the next update.
	if _, err := Validate(dir, nil, nil); err != nil {
		t.Fatalf("the generated marketplace does not validate: %v", err)
	}
}

func TestWriteMarketplaceWritesNothingForAPackWithoutPlugins(t *testing.T) {
	files := good()
	for k := range files {
		if strings.HasPrefix(k, "plugins/") {
			delete(files, k)
		}
	}
	dir := packTree(t, files)
	c, err := Validate(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteMarketplace(dir, c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude-plugin")); !os.IsNotExist(err) {
		t.Fatalf("a pack without plugins got a .claude-plugin directory (%v)", err)
	}
}

func TestRecordOriginSpellsTheSource(t *testing.T) {
	g := Record{Source: "git", URL: "git@example:org/p.git", Ref: "main"}
	if got := g.Origin(); got != "git git@example:org/p.git@main" {
		t.Errorf("git origin = %q", got)
	}
	f := Record{Source: "file", File: "example-pack-1.0.0.zip"}
	if got := f.Origin(); got != "file example-pack-1.0.0.zip" {
		t.Errorf("file origin = %q", got)
	}
}

func TestARecordRoundTripsPrivately(t *testing.T) {
	dir := t.TempDir()
	r := Record{Source: "file", File: "example-pack-1.0.0.zip", SHA256: "ab", Version: "1.0.0", Installed: "2026-10-15T00:00:00Z"}
	if err := WriteRecord(dir, r); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, RecordName))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("record mode = %v (%v), want 0600", st.Mode().Perm(), err)
	}
	got, err := ReadRecord(dir)
	if err != nil || *got != r {
		t.Fatalf("read back %+v (%v), want %+v", got, err, r)
	}
}

// symlink makes rel under root a link to target.
func symlink(t *testing.T, root, rel, target string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

// A pack's files are its own. A link anywhere in the staged tree -- deep in a
// plugin, or one of the directories Validate reads -- is refused by its path.
func TestALinkAnywhereInThePackIsRefused(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.json"), []byte(goodProfile), 0o600); err != nil {
		t.Fatal(err)
	}

	deep := packTree(t, good())
	symlink(t, deep, "plugins/org-example-org/skills/x/notes.md", filepath.Join(outside, "secret.json"))
	_, err := Validate(deep, nil, nil)
	wantRefusal(t, err, "plugins/org-example-org/skills/x/notes.md is a symlink")

	files := good()
	delete(files, "profiles/example.json")
	linked := packTree(t, files)
	if err := os.WriteFile(filepath.Join(outside, "example.json"), []byte(goodProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	symlink(t, linked, "profiles", outside)
	_, err = Validate(linked, nil, nil)
	wantRefusal(t, err, "profiles is a symlink")

	market := packTree(t, good())
	symlink(t, market, ".claude-plugin", t.TempDir())
	_, err = Validate(market, nil, nil)
	wantRefusal(t, err, ".claude-plugin is a symlink")
}

// WriteMarketplace runs on a validated tree, but must not trust that: a
// .claude-plugin that is a link would carry the write outside the pack.
func TestWriteMarketplaceNeverWritesThroughALink(t *testing.T) {
	dir := packTree(t, good())
	c, err := Validate(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	symlink(t, dir, ".claude-plugin", outside)
	if err := WriteMarketplace(dir, c); err == nil {
		t.Fatal("WriteMarketplace wrote through a linked .claude-plugin")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("%d file(s) were written outside the pack", len(entries))
	}
}

func TestAShippedMarketplaceEntryIsNamedForItsDirectory(t *testing.T) {
	renamed := `{"name": "example-pack", "owner": {"name": "x"}, "plugins": [{"name": "something", "source": "./plugins/org-example-org"}]}`
	_, err := Validate(packTree(t, with(good(), ".claude-plugin/marketplace.json", renamed)), nil, nil)
	wantRefusal(t, err, ".claude-plugin/marketplace.json", `"something"`, "./plugins/org-example-org")
}

// Ruling 5's warning for a profile the person cannot `profile remove`: one
// read from $ANTLER_PROFILE_PATH, which is read after packs and wins.
func TestShadowingAProfileOnThePathSaysItWins(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	origin := filepath.Join(t.TempDir(), "checkout", "profiles", "mine.json")
	installed := otherDoc(t, origin, `{"schema": "3.0", "name": "mine",
  "sources": {"mine-jira": {"kind": "jira", "host": "jira.mine.invalid", "credentialKey": "mine-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "mine-jira"}}}}`)
	c, err := Validate(packTree(t, good()), []*config.Document{installed}, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(c.Warnings, "\n")
	if !strings.Contains(joined, `organisation "example-org" is also declared by profile "mine"`) ||
		!strings.Contains(joined, "read after packs and wins over this pack's") {
		t.Fatalf("warnings = %q, want the path profile named as the winner", c.Warnings)
	}
	if strings.Contains(joined, "antler profile remove") {
		t.Fatalf("warnings offer profile remove for a profile it cannot remove: %q", c.Warnings)
	}
}

// Final review finding 4: a marketplace entry is a plugin's name and source,
// and Claude Code reads more keys than that -- hooks, mcpServers, a source
// of its own under another key -- each of which would install something
// Validate never read. Only the keys that describe the entry are allowed.
func TestAMarketplaceEntryWithAnUnknownKeyIsRefused(t *testing.T) {
	for _, extra := range []string{`"hooks": {"x": 1}`, `"mcpServers": {}`, `"strict": false`} {
		mk := `{"name": "example-pack", "owner": {"name": "x"}, "plugins": [{"name": "org-example-org", "source": "./plugins/org-example-org", ` + extra + `}]}`
		_, err := Validate(packTree(t, with(good(), ".claude-plugin/marketplace.json", mk)), nil, nil)
		wantRefusal(t, err, ".claude-plugin/marketplace.json", "org-example-org", strings.SplitN(extra, `"`, 3)[1])
	}
	ok := `{"name": "example-pack", "owner": {"name": "x"}, "plugins": [{"name": "org-example-org", "source": "./plugins/org-example-org", "description": "d", "version": "1.0.0"}]}`
	if _, err := Validate(packTree(t, with(good(), ".claude-plugin/marketplace.json", ok)), nil, nil); err != nil {
		t.Fatalf("description and version were refused: %v", err)
	}
}

// A plugin that runs something -- a hook on every tool call, an MCP server
// -- is marked, so the gate summary can say so.
func TestAPluginShippingHooksOrAnMCPServerIsMarked(t *testing.T) {
	const pj = "plugins/org-example-org/.claude-plugin/plugin.json"
	for _, c := range []struct {
		files      []string
		hooks, mcp bool
	}{
		{nil, false, false},
		{[]string{"plugins/org-example-org/hooks/hooks.json", `{}`}, true, false},
		{[]string{"plugins/org-example-org/.mcp.json", `{}`}, false, true},
		{[]string{pj, `{"name": "org-example-org", "version": "1.0.0", "hooks": "./h.json"}`}, true, false},
		{[]string{pj, `{"name": "org-example-org", "version": "1.0.0", "mcpServers": {"s": {}}}`}, false, true},
	} {
		c2, err := Validate(packTree(t, with(good(), c.files...)), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if p := c2.Plugins[0]; p.Hooks != c.hooks || p.MCP != c.mcp {
			t.Errorf("%q: plugin = %+v; want hooks %v, mcp %v", c.files, p, c.hooks, c.mcp)
		}
	}
}

// A file or directory name is the pack author's text, and every message and
// summary naming it prints it, so one holding a rune that cannot print is
// refused wherever it sits -- and the refusal shows the name escaped.
func TestAPackFileNameThatCannotPrintIsRefused(t *testing.T) {
	for _, name := range []string{
		"profiles/x\nFORGED.json",
		"projects/x\u2028FORGED.json",
		"plugins/org-example-org/skills/a\u202eFORGED/SKILL.md",
		"docs/x\u00a0FORGED.md",
	} {
		_, err := Validate(packTree(t, with(good(), name, "{}")), nil, nil)
		if err == nil || !strings.Contains(err.Error(), "may hold only printable characters") {
			t.Errorf("%q: %v", name, err)
			continue
		}
		if strings.ContainsAny(err.Error(), "\n\u2028\u202e\u00a0") || !strings.Contains(err.Error(), "FORGED") {
			t.Errorf("%q: the refusal does not show the name escaped: %q", name, err)
		}
	}
}

// An extends-only organisation declares (Phase 4 ruling 2): it may carry its
// own plugin, and it is a name a second pack may not declare.
func TestAnExtendsOnlyOrganisationIsADeclarationAtTheGate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	extending := `{"schema": "3.2", "name": "example",
  "sources": {"example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "example-jira"}}, "example-team": {"extends": "example-org"}}}
`
	files := with(good(), "profiles/example.json", extending,
		"plugins/org-example-team/.claude-plugin/plugin.json", `{"name": "org-example-team", "version": "1.0.0"}`,
		"plugins/org-example-team/skills/x/SKILL.md", "---\nname: x\ndescription: x\n---\n")
	if _, err := Validate(packTree(t, files), nil, nil); err != nil {
		t.Fatalf("a plugin for an extends-only organisation was refused: %v", err)
	}
	origin := filepath.Join(config.PacksDir(), "other-pack", "profiles", "other.json")
	installed := otherDoc(t, origin, `{"schema": "3.2", "name": "other",
  "organisations": {"example-team": {"extends": "example-org"}}}`)
	_, err := Validate(packTree(t, files), []*config.Document{installed}, nil)
	wantRefusal(t, err, `organisation "example-team" is already declared by pack other-pack`)
}

// suiteHouse is the suite's house profile, installed from origin.
func suiteHouse(t *testing.T, origin string) *config.Document {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "profiles", "suite", "house.json"))
	if err != nil {
		t.Fatal(err)
	}
	return otherDoc(t, origin, string(raw))
}

// teamPack is a pack whose one profile declares organisation team as body.
func teamPack(body string) map[string]string {
	return map[string]string{
		"antler-pack.json": `{"name": "team-pack", "version": "1.0.0"}`,
		"profiles/team.json": `{"schema": "3.2", "name": "team",
  "organisations": {"team": ` + body + `}}`,
	}
}

func reachLines(rs []Reach) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, strings.Join([]string{r.Org, string(r.Role), r.Source.Name, r.Source.Host, r.Source.CredentialKey, r.From, r.Origin}, " "))
	}
	return out
}

// Phase 4 ruling 8: a pack organisation may extend one installed elsewhere,
// and every source it reaches that way is a Reach with its host and key.
func TestAPackOrganisationMayExtendAnInstalledOne(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	house := suiteHouse(t, "/i/house.json")
	c, err := Validate(packTree(t, teamPack(`{"extends": "house"}`)), []*config.Document{house}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"team issues house-jira jira.house.example house-jira-pat house /i/house.json",
		"team code house-bitbucket bitbucket.house.example house-bitbucket-pat house /i/house.json",
		"team wiki house-confluence wiki.house.example house-confluence-pat house /i/house.json",
	}
	if got := reachLines(c.Reaches); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Reaches =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if c.Traces["team"] != config.TraceNone {
		t.Errorf("Traces = %v", c.Traces)
	}
	// A role the pack fills from its own source is not a reach.
	own := `{"schema": "3.2", "name": "team",
  "sources": {"team-jira": {"kind": "jira", "host": "jira.team.example", "credentialKey": "team-jira-pat"}},
  "organisations": {"team": {"extends": "house", "roles": {"issues": "team-jira"}}}}`
	c, err = Validate(packTree(t, with(teamPack(""), "profiles/team.json", own)), []*config.Document{house}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := reachLines(c.Reaches); len(got) != 2 || strings.Contains(strings.Join(got, "\n"), "team-jira") {
		t.Fatalf("Reaches = %q", got)
	}
}

// The gap ruling 8 closes alongside the new one: a role naming another
// document's source directly reaches it just as an inherited one does.
func TestAPackOrganisationNamingAnOutsideSourceDirectlyIsAReachToo(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	house := suiteHouse(t, "/i/house.json")
	c, err := Validate(packTree(t, teamPack(`{"roles": {"issues": "house-jira"}}`)), []*config.Document{house}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"team issues house-jira jira.house.example house-jira-pat team /i/house.json"}
	if got := reachLines(c.Reaches); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Reaches = %q, want %q", got, want)
	}
}

// Ruling 8: a pack extending another pack's organisation is installed after
// it; before, it is an extends naming nothing installed.
func TestAPackExtendingAnOrganisationNotInstalledIsRefused(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := Validate(packTree(t, teamPack(`{"extends": "company"}`)), nil, nil)
	wantRefusal(t, err, "profiles/team.json cannot be installed", `"company"`, "install the profile or pack declaring it first")
}

// Ruling 10: trace is never inherited, and a child is tracked only when
// every ancestor is, which only the universe can say.
func TestAPackOrganisationsEffectiveTraceIsComputedAgainstTheUniverse(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	house := suiteHouse(t, "/i/house.json")
	c, err := Validate(packTree(t, teamPack(`{"extends": "house", "trace": "tracked"}`)), []*config.Document{house}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Traces["team"] != config.TraceNone {
		t.Errorf("Traces[team] = %q, want none", c.Traces["team"])
	}
	want := `organisation "team" declares trace tracked, but "house", which it extends, is none; team reads as none`
	found := false
	for _, w := range c.Warnings {
		found = found || w == want
	}
	if !found {
		t.Errorf("warnings %q do not carry %q", c.Warnings, want)
	}
	// Tracked all the way up, it reads tracked and warns nothing.
	tracked := strings.Replace(strings.Replace(mustRead(t, filepath.Join("..", "..", "tests", "fixtures", "profiles", "suite", "house.json")),
		`"schema": "3.0"`, `"schema": "3.1"`, 1), `"alwaysShowFields"`, `"trace": "tracked", "alwaysShowFields"`, 1)
	c, err = Validate(packTree(t, teamPack(`{"extends": "house", "trace": "tracked"}`)), []*config.Document{otherDoc(t, "/i/house.json", tracked)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Traces["team"] != config.TraceTracked || len(c.Warnings) != 0 {
		t.Errorf("Traces = %v, warnings %q", c.Traces, c.Warnings)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Carried from Task 2's review: a pack's project config bound to an
// organisation that is only an overlay elsewhere is refused -- an overlay
// declares nothing.
func TestAPacksProjectMayNotBelongToAnOverlay(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	overlay := otherDoc(t, "/i/fields.json", `{"schema": "3.2", "name": "fields",
  "organisations": {"ghost": {"defaults": {"jira": {"project": "G"}}}}}`)
	files := with(good(), "projects/web.json", projectFile("web", "ghost"))
	_, err := Validate(packTree(t, files), []*config.Document{overlay}, nil)
	wantRefusal(t, err, "projects/web.json", `project "web" names organisation "ghost" as its primary, which this pack does not declare`)
}

// Fix round 1: the gate's catalog is read in discovery order. A document on
// $ANTLER_PROFILE_PATH is read after packs and wins, so what runs for a
// name it shares with the pack is its declaration -- the gate computes no
// reach or trace for the pack's as though it ran. The person's own profile
// is read before packs, and the pack's declaration is what runs.
func TestTheGateReadsTheCatalogInDiscoveryOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	house := suiteHouse(t, "/i/house.json")
	shadowRaw := `{"schema": "3.2", "name": "shadow",
  "organisations": {"team": {"roles": {"code": "house-bitbucket"}}}}`

	path := otherDoc(t, "/p/shadow.json", shadowRaw)
	c, err := Validate(packTree(t, teamPack(`{"extends": "house", "trace": "tracked"}`)), []*config.Document{house, path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Reaches) != 0 || len(c.Traces) != 0 {
		t.Errorf("a shadowed organisation was described as the pack's: reaches %q, traces %v", reachLines(c.Reaches), c.Traces)
	}
	if !strings.Contains(strings.Join(c.Warnings, "\n"), "wins over this pack's") {
		t.Errorf("the shadow is not said: %q", c.Warnings)
	}

	mine := otherDoc(t, filepath.Join(config.UserProfileDir(), "shadow.json"), shadowRaw)
	c, err = Validate(packTree(t, teamPack(`{"extends": "house"}`)), []*config.Document{mine, house}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Reaches) != 3 || c.Reaches[0].From != "house" {
		t.Errorf("under the person's own profile the pack's declaration runs; reaches = %q", reachLines(c.Reaches))
	}
}

// Ruling 19: an "also" organisation is checked like the primary -- a pack
// project config may bind only what the pack or something installed
// declares, because each one is read with the person's credentials.
func TestAPackProjectsAlsoMustNameADeclaredOrganisation(t *testing.T) {
	file := `{"schema": "3.3", "name": "widgets", "organisations": {"primary": "example-org", "also": ["ghost"]}}`
	_, err := Validate(packTree(t, with(good(), "projects/widgets.json", file)), nil, nil)
	wantRefusal(t, err, `projects/widgets.json: organisation "ghost" (in "also") is declared neither by this pack nor by anything installed`)

	// An overlay declares nothing, for "also" as for the primary.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	overlay := otherDoc(t, "/i/fields.json", `{"schema": "3.2", "name": "fields",
  "organisations": {"ghost": {"defaults": {"jira": {"project": "G"}}}}}`)
	_, err = Validate(packTree(t, with(good(), "projects/widgets.json", file)), []*config.Document{overlay}, nil)
	wantRefusal(t, err, `organisation "ghost" (in "also") is declared neither by this pack nor by anything installed`)

	// Something installed declaring it is enough.
	installed := otherDoc(t, "/elsewhere/other.json", `{"schema": "3.0", "name": "other",
  "sources": {"other-jira": {"kind": "jira", "host": "jira.other.invalid", "credentialKey": "other-pat"}},
  "organisations": {"ghost": {"roles": {"issues": "other-jira"}}}}`)
	if _, err := Validate(packTree(t, with(good(), "projects/widgets.json", file)), []*config.Document{installed}, nil); err != nil {
		t.Fatalf("an installed also organisation: %v", err)
	}
}
