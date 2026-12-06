package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// loadUserConfig writes body as the user's config.json and loads it.
func loadUserConfig(t *testing.T, body string) (*Config, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, path, body)
	c, err := Load(path)
	return c, path, err
}

// A profile's roots are its author's paths. The user's own file saying where
// this machine keeps the clone is what lets rule 4 fire here at all.
func TestUserRootsReplaceAProfilesRootsAndRule4FiresOnThem(t *testing.T) {
	base, here := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(here, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, path, err := loadUserConfig(t, `{"projects": {"apple": {"roots": ["`+here+`"]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	cat := rootedCatalog(t, base)
	cat.applyUserProjects(c.Projects, path)

	if got := cat.Projects["apple"].Roots; !reflect.DeepEqual(got, []string{here}) {
		t.Errorf("roots = %q, want only %q: a declared list replaces, never merges", got, here)
	}
	r, err := cat.Resolve(ResolveInput{Cwd: filepath.Join(here, "src"), SkipMarker: true})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if r.Project != "apple" || r.Reason != "roots match" {
		t.Errorf("got %q by %q, want apple by roots match", r.Project, r.Reason)
	}
	if _, ok := cat.projectForPath(filepath.Join(base, "apple"), ""); ok {
		t.Error("the profile's own root still matches after the user replaced it")
	}
	if o := cat.Origin("project", "apple"); !strings.HasSuffix(o, " (roots: "+path+")") {
		t.Errorf("origin = %q, want it to name %s as where the roots came from", o, path)
	}
	if o := cat.Origin("project", "banana"); strings.Contains(o, "roots:") {
		t.Errorf("an untouched project's origin changed: %q", o)
	}
}

func TestEmptyUserRootsClearAndAbsentRootsKeepTheProfiles(t *testing.T) {
	base := t.TempDir()
	c, path, err := loadUserConfig(t, `{"projects": {"apple": {"roots": []}, "banana": {}}}`)
	if err != nil {
		t.Fatal(err)
	}
	cat := rootedCatalog(t, base)
	cat.applyUserProjects(c.Projects, path)

	if got := cat.Projects["apple"].Roots; len(got) != 0 {
		t.Errorf("apple roots = %q, want none: [] says this machine has no clone", got)
	}
	if got, want := cat.Projects["banana"].Roots, []string{filepath.Join(base, "banana")}; !reflect.DeepEqual(got, want) {
		t.Errorf("banana roots = %q, want the profile's %q: no roots key changes nothing", got, want)
	}
	if o := cat.Origin("project", "banana"); strings.Contains(o, "roots:") {
		t.Errorf("banana's origin claims roots from the user file: %q", o)
	}
	if len(cat.Clashes) != 0 {
		t.Errorf("unexpected clashes: %q", cat.Clashes)
	}
}

func TestUserRootsForAnUndeclaredProjectAreReported(t *testing.T) {
	c, path, err := loadUserConfig(t, `{"projects": {"aple": {"roots": ["/x"]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	cat := rootedCatalog(t, t.TempDir())
	cat.applyUserProjects(c.Projects, path)

	if _, ok := cat.Projects["aple"]; ok {
		t.Error("a user roots entry manufactured a project no profile declares")
	}
	want := `project "aple": roots set in ` + path + `, but no profile or project config declares it`
	if len(cat.Clashes) != 1 || cat.Clashes[0] != want {
		t.Errorf("clashes = %q, want [%q]", cat.Clashes, want)
	}
}

// Anything but roots and settings is set aside and reported under the entry's
// name. A project's organisation is shared knowledge, and a private second
// definition of it would be a project nobody else's antler agrees with.
// It is a warning rather than a decode error so that every other command,
// `antler context --list` included, still runs.
func TestAUserProjectsEntryReportsEveryKeyButRootsSettingsAndTuiByName(t *testing.T) {
	here := t.TempDir()
	c, path, err := loadUserConfig(t, `{"projects": {
		"apple":  {"roots": ["`+here+`"], "settings": {}, "organisation": "beta"},
		"banana": {"rots": []}}}`)
	if err != nil {
		t.Fatalf("an entry with an unknown key stopped the config loading: %v", err)
	}
	cat := rootedCatalog(t, t.TempDir())
	cat.applyUserProjects(c.Projects, path)

	want := []string{
		`projects.apple in ` + path + `: ignored "organisation"; an entry there takes only "roots", "settings" and "tui", and a project's organisation belongs in a profile or project config`,
		`projects.banana in ` + path + `: ignored "rots"; an entry there takes only "roots", "settings" and "tui", and a project's organisation belongs in a profile or project config`,
	}
	if !reflect.DeepEqual(cat.Clashes, want) {
		t.Errorf("clashes =\n  %q\nwant\n  %q", cat.Clashes, want)
	}
	if got := cat.Projects["apple"]; !reflect.DeepEqual(got.Roots, []string{here}) || got.Organisation != "alpha" {
		t.Errorf("apple = %+v: its roots should apply and its organisation stay the profile's", got)
	}
}

// The wiring, end to end: Assemble is what every command calls, so a user
// roots entry has to reach rule 4 through it, not only through a catalog a
// test built by hand.
func TestAssembleAppliesTheUserConfigsRoots(t *testing.T) {
	profiles, here := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(profiles, "test.json"),
		strings.ReplaceAll(twoOrgs, "ROOT", "/nowhere"))
	cfg := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, cfg, `{"projects": {"apple": {"roots": ["`+here+`"]}}}`)
	t.Setenv("ANTLER_CONFIG", cfg)
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROJECT", "")

	c, err := Assemble(ResolveInput{Cwd: here, SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr != nil {
		t.Fatalf("resolution: %v", c.ResolutionErr)
	}
	if c.Resolution.Project != "apple" || c.Resolution.Reason != "roots match" {
		t.Errorf("got %q by %q, want apple by roots match", c.Resolution.Project, c.Resolution.Reason)
	}
}

// Settings on a name nothing declares are reported the way roots are: a typo
// in the project name would otherwise leave the override dead with no word.
func TestUserProjectSettingsOnAnUnknownProjectAreReported(t *testing.T) {
	c, path, err := loadUserConfig(t, `{"projects": {
		"aple":  {"settings": {"jira": {"project": "X"}}},
		"bnana": {"roots": ["/x"], "settings": {"jira": {"project": "Y"}}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	cat := rootedCatalog(t, t.TempDir())
	cat.applyUserProjects(c.Projects, path)

	want := []string{
		`project "aple": settings set in ` + path + `, but no profile or project config declares it`,
		`project "bnana": roots and settings set in ` + path + `, but no profile or project config declares it`,
	}
	if !reflect.DeepEqual(cat.Clashes, want) {
		t.Errorf("clashes =\n  %q\nwant\n  %q", cat.Clashes, want)
	}
	if _, ok := cat.Projects["aple"]; ok {
		t.Error("a user settings entry manufactured a project nothing declares")
	}
}

// Final review M3: the orphan line names the keys the entry holds. An entry
// holding only tui used to be reported as "roots set", naming a key the
// person never wrote, on the line that exists to catch a typo in the name.
func TestAnOrphanedEntryNamesTheKeysItHolds(t *testing.T) {
	c, path, err := loadUserConfig(t, `{"projects": {
		"aple":   {"tui": {"refetchMinutes": 10}},
		"bnana":  {"roots": ["/x"], "settings": {"jira": {"project": "Y"}}, "tui": {"refetchMinutes": 10}},
		"cherri": {"tui": {"sectons": []}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	cat := rootedCatalog(t, t.TempDir())
	cat.applyUserProjects(c.Projects, path)
	var orphans []string
	for _, l := range cat.Clashes {
		if strings.HasPrefix(l, "project ") {
			orphans = append(orphans, l)
		}
	}
	want := []string{
		`project "aple": tui set in ` + path + `, but no profile or project config declares it`,
		`project "bnana": roots, settings and tui set in ` + path + `, but no profile or project config declares it`,
		`project "cherri": tui set in ` + path + `, but no profile or project config declares it`,
	}
	if !reflect.DeepEqual(orphans, want) {
		t.Errorf("orphan lines =\n  %q\nwant\n  %q", orphans, want)
	}
}

// tui on a projects entry is that project's board, the first of antler tui's
// four layers, beside roots and settings rather than set aside.
func TestUserProjectTuiIsReadAsThatProjectsBoard(t *testing.T) {
	c, _, err := loadUserConfig(t, `{"projects": {"apple": {"tui": {"sections": [], "refetchMinutes": 0}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.IgnoredProjectKeys(); len(got) != 0 {
		t.Errorf("ignored = %q", got)
	}
	tb := c.Projects["apple"].TUI
	if tb == nil || tb.Sections == nil || tb.RefetchMinutes == nil || *tb.RefetchMinutes != 0 {
		t.Fatalf("TUI = %+v", tb)
	}
}

// A settings that is not sections of objects would be dropped without a word
// by the merge. It is set aside and reported, naming the entry (final review,
// finding 3), rather than failing Parse: a decode error stops every command,
// `antler config unset` -- the fix -- included.
func TestUserProjectSettingsThatAreNotSectionsAreIgnoredWithAWarning(t *testing.T) {
	for body, want := range map[string]string{
		`{"projects": {"apple": {"settings": []}}}`:                  `projects.apple.settings is not an object`,
		`{"projects": {"apple": {"settings": {"jira": "ACME"}}}}`:    `projects.apple.settings.jira is not an object`,
		`{"projects": {"apple": {"settings": "jira.project=ACME"}}}`: `projects.apple.settings is not an object`,
	} {
		c, path, err := loadUserConfig(t, body)
		if err != nil {
			t.Fatalf("%s: refused at load: %v", body, err)
		}
		if got := c.IgnoredProjectKeys(); !reflect.DeepEqual(got, []string{"projects.apple.settings"}) {
			t.Errorf("%s: ignored = %q", body, got)
		}
		if c.Projects["apple"].Settings != nil {
			t.Errorf("%s: the malformed settings were kept", body)
		}
		cat := rootedCatalog(t, t.TempDir())
		cat.applyUserProjects(c.Projects, path)
		if len(clashesNaming(cat.Clashes, "projects.apple.settings in "+path+" is ignored, because "+want)) != 1 {
			t.Errorf("%s: clashes = %q", body, cat.Clashes)
		}
	}
	if _, _, err := loadUserConfig(t, `{"projects": {"apple": {"settings": null}}}`); err != nil {
		t.Errorf("settings null refused: %v", err)
	}
}

// settings.tui would fold into nothing -- tui never enters the effective
// view -- so it is reported beside the entry's other ignored keys, and the
// rest of the settings still apply.
func TestUserProjectSettingsTuiIsIgnoredWithAWarning(t *testing.T) {
	c, path, err := loadUserConfig(t, `{"projects": {"apple": {"settings": {"jira": {"project": "A"}, "tui": {"sections": []}}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.IgnoredProjectKeys(); !reflect.DeepEqual(got, []string{"projects.apple.settings.tui"}) {
		t.Errorf("ignored = %q", got)
	}
	if c.Projects["apple"].Settings == nil {
		t.Error("the jira section went with the tui one")
	}
	cat := rootedCatalog(t, t.TempDir())
	cat.applyUserProjects(c.Projects, path)
	if len(clashesNaming(cat.Clashes, "projects.apple.settings.tui in "+path+" is ignored, because", "projects.apple.tui, beside settings")) != 1 {
		t.Errorf("clashes = %q", cat.Clashes)
	}
}

// End to end through Assemble, with the project defined by a central project
// config rather than a profile: the override reads by project name, whichever
// file defined it.
func TestAssembleAppliesTheUserConfigsProjectSettings(t *testing.T) {
	profiles, xdg := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(profiles, "test.json"),
		strings.ReplaceAll(twoOrgs, "ROOT", "/nowhere"))
	projDir := filepath.Join(xdg, "antler", "projects")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(projDir, "cherry.json"), `{
	  "schema": "3.1", "name": "cherry",
	  "organisations": {"primary": "alpha"},
	  "settings": {"jira": {"project": "CENTRAL", "board": "1"}}
	}`)
	cfg := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, cfg, `{"projects": {"cherry": {"settings": {"jira": {"project": "MINE"}}}}}`)
	t.Setenv("ANTLER_CONFIG", cfg)
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("ANTLER_PROJECT", "cherry")

	c, err := Assemble(ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr != nil {
		t.Fatalf("resolution: %v", c.ResolutionErr)
	}
	if got := c.Eff.String("jira", "project"); got != "MINE" {
		t.Errorf("jira.project = %q, want MINE: the person's override beats the project's file", got)
	}
	if got := c.Eff.String("jira", "board"); got != "1" {
		t.Errorf("jira.board = %q, want the project file's 1: only declared keys are overridden", got)
	}
}

// Follow-up 7: "tui": null states nothing, as "settings": null does, so an
// orphaned entry is not reported as having set a board.
func TestANullBoardIsNotNamedInTheOrphanLine(t *testing.T) {
	c, path, err := loadUserConfig(t, `{"projects": {
		"dates": {"roots": ["/x"], "tui": null},
		"elder": {"tui": null}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if c.Projects["dates"].TUI != nil {
		t.Errorf("a null tui was read as a board: %+v", c.Projects["dates"].TUI)
	}
	cat := rootedCatalog(t, t.TempDir())
	cat.applyUserProjects(c.Projects, path)
	var orphans []string
	for _, l := range cat.Clashes {
		if strings.HasPrefix(l, "project ") {
			orphans = append(orphans, l)
		}
	}
	want := []string{
		`project "dates": roots set in ` + path + `, but no profile or project config declares it`,
		`project "elder": an entry set in ` + path + `, but no profile or project config declares it`,
	}
	if !reflect.DeepEqual(orphans, want) {
		t.Errorf("orphan lines =\n  %q\nwant\n  %q", orphans, want)
	}
}
