package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// gitlabExampleEnv resolves a FIXTURE profile whose one gitlab source fills
// all three roles -- the arrangement phase 6 exists to make possible.
//
// A fixture rather than the shipped GitLab organisation, for the reason
// runConfluenceGolden gives: this test asserts the project list reaches the
// adapters, and the shipped organisation's repositories are confidential
// values the boundary scanner looks for in Go source. The shipped profile has
// its own test below, which asserts only what can be said without naming one.
func gitlabExampleEnv(t *testing.T) (*Env, []string) {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "gitlab"))
	t.Setenv("ANTLER_PROJECT", "gitlab-example")
	c, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Resolution == nil {
		t.Fatalf("the fixture organisation did not resolve: %v", c.ResolutionErr)
	}
	return &Env{Opts: &Options{}, Store: secret.Fake{"example-gitlab-pat": "tok"}, Cfg: c},
		[]string{"acme/widgets", "acme/group/sub/gadgets"}
}

// One source, three adapters. Before phase 6 the issues and wiki roles
// refused a gitlab source by name; this is the gate that says they no longer
// do, and that each returns a real adapter rather than a nil interface.
func TestOneGitLabSourceFillsAllThreeRoles(t *testing.T) {
	env, _ := gitlabExampleEnv(t)

	if c, _, err := env.code(config.RoleCode); err != nil || c == nil {
		t.Errorf("code role: %v / %v", c, err)
	}
	if i, _, err := env.issues(config.RoleIssues); err != nil || i == nil {
		t.Errorf("issues role: %v / %v", i, err)
	}
	w, _, err := env.wikiFor(config.RoleWiki)
	if err != nil || w == nil {
		t.Fatalf("wiki role: %v / %v", w, err)
	}
	// The capability set is the visible difference from Confluence, and it is
	// what stops `antler cql` pretending to search a GitLab wiki.
	if w.Capabilities().Can(wiki.FeatureStructuredQuery) {
		t.Error("a GitLab wiki declared CQL")
	}
}

// Spec D9: the issues and wiki roles address the SAME projects the code role
// does, because a GitLab project is the container for all three. There is no
// new configuration key, and this is what says so -- the wiki's Spaces needs
// no server, so the list can be followed all the way from the profile to the
// adapter's own answer.
func TestTheGitLabRolesShareOneProjectList(t *testing.T) {
	env, repos := gitlabExampleEnv(t)

	for _, role := range config.AllRoles {
		if role == config.RoleCI {
			continue // GitLab has no CI role to fill
		}
		src, err := env.source(role)
		if err != nil {
			t.Fatalf("role %s: %v", role, err)
		}
		if got := pkgclient.Projects(env.Cfg.Eff, src); strings.Join(got, ",") != strings.Join(repos, ",") {
			t.Errorf("role %s addresses %v, want the one repos setting %v", role, got, repos)
		}
	}

	w, _, err := env.wikiFor(config.RoleWiki)
	if err != nil {
		t.Fatal(err)
	}
	spaces, err := w.Spaces(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(spaces) != len(repos) {
		t.Fatalf("got %d spaces from %d configured projects: %+v", len(spaces), len(repos), spaces)
	}
	for i := range repos {
		if spaces[i].Key != repos[i] {
			t.Errorf("space %d is %q, want the configured project %q", i, spaces[i].Key, repos[i])
		}
	}
}

// A GitLab organisation filling all three roles is what phase 6 ends on: one
// source, three roles, with projects configured for them to address.
//
// **It used to resolve a SHIPPED profile with a GitLab source**, on the reasoning
// that the claim was about that profile. That coupled a statement about what
// GitLab CAN do to one organisation's configuration choice, and the coupling bit
// the moment that organisation pointed its issues and wiki roles at Atlassian
// Cloud --
// a change that takes nothing away from GitLab.
//
// So the claim is tested where it belongs: against the fixture profile that
// exists for it. Nothing here asserts a repository NAME -- that is a
// confidential value the boundary scanner looks for, and the assertion that
// matters is that the list is not empty.
func TestAGitLabOrganisationCanFillAllThreeRoles(t *testing.T) {
	// This test's subject is resolution, so it clears the organisation
	// TestMain selects for the rest of the package.
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", "../../tests/fixtures/profiles/gitlab")
	t.Setenv("ANTLER_PROJECT", "")

	c, err := config.Assemble(config.ResolveInput{For: "example", SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Resolution == nil {
		t.Fatalf("the example GitLab organisation did not resolve: %v", c.ResolutionErr)
	}
	env := &Env{Opts: &Options{}, Store: secret.Fake{}, Cfg: c}
	for _, role := range config.AllRoles {
		if role == config.RoleCI {
			continue // the three roles are the test's claim; ci is Jenkins's
		}
		s, err := env.source(role)
		if err != nil {
			t.Fatalf("role %s is unfilled: %v", role, err)
		}
		if s.Kind != "gitlab" {
			t.Errorf("role %s is filled by kind %q", role, s.Kind)
		}
		ct, _, err := pkgclient.ContractFor(s)
		if err != nil {
			t.Errorf("role %s is filled by %q, which resolves to no contract: %v", role, s.Kind, err)
		} else if !contractServesRole(ct.ID, role) {
			t.Errorf("role %s is filled by %q (contract %s), which has no adapter for it", role, s.Kind, ct.ID)
		}
		if len(pkgclient.Projects(env.Cfg.Eff, s)) == 0 {
			t.Errorf("role %s resolves but addresses no project", role)
		}
	}
}

// A GitLab wiki page is a slug inside a project, and Confluence's
// viewpage.action route would be a link that looks right and goes nowhere.
//
// The Confluence arm is asserted in the same table, because the branch is
// only worth having if the other side of it still holds -- a kind-aware
// function that quietly changed every Confluence link would be a worse defect
// than the one it fixes.
func TestThePageLinkFollowsTheWikiKind(t *testing.T) {
	glEnv, _ := gitlabExampleEnv(t)
	if got := glEnv.wikiPageURL("acme/widgets", "ops/restart"); got != "https://gitlab.example/acme/widgets/-/wikis/ops/restart" {
		t.Errorf("GitLab page link is %q", got)
	}
	// Two projects are configured in the fixture, so there is nothing honest
	// to fall back to and the link is empty rather than guessed.
	if got := glEnv.wikiPageURL("", "home"); got != "" {
		t.Errorf("an unnamed project with two configured gave %q, want no link", got)
	}

	cfEnv := &Env{Opts: &Options{}, Cfg: &config.Config{
		Resolution: &config.Resolution{Org: "o", Roles: map[config.Role]config.Source{
			config.RoleWiki: {Name: "w", Kind: "confluence", Host: "wiki.example"},
		}},
	}}
	if got := cfEnv.wikiPageURL("", "12345"); got != "https://wiki.example/pages/viewpage.action?pageId=12345" {
		t.Errorf("Confluence page link is %q, and it must not have moved", got)
	}
}

// The same defect as the wiki page link, in the command people run most, and
// found the same way -- by running it against a real project rather than by
// any test. /browse/<key> is Jira's route and means nothing on GitLab.
func TestTheIssueLinkFollowsTheTrackerKind(t *testing.T) {
	glEnv, _ := gitlabExampleEnv(t)
	if got := glEnv.jiraURL("acme/group/sub/widgets#42"); got != "https://gitlab.example/acme/group/sub/widgets/-/issues/42" {
		t.Errorf("GitLab issue link is %q", got)
	}
	// A key that carries no project cannot be linked, and guessing one would
	// be a link to somebody else's issue 42.
	if got := glEnv.jiraURL("ACME-355"); got != "ACME-355" {
		t.Errorf("an unsplittable key gave %q, want it left alone", got)
	}

	jiraEnv := &Env{Opts: &Options{}, Cfg: &config.Config{
		Resolution: &config.Resolution{Org: "o", Roles: map[config.Role]config.Source{
			config.RoleIssues: {Name: "j", Kind: "jira", Host: "jira.example"},
		}},
	}}
	if got := jiraEnv.jiraURL("ACME-355"); got != "https://jira.example/browse/ACME-355" {
		t.Errorf("Jira issue link is %q, and it must not have moved", got)
	}
}

// A GitLab issue ref and a change-request ref wear the same "#" to the
// grammar, which is source-blind by design. Resolving one to the wrong ENTITY
// is the worst failure in this phase -- `antler show <issue ref>` printed a merge
// request, silently, and no test noticed because no test had a GitLab issues
// role to mint one from.
func TestAGitLabIssueRefIsNotReadAsAChangeRequest(t *testing.T) {
	env, _ := gitlabExampleEnv(t)
	src, err := env.issuesSource()
	if err != nil {
		t.Fatal(err)
	}

	r, err := ref.Parse(src.Name + ":acme/widgets#42")
	if err != nil {
		t.Fatal(err)
	}
	// The grammar's own answer, which is right for every other source and is
	// asserted here so the premise cannot quietly move.
	if r.Kind != ref.PR {
		t.Fatalf("the grammar reads %q as %q; this test exists because it reads it as a change request", r, r.Kind)
	}
	if !env.issueRefOnGitLab(r) {
		t.Error("a # ref on a GitLab issues source must be read as an issue")
	}

	// A merge request on the same source wears "!", which is GitLab's own
	// notation and must keep meaning a merge request.
	mr, err := ref.Parse(src.Name + ":acme/widgets!42")
	if err != nil {
		t.Fatal(err)
	}
	if env.issueRefOnGitLab(mr) {
		t.Error("a ! ref was read as an issue")
	}

	// A ref naming some OTHER source is not this source's issue, whatever
	// sigil it wears.
	other, _ := ref.Parse("some-bitbucket:PROJ/repo#823")
	if env.issueRefOnGitLab(other) {
		t.Error("a ref from another source was claimed as a GitLab issue")
	}
}

// The state key for a GitLab issue must be the SAME string however it is
// reached, or a watch never clears. Upper-casing was unconditional, which is
// invisible on a Jira key and destroys a GitLab one.
func TestAGitLabIssueMintsOneStateKeyHoweverItIsReached(t *testing.T) {
	env, _ := gitlabExampleEnv(t)
	src, err := env.issuesSource()
	if err != nil {
		t.Fatal(err)
	}

	// The project path must survive VERBATIM. Asserting only that the whole
	// key is not all-upper is not enough and was the first version of this
	// test: ref.Ref.String() prefixes the source name, which is already
	// lower-case, so a fully upper-cased ID still fails that check to pass.
	// The planted defect slipped straight through it.
	direct := issueRefKey(src, "acme/widgets#42")
	if want := src.Name + ":acme/widgets#42"; direct != want {
		t.Errorf("issueRefKey minted %q, want %q -- a GitLab project path is not a Jira key", direct, want)
	}
	viaRef, err := env.notifRef(flagLookup{fs: pflag.NewFlagSet("t", pflag.ContinueOnError)},
		src.Name+":acme/widgets#42")
	if err != nil {
		t.Fatal(err)
	}
	if viaRef != direct {
		t.Errorf("notifRef minted %q and issueRefKey minted %q; a watch stored under one\n"+
			"and marked under the other never clears", viaRef, direct)
	}

	// A Jira key is still upper-cased, which is what every existing mark on
	// disk was written with.
	jiraSrc := config.Source{Name: "j", Kind: "jira"}
	if got := issueRefKey(jiraSrc, "acme-355"); got != "j:ACME-355" {
		t.Errorf("Jira key minted %q, and that must not have moved", got)
	}
}

// The defect a live run found and the whole Go suite was green through.
//
// `antler issue` resolves --field NAMES before it fetches, and it did that
// through jiraClient() -- which goes through client(), which serves three
// Atlassian kinds and refuses a gitlab source by name. So every `antler issue`
// against GitLab failed with "this command cannot read yet", from a function
// that only exists to look up custom fields the source does not have. No test
// caught it because no test drove a GitLab issues role through it.
//
// The contract: a tracker with no custom fields answers "all absent", without
// an error and without opening a client.
func TestFieldNamesResolveToAbsentOnATrackerWithoutCustomFields(t *testing.T) {
	env, _ := gitlabExampleEnv(t)
	// A Store that fails every lookup: reaching a client at all is the defect.
	env.Store = secret.Fake{}

	want := []string{"Some Field", "Another One"}
	found, absent, err := env.resolveFieldNames(context.Background(), want)
	if err != nil {
		t.Fatalf("a tracker with no custom fields must answer, not fail: %v", err)
	}
	if len(found) != 0 {
		t.Errorf("resolved %+v against a tracker that has no custom fields", found)
	}
	if strings.Join(absent, ",") != strings.Join(want, ",") {
		t.Errorf("absent is %v, want every name asked for", absent)
	}

	if !pkgclient.KindHasCustomFields("jira") {
		t.Error("jira has custom fields, and the Jira path must still resolve them")
	}
	if pkgclient.KindHasCustomFields("gitlab") {
		t.Error("gitlab has no custom fields")
	}
}

// effWithRepos builds an effective config carrying one kind's repos setting,
// by writing a user config and loading it -- pkg/config's own accessors
// are unexported, and a test that reached around them would be asserting
// against a shape no real run produces.
func effWithRepos(t *testing.T, kind string, repos []string) *config.Effective {
	t.Helper()
	doc := map[string]any{}
	if len(repos) > 0 {
		doc[kind] = map[string]any{"repos": repos}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return c.Eff
}

// #209: --type selects among Confluence's space types. A GitLab wiki has
// none, so a type other than the default is refused rather than answered with
// a list that is not of that type; the default still lists, as before.
func TestAGitLabWikiRefusesASpaceType(t *testing.T) {
	env, repos := gitlabExampleEnv(t)
	var out bytes.Buffer
	env.Stdout = &out
	if err := runRegistered(t, env, spacesRegistration(), "--type", "personal"); err == nil ||
		!strings.Contains(err.Error(), "no space types") {
		t.Fatalf("err = %v, want the refusal by name", err)
	}
	if err := runRegistered(t, env, spacesRegistration()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), repos[0]) {
		t.Fatalf("the default listing lost its spaces:\n%s", out.String())
	}
}
