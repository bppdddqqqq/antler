package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// issuesHarness points a real Env's `issues` role at an httptest server and
// counts what reaches it. The count is the point: a refusal and a request that
// merely failed are the same error to a caller, and this listing's defect was
// that it SENT something -- `project = ` with nothing after it -- rather than
// declining to build it.
func newIssuesHarness(t *testing.T, project string) (*Env, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"issues": [], "total": 0, "values": []}`)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")

	// The shipped profile carries defaults.jira.project, and TestMain selects
	// it for the whole package -- so a test about a MISSING project has to
	// name a profile that declares none, or it silently grades a configured
	// one instead. That is the shape this fixture reproduces: an organisation
	// compounding several internal projects, which has no single key.
	abs, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "profiles", "noproject"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", abs)
	t.Setenv("ANTLER_PROJECT", "noproject-example")

	section := ""
	if project != "" {
		section = fmt.Sprintf(`"jira": {"project": %q},`, project)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("{%s\"targets\": []}", section)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := cfg.Resolution.Source(config.RoleIssues)
	if !ok {
		t.Fatal("the fixture profile did not fill the issues role")
	}
	s.Host, s.CredentialKey, s.Kind = host, "svc", "jira"
	cfg.Resolution.Roles[config.RoleIssues] = s
	return &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: &strings.Builder{}, Stderr: &strings.Builder{},
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}, &calls
}

// The harness is only a test of anything if it really produces the state it
// claims. An earlier version of it did not: TestMain selects the shipped
// profile for this package, whose organisation carries a default project, so
// every "no project" case silently graded that project instead. This pins the
// precondition the four tests below rest on.
func TestTheNoProjectHarnessReallyHasNoProject(t *testing.T) {
	env, _ := newIssuesHarness(t, "")
	if got := env.jiraProject(""); got != "" {
		t.Fatalf("the harness resolved project %q; these tests need none configured", got)
	}
	env2, _ := newIssuesHarness(t, "CONFIGURED")
	if got := env2.jiraProject(""); got != "CONFIGURED" {
		t.Fatalf("the harness ignored a configured project, resolving %q", got)
	}
}

// The defect in #83: with no project configured and no --project, issuesJQL
// interpolated the empty string and produced `project = `, which the server
// answers with a syntax error naming neither the project nor the config. The
// listing must refuse before it sends anything.
func TestAnIssuesListingWithNoProjectRefusesInsteadOfSendingAnEmptyClause(t *testing.T) {
	env, calls := newIssuesHarness(t, "")
	iq, err := issuesFilter(nil, false, "", false, "updated")
	if err != nil {
		t.Fatalf("building the filter should not itself fail: %v", err)
	}
	_, _, _, _, err = env.searchIssues(context.Background(), iq, 20)
	if err == nil {
		t.Fatal("a listing with no project was not refused")
	}
	if !strings.Contains(err.Error(), "--project") {
		t.Errorf("refusal %q does not tell the user how to supply a project", err)
	}
	if *calls != 0 {
		t.Errorf("the listing sent %d request(s); it must refuse before sending", *calls)
	}
}

// The counterpart rail: `mine` has never needed a project -- pkg/client's MineJQL adds the
// clause only when there is one -- so the guard must not reach it.
func TestMineIsNotRefusedWhenNoProjectIsConfigured(t *testing.T) {
	env, calls := newIssuesHarness(t, "")
	iq := pkgclient.MineFilter(false, "", "")
	if _, _, _, _, err := env.searchIssues(context.Background(), iq, 20); err != nil {
		t.Fatalf("mine needs no project and must not be refused: %v", err)
	}
	if *calls == 0 {
		t.Error("mine refused to send anything; the guard reached a listing it does not govern")
	}
}

// #83's two siblings, named in the issue: both take jiraProject's value and
// neither checked it. `issue fields` built
// /rest/api/2/issue/createmeta//issuetypes -- note the double slash -- after
// printing a header reading "issue types in :". `issue create` built
// {"project": {"key": ""}}, which is a write.
func TestIssueFieldsRefusesWhenNoProjectIsConfigured(t *testing.T) {
	env, calls := newIssuesHarness(t, "")
	var out strings.Builder
	env.Stdout = &out
	err := runIssueFields(env, Spec{}, flagLookup{}, nil)
	if err == nil {
		t.Fatal("issue fields with no project was not refused")
	}
	if !strings.Contains(err.Error(), "--project") {
		t.Errorf("refusal %q does not tell the user how to supply a project", err)
	}
	if strings.Contains(out.String(), "issue types in :") {
		t.Errorf("a header was printed for an empty project: %q", out.String())
	}
	if *calls != 0 {
		t.Errorf("issue fields sent %d request(s); it must refuse before sending", *calls)
	}
}

func TestIssueCreateRefusesWhenNoProjectIsConfigured(t *testing.T) {
	env, calls := newIssuesHarness(t, "")
	err := runIssueCreate(env, Spec{}, flagLookup{}, nil)
	if err == nil {
		t.Fatal("issue create with no project was not refused")
	}
	if !strings.Contains(err.Error(), "--project") {
		t.Errorf("refusal %q does not tell the user how to supply a project", err)
	}
	if *calls != 0 {
		t.Errorf("issue create sent %d request(s); a write must refuse before sending", *calls)
	}
}

// The guard must not fire when a project IS configured -- a refusal that
// over-fires is a worse defect than the one it replaced, because it takes a
// working command away.
func TestAListingWithAConfiguredProjectIsNotRefused(t *testing.T) {
	env, calls := newIssuesHarness(t, "CONFIGURED")
	iq, err := issuesFilter(env.jiraProjects(""), false, "", false, "updated")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, shown, err := env.searchIssues(context.Background(), iq, 20); err != nil {
		t.Fatalf("a listing with a configured project was refused: %v", err)
	} else if !strings.Contains(shown, "project = CONFIGURED") {
		t.Errorf("the query does not name the configured project: %q", shown)
	}
	if *calls == 0 {
		t.Error("nothing was sent for a listing that should have run")
	}
}
