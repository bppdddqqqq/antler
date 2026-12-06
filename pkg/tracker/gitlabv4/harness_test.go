package gitlabv4

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The project names in these tests are invented. The shipped GitLab profile is
// confidential, so its host, credential key and repositories are terms the
// boundary scanner looks for in Go source -- a test that named the real one
// would fail that check, and rightly.
const (
	oneProject   = "acme/widgets"
	deepProject  = "acme/group/sub/widgets"
	otherProject = "acme/gadgets"
)

// serve follows the shape pkg/tracker/jirav2 and pkg/wiki/
// confluencev1 already use: one handler, the asked-for paths recorded,
// because a test that only counts results passes under an implementation that
// asked the wrong server for them.
func serve(t *testing.T, projects []string, h http.HandlerFunc) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Kind: "gitlab",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
	}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "src", projects), &asked
}

// body is serve for the common case: one canned response, any request.
func body(t *testing.T, projects []string, payload string) (*Adapter, *[]string) {
	t.Helper()
	return serve(t, projects, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	})
}

// oneIssue is the shape a real GET /projects/:p/issues/:iid returned, cut to
// the fields this adapter reads plus two it deliberately ignores.
const oneIssue = `{
  "id": 9910001, "iid": 42, "project_id": 77,
  "title": "Sorting drops the last row",
  "description": "## Steps\n\n- open the grid\n- sort by name\n\n!not-an-image!",
  "state": "opened",
  "issue_type": "issue",
  "labels": ["bug", "grid"],
  "milestone": {"id": 5, "title": "2026.10"},
  "author": {"id": 3, "username": "r.reporter", "name": "R Reporter", "state": "active"},
  "assignees": [{"id": 4, "username": "a.assignee", "name": "A Assignee", "state": "active"}],
  "assignee": {"id": 4, "username": "a.assignee", "name": "A Assignee", "state": "active"},
  "created_at": "2026-09-01T08:15:00.000Z",
  "updated_at": "2026-09-19T11:02:33.000Z",
  "upvotes": 2, "downvotes": 0,
  "user_notes_count": 3,
  "weight": 3, "health_status": "on_track",
  "references": {"short": "#42", "relative": "#42", "full": "acme/widgets#42"},
  "web_url": "https://example.invalid/acme/widgets/-/issues/42"
}`
