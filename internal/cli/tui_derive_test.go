package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// deriveProfile is one organisation, "local", filling the issues, code and
// ci roles: a Jira project PROJ, two remembered repos named in full, and a
// Jenkins mapping for both, so every derived tab has something to derive
// from. Nothing here is ever asked over the network: the adapters are
// stubbed and the CI client comes through Env.tuiCI.
func deriveProfile(repos string) string {
	return `{"schema":"3.6","name":"derive",
  "sources": {
    "d-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "d-jira-cred"},
    "d-code": {"kind": "bitbucket", "host": "code.example.invalid", "credentialKey": "d-code-cred"},
    "d-ci": {"kind": "jenkins", "host": "jenkins.example.invalid", "credentialKey": "d-ci-cred", "contract": "jenkins-2"}
  },
  "organisations": {"local": {"roles": {"issues": "d-jira", "code": "d-code", "ci": "d-ci"}, "defaults": {
    "jira": {"project": "PROJ"},
    "bitbucket": {"repos": ` + repos + `},
    "jenkins": {"repos": {
      "repo-one": {"branches": "f/repo-one.commit.check", "pullRequests": "f/repo-one.pullrequests"},
      "repo-two": {"branches": "f/repo-two.commit.check", "pullRequests": "f/repo-two.pullrequests"}}}}}}
}`
}

// ciChildBuildsStub is a CI source that can look builds up by repository
// (ci.RepoBuilds), which is all the CI tab asks of one at start; nothing here
// is ever called.
type ciChildBuildsStub struct {
	ci.CI
	ci.RepoBuilds
}

// deriveBoard is stubbedTUI in a clone of a project binding "local" alone,
// whose tui block is tuiJSON ("" for none), with local's adapters stubbed
// and its CI source answering ci.RepoBuilds.
func deriveBoard(t *testing.T, repos, tuiJSON string) *boardRun {
	t.Helper()
	doc := `{"schema":"3.7","name":"mainline","organisations":{"primary":"local"}`
	if tuiJSON != "" {
		doc += `,"tui":` + tuiJSON
	}
	doc += `}`
	t.Chdir(cliProjectClone(t, doc, deriveProfile(repos)))
	b := stubbedTUI(t, "")
	b.stubs["local"] = &orgStubs{
		// Both of the built-ins' code features, so all three stand in.
		code: &activityStubCode{tuiStubCode{caps: forge.Capabilities{Verdicts: []string{"approved"},
			Features: []string{forge.FeatureAuthorMine, forge.FeatureReviewerMine}}}},
		issues: &tuiStubIssues{caps: tracker.Capabilities{
			Features: []string{tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin},
			Language: tracker.LanguageJQL}},
	}
	b.env.tuiCI = func(string) (ci.CI, error) { return ciChildBuildsStub{}, nil }
	return b
}

const twoRepos = `["PROJ/repo-one","PROJ/repo-two"]`

func runBoard(t *testing.T, b *boardRun) {
	t.Helper()
	if err := b.run(); err != nil {
		t.Fatal(err)
	}
	if !b.ran {
		t.Fatal("the program was not started")
	}
}

func TestWithNoSectionsTheBoardIsTheOverviewThenTheDerivedTabs(t *testing.T) {
	b := deriveBoard(t, twoRepos, "")
	runBoard(t, b)
	want := []string{"Overview", "PROJ", "repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if ov := b.opts.Sections[0]; ov.Role != tui.OverviewSection().Role || ov.From != "" {
		t.Fatalf("the Overview tab is %+v", ov)
	}
	if ci := b.opts.Sections[4]; ci.Role != config.RoleCI || ci.From != "" {
		t.Fatalf("the CI tab is %+v", ci)
	}
	if issues := b.opts.Sections[1]; issues.Role != config.RoleIssues || issues.Issues.Project != "PROJ" || issues.Issues.Mine {
		t.Fatalf("the project's issue list is %+v", issues)
	}
}

func TestDeclaredSectionsComeAfterTheDerivedOnes(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[`+mainlineSection+`]}`)
	runBoard(t, b)
	want := []string{"Overview", "PROJ", "repo-one", "repo-two", "CI", "Mainline"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
}

func TestAnEmptyDeclaredListLeavesTheOverviewAndTheDerivedTabs(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[]}`)
	runBoard(t, b)
	want := []string{"Overview", "PROJ", "repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
}

func TestHidingTheOverviewLandsOnTheFirstRemainingTab(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[],"hide":["Overview"]}`)
	runBoard(t, b)
	want := []string{"PROJ", "repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
}

func TestHidingEverythingLandsOnTheMenu(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[],"hide":["Overview","PROJ","repo-one","repo-two","CI"]}`)
	runBoard(t, b)
	if len(b.opts.Sections) != 0 {
		t.Fatalf("sections %v", titlesOf(b.opts))
	}
}

func TestAnOverviewSectionIsNeverAcceptedFromTuiSections(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[{"title":"X","role":"overview"}]}`)
	err := b.run()
	want := `tui section "X" names role "overview"`
	if err == nil || !strings.HasPrefix(err.Error(), want) || b.ran {
		t.Fatalf("got %v (ran %v), want prefix %q", err, b.ran, want)
	}
}

func TestTheOverviewIsHandedItsSeamsAndTheProjectName(t *testing.T) {
	b := boardWiring(t, inhousePublicDoc(`["inhouse/app"]`, `["public/antler"]`, `{"sections":[]}`), "")
	runBoard(t, b)
	if b.opts.OverviewNeeds == nil || b.opts.OverviewWork == nil {
		t.Fatalf("the root's Overview seams are %v and %v", b.opts.OverviewNeeds != nil, b.opts.OverviewWork != nil)
	}
	pub, ok := b.opts.Orgs["public"]
	if !ok || pub.OverviewNeeds == nil || pub.OverviewWork == nil {
		t.Fatalf("public's Overview seams: %+v", pub)
	}
	if b.opts.ProjectName != "mainline" {
		t.Fatalf("ProjectName = %q", b.opts.ProjectName)
	}
}

func TestADerivedRepoTabListsThatRepositorysOpenPullRequests(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[]}`)
	runBoard(t, b)
	s := b.opts.Sections[2]
	if s.Title != "repo-one" || s.Role != config.RoleCode || !slices.Equal(s.Code.Repos, []string{"PROJ/repo-one"}) ||
		s.Code.State != "open" || s.Code.Mine || s.Code.ReviewerMine || s.Code.Reviewer != "" || s.From != "" {
		t.Fatalf("the repo-one tab is %+v", s)
	}
}

func TestTwoReposSharingASlugAreTitledByTheirFullNames(t *testing.T) {
	b := deriveBoard(t, `["PROJ/repo-one","OTHER/repo-one","PROJ/repo-two"]`, `{"sections":[]}`)
	runBoard(t, b)
	want := []string{"Overview", "PROJ", "PROJ/repo-one", "OTHER/repo-one", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if r := b.opts.Sections[3].Code.Repos; !slices.Equal(r, []string{"OTHER/repo-one"}) {
		t.Fatalf("OTHER/repo-one's tab reads %v", r)
	}
}

func TestNoIssuesProjectGivesANoteAndNoIssuesTab(t *testing.T) {
	ot := orgTUI{issues: tuiStubIssues{}, opts: tui.Options{JiraProject: ""}}
	secs, notes := deriveSections(ot, "", jiraBoardSlot{})
	if len(secs) != 0 {
		t.Fatalf("derived %+v from an issues role naming no project", secs)
	}
	if len(notes) != 1 || !strings.Contains(notes[0].Note, "the issues role names no project here, so there is no project's issue list to show") {
		t.Fatalf("notes %+v", notes)
	}
	// And nothing at all from a role the organisation does not fill.
	if secs, notes := deriveSections(orgTUI{}, "", jiraBoardSlot{}); len(secs) != 0 || len(notes) != 0 {
		t.Fatalf("an organisation filling nothing derived %+v and %+v", secs, notes)
	}
}

func TestACINoteBecomesADroppedCITabWithItsTextOnOneLine(t *testing.T) {
	ot := orgTUI{ciNote: "the ci role's source cannot be opened: dial tcp\nforged line"}
	_, notes := deriveSections(ot, "", jiraBoardSlot{})
	if len(notes) != 1 || notes[0].Title != "CI" {
		t.Fatalf("notes %+v", notes)
	}
	want := derivedDroppedNote(config.Section{Title: "CI", Role: config.RoleCI}, "the ci role's source cannot be opened: dial tcp forged line")
	if notes[0].Note != want {
		t.Fatalf("note %q, want %q", notes[0].Note, want)
	}
	if want := "note: the \"CI\" tab antler derives from this project is not on this board: it needs the ci role's source cannot be opened: dial tcp forged line.\n" +
		"  It comes back on its own once this organisation can answer it -- see docs/configuration.md."; notes[0].Note != want {
		t.Fatalf("note %q, want %q", notes[0].Note, want)
	}
}

// inhousePublicDoc is twoOrgBoard's project with both organisations' repos
// named as given and tui block tuiJSON.
func inhousePublicDoc(gitlabRepos, githubRepos, tuiJSON string) string {
	return `{"schema":"3.7","name":"mainline","organisations":{"primary":"inhouse","also":["public"]},` +
		`"settings":{"gitlab":{"repos":` + gitlabRepos + `},"github":{"repos":` + githubRepos + `}},` +
		`"tui":` + tuiJSON + `}`
}

func TestAnotherBoundOrganisationGetsItsOwnDerivedTabsAfterTheActingOnes(t *testing.T) {
	// boardWiring finds the fixtures relative to the package directory, and
	// leaves the working directory in its clone.
	pkg, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	b := boardWiring(t, inhousePublicDoc(`["inhouse/app"]`, `["public/antler"]`, `{"sections":[`+mainlineSection+`]}`), "")
	runBoard(t, b)
	var got []string
	for _, s := range b.opts.Sections {
		got = append(got, s.Title+"|"+s.From)
	}
	// public's one repository is its issues' project, as inhouse's is on
	// GitLab, so each organisation derives the same two tabs (P6-E).
	want := []string{"Overview|", "inhouse/app|", "app|", "public/antler|public", "antler|public", "Mainline|"}
	if !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if pub, ok := b.opts.Orgs["public"]; !ok || pub.Org != "public" {
		t.Fatalf("Orgs = %v", b.opts.Orgs)
	}

	// With two repositories public's issues role names no project, so it
	// says so rather than deriving a tab listing every issue.
	t.Chdir(pkg)
	b = boardWiring(t, inhousePublicDoc(`["inhouse/app"]`, `["public/antler","public/other"]`, `{"sections":[`+mainlineSection+`]}`), "")
	runBoard(t, b)
	if !slices.ContainsFunc(b.opts.BoardNotes, func(n string) bool {
		return strings.Contains(n, "names no project") && strings.Contains(n, "public")
	}) {
		t.Fatalf("board notes %q", b.opts.BoardNotes)
	}
}

func TestABoundOrganisationThatCannotOpenCostsItsTabsAndANote(t *testing.T) {
	b := boardWiring(t, inhousePublicDoc(`["inhouse/app"]`, `["public/antler"]`, `{"sections":[`+mainlineSection+`]}`), "")
	seam := b.env.tuiAdapters
	b.env.tuiAdapters = func(org string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
		if org == "public" {
			b.seamCalls = append(b.seamCalls, org)
			return nil, nil, nil, errors.New("no credential for public\nat host.example.invalid")
		}
		return seam(org)
	}
	runBoard(t, b)
	for _, s := range b.opts.Sections {
		if s.From == "public" {
			t.Fatalf("a section of an organisation that could not open: %+v", s)
		}
	}
	want := "antler tui cannot open organisation public's tabs: no credential for public at host.example.invalid"
	if !slices.Contains(b.opts.BoardNotes, want) {
		t.Fatalf("board notes %q, want %q among them", b.opts.BoardNotes, want)
	}
	if _, ok := b.opts.Orgs["public"]; ok {
		t.Fatal("an organisation that could not open was handed to the program")
	}
}

func TestADeclaredRefusalStillReadsNoOtherOrganisation(t *testing.T) {
	bugs := `{"title":"Bugs","role":"issues","issues":{"jql":"type = Bug"}}`
	b := boardWiring(t, inhousePublicDoc(`["inhouse/app"]`, `["public/antler"]`, `{"sections":[`+bugs+`]}`), "")
	b.stubs["inhouse"].issues = &tuiStubIssues{caps: tracker.Capabilities{}} // no query language
	err := b.run()
	if err == nil || !strings.Contains(err.Error(), `tui section "Bugs" states "issues.jql"`) || b.ran {
		t.Fatalf("got %v (ran %v)", err, b.ran)
	}
	if !slices.Equal(b.seamCalls, []string{"inhouse"}) {
		t.Fatalf("adapters were built for %v before the refusal", b.seamCalls)
	}
}

func TestHideLeavesOutEveryTabWithThatLabelAndNotesOneThatNamesNone(t *testing.T) {
	ownRepoOne := `{"title":"repo-one","role":"code","code":{"repos":["PROJ/repo-one"],"state":"merged"}}`
	b := deriveBoard(t, twoRepos, `{"sections":[`+ownRepoOne+`],"hide":["repo-one","Nope"]}`)
	runBoard(t, b)
	want := []string{"Overview", "PROJ", "repo-two", "CI"}
	if got := titlesOf(b.opts); !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if wantNotes := []string{`note: tui.hide names "Nope", which is no tab on this board.`}; !slices.Equal(b.opts.BoardNotes, wantNotes) {
		t.Fatalf("board notes %q, want %q", b.opts.BoardNotes, wantNotes)
	}
}

func TestHideNamesAnotherOrganisationsTabWithItsAtLabel(t *testing.T) {
	b := boardWiring(t, inhousePublicDoc(`["inhouse/repo-one"]`, `["public/repo-one"]`,
		`{"sections":[],"hide":["repo-one @public"]}`), "")
	runBoard(t, b)
	var got []string
	for _, s := range b.opts.Sections {
		got = append(got, s.Title+"|"+s.From)
	}
	// The hide names public's pull-request tab; its issue tab is another
	// label, "public/repo-one @public", and stays.
	want := []string{"Overview|", "inhouse/repo-one|", "repo-one|", "public/repo-one|public"}
	if !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	for _, n := range b.opts.BoardNotes {
		if strings.Contains(n, "tui.hide") {
			t.Fatalf("a hide entry naming a real tab was noted: %q", n)
		}
	}
}

// A dropped tab is a tab as far as tui.hide is concerned: naming it is not a
// note, and it leaves the tab row and `?` as a kept tab leaves the board --
// "not shown: CI" for a tab the person asked to hide would be a nag about a
// choice they made. A titleless note is no tab, so no entry can hide it.
func TestHideCountsADroppedTabAsATab(t *testing.T) {
	kept, keptDropped, notes := applyHide(
		[]config.Section{{Title: "repo-one"}, {Title: "repo-one", From: "public"}},
		[]tui.DroppedSection{{Title: "CI"}, {Title: "CI @public"}, {Note: "titleless"}},
		[]string{"CI", "repo-one"})
	if len(kept) != 1 || kept[0].From != "public" || len(notes) != 0 {
		t.Fatalf("kept %+v, notes %q", kept, notes)
	}
	want := []tui.DroppedSection{{Title: "CI @public"}, {Note: "titleless"}}
	if !slices.Equal(keptDropped, want) {
		t.Fatalf("dropped %+v after hiding CI, want %+v", keptDropped, want)
	}
}

func TestOutsideAnyProjectTheDefaultOrganisationsRepoAndProjectAreDerived(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{
	  "jira": {"project": "PROJ"},
	  "bitbucket": {"project": "PROJ", "repos": ["repo-one"]},
	  "targets": [
	    {"name": "jira", "host": "jira.example.invalid", "credentialKey": "jsvc", "kind": "jira"},
	    {"name": "bitbucket", "host": "code.example.invalid", "credentialKey": "svc", "kind": "bitbucket"}],
	  "tui": {"sections": []}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	t.Chdir(t.TempDir())
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if r := cfg.Resolution; r != nil && r.Project != "" {
		t.Fatalf("a project resolved: %q", r.Project)
	}
	code := tuiStubCode{caps: forge.Capabilities{Features: []string{forge.FeatureAuthorMine}}}
	issues := tuiStubIssues{caps: tracker.Capabilities{Language: tracker.LanguageJQL}}
	var got tui.Options
	env := &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: &strings.Builder{}, Stderr: &strings.Builder{}, Stdin: strings.NewReader(""),
		Store:      secret.Fake{"svc": "NOTAREALTOKEN", "jsvc": "NOTAREALTOKEN"},
		StdinIsTTY: true,
		tuiAdapters: func(string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
			return code, issues, nil, nil
		},
		tuiRun: func(o tui.Options) error { got = o; return nil },
	}
	if err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatal(err)
	}
	if titles := titlesOf(got); !slices.Equal(titles, []string{"Overview", "PROJ", "repo-one"}) {
		t.Fatalf("sections %v", titles)
	}
}

func TestACISectionIsNeverAcceptedFromTuiSections(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[{"title":"Builds","role":"ci"}]}`)
	err := b.run()
	want := `tui section "Builds" names role "ci", which the board cannot show yet; the roles it can are `
	if err == nil || !strings.HasPrefix(err.Error(), want) || b.ran {
		t.Fatalf("got %v (ran %v), want prefix %q", err, b.ran, want)
	}
}

// A derived CI section reaches planning without ValidateSections' refusal of
// its role, which is meant for tui.sections alone.
func TestPlanningKeepsADerivedCISection(t *testing.T) {
	s := config.Section{Title: "CI", Role: config.RoleCI}
	kept, dropped, err := planBoardAs([]config.Section{s}, originDerived, sectionFeatures{}, nil, nil)
	if err != nil || len(kept) != 1 || len(dropped) != 0 {
		t.Fatalf("kept %+v, dropped %+v, err %v", kept, dropped, err)
	}
	if _, _, err := planBoard([]config.Section{s}, sectionFeatures{}, nil, nil); err == nil {
		t.Fatal("a declared CI section was planned")
	}
}

// Under originDerived a section the organisation cannot answer is dropped
// with the derived note, never refused.
func TestADerivedSectionThatCannotBeAnsweredIsDroppedWithTheDerivedNote(t *testing.T) {
	s := config.Section{Title: "Docs", Role: config.RoleWiki, Wiki: config.WikiSection{Space: "OPS"}}
	kept, dropped, err := planSectionsAs([]config.Section{s}, originDerived, sectionFeatures{})
	if err != nil || len(kept) != 0 || len(dropped) != 1 {
		t.Fatalf("kept %+v, dropped %+v, err %v", kept, dropped, err)
	}
	if want := derivedDroppedNote(s, fmt.Sprintf("the %s role, which this organisation does not fill", s.Role)); dropped[0].Note != want {
		t.Fatalf("note %q, want %q", dropped[0].Note, want)
	}
}

// End to end, a hidden dropped tab is gone from what the program is handed:
// tuiDerivedBoard must keep applyHide's dropped list, not only its sections.
func TestHidingADroppedCITabLeavesItOffTheTabRowAndTheNotes(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[],"hide":["CI"]}`)
	b.env.tuiCI = func(string) (ci.CI, error) { return nil, errors.New("cannot open") }
	runBoard(t, b)
	for _, d := range b.opts.Dropped {
		if d.Title == "CI" {
			t.Fatalf("a hidden dropped CI tab was still handed over: %+v", b.opts.Dropped)
		}
	}
	for _, n := range b.opts.BoardNotes {
		if strings.Contains(n, "tui.hide") {
			t.Fatalf("a hide entry naming a dropped tab was noted: %q", n)
		}
	}
}

// A bad tui.theme or tui.refetchMinutes is a fact about the person's own
// config, refused before anything is drawn -- and before another bound
// organisation is opened for its derived tabs, which reads its credential
// for a program that is about to refuse.
func TestAConfigOnlyRefusalOpensNoOtherOrganisation(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(c *config.Config)
		want string
	}{
		{"theme", func(c *config.Config) { c.TUI.Theme = config.Theme{"nosuchstyle": {}} }, "nosuchstyle"},
		{"refetch", func(c *config.Config) { c.TUI.RefetchMinutes = -1 }, "refetchMinutes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardWiring(t, inhousePublicDoc(`["inhouse/app"]`, `["public/antler"]`, `{"sections":[]}`), "")
			tc.set(b.env.Cfg)
			err := b.run()
			if err == nil || !strings.Contains(err.Error(), tc.want) || b.ran {
				t.Fatalf("got %v (ran %v), want a refusal naming %q", err, b.ran, tc.want)
			}
			if slices.Contains(b.seamCalls, "public") {
				t.Fatalf("adapters were built for %v before the refusal", b.seamCalls)
			}
		})
	}
}

// Another organisation's dropped tab is not "this organisation"'s: on a board
// of two, that would point the person at the one they are acting as.
func TestADroppedTabOfAnotherOrganisationNamesThatOrganisation(t *testing.T) {
	_, notes := deriveSections(orgTUI{ciNote: "cannot"}, "public", jiraBoardSlot{})
	if len(notes) != 1 || notes[0].Title != "CI @public" {
		t.Fatalf("notes %+v", notes)
	}
	if n := notes[0].Note; strings.Contains(n, "this organisation") || !strings.Contains(n, "organisation public can answer it") {
		t.Fatalf("note %q does not name organisation public", n)
	}
	_, notes = deriveSections(orgTUI{ciNote: "cannot"}, "", jiraBoardSlot{})
	if n := notes[0].Note; !strings.Contains(n, "once this organisation can answer it") {
		t.Fatalf("the acting organisation's note changed: %q", n)
	}
}

// The header names the project, else the organisation, so a run outside any
// project still says whose board it is.
func TestTheProjectNameFallsBackToTheOrganisationWhenNoProjectResolves(t *testing.T) {
	b := deriveBoard(t, twoRepos, `{"sections":[]}`)
	b.env.Cfg.Resolution.Project = ""
	runBoard(t, b)
	if want := b.env.Cfg.Resolution.Org; want == "" || b.opts.ProjectName != want {
		t.Fatalf("ProjectName = %q, want the organisation %q", b.opts.ProjectName, want)
	}
}
