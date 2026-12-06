package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// writeHarness is the general shape prEditHarness (write_pr_edit_test.go) grew
// out of: a real Env pointed at a local httptest server, so a write's request
// is asserted rather than the body a command merely built. newPREditHarness is
// now a thin wrapper over this with its three routes -- see below.
type writeHarness struct {
	env      *Env
	stdout   *bytes.Buffer
	stderr   *bytes.Buffer
	requests []recordedRequest
	// me is the X-AUSERNAME the server hands back for Me() and for the
	// rail-11 PUT echo -- the fixture's author placeholder by default,
	// overridable to any other fixture login to exercise a caller who is a
	// reviewer rather than the author.
	me string
}

type recordedRequest struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte
}

// serve answers 200, application/json, with body -- the shape most routes
// need; a route that must inspect or record the request body writes its own
// http.HandlerFunc instead.
func serve(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}
}

// asMap narrows an any decoded from JSON down to the object it is expected to
// be, or nil -- for reading a nested field off a POST body the test decoded
// generically.
func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

// newWriteHarness routes "<METHOD> <path>" to a handler and records every
// request, query included. A path this test did not declare a route for
// answers 404, so a test cannot pass by accident on a request it never
// examined. It remembers exactly one repository, "repo-one" -- see
// newWriteHarnessRepos for a caller that needs more than one.
func newWriteHarness(t *testing.T, routes map[string]http.HandlerFunc) *writeHarness {
	t.Helper()
	return newWriteHarnessRepos(t, []string{"repo-one"}, routes)
}

// newWriteHarnessRepos is newWriteHarness with the remembered repository list
// under the caller's control. newWriteHarness itself always remembers exactly
// one, which cannot exercise a listing that walks SEVERAL -- the shape
// TestMineOnBitbucketWithTwoRemoteReposCarriesTheFilterOnBoth needs, to grade that a
// filter answered once (Me() is memoised) is still sent on every repo's own
// request and not only the first.
func newWriteHarnessRepos(t *testing.T, repos []string, routes map[string]http.HandlerFunc) *writeHarness {
	t.Helper()
	h := &writeHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, me: "pat.sample"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := []byte{}
		if r.Body != nil {
			buf := new(bytes.Buffer)
			buf.ReadFrom(r.Body)
			body = buf.Bytes()
		}
		h.requests = append(h.requests, recordedRequest{r.Method, r.URL.Path, r.URL.Query(), body})
		w.Header().Set("X-AUSERNAME", h.me)
		if fn, ok := routes[r.Method+" "+r.URL.Path]; ok {
			// Content-Type is set here, not unconditionally above, so an
			// unrouted request falls through to http.NotFound's own
			// text/plain body untouched -- claiming application/json for a
			// 404 page would make the failure surface as an unreadable JSON
			// decode error instead of the plain "antler: 404 <path>" one.
			w.Header().Set("Content-Type", "application/json")
			fn(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	reposJSON, err := json.Marshal(repos)
	if err != nil {
		t.Fatal(err)
	}
	// The config goes through config.Load rather than being built by hand, so
	// the effective map the command bodies actually read is the real one.
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{
	  "bitbucket": {"project": "PROJ", "repos": %s},
	  "targets": [{"name": "bitbucket", "host": %q, "credentialKey": "svc", "kind": "bitbucket"}]
	}`, reposJSON, host)), 0o600); err != nil {
		t.Fatal(err)
	}
	// Assembled the way the tool assembles it, so the command reaches its
	// source through the resolution rather than through a hand-built target
	// list -- otherwise this would keep passing after the role helpers stopped
	// working.
	t.Setenv("ANTLER_CONFIG", path)
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	// Point the code role at the local httptest server rather than the real
	// host, keeping every other part of the resolution intact.
	if s, ok := cfg.Resolution.Source(config.RoleCode); ok {
		s.Host, s.CredentialKey = host, "svc"
		cfg.Resolution.Roles[config.RoleCode] = s
	}
	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

// run builds a throwaway root carrying only the persistent flags a real `antler`
// root would (--json, --json-raw, --max-chars) bound at Env.Opts, the same
// fields jsonMode() reads (see modelHarness.run, pr_model_test.go). verb is the
// built command's own Use (its bare verb, e.g. "merge"), since a grouped
// registration's Use is never its retired flat name.
func (h *writeHarness) run(t *testing.T, reg registration, verb string, args ...string) error {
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

// one returns the one request of that method, and fails if there was not
// exactly one -- the same shape prEditHarness.sent grades a PUT with, made
// general so every write test can grade its own verb.
func (h *writeHarness) one(t *testing.T, method string) recordedRequest {
	t.Helper()
	var found []recordedRequest
	for _, r := range h.requests {
		if r.Method == method {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d %s requests, want 1", len(found), method)
	}
	return found[0]
}

// count is how many requests of that method were made -- for asserting that a
// refusal happened before anything was sent, where "zero" is the interesting
// answer rather than "exactly one".
func (h *writeHarness) count(method string) int {
	n := 0
	for _, r := range h.requests {
		if r.Method == method {
			n++
		}
	}
	return n
}

// prEditHarness is newWriteHarness pinned to pr-edit's own routes -- PUT
// echoes what it was sent, /reviewer-groups and /projects (Me()) both answer
// empty, and the PR fetch (asked twice: once by the command, once by EditPR's
// own rail-11 re-read) answers the fixture PR. Kept as its own type because
// its tests reach into it as *prEditHarness (h.me, h.sent, h.run without a
// registration/verb pair). h.me itself needs no route of its own: the
// X-AUSERNAME header newWriteHarness sets on every response already reads it
// fresh at request time, which is what lets a test flip it after construction.
type prEditHarness struct {
	*writeHarness
}

func newPREditHarness(t *testing.T, pr []byte) *prEditHarness {
	t.Helper()
	var h *writeHarness
	h = newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854":        serve(pr),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups": serve([]byte(`[]`)),
		"GET /rest/api/1.0/projects":                                              serve([]byte(`{"values":[]}`)),
		"PUT /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854": func(w http.ResponseWriter, r *http.Request) {
			// The server's answer echoes what it was sent, which is what the
			// closing lines report -- so a wrong request produces a wrong
			// report rather than a plausible one. h.requests already carries
			// this exact request: newWriteHarness records it before invoking
			// the route.
			w.Write(h.requests[len(h.requests)-1].Body)
		},
	})
	return &prEditHarness{h}
}

func (h *prEditHarness) run(t *testing.T, args ...string) error {
	t.Helper()
	reg := prEditRegistration()
	cmd := reg.build(h.env, reg.spec)
	cmd.SetArgs(args)
	cmd.SetOut(h.stdout)
	cmd.SetErr(h.stderr)
	return cmd.Execute()
}
