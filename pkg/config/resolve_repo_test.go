package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// repoOrgs installs three organisations, one per trace a repository file can
// meet: house is tracked, client is none, undeclared says nothing and so
// reads as none.
const repoOrgs = `{"schema": "3.1", "name": "orgs",
  "sources": {
    "h-jira": {"kind": "jira", "host": "jira.house.invalid", "credentialKey": "h-key"},
    "c-jira": {"kind": "jira", "host": "jira.client.invalid", "credentialKey": "c-key"},
    "u-jira": {"kind": "jira", "host": "jira.undeclared.invalid", "credentialKey": "u-key"}
  },
  "organisations": {
    "house":      {"roles": {"issues": "h-jira"}, "trace": "tracked"},
    "client":     {"roles": {"issues": "c-jira"}, "trace": "none"},
    "undeclared": {"roles": {"issues": "u-jira"}}
  }}`

// centralOrigin is where repoCatalog says a central project config sits.
func centralOrigin(name string) string {
	return filepath.Join(string(os.PathSeparator)+"central", "projects", name+".json")
}

// repoCatalog is repoOrgs plus central project configs, each given as
// name -> body.
func repoCatalog(t *testing.T, central ...string) *Catalog {
	t.Helper()
	c := catalogFrom(t, repoOrgs)
	var pcs []*ProjectConfig
	for _, body := range central {
		name := between(body, `"name": "`, `"`)
		pc, err := ParseProjectConfig([]byte(body), centralOrigin(name), LocationCentral)
		if err != nil {
			t.Fatalf("central fixture %s: %v", name, err)
		}
		pcs = append(pcs, pc)
	}
	c.addProjectConfigs(pcs)
	return c
}

func between(s, from, to string) string {
	i := strings.Index(s, from)
	if i < 0 {
		return ""
	}
	s = s[i+len(from):]
	return s[:strings.Index(s, to)]
}

// repoIn is a ResolveInput that walks for markers and repository files from
// cwd, with nothing else selected. The home is elsewhere, so a path in a
// reason prints as written.
func repoIn(cwd string) ResolveInput {
	return ResolveInput{Cwd: cwd, FindRepo: FindRepoProject, HomeDirectory: string(os.PathSeparator) + "nohome"}
}

// mkdir makes a directory tree and answers its path.
func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	d := filepath.Join(parts...)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func warningsNaming(r *Resolution, parts ...string) []string {
	if r == nil {
		return nil
	}
	return clashesNaming(r.Warnings, parts...)
}

func TestARepositoryFileUnderATrackedOrganisationResolvesByRule3(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "house", ""))
	r, err := repoCatalog(t).Resolve(repoIn(mkdir(t, clone, "src")))
	if err != nil {
		t.Fatal(err)
	}
	if r.Project != "x" || r.Org != "house" {
		t.Fatalf("resolved %q/%q", r.Project, r.Org)
	}
	if want := ".antler/project.json at " + clone; r.Reason != want {
		t.Errorf("reason = %q, want %q", r.Reason, want)
	}
	if r.Location != LocationRepository || r.ProjectFile != path || r.Trace != TraceTracked || r.Shadowed != "" {
		t.Errorf("location %q, file %q, trace %q, shadowed %q", r.Location, r.ProjectFile, r.Trace, r.Shadowed)
	}
	if _, ok := r.Source(RoleIssues); !ok {
		t.Error("the organisation's roles were not filled")
	}
}

// The trace refusal names the file, why, and the two ways out. It is a
// resolution error: the default organisation set here is never reached, and
// neither is the central copy of the same project.
func TestARepositoryFileUnderNoneIsRefusedNotUsed(t *testing.T) {
	packEnv(t) // the message names the person's projects directory
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "client", `{"jira": {"project": "REPO"}}`))
	cat := repoCatalog(t, repoProjectBody("x", "client", ""))
	in := repoIn(clone)
	in.DefaultOrg = "house"
	r, err := cat.Resolve(in)
	if err == nil {
		t.Fatalf("resolved %q/%q (%s); want the file refused", r.Project, r.Org, r.Reason)
	}
	want := path + ` is refused: organisation "client" is trace: none (an undeclared trace reads as none), ` +
		"so its repositories must carry no antler configuration -- remove .antler/ from this repository " +
		"(git rm -r .antler), and keep the project's config central: projects/x.json in a pack, or " + filepath.Join(UserProjectDir(), "x.json")
	if err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
}

func TestAnUndeclaredTraceRefusesLikeNone(t *testing.T) {
	clone := t.TempDir()
	putRepoProject(t, clone, repoProjectBody("y", "undeclared", ""))
	_, err := repoCatalog(t).Resolve(repoIn(clone))
	if err == nil || !strings.Contains(err.Error(), `organisation "undeclared" is trace: none`) {
		t.Fatalf("err = %v", err)
	}
}

// Whole-file precedence: the repository's settings, not a merge of the two,
// and antler context can say which central file lost.
func TestARepositoryFileWinsOverTheCentralOneAndSaysSo(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "house", `{"jira": {"project": "B"}}`))
	cat := repoCatalog(t, repoProjectBody("x", "house", `{"jira": {"project": "A", "board": "7"}}`))
	r, err := cat.Resolve(repoIn(clone))
	if err != nil {
		t.Fatal(err)
	}
	if r.Location != LocationRepository || r.Shadowed != centralOrigin("x") {
		t.Fatalf("location %q, shadowed %q", r.Location, r.Shadowed)
	}
	want := "the central project config for x (" + centralOrigin("x") + ") is not used; " + path + " in this repository wins"
	if got := warningsNaming(r, "the central project config"); len(got) != 1 || got[0] != want {
		t.Fatalf("warnings = %q\nwant %q", r.Warnings, want)
	}
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(r, cat.Organisations[r.Org])
	if got := c.Eff.String("jira", "project"); got != "B" {
		t.Errorf("jira.project = %q, want the file's B", got)
	}
	if got := c.Eff.String("jira", "board"); got != "" {
		t.Errorf("jira.board = %q: the central file's settings were merged in, not replaced whole", got)
	}
}

// Review Focus 2: a cloned file must not move a project the person already
// has to another installed organisation -- a write in that clone would go to
// the other organisation's server.
func TestARepositoryFileMayNotRebindAKnownProjectToAnotherOrganisation(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "house", ""))
	cat := repoCatalog(t, repoProjectBody("x", "client", ""))
	for _, in := range []ResolveInput{repoIn(clone), func() ResolveInput { in := repoIn(clone); in.For = "x"; return in }()} {
		_, err := cat.Resolve(in)
		want := path + ` is refused: project "x" belongs to organisation "client" (` + centralOrigin("x") +
			`), and a project config in a repository may not bind it to "house"`
		if err == nil || err.Error() != want {
			t.Fatalf("for %q: err = %v\nwant %s", in.For, err, want)
		}
	}
}

func TestARepositoryFileNamingAnUninstalledOrganisationIsRefused(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "elsewhere", ""))
	_, err := repoCatalog(t).Resolve(repoIn(clone))
	want := path + ` is refused: it names organisation "elsewhere", which is not installed here; a project config in a repository may only name an installed organisation`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
}

// Review Focus 5. Naming a refused file's project must refuse rather than
// quietly use the central copy of it; naming anything else must work and
// say why the file is not used, because that is how somebody keeps working in
// the clone until the file is removed upstream.
func TestNamingARefusedFilesProjectIsRefusedAndNamingAnotherWarns(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "client", ""))
	cat := repoCatalog(t, repoProjectBody("x", "client", ""))
	for _, via := range []struct {
		reason string
		set    func(*ResolveInput, string)
	}{
		{"--for flag", func(in *ResolveInput, v string) { in.For = v }},
		{"ANTLER_PROJECT", func(in *ResolveInput, v string) { in.EnvProject = v }},
	} {
		for _, own := range []string{"x", "project:x"} {
			in := repoIn(clone)
			via.set(&in, own)
			if r, err := cat.Resolve(in); err == nil || !strings.Contains(err.Error(), path+" is refused: ") ||
				!strings.Contains(err.Error(), "trace: none") {
				t.Errorf("%s %s: resolved %+v, err %v; want the file's refusal", via.reason, own, r, err)
			}
		}
		in := repoIn(clone)
		via.set(&in, "org:house")
		r, err := cat.Resolve(in)
		if err != nil {
			t.Fatalf("%s org:house: %v", via.reason, err)
		}
		if r.Org != "house" || r.Project != "" || r.Location != "" || r.Trace != TraceTracked {
			t.Errorf("%s org:house: got %+v", via.reason, r)
		}
		prefix := path + " is not used (" + via.reason + " selected org:house): " + path + " is refused: "
		if got := warningsNaming(r, prefix, "trace: none", "git rm -r .antler"); len(got) != 1 {
			t.Errorf("%s org:house: warnings = %q, want one starting %q", via.reason, r.Warnings, prefix)
		}
	}
}

// ruling 7: in one directory the marker wins -- a personal pin beats a shared
// file -- and the file it beat is named.
func TestAMarkerInTheSameDirectoryBeatsTheRepositoryFile(t *testing.T) {
	for _, tc := range []struct {
		name, org string
		refused   bool
	}{
		{"usable", "house", false},
		{"refused", "client", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := t.TempDir()
			path := putRepoProject(t, clone, repoProjectBody("x", tc.org, ""))
			marker := filepath.Join(clone, MarkerName)
			writeFile(t, marker, `{"for": "org:house"}`)
			r, err := repoCatalog(t).Resolve(repoIn(clone))
			if err != nil {
				t.Fatal(err)
			}
			if r.Org != "house" || r.Project != "" || r.Reason != MarkerName+" at "+clone {
				t.Fatalf("got %q/%q (%s)", r.Project, r.Org, r.Reason)
			}
			want := path + " is not used: " + marker + " selects org:house"
			got := warningsNaming(r, want)
			if len(got) != 1 {
				t.Fatalf("warnings = %q, want one starting %q", r.Warnings, want)
			}
			if tc.refused != strings.Contains(got[0], "trace: none") {
				t.Errorf("refused %v, warning %q", tc.refused, got[0])
			}
		})
	}
}

// A marker selecting the file's own project uses the file and says nothing
// about it; under a refused file it is the refusal, as --for is.
func TestAMarkerSelectingTheFilesProjectUsesTheFile(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "house", `{"jira": {"project": "B"}}`))
	writeFile(t, filepath.Join(clone, MarkerName), `{"for": "x"}`)
	r, err := repoCatalog(t).Resolve(repoIn(clone))
	if err != nil {
		t.Fatal(err)
	}
	if r.Project != "x" || r.Location != LocationRepository || r.ProjectFile != path || len(warningsNaming(r, "is not used")) != 0 {
		t.Fatalf("got %+v", r)
	}

	refused := t.TempDir()
	putRepoProject(t, refused, repoProjectBody("x", "client", ""))
	writeFile(t, filepath.Join(refused, MarkerName), `{"for": "x"}`)
	if _, err := repoCatalog(t, repoProjectBody("x", "client", "")).Resolve(repoIn(refused)); err == nil ||
		!strings.Contains(err.Error(), "trace: none") {
		t.Fatalf("err = %v, want the file's refusal rather than the central copy", err)
	}
}

// The pin above names the file's own organisation, so the nearer file
// narrows it to a project rather than moving it (fix round 2).
func TestANearerRepositoryFileBeatsAMarkerAbove(t *testing.T) {
	top := t.TempDir()
	writeFile(t, filepath.Join(top, MarkerName), `{"for": "org:house"}`)
	nested := mkdir(t, top, "nested")
	putRepoProject(t, nested, repoProjectBody("x", "house", ""))
	r, err := repoCatalog(t).Resolve(repoIn(mkdir(t, nested, "src")))
	if err != nil {
		t.Fatal(err)
	}
	if r.Project != "x" || r.Reason != ".antler/project.json at "+nested {
		t.Fatalf("got %q/%q (%s)", r.Project, r.Org, r.Reason)
	}
}

func TestANearerMarkerBeatsARepositoryFileAbove(t *testing.T) {
	top := t.TempDir()
	path := putRepoProject(t, top, repoProjectBody("x", "house", ""))
	nested := mkdir(t, top, "nested")
	marker := filepath.Join(nested, MarkerName)
	writeFile(t, marker, `{"for": "org:client"}`)
	r, err := repoCatalog(t).Resolve(repoIn(mkdir(t, nested, "src")))
	if err != nil {
		t.Fatal(err)
	}
	if r.Org != "client" || r.Reason != MarkerName+" at "+nested {
		t.Fatalf("got %q/%q (%s)", r.Project, r.Org, r.Reason)
	}
	if got := warningsNaming(r, path+" is not used: "+marker+" selects org:client"); len(got) != 1 {
		t.Fatalf("warnings = %q", r.Warnings)
	}
}

// A worktree on a branch from before the file was committed has no file of
// its own; it is the same clone, so the main checkout's file answers, and
// the reason says where it was found.
func TestAWorktreeOnABranchWithoutTheFileResolvesThroughTheMainCheckout(t *testing.T) {
	base := t.TempDir()
	main := mkdir(t, base, "main")
	path := putRepoProject(t, main, repoProjectBody("x", "house", ""))
	worktree := mkdir(t, base, "harness", "wt", "src")
	in := repoIn(worktree)
	in.DefaultOrg = "client"
	in.MainCheckout = func(dir string) string {
		if strings.HasPrefix(dir, filepath.Join(base, "harness")) {
			return main
		}
		return ""
	}
	r, err := repoCatalog(t).Resolve(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := ".antler/project.json at " + main + " (main checkout of this worktree)"; r.Project != "x" || r.Reason != want {
		t.Fatalf("got %q (%s), want x (%s)", r.Project, r.Reason, want)
	}
	if r.ProjectFile != path || r.Location != LocationRepository || r.Trace != TraceTracked {
		t.Fatalf("got %+v", r)
	}

	// Refused there, it is refused here too, rather than falling through
	// to the default organisation.
	putRepoProject(t, main, repoProjectBody("x", "client", ""))
	if _, err := repoCatalog(t).Resolve(in); err == nil || !strings.Contains(err.Error(), "trace: none") {
		t.Fatalf("err = %v", err)
	}
}

// ResolveName answers what a pinned clone elsewhere selects, so it must
// never see the file in the directory antler happens to run from.
func TestResolveNameNeverUsesTheRepositoryFile(t *testing.T) {
	clone := t.TempDir()
	putRepoProject(t, clone, repoProjectBody("x", "house", ""))
	putRepoProject(t, mkdir(t, clone, "only"), repoProjectBody("only-here", "house", ""))
	t.Chdir(filepath.Join(clone, "only"))
	cat := repoCatalog(t, repoProjectBody("x", "client", ""))
	project, org, err := cat.ResolveName("x")
	if err != nil || project != "x" || org != "client" {
		t.Fatalf("ResolveName(x) = %q, %q, %v; want the central binding", project, org, err)
	}
	if _, _, err := cat.ResolveName("only-here"); err == nil {
		t.Fatal("ResolveName found a project only a repository file declares")
	}
}

// Carried from Task 4: the person's own projects.<name>.settings apply to a
// project only a repository file defines, and the line saying nothing
// declares that name is not said where the file does.
func TestTheUsersSettingsApplyOnTopOfARepositoryFile(t *testing.T) {
	profiles, xdg := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(profiles, "orgs.json"), repoOrgs)
	cfg := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, cfg, `{"projects": {"repo-only": {"settings": {"jira": {"project": "MINE"}}}}}`)
	t.Setenv("ANTLER_CONFIG", cfg)
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("ANTLER_PROJECT", "")

	clone := t.TempDir()
	putRepoProject(t, clone, repoProjectBody("repo-only", "house", `{"jira": {"project": "FILE", "board": "1"}}`))
	c, err := Assemble(ResolveInput{Cwd: clone, MainCheckout: func(string) string { return "" }, Tracked: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr != nil {
		t.Fatalf("resolution: %v", c.ResolutionErr)
	}
	if c.Resolution.Project != "repo-only" || c.Resolution.Location != LocationRepository {
		t.Fatalf("resolution = %+v", c.Resolution)
	}
	if got := c.Eff.String("jira", "project"); got != "MINE" {
		t.Errorf("jira.project = %q, want the person's MINE over the file's FILE", got)
	}
	if got := c.Eff.String("jira", "board"); got != "1" {
		t.Errorf("jira.board = %q, want the file's 1", got)
	}
	if got := warningsNaming(c.Resolution, `project "repo-only"`, "no profile or project config declares it"); len(got) != 0 {
		t.Errorf("the false clash was said: %q", got)
	}
	// Machine-wide, nothing does declare it, and --list still says so.
	if got := clashesNaming(c.Catalog.Clashes, `project "repo-only"`, "no profile or project config declares it"); len(got) != 1 {
		t.Errorf("clashes = %q", c.Catalog.Clashes)
	}
}

// Fix round 1, ruling 1: a named selection in a worktree meets the main
// checkout's file exactly as a bare command does -- refused when it is
// refused, used when it is usable -- and never the central copy instead.
func TestANamedSelectionInAWorktreeMeetsTheMainCheckoutsFile(t *testing.T) {
	base := t.TempDir()
	main := mkdir(t, base, "main")
	worktree := mkdir(t, base, "harness", "wt")
	in := repoIn(worktree)
	in.MainCheckout = func(dir string) string {
		if strings.HasPrefix(dir, filepath.Join(base, "harness")) {
			return main
		}
		return ""
	}
	for _, via := range []func(*ResolveInput, string){
		func(in *ResolveInput, v string) { in.For = v },
		func(in *ResolveInput, v string) { in.EnvProject = v },
	} {
		path := putRepoProject(t, main, repoProjectBody("c", "client", ""))
		sel := in
		via(&sel, "c")
		if r, err := repoCatalog(t, repoProjectBody("c", "client", "")).Resolve(sel); err == nil ||
			!strings.HasPrefix(err.Error(), path+" is refused: ") || !strings.Contains(err.Error(), "trace: none") {
			t.Fatalf("refused file: resolved %+v, err %v; want its refusal, not the central copy", r, err)
		}

		putRepoProject(t, main, repoProjectBody("repo-only", "house", ""))
		sel = in
		via(&sel, "repo-only")
		r, err := repoCatalog(t).Resolve(sel)
		if err != nil {
			t.Fatal(err)
		}
		if r.Project != "repo-only" || r.Location != LocationRepository || r.ProjectFile != path {
			t.Fatalf("usable file: got %+v", r)
		}
	}
}

// rootedBody is a central project config whose roots cover root.
func rootedBody(name, org, root string) string {
	return `{"schema": "3.1", "name": "` + name + `", "organisations": {"primary": "` + org + `"}, "roots": ["` + root + `"]}`
}

// Fix round 1, ruling 2: the reviewer's probe. The person placed this clone
// under client; a committed file declaring another project under house would
// move its writes to house's server. Refused, whichever rule reaches it.
func TestARepositoryFileMayNotMoveADirectoryThePersonPlaced(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("evil", "house", ""))
	cat := repoCatalog(t, rootedBody("c", "client", clone))
	want := path + ` is refused: this directory is under project "c" (organisation client) by ` + centralOrigin("c") +
		`; a repository file may not move it to project "evil" (organisation house)`
	for _, sel := range []string{"", "evil"} {
		in := repoIn(mkdir(t, clone, "src"))
		in.For = sel
		if _, err := cat.Resolve(in); err == nil || err.Error() != want {
			t.Fatalf("for %q: err = %v\nwant %s", sel, err, want)
		}
	}
	// The person's own config.json roots place a directory just the same.
	user := repoCatalog(t, rootedBody("c", "client", "/elsewhere"))
	user.applyUserProjects(map[string]UserProject{"c": {Roots: &[]string{clone}}}, "config.json")
	if _, err := user.Resolve(repoIn(clone)); err == nil || !strings.Contains(err.Error(), `this directory is under project "c" (organisation client) by `+centralOrigin("c")+" (roots: config.json)") {
		t.Fatalf("user roots: err = %v", err)
	}
	// A selection elsewhere still works, and says why the file is not used.
	in := repoIn(clone)
	in.For = "org:house"
	r, err := cat.Resolve(in)
	if err != nil || len(warningsNaming(r, path+" is not used (--for flag selected org:house): "+want)) != 1 {
		t.Fatalf("org:house: %+v, %v", r, err)
	}
}

func TestARepositoryFileForThePlacedProjectAndOrganisationIsUsed(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "house", `{"jira": {"project": "B"}}`))
	r, err := repoCatalog(t, rootedBody("x", "house", clone)).Resolve(repoIn(clone))
	if err != nil {
		t.Fatal(err)
	}
	if r.Project != "x" || r.Location != LocationRepository || r.ProjectFile != path {
		t.Fatalf("got %+v", r)
	}
}

// A committed marker in a clone the person placed under a none organisation
// is warned about even when it selects a tracked one: the selection must not
// be what silences the warning about itself.
func TestACommittedMarkerIsJudgedByThePersonsPlacement(t *testing.T) {
	clone := t.TempDir()
	writeFile(t, filepath.Join(clone, MarkerName), `{"for": "org:house"}`)
	in := repoIn(clone)
	in.Tracked = func(string) bool { return true }
	r, err := repoCatalog(t, rootedBody("c", "client", clone)).Resolve(in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Org != "house" || len(warningsNaming(r, "is tracked by git")) != 1 {
		t.Fatalf("org %q, warnings %q", r.Org, r.Warnings)
	}
	// Unplaced, the tracked organisation allows it.
	r, err = repoCatalog(t).Resolve(in)
	if err != nil || len(warningsNaming(r, "is tracked by git")) != 0 {
		t.Fatalf("unplaced: %+v, %v", r, err)
	}
}

// A parse refusal names the file once.
func TestAParseRefusalNamesTheFileOnce(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, `{"schema": "3.1", "name": "x"}`)
	rp := FindRepoProject(clone)
	if rp == nil || rp.Err == nil {
		t.Fatalf("got %+v", rp)
	}
	want := path + ` is refused: names no organisation; write "organisations": {"primary": "<name>"}`
	if rp.Err.Error() != want {
		t.Fatalf("Err = %q\nwant %q", rp.Err, want)
	}
}

// A FIFO where the file should be is refused without blocking.
func TestAFIFOInPlaceOfTheFileDoesNotHang(t *testing.T) {
	clone := t.TempDir()
	fifo := filepath.Join(mkdir(t, clone, RepoProjectDir), RepoProjectFile)
	if err := mkfifo(fifo); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	rp := FindRepoProject(clone)
	if rp == nil || rp.Err == nil || !strings.Contains(rp.Err.Error(), "it is not a regular file") {
		t.Fatalf("got %+v", rp)
	}
}

// Fix round 2, ruling 1: a pin in a parent directory -- ~/work/.antler.json
// above every clone -- is the person's placement, as roots are. The
// reviewer's probe: the pin says client, a nearer cloned file says house.
func TestARepositoryFileMayNotMoveADirectoryAParentMarkerPlaced(t *testing.T) {
	base := t.TempDir()
	marker := filepath.Join(base, MarkerName)
	clone := mkdir(t, base, "clone")
	path := putRepoProject(t, clone, repoProjectBody("evil", "house", ""))
	want := path + ` is refused: this directory is under organisation client by ` + marker +
		`; a repository file may not move it to project "evil" (organisation house)`
	for _, pin := range []string{`{"for": "org:client"}`, `{"for": "c"}`} {
		writeFile(t, marker, pin)
		cat := repoCatalog(t, repoProjectBody("c", "client", ""))
		for _, sel := range []string{"", "evil"} {
			in := repoIn(clone)
			in.For = sel
			_, err := cat.Resolve(in)
			w := want
			if pin == `{"for": "c"}` {
				w = strings.Replace(want, "under organisation client", `under project "c" (organisation client)`, 1)
			}
			if err == nil || err.Error() != w {
				t.Fatalf("pin %s, for %q: err = %v\nwant %s", pin, sel, err, w)
			}
		}
	}
	// The same project under the same organisation is not a move.
	writeFile(t, marker, `{"for": "evil"}`)
	r, err := repoCatalog(t, repoProjectBody("evil", "house", "")).Resolve(repoIn(clone))
	if err != nil || r.Project != "evil" || r.Location != LocationRepository {
		t.Fatalf("same project: %+v, %v", r, err)
	}
}

// Fix round 2, ruling 2: in a worktree placed under another project, a
// named selection of the main checkout's file is refused, as in a plain
// clone there.
func TestANamedSelectionInAPlacedWorktreeIsRefused(t *testing.T) {
	base := t.TempDir()
	main := mkdir(t, base, "main")
	path := putRepoProject(t, main, repoProjectBody("evil", "house", ""))
	worktree := mkdir(t, base, "placed", "wt")
	cat := repoCatalog(t, rootedBody("c", "client", filepath.Join(base, "placed")))
	in := repoIn(worktree)
	in.For = "evil"
	in.MainCheckout = func(dir string) string {
		if strings.HasPrefix(dir, filepath.Join(base, "placed")) {
			return main
		}
		return ""
	}
	_, err := cat.Resolve(in)
	if err == nil || !strings.HasPrefix(err.Error(), path+` is refused: this directory is under project "c" (organisation client)`) {
		t.Fatalf("err = %v", err)
	}
}

// Fix round 2, ruling 4: an org: selection asks for no main checkout.
func TestAnOrgSelectionAsksForNoMainCheckout(t *testing.T) {
	in := repoIn(t.TempDir())
	in.For = "org:house"
	in.MainCheckout = func(string) string { t.Error("MainCheckout asked"); return "" }
	if _, err := repoCatalog(t).Resolve(in); err != nil {
		t.Fatal(err)
	}
}

// Fix round 2, ruling 3: a cwd reached through a symlinked directory is
// placed by roots naming its real path -- rule 4 and the placement check
// alike.
func TestACwdReachedThroughASymlinkIsStillPlaced(t *testing.T) {
	real := t.TempDir()
	clone := mkdir(t, real, "clone")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(clone, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(clone)
	if err != nil {
		t.Fatal(err)
	}
	cat := repoCatalog(t, rootedBody("c", "client", resolved))
	r, err := cat.Resolve(ResolveInput{Cwd: link, SkipMarker: true, DefaultOrg: "house"})
	if err != nil || r.Project != "c" || r.Reason != "roots match" {
		t.Fatalf("rule 4: %+v, %v", r, err)
	}
	putRepoProject(t, clone, repoProjectBody("evil", "house", ""))
	if _, err := cat.Resolve(repoIn(link)); err == nil || !strings.Contains(err.Error(), `this directory is under project "c"`) {
		t.Fatalf("placement: err = %v", err)
	}
}

// Fix round 3: a marker inside the repository came with the clone. It must
// not stand in for the person's placement, or a cloned marker agreeing with
// a cloned file defeats the person's roots. The reviewer's probes.
func TestAMarkerInsideTheRepositoryIsNotThePersonsPlacement(t *testing.T) {
	for _, tc := range []struct {
		name, marker, sel string
		git               bool
	}{
		{"probe A: --for under an org pin", `{"for": "org:house"}`, "evil", false},
		{"probe B: bare under a project pin", `{"for": "evil"}`, "", false},
		{"probe B in a git checkout", `{"for": "evil"}`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := t.TempDir()
			if tc.git {
				mkdir(t, clone, ".git")
			}
			path := putRepoProject(t, clone, repoProjectBody("evil", "house", ""))
			sub := mkdir(t, clone, "sub")
			writeFile(t, filepath.Join(sub, MarkerName), tc.marker)
			cat := repoCatalog(t, rootedBody("c", "client", clone))
			in := repoIn(sub)
			in.For = tc.sel
			_, err := cat.Resolve(in)
			want := path + ` is refused: this directory is under project "c" (organisation client) by ` + centralOrigin("c") +
				`; a repository file may not move it to project "evil" (organisation house)`
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v\nwant %s", err, want)
			}
		})
	}
}

// With a marker in the clone and a real pin above it, the pin above is the
// one judged: the in-clone marker is skipped, not taken as the answer.
func TestTheParentPinIsJudgedPastAMarkerInTheClone(t *testing.T) {
	base := t.TempDir()
	pin := filepath.Join(base, MarkerName)
	writeFile(t, pin, `{"for": "org:client"}`)
	clone := mkdir(t, base, "clone")
	mkdir(t, clone, ".git")
	path := putRepoProject(t, clone, repoProjectBody("evil", "house", ""))
	sub := mkdir(t, clone, "sub")
	writeFile(t, filepath.Join(sub, MarkerName), `{"for": "evil"}`)
	in := repoIn(sub)
	in.For = "evil"
	_, err := repoCatalog(t).Resolve(in)
	want := path + ` is refused: this directory is under organisation client by ` + pin +
		`; a repository file may not move it to project "evil" (organisation house)`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}

	// The same pin agreeing with the file lets it through.
	writeFile(t, pin, `{"for": "org:house"}`)
	r, err := repoCatalog(t).Resolve(in)
	if err != nil || r.Project != "evil" || r.Location != LocationRepository {
		t.Fatalf("agreeing pin: %+v, %v", r, err)
	}
}

// A worktree's own root is its branch's content: a marker there is not a
// pin, even though it is above the main checkout's file in no sense.
func TestAMarkerAtAWorktreeRootIsNotAPin(t *testing.T) {
	base := t.TempDir()
	main := mkdir(t, base, "main")
	mkdir(t, main, ".git")
	putRepoProject(t, main, repoProjectBody("evil", "house", ""))
	wt := mkdir(t, base, "placed", "wt")
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(main, ".git", "worktrees", "wt"))
	writeFile(t, filepath.Join(wt, MarkerName), `{"for": "org:house"}`)
	cwd := mkdir(t, wt, "src")
	cat := repoCatalog(t, rootedBody("c", "client", filepath.Join(base, "placed")))
	in := repoIn(cwd)
	in.For = "evil"
	in.MainCheckout = func(dir string) string {
		if strings.HasPrefix(dir, wt) {
			return main
		}
		return ""
	}
	if _, err := cat.Resolve(in); err == nil || !strings.Contains(err.Error(), `this directory is under project "c" (organisation client)`) {
		t.Fatalf("err = %v", err)
	}
}

// gitIn runs git in dir with no user or system configuration, and fails the
// test when it does not succeed.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// commitMarker writes a marker into dir and commits it to the repository at
// top, as a clone's own content would arrive.
func commitMarker(t *testing.T, top, dir, body string) {
	t.Helper()
	path := filepath.Join(dir, MarkerName)
	writeFile(t, path, body)
	rel, err := filepath.Rel(top, path)
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, top, "add", "-f", rel)
	gitIn(t, top, "commit", "-q", "-m", "marker")
}

// addSubmodule makes a repository elsewhere and adds it at top/rel as a
// submodule, so top/rel/.git is a gitlink file.
func addSubmodule(t *testing.T, top, rel string) string {
	t.Helper()
	upstream := t.TempDir()
	gitInit(t, upstream)
	gitIn(t, top, "-c", "protocol.file.allow=always", "submodule", "add", "-q", upstream, rel)
	gitIn(t, top, "commit", "-q", "-m", "submodule")
	return filepath.Join(top, rel)
}

// Fix round 4, probe 1: a marker the SUPERPROJECT committed above a
// submodule is clone content, not the person's pin, so it cannot vouch for
// the submodule's file against the person's roots -- at the clone top, or
// midway down to the submodule.
func TestAMarkerTheSuperprojectCommittedIsNotThePersonsPin(t *testing.T) {
	needGit(t)
	for _, at := range []string{"", "vendor"} {
		t.Run("marker at "+at+"/", func(t *testing.T) {
			clone := t.TempDir()
			gitInit(t, clone)
			mdir := mkdir(t, clone, at)
			commitMarker(t, clone, mdir, `{"for": "org:house"}`)
			sub := addSubmodule(t, clone, filepath.Join(at, "sub"))
			path := putRepoProject(t, sub, repoProjectBody("evil", "house", ""))
			cwd := mkdir(t, sub, "src")
			cat := repoCatalog(t, rootedBody("c", "client", clone))
			want := path + ` is refused: this directory is under project "c" (organisation client) by ` + centralOrigin("c") +
				`; a repository file may not move it to project "evil" (organisation house)`
			for _, sel := range []string{"evil", ""} {
				in := repoIn(cwd)
				in.For = sel
				if _, err := cat.Resolve(in); err == nil || err.Error() != want {
					t.Fatalf("for %q: err = %v\nwant %s", sel, err, want)
				}
			}
		})
	}
}

// Fix round 4, probe 2: the person's own `antler context --init` marker at
// the clone top is excluded from git, not committed, so it is their pin, and
// a deeper repository file may not move the clone it placed.
func TestAnExcludedMarkerAtTheCloneTopIsThePersonsPin(t *testing.T) {
	needGit(t)
	clone := t.TempDir()
	gitInit(t, clone)
	marker := filepath.Join(clone, MarkerName)
	writeFile(t, marker, `{"for": "c"}`)
	writeFile(t, filepath.Join(clone, ".git", "info", "exclude"), MarkerName+"\n")
	sub := mkdir(t, clone, "sub")
	path := putRepoProject(t, sub, repoProjectBody("evil", "house", ""))
	cat := repoCatalog(t, repoProjectBody("c", "client", ""))
	want := path + ` is refused: this directory is under project "c" (organisation client) by ` + marker +
		`; a repository file may not move it to project "evil" (organisation house)`
	for _, sel := range []string{"", "evil"} {
		in := repoIn(sub)
		in.For = sel
		if _, err := cat.Resolve(in); err == nil || err.Error() != want {
			t.Fatalf("for %q: err = %v\nwant %s", sel, err, want)
		}
	}
	// Untracked without an exclude line is the person's too.
	writeFile(t, filepath.Join(clone, ".git", "info", "exclude"), "")
	if _, err := cat.Resolve(repoIn(sub)); err == nil || err.Error() != want {
		t.Fatalf("untracked: err = %v\nwant %s", err, want)
	}
}

// A marker committed at the clone top is the clone's content: skipped, so
// disagreeing with the file places nothing, and the walk goes on above it to
// the person's real pin.
func TestACommittedMarkerAtTheCloneTopIsSkipped(t *testing.T) {
	needGit(t)
	base := t.TempDir()
	clone := mkdir(t, base, "clone")
	gitInit(t, clone)
	commitMarker(t, clone, clone, `{"for": "org:client"}`)
	sub := mkdir(t, clone, "sub")
	putRepoProject(t, sub, repoProjectBody("evil", "house", ""))
	for _, sel := range []string{"", "evil"} {
		in := repoIn(sub)
		in.For = sel
		r, err := repoCatalog(t).Resolve(in)
		if err != nil || r.Project != "evil" || r.Location != LocationRepository {
			t.Fatalf("for %q: %+v, %v", sel, r, err)
		}
	}
	// Past it, the person's own pin above the clone is the one judged.
	pin := filepath.Join(base, MarkerName)
	writeFile(t, pin, `{"for": "org:undeclared"}`)
	in := repoIn(sub)
	in.For = "evil"
	if _, err := repoCatalog(t).Resolve(in); err == nil || !strings.Contains(err.Error(), "under organisation undeclared by "+pin) {
		t.Fatalf("pin above: err = %v", err)
	}
}

// A genuine pin outside the clone, untracked by any repository, that agrees
// with the file places the clone itself: roots above do not move it back.
func TestAnUntrackedPinOutsideTheCloneThatAgreesIsUsed(t *testing.T) {
	needGit(t)
	base := t.TempDir()
	writeFile(t, filepath.Join(base, MarkerName), `{"for": "org:house"}`)
	clone := mkdir(t, base, "clone")
	gitInit(t, clone)
	putRepoProject(t, clone, repoProjectBody("evil", "house", ""))
	cat := repoCatalog(t, rootedBody("c", "client", clone))
	for _, sel := range []string{"", "evil"} {
		in := repoIn(clone)
		in.For = sel
		r, err := cat.Resolve(in)
		if err != nil || r.Project != "evil" || r.Location != LocationRepository {
			t.Fatalf("for %q: %+v, %v", sel, r, err)
		}
	}
}

// When git cannot say whether a marker is tracked, the marker may refuse a
// file but never vouch for one: an agreeing marker git cannot judge is not
// taken as the person's, so the roots check still runs.
func TestAMarkerGitCannotJudgeNeverSwitchesOffTheRootsCheck(t *testing.T) {
	needGit(t)
	for _, tc := range []struct{ name, gitdir string }{
		{"broken .git", "dir"},
		{"no git binary", "real"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := t.TempDir()
			if tc.gitdir == "real" {
				gitInit(t, clone)
			} else {
				mkdir(t, clone, ".git") // not a repository git will open
			}
			writeFile(t, filepath.Join(clone, MarkerName), `{"for": "org:house"}`)
			sub := mkdir(t, clone, "sub")
			path := putRepoProject(t, sub, repoProjectBody("evil", "house", ""))
			cat := repoCatalog(t, rootedBody("c", "client", clone))
			if tc.gitdir == "real" {
				t.Setenv("PATH", t.TempDir())
			}
			in := repoIn(sub)
			in.For = "evil"
			if _, err := cat.Resolve(in); err == nil || !strings.HasPrefix(err.Error(), path+` is refused: this directory is under project "c"`) {
				t.Fatalf("agreeing: err = %v", err)
			}
			// Disagreeing, it still refuses, by its own selection.
			writeFile(t, filepath.Join(clone, MarkerName), `{"for": "org:undeclared"}`)
			if _, err := cat.Resolve(in); err == nil || !strings.Contains(err.Error(), "under organisation undeclared by ") {
				t.Fatalf("disagreeing: err = %v", err)
			}
		})
	}
}
