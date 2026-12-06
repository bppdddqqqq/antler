package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// listHarness points the ISSUES role at a test server and records what
// arrived -- the request line for a GET, the body for a POST.
//
// The request is the subject here, not the rendering. `antler issues` and `antler
// mine` build a filter, and the whole question this file settles is which
// FORM of that filter reaches the server: JQL for a tracker that has a query
// language, GitLab's own query parameters for one that has not. --dry-run
// cannot answer that (these are reads) and neither can a golden, so the test
// reads what was sent.
type listHarness struct {
	env    *Env
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	asked  []string
	bodies []string
}

func newListHarness(t *testing.T, kind string, repos []string, reply func(string) string) *listHarness {
	t.Helper()
	h := &listHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.asked = append(h.asked, r.URL.RequestURI())
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			h.bodies = append(h.bodies, string(b))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply(r.URL.EscapedPath())))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTLER_STATE", t.TempDir())

	cfg := &config.Config{Resolution: &config.Resolution{
		Org: "test-org",
		Roles: map[config.Role]config.Source{
			config.RoleIssues: {
				Name: "test-issues", Kind: kind,
				Host:          strings.TrimPrefix(srv.URL, "http://"),
				CredentialKey: "svc",
			},
		},
	}}
	cfg.Eff = effWithRepos(t, kind, repos)
	h.env = &Env{
		Opts: &Options{MaxChars: 6000}, Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		Cfg:             cfg,
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

func (h *listHarness) run(t *testing.T, reg registration, verb string, args ...string) error {
	t.Helper()
	root := &cobra.Command{Use: "antler", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&h.env.Opts.JSON, "json", false, "")
	root.PersistentFlags().BoolVar(&h.env.Opts.JSONRaw, "json-raw", false, "")
	root.PersistentFlags().IntVar(&h.env.Opts.MaxChars, "max-chars", 6000, "")
	sub := reg.build(h.env, reg.spec)
	root.AddCommand(sub)
	root.SetArgs(append([]string{verb}, args...))
	root.SetOut(h.stdout)
	root.SetErr(h.stderr)
	return root.Execute()
}

func gitlabListReply(path string) string {
	if strings.HasSuffix(path, "/user") {
		return `{"id":7,"username":"a.user","name":"A User"}`
	}
	if strings.Contains(path, "/projects/") && !strings.Contains(path, "/issues") {
		return `{"id":77,"issues_access_level":"enabled"}`
	}
	return `[]`
}

// `antler issues` against GitLab must reach GitLab's own Issues API with its own
// query parameters -- not a JQL string, which GitLab has no way to read.
func TestIssuesAgainstGitLabSendsGitLabsOwnFilters(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, gitlabListReply)
	if err := h.run(t, issuesRegistration(), "issues",
		"--assignee", "a.dev", "--sort", "priority", "-n", "7"); err != nil {
		t.Fatal(err)
	}
	got := h.asked[0]
	if !strings.HasPrefix(got, "/api/v4/projects/acme%2Fwidgets/issues?") {
		t.Fatalf("asked %q, want GitLab's own issues endpoint", got)
	}
	for _, want := range []string{"assignee_username=a.dev", "order_by=priority", "per_page=7"} {
		if !strings.Contains(got, want) {
			t.Errorf("asked %q, want it to carry %q", got, want)
		}
	}
	if strings.Contains(got, "jql") || strings.Contains(strings.Join(h.bodies, ""), "jql") {
		t.Errorf("a JQL string reached GitLab: %q %v", got, h.bodies)
	}
	// The line above the listing describes the filter that was actually
	// sent. Printing "jql:" here would name a language nothing ran.
	out := h.stdout.String()
	if strings.Contains(out, "jql:") {
		t.Errorf("output names jql against a tracker that has none:\n%s", out)
	}
	if !strings.Contains(out, "filter: project=acme/widgets") {
		t.Errorf("output does not describe the filter:\n%s", out)
	}
}

// `antler mine` resolves "me" through the ADAPTER, which asks GitLab who the
// credential is -- the CLI never fetches a login to pass back in.
func TestMineAgainstGitLabAsksForTheCredentialsOwnIssues(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, gitlabListReply)
	if err := h.run(t, mineRegistration(), "mine"); err != nil {
		t.Fatal(err)
	}
	var issuesReq string
	for _, a := range h.asked {
		if strings.Contains(a, "/issues") {
			issuesReq = a
		}
	}
	for _, want := range []string{"assignee_username=a.user", "state=opened"} {
		if !strings.Contains(issuesReq, want) {
			t.Errorf("asked %q, want it to carry %q", issuesReq, want)
		}
	}
	// --all drops the state filter rather than sending a different one:
	// "every state" is the absence of the filter, not a third value.
	h2 := newListHarness(t, "gitlab", []string{"acme/widgets"}, gitlabListReply)
	if err := h2.run(t, mineRegistration(), "mine", "--all"); err != nil {
		t.Fatal(err)
	}
	for _, a := range h2.asked {
		if strings.Contains(a, "/issues") && strings.Contains(a, "state=") {
			t.Errorf("--all still sent a state filter: %q", a)
		}
	}
}

// The Jira side must be UNCHANGED. Rerouting the two listings through a
// capability check is exactly the sort of change that quietly alters the
// query a working deployment has been sending for a year, so the JQL is
// asserted verbatim.
func TestIssuesAndMineAgainstJiraStillSendTheSameJQL(t *testing.T) {
	for _, c := range []struct {
		name string
		reg  registration
		verb string
		args []string
		want string
	}{
		{
			"issues", issuesRegistration(), "issues",
			[]string{"--project", "PROJ", "--assignee", "a.dev", "--sort", "priority"},
			`project = PROJ AND assignee = "a.dev" ORDER BY priority DESC`,
		},
		{
			"mine", mineRegistration(), "mine", nil,
			`assignee = currentUser() AND statusCategory != Done ORDER BY updated DESC`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newListHarness(t, "jira", nil, func(string) string {
				return `{"issues":[],"total":0}`
			})
			if err := h.run(t, c.reg, c.verb, c.args...); err != nil {
				t.Fatal(err)
			}
			// The body is decoded rather than substring-matched: a JQL
			// clause carries double quotes, which JSON escapes, so a
			// Contains against the raw bytes fails on exactly the queries
			// worth checking. The first version of this test did that and
			// failed on the assignee clause.
			var sent struct {
				JQL string `json:"jql"`
			}
			if err := json.Unmarshal([]byte(strings.Join(h.bodies, "")), &sent); err != nil {
				t.Fatalf("Jira received %q, which is not the search body: %v", h.bodies, err)
			}
			if sent.JQL != c.want {
				t.Errorf("Jira received JQL %q, want %q", sent.JQL, c.want)
			}
			// And the line above the listing still names JQL, which is what
			// it has always printed.
			if !strings.Contains(h.stdout.String(), "jql: "+c.want) {
				t.Errorf("output lost the jql line:\n%s", h.stdout.String())
			}
		})
	}
}

// antler issue query sends GLQL to a GitLab tracker verbatim, and decodes the
// work items it answers with into rows keyed <path>#<iid> (#162). The node is
// the shape measured on gitlab.com.
func TestIssueQuerySendsGLQLToGitLab(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, func(path string) string {
		return `{"success":true,"data":{"count":1,"nodes":[{"iid":"7","title":"A bug",` +
			`"state":"OPEN","updatedAt":"2026-09-23T00:00:00Z","project":{"fullPath":"acme/widgets"}}]}}`
	})
	query := `project = "acme/widgets" AND state = opened`
	if err := h.run(t, queryRegistration(), "query", query); err != nil {
		t.Fatal(err)
	}
	if len(h.asked) != 1 || h.asked[0] != "/api/v4/glql" {
		t.Fatalf("asked %v, want one POST to /api/v4/glql", h.asked)
	}
	var body struct {
		YAML string `json:"glql_yaml"`
	}
	if err := json.Unmarshal([]byte(h.bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.YAML, `query: "project = \"acme/widgets\" AND state = opened"`+"\n") {
		t.Errorf("the query was not sent verbatim:\n%s", body.YAML)
	}
	if !strings.Contains(h.stdout.String(), "acme/widgets#7") {
		t.Errorf("output lacks the row's key:\n%s", h.stdout.String())
	}
}
