package cli

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// multiorgServer is one httptest server standing in for EVERY host a
// multi-organisation project names: each client is dialled to it whatever
// its hostname, and each request is recorded under the Host it was sent to.
// That is what lets a test say which organisation's server a write reached,
// rather than only that something answered.
type multiorgServer struct {
	hosts []string // one per request, in order
	paths []string
}

func (m *multiorgServer) requestsTo(host string) int {
	n := 0
	for _, h := range m.hosts {
		if h == host {
			n++
		}
	}
	return n
}

// multiorgEnv is the configuration assembled in the working directory --
// narrowed to forOrg when it is set -- on an Env whose every client reaches
// one local server answering GitHub's issue read and comment post.
func multiorgEnv(t *testing.T, forOrg string) (*Env, *multiorgServer, *bytes.Buffer) {
	t.Helper()
	return multiorgEnvWith(t, forOrg, nil)
}

// multiorgEnvWith is multiorgEnv with routes of the test's own, keyed
// "<host> <METHOD> <path>" and tried before the default answers, so a test
// can make two hosts say different things.
func multiorgEnvWith(t *testing.T, forOrg string, routes map[string]http.HandlerFunc) (*Env, *multiorgServer, *bytes.Buffer) {
	t.Helper()
	// Non-loopback hostnames are paced, and the pacing is the machine's: keep
	// its bucket files out of the developer's cache.
	t.Setenv("ANTLER_CACHE", t.TempDir())
	m := &multiorgServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.hosts = append(m.hosts, r.Host)
		m.paths = append(m.paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if fn, ok := routes[r.Host+" "+r.Method+" "+r.URL.Path]; ok {
			fn(w, r)
			return
		}
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments"):
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":7,"body":"hi"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v4/") && strings.HasSuffix(r.URL.Path, "/issues/1"):
			w.Write([]byte(`{"iid":1,"title":"t","state":"opened","web_url":"https://example.invalid/1"}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues/42"):
			w.Write([]byte(`{"number":42,"title":"t","state":"open","html_url":"https://example.invalid/42"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	tr := srv.Client().Transport.(*http.Transport).Clone()
	addr := srv.Listener.Addr().String()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	hc := &http.Client{Transport: tr}

	c, err := config.Assemble(config.ResolveInput{For: forOrg})
	if err != nil || c.ResolutionErr != nil {
		t.Fatalf("resolution: %v %v", err, c.ResolutionErr)
	}
	var out bytes.Buffer
	return &Env{
		Cfg: c, Opts: &Options{MaxChars: 6000}, Stdout: &out, Stderr: &out,
		Stdin:           strings.NewReader(""),
		Store:           secret.Fake{"public-github-pat": "NOTAREALTOKEN", "inhouse-gitlab-pat": "NOTAREALTOKEN"},
		aimClientAtTest: func(cl *transport.Client) { cl.SetSchemeForTest("http", hc) },
	}, m, &out
}

// runOn runs one registration's command on env, through the same RunE --
// routing included -- a real invocation takes.
func runOn(env *Env, reg registration, args ...string) error {
	root := &cobra.Command{Use: "antler", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(reg.build(env, reg.spec))
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

// cliOneRepoMainline is cliMainlineClone with one repository per
// organisation, so a bare #<n> names an issue without naming its repository
// -- the spec's own spelling, public-github:#42.
func cliOneRepoMainline(t *testing.T) string {
	t.Helper()
	return cliProjectClone(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public"]},`+
		`"settings":{"gitlab":{"repos":["inhouse/app"]},"github":{"repos":["public/antler"]}}}`)
}

const publicTarget = "  target: organisation public (source public-github at api.github.public.example), not project mainline's primary inhouse"

// Review focus 4: --yes on a write a ref routed to another bound
// organisation. The line naming the host it reaches is printed before the
// request goes, and the request goes there and nowhere else.
func TestAWriteToAnotherBoundOrganisationNamesItsHostBeforeSending(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, srv, stdout := multiorgEnv(t, "")
	if err := runOn(env, issueCommentRegistration(), "comment", "public-github:#42", "--message", "hi", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	out := stdout.String()
	i := strings.Index(out, publicTarget+"\n")
	j := strings.Index(out, "--yes given; sent.")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("target line missing or after the send:\n%s", out)
	}
	if got := srv.requestsTo("api.github.public.example"); got == 0 || srv.requestsTo("gitlab.inhouse.example") != 0 ||
		got != len(srv.hosts) {
		t.Fatalf("the write did not go (only) to the named organisation's source: %v %v", srv.hosts, srv.paths)
	}
	posts := 0
	for _, p := range srv.paths {
		if strings.HasPrefix(p, "POST ") {
			posts++
		}
	}
	if posts != 1 {
		t.Fatalf("%d POSTs, want 1: %v", posts, srv.paths)
	}
}

// --for narrowing is the other way a write reaches a non-primary
// organisation, and the creates -- which take no key for route to read a
// role from -- are where the role has to be set by hand. A dry run is
// enough: the line comes from the gate, before anything is sent.
func TestANarrowedWriteNamesItsHostToo(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, _, stdout := multiorgEnv(t, "public")
	if err := runOn(env, issueCommentRegistration(), "comment", "42", "--message", "hi", "--dry-run"); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	if !strings.Contains(stdout.String(), "\n"+publicTarget+"\n  --dry-run given;") {
		t.Fatalf("narrowed comment printed no target line:\n%s", stdout)
	}

	env, _, stdout = multiorgEnv(t, "public")
	err := runOn(env, issueCreateRegistration(), "create",
		"--summary", "s", "--description", "d", "--dry-run")
	if err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	if !strings.Contains(stdout.String(), "\n"+publicTarget+"\n") {
		t.Fatalf("narrowed issue create printed no target line:\n%s", stdout)
	}
}

// Every existing setup, and every write the primary takes, prints exactly
// what it printed before: no target line.
func TestAPrimaryWriteHasNoTargetLine(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, _, stdout := multiorgEnv(t, "")
	_ = runOn(env, issueCommentRegistration(), "comment", "inhouse-gitlab:#1", "--message", "x", "--dry-run")
	if strings.Contains(stdout.String(), "target:") {
		t.Fatalf("a primary write printed a target line:\n%s", stdout)
	}
	if !strings.Contains(stdout.String(), "--dry-run given") {
		t.Fatalf("the dry run never reached the gate, so this checked nothing:\n%s", stdout)
	}
	// Narrowing to the primary itself is the primary acting.
	env, _, stdout = multiorgEnv(t, "inhouse")
	_ = runOn(env, issueCommentRegistration(), "comment", "#1", "--message", "x", "--dry-run")
	if strings.Contains(stdout.String(), "target:") || !strings.Contains(stdout.String(), "--dry-run given") {
		t.Fatalf("--for <the primary> printed a target line, or never reached the gate:\n%s", stdout)
	}
}

// The target line reads the role a write reaches. A shared write takes it
// from the key route() routed, and the two that take no key set it
// themselves -- so a new shared write with neither would print no line on
// another organisation's server, which is what this refuses.
func TestEverySharedWriteNamesTheRoleItWrites(t *testing.T) {
	setsItsOwn := map[string]bool{"issue create": true, "pr create": true}
	for _, r := range registry(config.Builtin()) {
		if r.writes != scopeShared {
			continue
		}
		name := strings.TrimSpace(r.group + " " + r.spec.Name)
		fixed := false
		for _, k := range r.spec.Keys {
			// A flag key never moves a write (follow-up ruling 3), so only a positional names the role.
			if !k.Each && !k.Infer && k.Flag == "" && k.Role != "" {
				fixed = true
			}
		}
		if fixed == setsItsOwn[name] {
			t.Errorf("%s: a shared write must name its role exactly once -- by a fixed-role key, or by setting writeRole (fixed key: %v)", name, fixed)
		}
	}
}

// Review focus 5: a first run under --for <also org> on a machine holding
// pre-ref keys. They name no source, and the one they were written against
// is the primary's.
func TestV1KeysMigrateToThePrimarysSourceEvenWhenNarrowed(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	// Unnarrowed, the primary acts; under --for public another organisation
	// does. The answer is the primary's sources either way: a pull request
	// key becomes the primary's GitLab merge request (the "!" sigil), not a
	// GitHub pull request.
	for _, forOrg := range []string{"", "public"} {
		t.Run("for="+forOrg, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "seen.json")
			t.Setenv("ANTLER_STATE", path)
			if err := os.WriteFile(path, []byte(`{"version":1,"seen":{"jira:OLD-1":1,"pr:inhouse/app/5":2},"watch":["jira:OLD-2"],"ping":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := config.Assemble(config.ResolveInput{For: forOrg})
			if err != nil || c.ResolutionErr != nil || c.Resolution.Narrowed != (forOrg != "") {
				t.Fatalf("resolution: %v %v", err, c.ResolutionErr)
			}
			e := &Env{Cfg: c, Stderr: io.Discard}
			st := e.loadState(state.Path())
			seen := st.Seen()
			if _, ok := seen["inhouse-gitlab:OLD-1"]; !ok {
				t.Fatalf("v1 key did not migrate to the primary's source: %v", seen)
			}
			if _, ok := seen["public-github:OLD-1"]; ok {
				t.Fatalf("v1 key migrated to the narrowed organisation's source")
			}
			if _, ok := seen["inhouse-gitlab:inhouse/app!5"]; !ok || len(seen) != 2 {
				t.Fatalf("v1 pull request key did not become the primary's merge request: %v", seen)
			}
			if w := st.Watch(); len(w) != 1 || w[0] != "inhouse-gitlab:OLD-2" {
				t.Fatalf("v1 watch did not migrate to the primary's source: %v", w)
			}
		})
	}
}

// A resolution naming no primary is not "another organisation acting": the
// line would name nobody as the primary. primarySource reads it the same way.
func TestNoPrimaryMeansNoTargetLine(t *testing.T) {
	e := &Env{Cfg: &config.Config{Resolution: &config.Resolution{Org: "public",
		Roles: map[config.Role]config.Source{config.RoleIssues: {Name: "public-github", Host: "api.github.public.example"}}}},
		writeRole: config.RoleIssues}
	if got := e.writeTarget(); got != "" {
		t.Fatalf("got %q", got)
	}
	e.Cfg.Resolution.Primary = "inhouse"
	if got := e.writeTarget(); !strings.HasPrefix(got, "  target: organisation public") {
		t.Fatalf("with a primary named, the line went missing: %q", got)
	}
}

// pr create takes no key, so the role its gate names is set by hand; under
// --for another organisation, its dry run names that organisation's host.
func TestANarrowedPullRequestCreateNamesItsHost(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	const gh = "api.github.public.example"
	ok := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }
	}
	env, srv, stdout := multiorgEnvWith(t, "public", map[string]http.HandlerFunc{
		gh + " GET /user":                             ok(`{"login":"pub.me"}`),
		gh + " GET /repos/public/antler":              ok(`{"full_name":"public/antler","default_branch":"main"}`),
		gh + " GET /repos/public/antler/branches/f/x": ok(`{"name":"f/x"}`),
	})
	err := runOn(env, prCreateRegistration(), "create", "--repo", "public/antler", "--from", "f/x",
		"--title", "T", "-d", "why", "--dry-run")
	if err != nil {
		t.Fatalf("%v\n%s\n%v", err, stdout, srv.paths)
	}
	if !strings.Contains(stdout.String(), "\n"+publicTarget+"\n  --dry-run given;") {
		t.Fatalf("narrowed pr create printed no target line:\n%s", stdout)
	}
	if srv.requestsTo(gh) != len(srv.hosts) {
		t.Fatalf("pr create under --for public reached another host: %v", srv.hosts)
	}
}
