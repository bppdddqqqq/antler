package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// newCodeWriteHarness is newWriteHarness for a code source of any kind: the
// same recording and routing, a resolution whose code role is that kind, and
// the one repository given. newWriteHarness is Bitbucket-only by
// construction -- its config is a bitbucket block and an X-AUSERNAME header
// -- which is why no test had driven pr create anywhere else (#89).
func newCodeWriteHarness(t *testing.T, kind, repo string, routes map[string]http.HandlerFunc) *writeHarness {
	t.Helper()
	h := &writeHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := new(bytes.Buffer)
		if r.Body != nil {
			buf.ReadFrom(r.Body)
		}
		h.requests = append(h.requests, recordedRequest{r.Method, r.URL.Path, r.URL.Query(), buf.Bytes()})
		if fn, ok := routes[r.Method+" "+r.URL.Path]; ok {
			w.Header().Set("Content-Type", "application/json")
			fn(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTLER_STATE", t.TempDir())
	cfg := &config.Config{Resolution: &config.Resolution{
		Org: "test-org",
		Roles: map[config.Role]config.Source{
			config.RoleCode: {Name: "test-code", Kind: kind,
				Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "svc"},
		},
	}}
	cfg.Eff = effWithRepos(t, kind, []string{repo})
	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000}, Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

// On a GitLab source pr create opens a merge request, targeting the branch
// the project itself names as default. It used to refuse before asking
// anything, because it opened Bitbucket's client unconditionally for the
// default branch, the reviewer groups and the default reviewers (#89).
func TestCreateOpensAMergeRequestOnGitLab(t *testing.T) {
	h := newCodeWriteHarness(t, "gitlab", "acme/widgets", map[string]http.HandlerFunc{
		// A non-master default, so the assertion can only pass if this route
		// supplied --to rather than the "master" fallback.
		"GET /api/v4/projects/acme/widgets": serve([]byte(`{"id": 7, "default_branch": "main"}`)),

		"GET /api/v4/projects/acme/widgets/repository/branches/feature/x": serve([]byte(`{"name": "feature/x"}`)),

		"GET /api/v4/user": serve([]byte(`{"id": 1, "username": "me.dev"}`)),

		"POST /api/v4/projects/acme/widgets/merge_requests": serve([]byte(`{"iid": 12, "title": "Add the thing",
		  "state": "opened", "source_branch": "feature/x", "target_branch": "main",
		  "author": {"username": "me.dev"}, "reviewers": [], "web_url": "https://code.example.invalid/acme/widgets/-/merge_requests/12"}`)),
	})
	if err := h.run(t, prCreateRegistration(), "create", "--from", "feature/x",
		"--title", "Add the thing", "-d", "why", "--yes"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
		t.Fatal(err)
	}
	if body["source_branch"] != "feature/x" || body["target_branch"] != "main" || body["title"] != "Add the thing" {
		t.Errorf("POST body = %v, want feature/x -> main titled %q", body, "Add the thing")
	}
	for _, r := range h.requests {
		if strings.HasPrefix(r.Path, "/rest/") {
			t.Errorf("asked a Bitbucket path on a GitLab source: %s %s", r.Method, r.Path)
		}
	}
	if !strings.Contains(h.stdout.String(), "#12") {
		t.Errorf("closing line does not name the merge request:\n%s", h.stdout.String())
	}
	if strings.Contains(h.stderr.String(), "Bitbucket") {
		t.Errorf("stderr talks about Bitbucket on a GitLab source:\n%s", h.stderr.String())
	}
}

// GitHub's head and base are branch names. The intent carries full refs, which
// is what Bitbucket reads, so GitHub's adapter strips the prefix as GitLab's
// always has -- and the default branch is the repository's own.
func TestCreateSendsBranchNamesToGitHub(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "acme/widgets", map[string]http.HandlerFunc{
		"GET /repos/acme/widgets": serve([]byte(`{"default_branch": "trunk"}`)),

		"GET /repos/acme/widgets/branches/feature/x": serve([]byte(`{"name": "feature/x"}`)),

		"GET /user": serve([]byte(`{"login": "me-dev"}`)),

		"POST /repos/acme/widgets/pulls": serve([]byte(`{"number": 5, "title": "Add the thing", "state": "open",
		  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "me-dev"},
		  "html_url": "https://github.com/acme/widgets/pull/5"}`)),
	})
	if err := h.run(t, prCreateRegistration(), "create", "--from", "feature/x",
		"--title", "Add the thing", "--yes"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
		t.Fatal(err)
	}
	if body["head"] != "feature/x" || body["base"] != "trunk" {
		t.Errorf("POST body = %v, want head feature/x and base trunk -- branch names, not refs", body)
	}
}

// --reviewer-group names a concept GitLab does not have, so it is refused by
// name before any request, instead of reaching Bitbucket's endpoint through a
// client that cannot open, or answering "Available: (none)".
func TestAReviewerGroupIsRefusedByNameWhereTheHostHasNone(t *testing.T) {
	for _, reg := range []struct {
		name string
		args []string
	}{
		{"create", []string{"--from", "feature/x", "--reviewer-group", "backend", "--yes"}},
		{"edit", []string{"12", "--reviewer-group", "backend", "--yes"}},
	} {
		t.Run(reg.name, func(t *testing.T) {
			h := newCodeWriteHarness(t, "gitlab", "acme/widgets", nil)
			r := prCreateRegistration()
			if reg.name == "edit" {
				r = prEditRegistration()
			}
			err := h.run(t, r, reg.name, reg.args...)
			if !errors.Is(err, errNoReviewerGroups) {
				t.Fatalf("err = %v, want errNoReviewerGroups", err)
			}
			if len(h.requests) != 0 {
				t.Errorf("asked %d requests before refusing, want 0", len(h.requests))
			}
		})
	}
}

// With no reviewer named, Bitbucket's default reviewers are asked for through
// the adapter -- the repository's numeric id, then the plugin's endpoint with
// both refs -- and put on the request. The id is sent as an integer: the
// adapter decodes JSON numbers as float64, and a naive format of one past a
// million is "1.234567e+06".
func TestCreateAddsBitbucketsDefaultReviewers(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects": serve([]byte(`{"values":[]}`)),

		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches/default": serve(
			[]byte(`{"id":"refs/heads/develop","displayId":"develop"}`)),

		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches": serve(
			[]byte(`{"values":[{"displayId":"feature/x","id":"refs/heads/feature/x"}]}`)),

		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups": serve([]byte(`[]`)),

		"GET /rest/api/1.0/projects/PROJ/repos/repo-one": serve([]byte(`{"id": 1234567, "slug": "repo-one"}`)),

		"GET /rest/default-reviewers/1.0/projects/PROJ/repos/repo-one/reviewers": serve([]byte(`[{"name": "c.dev"}]`)),

		"GET /rest/api/1.0/users/c.dev": serve([]byte(`{"name":"c.dev","displayName":"C Dev","emailAddress":"c@example.invalid","active":true}`)),

		"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"id":856,"version":0,"state":"OPEN","title":"t","draft":false,
			  "fromRef":{"displayId":"feature/x","id":"refs/heads/feature/x"},"toRef":{"displayId":"develop","id":"refs/heads/develop"},
			  "author":{"user":{"name":"pat.sample"}},"reviewers":[{"user":{"name":"c.dev"},"status":"UNAPPROVED"}],"links":{"self":[{"href":"http://x/pr/856"}]}}`)),
	})
	if err := h.run(t, prCreateRegistration(), "create", "--repo", "repo-one", "--from", "feature/x",
		"--title", "t", "--yes"); err != nil {
		t.Fatal(err)
	}
	var asked *recordedRequest
	for i, r := range h.requests {
		if strings.HasPrefix(r.Path, "/rest/default-reviewers/") {
			asked = &h.requests[i]
		}
	}
	if asked == nil {
		t.Fatal("the default reviewers were never asked for")
	}
	for k, want := range map[string]string{
		"sourceRepoId": "1234567", "targetRepoId": "1234567",
		"sourceRefId": "refs/heads/feature/x", "targetRefId": "refs/heads/develop",
	} {
		if got := asked.Query.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
		t.Fatal(err)
	}
	if names := reviewerNames(t, body); len(names) != 1 || names[0] != "c.dev" {
		t.Errorf("reviewers on the wire: %v, want the default reviewer c.dev", names)
	}
}

// The reviewer warning asks Bitbucket's directory, reached through Bitbucket's
// client; on any other code host every login used to come back "unknown" and
// be reported under a warning about what Bitbucket rejects.
func TestTheReviewerWarningIsSilentWithoutABitbucketDirectory(t *testing.T) {
	h := newCodeWriteHarness(t, "gitlab", "acme/widgets", nil)
	h.env.warnReviewers(context.Background(), []string{"b.dev"})
	if s := h.stderr.String(); s != "" {
		t.Errorf("warned on a GitLab source:\n%s", s)
	}
	if len(h.requests) != 0 {
		t.Errorf("asked %d requests, want 0", len(h.requests))
	}
}

// --reviewer-group on Bitbucket reads the groups once, through the adapter's
// paged-response parse, and puts every member on the POST; an unknown group
// is refused with the real ones listed, before anything is sent. Both halves
// moved in #89 -- groupMembers became a pure function over the adapter's
// answer -- on a path no Bitbucket write has ever exercised live (#78).
func TestAReviewerGroupOnBitbucketAddsItsMembersFromOneRead(t *testing.T) {
	routes := func() map[string]http.HandlerFunc {
		return map[string]http.HandlerFunc{
			"GET /rest/api/1.0/projects": serve([]byte(`{"values":[]}`)),

			"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches/default": serve(
				[]byte(`{"id":"refs/heads/master","displayId":"master"}`)),

			"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches": serve(
				[]byte(`{"values":[{"displayId":"feature/x","id":"refs/heads/feature/x"}]}`)),

			"GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups": serve([]byte(`{"values":[
			  {"name":"backend","users":[{"name":"d.dev"},{"name":"e.dev"}]},
			  {"name":"frontend","users":[{"name":"f.dev"}]}]}`)),

			"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": serve([]byte(`{"id":857,"version":0,"state":"OPEN","title":"t","draft":false,
			  "fromRef":{"displayId":"feature/x","id":"refs/heads/feature/x"},"toRef":{"displayId":"master","id":"refs/heads/master"},
			  "author":{"user":{"name":"pat.sample"}},"reviewers":[],"links":{"self":[{"href":"http://x/pr/857"}]}}`)),
		}
	}
	h := newWriteHarness(t, routes())
	if err := h.run(t, prCreateRegistration(), "create", "--repo", "repo-one", "--from", "feature/x",
		"--title", "t", "--reviewer-group", "backend", "--yes"); err != nil {
		t.Fatal(err)
	}
	groupReads := 0
	for _, r := range h.requests {
		if strings.HasSuffix(r.Path, "/settings/reviewer-groups") {
			groupReads++
		}
	}
	if groupReads != 1 {
		t.Errorf("read the reviewer groups %d times, want once", groupReads)
	}
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
		t.Fatal(err)
	}
	if names := reviewerNames(t, body); strings.Join(names, ",") != "d.dev,e.dev" {
		t.Errorf("reviewers on the wire: %v, want backend's members d.dev,e.dev", names)
	}

	h = newWriteHarness(t, routes())
	err := h.run(t, prCreateRegistration(), "create", "--repo", "repo-one", "--from", "feature/x",
		"--title", "t", "--reviewer-group", "ops", "--yes")
	want := "no reviewer group 'ops' in PROJ/repo-one. Available: backend, frontend"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if n := h.count("POST"); n != 0 {
		t.Errorf("sent %d POSTs after refusing an unknown group, want 0", n)
	}
}

// --draft is a create that reviewers are not yet asked to read (#217). It
// used to be a create and then pr edit --draft, by which time the create had
// already gone out as ready. Each host spells a draft its own way: Bitbucket
// and GitHub a field, GitLab a title prefix.
func TestCreateWithDraftSendsEachHostsDraftSpelling(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		routes map[string]http.HandlerFunc
		check  func(body map[string]any) bool
	}{
		{"github", map[string]http.HandlerFunc{
			"GET /repos/acme/widgets":                    serve([]byte(`{"default_branch": "trunk"}`)),
			"GET /repos/acme/widgets/branches/feature/x": serve([]byte(`{"name": "feature/x"}`)),
			"GET /user": serve([]byte(`{"login": "me-dev"}`)),
			"POST /repos/acme/widgets/pulls": serve([]byte(`{"number": 5, "title": "T", "state": "open", "draft": true,
			  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "me-dev"}}`)),
		}, func(b map[string]any) bool { return b["draft"] == true }},
		{"gitlab", map[string]http.HandlerFunc{
			"GET /api/v4/projects/acme/widgets":                               serve([]byte(`{"id": 7, "default_branch": "main"}`)),
			"GET /api/v4/projects/acme/widgets/repository/branches/feature/x": serve([]byte(`{"name": "feature/x"}`)),
			"GET /api/v4/user": serve([]byte(`{"id": 1, "username": "me.dev"}`)),
			"POST /api/v4/projects/acme/widgets/merge_requests": serve([]byte(`{"iid": 12, "title": "Draft: T",
			  "state": "opened", "source_branch": "feature/x", "target_branch": "main", "author": {"username": "me.dev"}}`)),
		}, func(b map[string]any) bool { return b["title"] == "Draft: T" }},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newCodeWriteHarness(t, tc.kind, "acme/widgets", tc.routes)
			if err := h.run(t, prCreateRegistration(), "create", "--from", "feature/x",
				"--title", "T", "--draft", "--yes"); err != nil {
				t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
			}
			var body map[string]any
			if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
				t.Fatal(err)
			}
			if !tc.check(body) {
				t.Errorf("POST body = %v, does not ask for a draft", body)
			}
			if !strings.Contains(h.stdout.String(), "CREATE a DRAFT pull request") {
				t.Errorf("confirmation does not say it is a draft:\n%s", h.stdout.String())
			}
		})
	}
}

// A GitLab create naming a reviewer GitLab does not know is refused by name,
// and under --dry-run too: the refusal comes before anything is sent, so the
// dry run shows it rather than a request without that reviewer in it.
func TestCreateOnGitLabRefusesAReviewerItCannotResolveEvenUnderDryRun(t *testing.T) {
	h := newCodeWriteHarness(t, "gitlab", "acme/widgets", map[string]http.HandlerFunc{
		"GET /api/v4/projects/acme/widgets":                               serve([]byte(`{"id": 7, "default_branch": "main"}`)),
		"GET /api/v4/projects/acme/widgets/repository/branches/feature/x": serve([]byte(`{"name": "feature/x"}`)),
		"GET /api/v4/user": serve([]byte(`{"id": 1, "username": "me.dev"}`)),
		"GET /api/v4/users": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("username") == "b.dev" {
				w.Write([]byte(`[{"id": 12, "username": "b.dev"}]`))
				return
			}
			w.Write([]byte(`[]`))
		},
	})
	err := h.run(t, prCreateRegistration(), "create", "--from", "feature/x",
		"--title", "Add the thing", "-d", "why", "--reviewer", "b.dev", "--reviewer", "ghost.dev", "--dry-run")
	if err == nil || !strings.Contains(err.Error(), `"ghost.dev"`) {
		t.Fatalf("err = %v, want a refusal naming ghost.dev", err)
	}
	if strings.Contains(h.stdout.String(), "[dry-run] POST") {
		t.Errorf("the dry run printed a request without the reviewer:\n%s", h.stdout.String())
	}
	for _, r := range h.requests {
		if r.Method == "POST" {
			t.Errorf("sent %s %s", r.Method, r.Path)
		}
	}
}
