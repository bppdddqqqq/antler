package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// projectsProfile declares organisation example with roles, tracked so a
// trace read through the catalog can tell a project config's organisation
// from the none an unknown project reads as. extra is spliced in at the top
// level, for a projects block.
func projectsProfile(extra string) string {
	return `{"schema": "3.1", "name": "p",
  "sources": {"ex-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "ex-key"}},
  "organisations": {"example": {"roles": {"issues": "ex-jira"}, "trace": "tracked"}}` + extra + `}`
}

func projectConfigBody(name, root string) string {
	return `{"schema": "3.1", "name": "` + name + `", "organisations": {"primary": "example"}, "roots": ["` + root + `"]}`
}

// assembleHere runs Assemble with an empty user config and nothing selected
// but what in says.
func assembleHere(t *testing.T, in ResolveInput) *Config {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("ANTLER_PROJECT", "")
	in.SkipMarker = true
	c, err := Assemble(in)
	if err != nil {
		t.Fatal(err)
	}
	if c.Catalog == nil {
		t.Fatal("no catalog")
	}
	return c
}

func clashesNaming(clashes []string, parts ...string) []string {
	var out []string
	for _, c := range clashes {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(c, p)
		}
		if all {
			out = append(out, c)
		}
	}
	return out
}

// The phase's exit: a project defined only in a pack resolves.
func TestAProjectDefinedOnlyInAPackIsInTheCatalog(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	file := filepath.Join(dir, "projects", "example-project.json")
	putFile(t, file, projectConfigBody("example-project", "/a"))

	c := assembleHere(t, ResolveInput{For: "example-project"})
	p, ok := c.Catalog.Projects["example-project"]
	if !ok {
		t.Fatalf("projects = %v; want example-project", sortedKeys(c.Catalog.Projects))
	}
	if p.Location != LocationCentral || p.Origin != file || p.Organisation != "example" {
		t.Fatalf("project = %+v", p)
	}
	if got := c.Catalog.Origin("project", "example-project"); got != file {
		t.Fatalf("origin = %q, want %q", got, file)
	}
	if c.ResolutionErr != nil || c.Resolution.Project != "example-project" || c.Resolution.Org != "example" {
		t.Fatalf("resolution = %+v, err %v", c.Resolution, c.ResolutionErr)
	}
	// Carried from Task 1: trace resolution reads the catalog's projects, so
	// a central one has to be among them.
	if got := c.Catalog.TraceFor("example-project", ""); got != TraceTracked {
		t.Fatalf("TraceFor = %q, want %q", got, TraceTracked)
	}
}

// Controller ruling (fix round 1, overriding ruling 6's order for project
// configs): every pack, then the user's directory, so a pack install or
// update can never replace the person's own file.
func TestTheUsersCentralDirectoryBeatsEveryPack(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	packFile := filepath.Join(dir, "projects", "example-project.json")
	putFile(t, packFile, projectConfigBody("example-project", "/pack"))
	userFile := filepath.Join(UserProjectDir(), "example-project.json")
	putFile(t, userFile, projectConfigBody("example-project", "/user"))

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Projects) != 2 || found.Projects[0].Origin != packFile || found.Projects[1].Origin != userFile {
		t.Fatalf("projects read out of order: %+v", found.Projects)
	}

	c := assembleHere(t, ResolveInput{})
	if got := c.Catalog.Projects["example-project"].Roots; !reflect.DeepEqual(got, []string{"/user"}) {
		t.Fatalf("roots = %q, want the user's", got)
	}
	if got := c.Catalog.Origin("project", "example-project"); got != userFile {
		t.Fatalf("origin = %q, want %q", got, userFile)
	}
	if got := clashesNaming(c.Catalog.Clashes, `project "example-project"`, packFile, userFile+" wins"); len(got) != 1 {
		t.Fatalf("clashes = %q; want one line naming both files, the user's winning", c.Catalog.Clashes)
	}
}

// A clash that moves a project to another organisation moves its writes to
// another server, so the line says which organisation each file binds. The
// pack's file names the pack's own organisation: one naming another is set
// aside before any clash (fix round 2).
func TestAClashBetweenOrganisationsSaysSo(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	packFile := filepath.Join(dir, "projects", "example-project.json")
	putFile(t, packFile, projectConfigBody("example-project", "/pack"))
	userFile := filepath.Join(UserProjectDir(), "example-project.json")
	putFile(t, userFile, `{"schema": "3.1", "name": "example-project", "organisations": {"primary": "other"}, "roots": ["/user"]}`)

	c := assembleHere(t, ResolveInput{})
	want := `project "example-project": ` + packFile + ` binds it to organisation example, ` +
		userFile + ` to organisation other; ` + userFile + ` wins`
	if got := clashesNaming(c.Catalog.Clashes, `project "example-project"`); len(got) != 1 || got[0] != want {
		t.Fatalf("clashes = %q\nwant one line %q", c.Catalog.Clashes, want)
	}
	if got := c.Catalog.Projects["example-project"].Organisation; got != "other" {
		t.Fatalf("organisation = %q, want the user's", got)
	}
}

// The copy of a pack installed before pack add refused it: a project naming
// an organisation its pack does not declare is not taken, and is said.
func TestAPacksProjectForAnOrganisationItDoesNotDeclareIsSetAside(t *testing.T) {
	packEnv(t)
	installPack(t, "b-pack", map[string]string{"other.json": `{"schema": "3.1", "name": "o",
  "sources": {"o-jira": {"kind": "jira", "host": "jira.o.invalid", "credentialKey": "o-key"}},
  "organisations": {"other": {"roles": {"issues": "o-jira"}}}}`})
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	packFile := filepath.Join(dir, "projects", "example-project.json")
	putFile(t, packFile, `{"schema": "3.1", "name": "example-project", "organisations": {"primary": "other"}, "roots": ["/pack"]}`)

	c := assembleHere(t, ResolveInput{})
	if p, ok := c.Catalog.Projects["example-project"]; ok {
		t.Fatalf("the project was taken: %+v", p)
	}
	if got := clashesNaming(c.Catalog.Clashes, `project example-project (`+packFile+`) is not read`, `which its pack a-pack does not declare`); len(got) != 1 {
		t.Fatalf("clashes = %q; want the line setting it aside", c.Catalog.Clashes)
	}
}

// A user directory that cannot be read would silently hand the person's
// projects to whatever a pack declares.
func TestAnUnreadableUserProjectDirectoryIsFatal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-0 directory anyway")
	}
	packEnv(t)
	dir := UserProjectDir()
	putFile(t, filepath.Join(dir, "example-project.json"), projectConfigBody("example-project", "/u"))
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if _, err := DiscoverAll(); err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("err = %v, want %s named", err, dir)
	}
}

// A skipped pack whose projects/ cannot be listed still claims what its
// profiles declare; Unreadable says the rest could not be checked.
func TestASkippedPacksProfileClaimsSurviveAnUnreadableProjectsDirectory(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(dir, "projects")); err != nil {
		t.Fatal(err)
	}
	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Skipped) != 1 || found.Skipped[0].Unreadable == nil {
		t.Fatalf("skipped = %+v; want a-pack, unreadable", found.Skipped)
	}
	claims := found.Skipped[0].Claims
	if len(claims) != 1 || claims[0].Sources["ex-jira"].CredentialKey != "ex-key" {
		t.Fatalf("claims = %q; want the profile's kept", origins(claims))
	}
}

// Ruling 6: the deprecated form never wins, whatever the order.
func TestAProjectConfigBeatsAProfilesProjectsEntryOfTheSameName(t *testing.T) {
	packEnv(t)
	// On the path, which is read after every pack: order alone would let
	// the profile win.
	path := t.TempDir()
	profile := filepath.Join(path, "p.json")
	putFile(t, profile, projectsProfile(`,
  "projects": {"example-project": {"organisation": "example", "roots": ["/a"]}}`))
	t.Setenv("ANTLER_PROFILE_PATH", path)
	file := filepath.Join(UserProjectDir(), "example-project.json")
	putFile(t, file, projectConfigBody("example-project", "/b"))

	c := assembleHere(t, ResolveInput{})
	p := c.Catalog.Projects["example-project"]
	if !reflect.DeepEqual(p.Roots, []string{"/b"}) || p.Location != LocationCentral {
		t.Fatalf("project = %+v; want the file's", p)
	}
	if got := clashesNaming(c.Catalog.Clashes, `project "example-project"`, profile, file+" wins"); len(got) != 1 {
		t.Fatalf("clashes = %q; want one line saying the file wins", c.Catalog.Clashes)
	}
}

// Ruling 6 and Phase 2 ruling 16: a pack is one unit.
func TestABrokenProjectConfigSkipsItsPackWhole(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	putFile(t, filepath.Join(dir, "projects", "x.json"), `{`)

	found, err := DiscoverAll()
	if err != nil {
		t.Fatalf("a broken pack must not be fatal: %v", err)
	}
	if len(found.Docs) != 0 || len(found.Projects) != 0 {
		t.Fatalf("read %q and %d project configs; a-pack is skipped whole", origins(found.Docs), len(found.Projects))
	}
	if len(found.Warnings) != 1 || !strings.Contains(found.Warnings[0], "pack a-pack is skipped:") ||
		!strings.Contains(found.Warnings[0], filepath.Join(dir, "projects", "x.json")) {
		t.Fatalf("warnings = %q", found.Warnings)
	}
	if len(found.Skipped) != 1 || found.Skipped[0].Unreadable != nil {
		t.Fatalf("skipped = %+v", found.Skipped)
	}
	var claimed []string
	for _, d := range found.Skipped[0].Claims {
		if !d.Unloaded {
			t.Errorf("claim %s is not marked Unloaded", d.Origin)
		}
		claimed = append(claimed, sortedKeys(d.Projects)...)
	}
	if strings.Join(claimed, ",") != "x" {
		t.Fatalf("claimed projects = %q, want [x]", claimed)
	}

	c := assembleHere(t, ResolveInput{})
	if _, ok := c.Catalog.Organisations["example"]; ok {
		t.Fatal("the skipped pack's organisation loaded")
	}
}

// Ruling 6: a file the person put there is worth dying for.
func TestABrokenProjectConfigInTheUsersDirectoryIsFatal(t *testing.T) {
	packEnv(t)
	file := filepath.Join(UserProjectDir(), "x.json")
	putFile(t, file, `{`)
	if _, err := DiscoverAll(); err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("err = %v, want %s named", err, file)
	}
}

// packProfileFiles' link rule, for projects/: a link could read a project
// config from anywhere on the machine.
func TestALinkedProjectConfigInAPackIsNotRead(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	elsewhere := filepath.Join(t.TempDir(), "x.json")
	putFile(t, elsewhere, projectConfigBody("x", "/x"))
	link := filepath.Join(dir, "projects", "x.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Projects) != 0 || len(found.Docs) != 1 {
		t.Fatalf("read %d project configs and %q; want the profile alone", len(found.Projects), origins(found.Docs))
	}
	if len(found.Warnings) != 1 || !strings.Contains(found.Warnings[0], link) ||
		!strings.Contains(found.Warnings[0], "is not a regular file (a symlink?), so it is not read") {
		t.Fatalf("warnings = %q", found.Warnings)
	}
}

// Carried from Task 2: a file name that cannot print is passed over with a
// line, in the user's directory and in a pack, and the rest still loads.
func TestAnUnprintableProjectConfigFileNameIsNotRead(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"p.json": projectsProfile("")})
	putFile(t, filepath.Join(dir, "projects", "x\x1b.json"), projectConfigBody("x", "/x"))
	putFile(t, filepath.Join(UserProjectDir(), "y .json"), projectConfigBody("y", "/y"))
	putFile(t, filepath.Join(UserProjectDir(), "example-project.json"), projectConfigBody("example-project", "/e"))

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Projects) != 1 || found.Projects[0].Name != "example-project" || len(found.Docs) != 1 {
		t.Fatalf("projects = %+v, docs %q", found.Projects, origins(found.Docs))
	}
	if len(found.Warnings) != 2 {
		t.Fatalf("warnings = %q, want two", found.Warnings)
	}
	for _, w := range found.Warnings {
		if !strings.Contains(w, "not printable") || !SafeName(w) {
			t.Errorf("warning %q does not say why, or echoes the name raw", w)
		}
	}
}

// Ruling 13: still loads under 3.x, said once in Deprecations, and kept out
// of the warnings every resolution and doctor.sh show.
func TestAProfilesProjectsBlockIsDeprecatedButStillLoads(t *testing.T) {
	packEnv(t)
	putFile(t, filepath.Join(UserProfileDir(), "p.json"), projectsProfile(`,
  "projects": {"zeta": {"organisation": "example"}, "example-project": {"organisation": "example", "roots": ["/a"]}}`))

	c := assembleHere(t, ResolveInput{For: "example-project"})
	want := `profile p declares projects example-project, zeta in its projects block, which is deprecated; ` +
		`move each to projects/<name>.json -- in a pack, or ` + UserProjectDir() + string(filepath.Separator)
	if len(c.Catalog.Deprecations) != 1 || c.Catalog.Deprecations[0] != want {
		t.Fatalf("deprecations = %q\nwant [%q]", c.Catalog.Deprecations, want)
	}
	if got := clashesNaming(c.Catalog.Clashes, "deprecated"); len(got) != 0 {
		t.Fatalf("a deprecation reached Clashes: %q", got)
	}
	if c.ResolutionErr != nil || c.Resolution.Project != "example-project" {
		t.Fatalf("resolution = %+v, err %v", c.Resolution, c.ResolutionErr)
	}
	for _, w := range c.Resolution.Warnings {
		if strings.Contains(w, "deprecated") {
			t.Fatalf("a deprecation reached the resolution's warnings: %q", w)
		}
	}
	if p := c.Catalog.Projects["example-project"]; p.Location != LocationProfile ||
		p.Origin != filepath.Join(UserProfileDir(), "p.json") {
		t.Fatalf("project = %+v; want LocationProfile and the profile as its origin", p)
	}
}

// Every existing setup keeps working: with no project config anywhere, the
// catalog is BuildCatalog's.
func TestAPackFreeCatalogIsUnchanged(t *testing.T) {
	packEnv(t)
	putFile(t, filepath.Join(UserProfileDir(), "p.json"), projectsProfile(`,
  "projects": {"example-project": {"organisation": "example", "roots": ["/a"]}}`))
	putFile(t, filepath.Join(UserProfileDir(), "q.json"), `{"schema": "3.1", "name": "q",
  "projects": {"example-project": {"organisation": "example", "roots": ["/q"]}}}`)

	docs, _, err := Discover()
	if err != nil {
		t.Fatal(err)
	}
	want := BuildCatalog(docs)
	got := assembleHere(t, ResolveInput{}).Catalog
	if !reflect.DeepEqual(got.Projects, want.Projects) || !reflect.DeepEqual(got.Origins, want.Origins) ||
		!reflect.DeepEqual(got.Clashes, want.Clashes) {
		t.Fatalf("assembled catalog differs from BuildCatalog:\nprojects %+v\nwant     %+v\norigins  %q\nwant     %q\nclashes  %q\nwant     %q",
			got.Projects, want.Projects, got.Origins, want.Origins, got.Clashes, want.Clashes)
	}
}

func TestProjectPackOf(t *testing.T) {
	packEnv(t)
	for origin, want := range map[string]string{
		filepath.Join(PacksDir(), "a-pack", "projects", "x.json"):   "a-pack",
		filepath.Join(PacksDir(), "a-pack", "profiles", "x.json"):   "",
		filepath.Join(PacksDir(), ".old-a-1", "projects", "x.json"): "",
		filepath.Join(UserProjectDir(), "x.json"):                   "",
		"": "",
	} {
		if got := ProjectPackOf(origin); got != want {
			t.Errorf("ProjectPackOf(%q) = %q, want %q", origin, got, want)
		}
	}
}

func TestOtherProjectsLeavesOutOnlyThatPacksConfigs(t *testing.T) {
	packEnv(t)
	putFile(t, filepath.Join(UserProjectDir(), "u.json"), projectConfigBody("u", "/u"))
	a := installPack(t, "a-pack", nil)
	putFile(t, filepath.Join(a, "projects", "a.json"), projectConfigBody("a", "/a"))
	b := installPack(t, "b-pack", nil)
	putFile(t, filepath.Join(b, "projects", "b.json"), projectConfigBody("b", "/b"))
	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	names := func(pcs []*ProjectConfig) string {
		var out []string
		for _, p := range pcs {
			out = append(out, p.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(found.OtherProjects("a-pack")); got != "b,u" {
		t.Fatalf("OtherProjects(a-pack) = %s, want b,u", got)
	}
	if got := names(found.OtherProjects("")); got != "a,b,u" {
		t.Fatalf(`OtherProjects("") = %s, want a,b,u`, got)
	}
}
