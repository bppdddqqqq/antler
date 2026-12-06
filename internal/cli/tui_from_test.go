package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// cliBoardClone is a clone whose central project config is doc, with the
// multiorg profiles installed and ANTLER_PROJECT cleared (installMultiorg
// clears it: the subject is resolution). It returns the clone's root.
func cliBoardClone(t *testing.T, doc string) string {
	t.Helper()
	return cliProjectClone(t, doc)
}

// boardProjectDoc is a mainline project (primary inhouse, also as given) at schema
// 3.4, whose tui sections are sectionsJSON.
func boardProjectDoc(also, sectionsJSON string) string {
	return `{"schema":"3.4","name":"mainline","organisations":{"primary":"inhouse","also":[` + also + `]},` +
		`"settings":{"gitlab":{"repos":["inhouse/app"]},"github":{"repos":["public/antler"]}},` +
		`"tui":{"sections":[` + sectionsJSON + `]}}`
}

const (
	mainlineSection      = `{"title":"Mainline","role":"issues","issues":{"mine":true}}`
	publicReportsSection = `{"title":"Public reports","role":"issues","from":"public","issues":{}}`
)

var twoOrgBoard = boardProjectDoc(`"public"`, mainlineSection+","+publicReportsSection)

type orgStubs struct {
	code   forge.Code
	issues tracker.Issues
}

// boardRun is antler tui's real body on the configuration assembled in the
// working directory, with each organisation's adapters stubbed through the
// seam and the program replaced by a capture.
type boardRun struct {
	env       *Env
	opts      tui.Options
	ran       bool
	seamCalls []string
	stubs     map[string]*orgStubs
}

// stubbedTUI builds a boardRun in the current directory, narrowed by forOrg
// when it is set. Every multiorg organisation gets a code stub with an
// activity feed (activityStubCode) and an issues stub speaking JQL; a test
// replaces one before run() to change what that organisation declares.
func stubbedTUI(t *testing.T, forOrg string) *boardRun {
	t.Helper()
	c, err := config.Assemble(config.ResolveInput{For: forOrg})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr != nil {
		t.Fatal(c.ResolutionErr)
	}
	b := &boardRun{stubs: map[string]*orgStubs{}}
	for _, org := range []string{"inhouse", "public", "sharer"} {
		b.stubs[org] = &orgStubs{
			code: &activityStubCode{tuiStubCode{caps: forge.Capabilities{Verdicts: []string{"approved"}}}},
			issues: &tuiStubIssues{caps: tracker.Capabilities{
				Features: []string{tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin},
				Language: tracker.LanguageJQL}},
		}
	}
	b.env = &Env{
		Cfg: c, Opts: &Options{MaxChars: 6000},
		Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Stdin: strings.NewReader(""),
		Store:      secret.Fake{"inhouse-gitlab-pat": "NOTAREALTOKEN", "public-github-pat": "NOTAREALTOKEN"},
		StdinIsTTY: true,
		tuiAdapters: func(org string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
			b.seamCalls = append(b.seamCalls, org)
			s := b.stubs[org]
			return s.code, s.issues, nil, nil
		},
		tuiRun: func(o tui.Options) error { b.ran, b.opts = true, o; return nil },
	}
	return b
}

func (b *boardRun) run() error { return runTUI(b.env, Spec{Name: "tui"}, flagLookup{}, nil) }

// boardWiring is stubbedTUI in a fresh clone of doc.
func boardWiring(t *testing.T, doc, forOrg string) *boardRun {
	t.Helper()
	t.Chdir(cliBoardClone(t, doc))
	return stubbedTUI(t, forOrg)
}

// recordingStore answers like secret.Fake and records every service asked for.
type recordingStore struct {
	secret.Fake
	asked *[]string
}

func (s recordingStore) Get(service string) (transport.Credential, error) {
	*s.asked = append(*s.asked, service)
	return s.Fake.Get(service)
}

func titlesOf(o tui.Options) []string {
	var out []string
	for _, s := range o.Sections {
		out = append(out, s.Title)
	}
	return out
}

// captureTUI runs antler tui's real body on env -- real adapters -- and
// returns the options the program would have been handed.
func captureTUI(t *testing.T, env *Env) tui.Options {
	t.Helper()
	var got tui.Options
	env.StdinIsTTY = true
	env.tuiRun = func(o tui.Options) error { got = o; return nil }
	if err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAFromSectionIsHandedItsOrganisationsOptions(t *testing.T) {
	b := boardWiring(t, twoOrgBoard, "")
	if err := b.run(); err != nil {
		t.Fatal(err)
	}
	if b.opts.Org != "" || len(b.opts.Orgs) != 1 {
		t.Fatalf("Org %q, %d organisations", b.opts.Org, len(b.opts.Orgs))
	}
	pub, ok := b.opts.Orgs["public"]
	if !ok || pub.Org != "public" {
		t.Fatalf("Orgs = %v", b.opts.Orgs)
	}
	if pub.Issues.(*tuiStubIssues) != b.stubs["public"].issues.(*tuiStubIssues) ||
		b.opts.Issues.(*tuiStubIssues) != b.stubs["inhouse"].issues.(*tuiStubIssues) {
		t.Fatal("a section's organisation got the other one's adapters")
	}
	// The derived tabs, the acting organisation's then public's, before
	// the declared ones.
	if got := titlesOf(b.opts); !slices.Equal(got, []string{"Overview", "inhouse/app", "app", "public/antler", "antler", "Mainline", "Public reports"}) {
		t.Fatalf("sections %v", got)
	}
}

// The spec's own sentence, and review focus 1 (seam half).
func TestAFromNamingAnUnboundOrganisationIsRefusedBeforeItsAdaptersAreBuilt(t *testing.T) {
	b := boardWiring(t, boardProjectDoc("", mainlineSection+","+publicReportsSection), "")
	err := b.run()
	want := `tui section "Public reports" reads from organisation public, which project mainline does not bind; it binds inhouse` +
		"\n  This board is from project config "
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("got %v", err)
	}
	if !slices.Equal(b.seamCalls, []string{"inhouse"}) || b.ran {
		t.Fatalf("adapters were built for %v, or the program ran, before the refusal", b.seamCalls)
	}
}

// Review focus 1 (credential half, pre-flight F14): real adapters, so a
// credential read is a credential read.
func TestAFromNamingAnUnboundOrganisationReadsNoCredentialOfIt(t *testing.T) {
	t.Chdir(cliBoardClone(t, boardProjectDoc("", mainlineSection+","+publicReportsSection)))
	env, srv, _ := multiorgEnvWith(t, "", nil)
	var asked []string
	env.Store = recordingStore{Fake: secret.Fake{"inhouse-gitlab-pat": "NOTAREALTOKEN", "public-github-pat": "NOTAREALTOKEN"}, asked: &asked}
	env.StdinIsTTY = true
	ran := false
	env.tuiRun = func(tui.Options) error { ran = true; return nil }
	err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil)
	if err == nil || !strings.Contains(err.Error(), "which project mainline does not bind") {
		t.Fatalf("got %v", err)
	}
	if !slices.Contains(asked, "inhouse-gitlab-pat") {
		t.Fatalf("the acting credential was never asked for (%v), so this store records nothing and the test proves nothing", asked)
	}
	if slices.Contains(asked, "public-github-pat") || ran || len(srv.hosts) != 0 {
		t.Fatalf("public's credential was read (%v), the program ran (%v), or a request left (%v)", asked, ran, srv.paths)
	}
}

func TestAFromNamingAnOrganisationThatDoesNotResolveIsRefusedWithItsReason(t *testing.T) {
	ghost := `{"title":"Ghost reports","role":"issues","from":"ghost","issues":{}}`
	b := boardWiring(t, boardProjectDoc(`"ghost"`, ghost), "")
	err := b.run()
	want := `tui section "Ghost reports" reads from organisation ghost, which does not resolve: no organisation named "ghost"`
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("got %v, want prefix %q", err, want)
	}
	if slices.Contains(b.seamCalls, "ghost") || b.ran {
		t.Fatalf("seam %v, ran %v", b.seamCalls, b.ran)
	}
}

func TestAFromWithNoProjectIsRefusedAsUnbound(t *testing.T) {
	installMultiorg(t)
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{"tui":{"sections":[`+publicReportsSection+`]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", cfg)
	t.Chdir(t.TempDir())
	b := stubbedTUI(t, "inhouse")
	err := b.run()
	want := `tui section "Public reports" reads from organisation public, but no project is resolved here, so this run binds only inhouse; "from" names an organisation the resolved project binds`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

func TestAFromSectionIsPlannedAgainstItsOwnOrganisationsDeclarations(t *testing.T) {
	jql := func(from string) string {
		return `{"title":"Bugs","role":"issues",` + from + `"issues":{"jql":"type = Bug"}}`
	}
	// installMultiorg finds the fixtures relative to the package directory,
	// and the first half leaves the working directory in its clone.
	pkg, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	b := boardWiring(t, boardProjectDoc(`"public"`, jql(`"from":"public",`)), "")
	b.stubs["public"].issues = &tuiStubIssues{caps: tracker.Capabilities{}} // no query language
	err = b.run()
	want := `tui section "Bugs" states "issues.jql", which this organisation's issues source does not support.` +
		"\n  Express the section with fields this source has, or drop the section" +
		"\n  Section \"Bugs\" reads from organisation public, so \"this organisation\" above is public." +
		"\n  This board is from project config "
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("got %v", err)
	}
	t.Chdir(pkg)
	ok := boardWiring(t, boardProjectDoc(`"public"`, jql("")), "")
	ok.stubs["public"].issues = &tuiStubIssues{caps: tracker.Capabilities{}}
	if err := ok.run(); err != nil || !slices.Equal(titlesOf(ok.opts), []string{"Overview", "inhouse/app", "app", "public/antler", "antler", "Bugs"}) {
		t.Fatalf("the same section on inhouse, which speaks JQL, was refused: %v", err)
	}
}

func TestAFromWhoseOrganisationDoesNotFillTheRoleIsRefusedNamingIt(t *testing.T) {
	b := boardWiring(t, boardProjectDoc(`"public"`, `{"title":"Public PRs","role":"code","from":"public"}`), "")
	b.stubs["public"].code = nil
	err := b.run()
	want := `tui section "Public PRs" needs the code role, which organisation public does not fill`
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("got %v, want prefix %q", err, want)
	}
}

// Pre-flight F11: real adapters, an organisation filling no code role.
func TestAFromIssuesSectionOnAnOrganisationWithNoCodeRoleIsKept(t *testing.T) {
	doc := `{"schema":"3.4","name":"mainline","organisations":{"primary":"inhouse","also":["sharer"]},` +
		`"settings":{"gitlab":{"repos":["inhouse/app"]}},` +
		`"tui":{"sections":[{"title":"Shared issues","role":"issues","from":"sharer","issues":{"project":"inhouse/app"}}]}}`
	t.Chdir(cliBoardClone(t, doc))
	env, _, _ := multiorgEnvWith(t, "", nil)
	opts := captureTUI(t, env)
	sharer, ok := opts.Orgs["sharer"]
	if !ok || sharer.Code != nil || sharer.Issues == nil {
		t.Fatalf("sharer's options: present %v, code %v, issues %v", ok, sharer.Code, sharer.Issues)
	}
	if !slices.Equal(titlesOf(opts), []string{"Overview", "inhouse/app", "app", "Shared issues"}) {
		t.Fatalf("sections %v", titlesOf(opts))
	}
}

func TestAFromNamingTheActingOrganisationIsAnOrdinarySection(t *testing.T) {
	b := boardWiring(t, boardProjectDoc(`"public"`, `{"title":"Ours","role":"issues","from":"inhouse","issues":{"mine":true}}`), "")
	if err := b.run(); err != nil {
		t.Fatal(err)
	}
	// public is open for its derived tabs; inhouse is the root, never an entry.
	if _, ok := b.opts.Orgs["inhouse"]; ok || !slices.Equal(titlesOf(b.opts), []string{"Overview", "inhouse/app", "app", "public/antler", "antler", "Ours"}) ||
		b.opts.Sections[5].From != "" {
		t.Fatalf("Orgs %v, sections %+v", b.opts.Orgs, b.opts.Sections)
	}
}

// Ruling 8 and review focus 6, the read half.
func TestANarrowedBoardReadsTheNarrowedOrganisationUnqualified(t *testing.T) {
	primaryReports := `{"title":"Primary reports","role":"issues","from":"inhouse","issues":{}}`
	b := boardWiring(t, boardProjectDoc(`"public"`, mainlineSection+","+primaryReports), "public")
	if err := b.run(); err != nil {
		t.Fatal(err)
	}
	if b.opts.Issues.(*tuiStubIssues) != b.stubs["public"].issues.(*tuiStubIssues) {
		t.Fatal("an unqualified section did not read the narrowed organisation")
	}
	inhouse, ok := b.opts.Orgs["inhouse"]
	if !ok || len(b.opts.Orgs) != 1 || inhouse.Issues.(*tuiStubIssues) != b.stubs["inhouse"].issues.(*tuiStubIssues) {
		t.Fatalf("a from:inhouse section did not read the primary: %v", b.opts.Orgs)
	}
	// The derived tabs follow the narrowing too: public's own, then the
	// primary's, before the declared ones.
	if !slices.Equal(titlesOf(b.opts), []string{"Overview", "public/antler", "antler", "inhouse/app", "app", "Mainline", "Primary reports"}) {
		t.Fatalf("narrowing changed the board: %v", titlesOf(b.opts))
	}
}

// Final review I1, the internal/cli half: the root is told which
// organisation --for narrowed the run to only when that is not the primary,
// so a command handed over for one of its rows can name it -- and an
// unnarrowed run, or one narrowed to the primary, is handed nothing, so its
// commands keep their bytes.
func TestANarrowingForIsHandedToTheTUIOnlyWhenItLeavesThePrimary(t *testing.T) {
	for _, tc := range []struct{ forOrg, want string }{
		{"public", "public"},
		{"inhouse", ""},
		{"", ""},
	} {
		t.Run("for="+tc.forOrg, func(t *testing.T) {
			b := boardWiring(t, twoOrgBoard, tc.forOrg)
			if err := b.run(); err != nil {
				t.Fatal(err)
			}
			if b.opts.Narrowed != tc.want {
				t.Fatalf("Narrowed = %q, want %q", b.opts.Narrowed, tc.want)
			}
		})
	}
}

// Final review M1: a from on a notifications section is refused by the
// structural pass whichever organisation acts. It used to be blanked first
// when it named the acting organisation, so the same board started without
// --for and was refused under --for public -- and antler config set refused
// it outright.
func TestAFromOnANotificationsSectionIsRefusedWhicheverOrganisationActs(t *testing.T) {
	inbox := `{"title":"Inbox","role":"notifications","from":"inhouse"}`
	want := `tui section "Inbox" is a notifications section, which already reads the watched items of every organisation the project binds; it takes no "from"`
	for _, forOrg := range []string{"", "public"} {
		t.Run("for="+forOrg, func(t *testing.T) {
			b := boardWiring(t, boardProjectDoc(`"public"`, inbox), forOrg)
			err := b.run()
			if err == nil || !strings.HasPrefix(err.Error(), want) || b.ran {
				t.Fatalf("got %v (ran %v), want the refusal %q", err, b.ran, want)
			}
		})
	}
}

// Review focus 4, the start half.
func TestANewerSectionKeyRefusesThatSectionAtStart(t *testing.T) {
	ahead := fmt.Sprintf("%d.%d", config.CurrentSchema.Major, config.CurrentSchema.Minor+1)
	doc := strings.Replace(boardProjectDoc(`"public"`, `{"title":"Soon","role":"issues","issues":{"mine":true,"priority":"high"}}`),
		`"schema":"3.4"`, `"schema":"`+ahead+`"`, 1)
	t.Chdir(cliBoardClone(t, doc))
	if _, stderr, code := runAntler(t, "context"); code != 0 {
		t.Fatalf("a newer section key stopped antler context (%d):\n%s", code, stderr)
	}
	b := stubbedTUI(t, "")
	err := b.run()
	want := `tui section "Soon" states "issues.priority", which this antler does not read -- its project config is a newer schema; update antler, or drop the key` +
		"\n  This board is from project config "
	if err == nil || !strings.HasPrefix(err.Error(), want) || b.ran {
		t.Fatalf("got %v (ran %v)", err, b.ran)
	}
}

// Review focus 5, the start half.
func TestAMalformedProjectBoardRefusesTheTUIAndNothingElse(t *testing.T) {
	t.Chdir(cliBoardClone(t, twoOrgBoard))
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{"projects":{"mainline":{"tui":{"sectons":[]}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", cfg)
	// antler context prints its warnings inside its own report, on stdout.
	stdout, stderr, code := runAntler(t, "context")
	if code != 0 || !strings.Contains(stdout+stderr, "projects.mainline.tui in ") {
		t.Fatalf("antler context: exit %d, stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	b := stubbedTUI(t, "")
	err := b.run()
	if err == nil || !strings.HasPrefix(err.Error(), "projects.mainline.tui in your config.json is set aside, because ") || b.ran {
		t.Fatalf("got %v (ran %v)", err, b.ran)
	}
}

// Byte-identity for one organisation.
func TestASingleOrganisationTUIIsHandedNoOtherOrganisation(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.Org != "" || w.opts.Orgs != nil {
		t.Fatalf("Org %q, Orgs %v; one organisation must hand over exactly what it did before", w.opts.Org, w.opts.Orgs)
	}
}

// Task 1's review carry: Project() hands out the parsed project config's own
// Sections slice, so blanking a from that names the acting organisation must
// happen on a copy. Written in place, a second Sections() call -- antler
// config's effective view, or a refusal's next read -- would show a board
// whose from the file never lost.
func TestNormalisingAFromLeavesTheParsedBoardAlone(t *testing.T) {
	b := boardWiring(t, boardProjectDoc(`"public"`, `{"title":"Ours","role":"issues","from":"inhouse","issues":{"mine":true}}`), "")
	if err := b.run(); err != nil {
		t.Fatal(err)
	}
	if n := len(b.opts.Sections); n == 0 || b.opts.Sections[n-1].Title != "Ours" || b.opts.Sections[n-1].From != "" {
		t.Fatalf("the program was handed %+v", b.opts.Sections)
	}
	again := b.env.Cfg.Sections()
	if len(again) != 1 || again[0].From != "inhouse" {
		t.Fatalf("normalising wrote into the parsed config: Sections() now %+v", again)
	}
}

// Ruling 12's notifications half. A notifications section reads every bound
// organisation's watched rows, so each other bound organisation gets options
// -- but only when the acting one can answer the section, since a section
// planBoard is about to refuse must not read every bound credential first.
// An organisation that cannot be opened for it costs its rows, not the board.
// Since every bound organisation is opened for its derived tabs anyway, a
// board with no notifications section opens public too -- once, after
// planBoard -- and one that fails is asked once, not once per reason.
func TestANotificationsSectionOpensTheOtherBoundOrganisations(t *testing.T) {
	inbox := `{"title":"Inbox","role":"notifications"}`
	t.Run("answerable", func(t *testing.T) {
		b := boardWiring(t, boardProjectDoc(`"public"`, inbox), "")
		if err := b.run(); err != nil {
			t.Fatal(err)
		}
		if _, ok := b.opts.Orgs["public"]; !ok || len(b.opts.Orgs) != 1 {
			t.Fatalf("Orgs = %v, want public's alone", b.opts.Orgs)
		}
	})
	t.Run("refused", func(t *testing.T) {
		b := boardWiring(t, boardProjectDoc(`"public"`, inbox), "")
		b.stubs["inhouse"].code = &tuiStubCode{} // no activity feed
		err := b.run()
		if err == nil || !strings.Contains(err.Error(), `tui section "Inbox" is a notifications section`) {
			t.Fatalf("got %v", err)
		}
		if !slices.Equal(b.seamCalls, []string{"inhouse"}) {
			t.Fatalf("adapters were built for %v before the refusal", b.seamCalls)
		}
	})
	t.Run("an organisation that cannot be opened", func(t *testing.T) {
		b := boardWiring(t, boardProjectDoc(`"public"`, inbox), "")
		seam := b.env.tuiAdapters
		b.env.tuiAdapters = func(org string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
			if org == "public" {
				b.seamCalls = append(b.seamCalls, org)
				return nil, nil, nil, fmt.Errorf("no credential for public")
			}
			return seam(org)
		}
		if err := b.run(); err != nil {
			t.Fatalf("one organisation's rows stopped the board: %v", err)
		}
		if b.opts.Orgs != nil || !slices.Equal(b.seamCalls, []string{"inhouse", "public"}) {
			t.Fatalf("Orgs = %v, seam %v", b.opts.Orgs, b.seamCalls)
		}
	})
	t.Run("no notifications section", func(t *testing.T) {
		b := boardWiring(t, boardProjectDoc(`"public"`, mainlineSection), "")
		if err := b.run(); err != nil {
			t.Fatal(err)
		}
		if _, ok := b.opts.Orgs["public"]; !ok || !slices.Equal(b.seamCalls, []string{"inhouse", "public"}) {
			t.Fatalf("a board with no notifications section built Orgs %v, seam %v", b.opts.Orgs, b.seamCalls)
		}
	})
}
