package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// fanHarness runs the real command tree's fanning listings against one
// httptest server standing in for every host a configuration names, each
// request recorded under the Host it was sent to. A host marked down
// refuses the connection, which is what an organisation off the VPN looks
// like to transport.
type fanHarness struct {
	t      *testing.T
	routes map[string]http.HandlerFunc
	hosts  []string
	paths  []string
	isDown map[string]bool
	hc     *http.Client
	// mount names top-level commands that do not fan out but are wanted in
	// the tree anyway (antler status), so a test can run them against the
	// same hosts without the harness mounting every command for everyone.
	mount map[string]bool
}

func newFanHarness(t *testing.T, routes map[string]http.HandlerFunc) *fanHarness {
	t.Helper()
	t.Setenv("ANTLER_CACHE", t.TempDir())
	h := &fanHarness{t: t, routes: routes, isDown: map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.hosts = append(h.hosts, r.Host)
		h.paths = append(h.paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if fn, ok := h.routes[r.Host+" "+r.Method+" "+r.URL.Path]; ok {
			fn(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	tr := srv.Client().Transport.(*http.Transport).Clone()
	addr := srv.Listener.Addr().String()
	tr.DialContext = func(ctx context.Context, network, to string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(to)
		if h.isDown[host] || h.isDown[to] {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	h.hc = &http.Client{Transport: tr}
	return h
}

func (h *fanHarness) down(host string) { h.isDown[host] = true }

// run is argv to stdout, stderr and exit code, through the registrations'
// own RunE (routing and the fan-out included) and ExecuteTTY's exit mapping.
// It builds the tree itself rather than calling ExecuteTTY only because the
// Env that one builds cannot be aimed at a test server.
func (h *fanHarness) run(args ...string) (string, string, int) {
	h.t.Helper()
	c, err := config.Assemble(config.ResolveInput{For: peekFor(args)})
	if err != nil {
		h.t.Fatal(err)
	}
	var out, errb bytes.Buffer
	opts := &Options{}
	env := &Env{
		Cfg: c, Opts: opts, Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(""),
		Store: secret.Fake{"public-github-pat": "NOTAREALTOKEN", "inhouse-gitlab-pat": "NOTAREALTOKEN",
			"house-jira-pat": "NOTAREALTOKEN", "house-bitbucket-pat": "NOTAREALTOKEN",
			"alpha-jira-pat": "NOTAREALTOKEN", "alpha-github-pat": "NOTAREALTOKEN",
			"beta-jira-pat": "NOTAREALTOKEN", "beta-github-pat": "NOTAREALTOKEN"},
		aimClientAtTest: func(cl *transport.Client) { cl.SetSchemeForTest("http", h.hc) },
	}
	root := &cobra.Command{Use: "antler", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&opts.JSON, "json", false, "")
	root.PersistentFlags().BoolVar(&opts.JSONRaw, "json-raw", false, "")
	root.PersistentFlags().IntVar(&opts.MaxChars, "max-chars", 6000, "")
	root.PersistentFlags().String("for", "", "")
	root.PersistentPreRunE = func(*cobra.Command, []string) error {
		if opts.JSONRaw {
			opts.JSON = true
		}
		return nil
	}
	groups := map[string]*cobra.Command{}
	for _, r := range registry(c) {
		if !r.spec.FansOut && !h.mount[r.spec.Name] {
			continue
		}
		parent := root
		if r.group != "" {
			if groups[r.group] == nil {
				groups[r.group] = &cobra.Command{Use: r.group}
				root.AddCommand(groups[r.group])
			}
			parent = groups[r.group]
		}
		parent.AddCommand(r.build(env, r.spec))
	}
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&errb)
	code := exitStatus(root.Execute(), &errb)
	return out.String(), errb.String(), code
}

func (h *fanHarness) requestsTo(host string) int {
	n := 0
	for _, x := range h.hosts {
		if x == host {
			n++
		}
	}
	return n
}

const (
	inhouseHost = "gitlab.inhouse.example"
	publicHost  = "api.github.public.example"
)

func answer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }
}

// twoHostHarness is mainline -- primary inhouse on GitLab, also public on
// GitHub, one repository each -- with inhouse answering issue #1 and public
// issue #2, to a listing and to `mine` alike.
func twoHostHarness(t *testing.T) *fanHarness {
	t.Helper()
	glIssue := `[{"iid":1,"title":"inhouse one","state":"opened","updated_at":"2026-10-01T00:00:00Z",` +
		`"web_url":"https://example.invalid/1","references":{"full":"inhouse/app#1"}}]`
	ghIssue := `[{"number":2,"title":"public two","state":"open","updated_at":"2026-10-01T00:00:00Z",` +
		`"html_url":"https://example.invalid/2","repository_url":"https://api.github.public.example/repos/public/antler"}]`
	return newFanHarness(t, map[string]http.HandlerFunc{
		inhouseHost + " GET /api/v4/user":                          answer(`{"id":5,"username":"house.me"}`),
		inhouseHost + " GET /api/v4/projects/inhouse/app/issues":   answer(glIssue),
		inhouseHost + " GET /api/v4/projects/inhouse%2Fapp/issues": answer(glIssue),
		publicHost + " GET /user":                                  answer(`{"login":"pub.me"}`),
		publicHost + " GET /repos/public/antler/issues":            answer(ghIssue),
	})
}

// oneHostHarness is the suite's house: one organisation, Jira answering a
// search with one issue.
func oneHostHarness(t *testing.T) *fanHarness {
	t.Helper()
	search := answer(`{"total":1,"issues":[{"key":"HOUSE-1","fields":{"summary":"s","status":{"name":"Open"},` +
		`"issuetype":{"name":"Task"},"updated":"2026-10-01T00:00:00.000+0000"}}]}`)
	return newFanHarness(t, map[string]http.HandlerFunc{
		"jira.house.example POST /rest/api/2/search": search,
		"jira.house.example GET /rest/api/2/search":  search,
	})
}

// sameJSON is whether two documents decode to the same value.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("%v: %s", err, a)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return reflect.DeepEqual(x, y)
}

// Ruling 11's text shape: a block per bound organisation, primary first and
// marked, each the command's own output -- with the ref in every identifier
// column, since a bare #1 copied out of it could name either server's issue.
func TestAllOrgsListsEveryBoundOrganisationPrimaryFirstWithRefs(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	h := twoHostHarness(t)
	out, stderr, code := h.run("issues", "--all-orgs")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, stderr)
	}
	i, j := strings.Index(out, "── inhouse  (primary) ──"), strings.Index(out, "── public ──")
	if i < 0 || j < i {
		t.Fatalf("blocks out of order:\n%s", out)
	}
	a, b := strings.Index(out, "inhouse-gitlab:inhouse/app#1  [opened"), strings.Index(out, "public-github:public/antler#2  [open")
	if a < i || a > j || b < j {
		t.Fatalf("rows do not carry refs, or sit in the wrong block:\n%s", out)
	}
	// Each block read its own server and nothing else.
	if h.requestsTo(inhouseHost) != 1 || h.requestsTo(publicHost) != 1 {
		t.Fatalf("requests: %v %v", h.hosts, h.paths)
	}
}

// And without the flag nothing changes: the primary alone, bare keys, no
// block heading.
func TestWithoutAllOrgsTheListingIsThePrimarysAlone(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	h := twoHostHarness(t)
	out, _, code := h.run("issues")
	if code != 0 || strings.Contains(out, "──") || strings.Contains(out, "inhouse-gitlab:") ||
		!strings.Contains(out, "  NEW inhouse/app#1 [opened") || h.requestsTo(publicHost) != 0 {
		t.Fatalf("exit %d\n%s\n%v", code, out, h.hosts)
	}
}

// pr list's identifier column takes the ref the same way.
func TestAllOrgsPullRequestRowsCarryRefs(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	pr := func(n string) string {
		return `{"number":` + n + `,"title":"t` + n + `","state":"open","user":{"login":"a"},` +
			`"html_url":"https://example.invalid/` + n + `","updated_at":"2026-10-01T00:00:00Z","head":{"ref":"f"},"base":{"ref":"main"}}`
	}
	h := newFanHarness(t, map[string]http.HandlerFunc{
		inhouseHost + " GET /api/v4/projects/inhouse/app/merge_requests": answer(`[{"iid":3,"title":"t3","state":"opened",` +
			`"author":{"username":"a"},"web_url":"https://example.invalid/3","updated_at":"2026-10-01T00:00:00Z",` +
			`"source_branch":"f","target_branch":"main"}]`),
		publicHost + " GET /repos/public/antler/pulls": answer(`[` + pr("4") + `]`),
	})
	out, stderr, code := h.run("pr", "list", "--all-orgs")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s\n%v", code, out, stderr, h.paths)
	}
	if !strings.Contains(out, "inhouse-gitlab:inhouse/app!3  [") || !strings.Contains(out, "public-github:public/antler#4  [") {
		t.Fatalf("pull request rows do not carry refs:\n%s", out)
	}
	out, _, _ = h.run("pr", "list")
	if !strings.Contains(out, "#3      [") || strings.Contains(out, "inhouse-gitlab:") {
		t.Fatalf("without --all-orgs the id column changed:\n%s", out)
	}
}

// Ruling 11's JSON shape: one document wrapping each organisation's own, so
// a consumer's parser for the single-organisation document reads result.
func TestAllOrgsJSONWrapsEachOrganisationsOwnDocument(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	h := twoHostHarness(t)
	alone, _, _ := h.run("--json", "issues") // the primary's own document
	all, stderr, code := h.run("--json", "issues", "--all-orgs")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var doc struct {
		Organisations []struct {
			Organisation string          `json:"organisation"`
			Primary      bool            `json:"primary"`
			Result       json.RawMessage `json:"result"`
			Error        string          `json:"error"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(all), &doc); err != nil {
		t.Fatalf("%v\n%s", err, all)
	}
	if len(doc.Organisations) != 2 || doc.Organisations[0].Organisation != "inhouse" || !doc.Organisations[0].Primary ||
		doc.Organisations[1].Organisation != "public" || doc.Organisations[1].Primary {
		t.Fatalf("got %+v", doc)
	}
	if !sameJSON(t, doc.Organisations[0].Result, []byte(alone)) {
		t.Fatalf("result is not the organisation's own document:\n%s\n---\n%s", doc.Organisations[0].Result, alone)
	}
	if !strings.Contains(string(doc.Organisations[1].Result), `"public/antler#2"`) {
		t.Fatalf("public's result: %s", doc.Organisations[1].Result)
	}
}

// The harness's own down() answers to a bare host and to host:port, and to
// nothing else. Every other test marks a bare host, so the host:port half of
// the dialler's check was never read: dropping it, or answering for any host
// at all, left the suite green.
func TestAFanHarnessHostIsDownByNameOrByNameAndPort(t *testing.T) {
	h := newFanHarness(t, nil)
	get := func(host string) error {
		// A reused connection is reached without dialling, so a host marked
		// down after a first answer would still answer through it. Closing
		// the idle pool first was not enough: the previous answer's
		// connection can rejoin the pool after that call (about one run in
		// three hundred), so no request here keeps its connection at all.
		req, err := http.NewRequest(http.MethodGet, "http://"+host+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Close = true
		resp, err := h.hc.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := get("one.example:80"); err != nil {
		t.Fatalf("a host nobody marked refused: %v", err)
	}
	h.down("one.example:80")
	if err := get("one.example:80"); err == nil {
		t.Error("a host marked down as host:port still answered")
	}
	if err := get("two.example:80"); err != nil {
		t.Errorf("marking one host down refused another: %v", err)
	}
	h.down("three.example")
	if err := get("three.example:80"); err == nil {
		t.Error("a host marked down by bare name still answered")
	}
}

// Review focus 6: one organisation's host down. The other block still
// prints, the failure is named by organisation, and the exit code is the
// unreachable host's 3 (#220) -- reported once, not twice.
func TestAFanOutKeepsGoingPastAnUnreachableOrganisation(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	h := twoHostHarness(t)
	h.down(publicHost)
	out, stderr, code := h.run("issues", "--all-orgs")
	if code != 3 || !strings.Contains(out, "inhouse-gitlab:inhouse/app#1") || !strings.Contains(out, "── public ──") ||
		!strings.Contains(stderr, "antler: public: ") || strings.Count(stderr, "host unreachable") != 1 {
		t.Fatalf("code %d\nout:\n%s\nerr:\n%s", code, out, stderr)
	}
	// The primary down instead: public still answers.
	h = twoHostHarness(t)
	h.down(inhouseHost)
	out, stderr, code = h.run("--json", "issues", "--all-orgs")
	if code != 3 || !strings.Contains(out, `"organisation": "inhouse"`) || !strings.Contains(out, `"error": "host unreachable`) ||
		!strings.Contains(out, `"public/antler#2"`) || !strings.Contains(stderr, "inhouse: host unreachable") {
		t.Fatalf("code %d\nout:\n%s\nerr:\n%s", code, out, stderr)
	}
}

func TestAllOrgsUnderANarrowingIsRefused(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	_, stderr, code := runAntler(t, "--for", "public", "issues", "--all-orgs")
	if code != 1 || !strings.Contains(stderr, `--for narrowed this run to "public"; --all-orgs reads every bound organisation -- pass one`) {
		t.Fatalf("code %d %s", code, stderr)
	}
}

func TestAllOrgsWithJSONRawIsRefused(t *testing.T) {
	_, stderr, code := runAntler(t, "--json-raw", "mine", "--all-orgs")
	if code != 1 || !strings.Contains(stderr, "--json-raw has no one server's payload under --all-orgs") {
		t.Fatalf("code %d %s", code, stderr)
	}
}

// The shape does not vary with the configuration: one bound organisation
// still gets the wrapper, so a program reading --all-orgs needs one parser.
func TestAllOrgsWithOneOrganisationStillUsesTheFanOutShape(t *testing.T) {
	h := oneHostHarness(t)
	out, stderr, code := h.run("--json", "mine", "--all-orgs")
	if code != 0 || !strings.Contains(out, `"organisations"`) || !strings.Contains(out, `"organisation": "house"`) ||
		!strings.Contains(out, `"primary": true`) || !strings.Contains(out, `"HOUSE-1"`) {
		t.Fatalf("code %d %s %s", code, out, stderr)
	}
	out, _, _ = h.run("mine", "--all-orgs")
	if !strings.Contains(out, "── house  (primary) ──") || !strings.Contains(out, "house-jira:HOUSE-1  [Open") {
		t.Fatalf("got %s", out)
	}
}

// duoProfiles are two organisations each on Jira and GitHub, bound by one
// project, so the fan-out of antler log is exercised against a JQL tracker
// as well as the mainline fixture's GitLab and GitHub ones.
const (
	alphaProfile = `{"schema":"3.3","name":"alpha","sources":{` +
		`"alpha-jira":{"kind":"jira","host":"127.0.0.1:7101","credentialKey":"alpha-jira-pat"},` +
		`"alpha-github":{"kind":"github","host":"127.0.0.1:7102","credentialKey":"alpha-github-pat"}},` +
		`"organisations":{"alpha":{"roles":{"issues":"alpha-jira","code":"alpha-github"},"trace":"tracked",` +
		`"defaults":{"jira":{"project":"ALPHA"},"github":{"repos":["alpha/app"]}}}}}`
	betaProfile = `{"schema":"3.3","name":"beta","sources":{` +
		`"beta-jira":{"kind":"jira","host":"127.0.0.1:7201","credentialKey":"beta-jira-pat"},` +
		`"beta-github":{"kind":"github","host":"127.0.0.1:7202","credentialKey":"beta-github-pat"}},` +
		`"organisations":{"beta":{"roles":{"issues":"beta-jira","code":"beta-github"},"trace":"tracked",` +
		`"defaults":{"jira":{"project":"BETA"},"github":{"repos":["beta/app"]}}}}}`
)

func duoHarness(t *testing.T) *fanHarness {
	t.Helper()
	return duoHarnessWith(t, `["beta"]`, nil)
}

// duoHarnessWith is duoHarness binding also (a JSON array), with routes of
// the test's own laid over the defaults.
func duoHarnessWith(t *testing.T, also string, routes map[string]http.HandlerFunc) *fanHarness {
	t.Helper()
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"duo","organisations":{"primary":"alpha","also":`+also+`}}`,
		alphaProfile, betaProfile))
	empty := answer(`{"total":0,"issues":[]}`)
	all := map[string]http.HandlerFunc{
		"127.0.0.1:7101 POST /rest/api/2/search":    empty,
		"127.0.0.1:7201 POST /rest/api/2/search":    empty,
		"127.0.0.1:7102 GET /user":                  answer(`{"login":"alpha.me"}`),
		"127.0.0.1:7202 GET /user":                  answer(`{"login":"beta.me"}`),
		"127.0.0.1:7102 GET /repos/alpha/app/pulls": answer(`[]`),
		"127.0.0.1:7202 GET /repos/beta/app/pulls":  answer(`[]`),
		"127.0.0.1:7202 GET /repos/beta/app/pulls/2": answer(`{"number":2,"title":"watched two","state":"open",` +
			`"user":{"login":"beta.me"},"html_url":"https://example.invalid/2","updated_at":"2026-10-01T00:00:00Z",` +
			`"head":{"ref":"f"},"base":{"ref":"main"}}`),
	}
	for k, v := range routes {
		all[k] = v
	}
	return newFanHarness(t, all)
}

func setWatch(t *testing.T, keys ...string) {
	t.Helper()
	st := state.Load(state.Path(), io.Discard)
	st.SetWatch(keys)
	st.Save(state.Path(), io.Discard)
}

// Ruling 2 under --all-orgs: an "also" organisation that is not installed
// is not dropped from the run with nothing said. It is its own failed block
// -- heading, reason, an error group under --json -- the other blocks still
// print, and the exit code says something failed.
func TestAnAlsoOrganisationThatDoesNotResolveIsItsOwnFailedBlock(t *testing.T) {
	h := duoHarnessWith(t, `["beta","ghost"]`, nil)
	out, stderr, code := h.run("log", "--all-orgs")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, out, stderr)
	}
	a, b, g := strings.Index(out, "── alpha  (primary) ──"), strings.Index(out, "── beta ──"), strings.Index(out, "── ghost ──")
	if a < 0 || b < a || g < b {
		t.Fatalf("blocks missing or out of order:\n%s", out)
	}
	if !strings.Contains(stderr, `antler: ghost: this project binds it, but it is not read: no organisation named "ghost"`) ||
		strings.Contains(stderr, "antler: alpha:") || strings.Contains(stderr, "antler: beta:") {
		t.Fatalf("stderr:\n%s", stderr)
	}
	if strings.Count(out, "change(s) since last seen") != 2 {
		t.Fatalf("the resolvable blocks did not both print:\n%s", out)
	}

	out, stderr, code = h.run("--json", "log", "--all-orgs")
	var doc struct {
		Organisations []struct {
			Organisation string          `json:"organisation"`
			Result       json.RawMessage `json:"result"`
			Error        string          `json:"error"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 1 {
		t.Fatalf("exit %d %v\n%s\n%s", code, err, out, stderr)
	}
	if len(doc.Organisations) != 3 || doc.Organisations[2].Organisation != "ghost" ||
		!strings.Contains(doc.Organisations[2].Error, `no organisation named "ghost"`) || doc.Organisations[2].Result != nil ||
		doc.Organisations[1].Result == nil {
		t.Fatalf("got %+v", doc)
	}
	if !strings.Contains(stderr, `ghost: this project binds it, but it is not read`) {
		t.Fatalf("stderr: %s", stderr)
	}
}

// log --all-orgs: each block reads only the watches its own organisation's
// sources hold, so a watched entity is read, and printed, once -- in its
// own organisation's block, from its own host.
func TestLogAllOrgsReadsEachWatchedRefOnce(t *testing.T) {
	h := duoHarness(t)
	const watched = "beta-github:beta/app#2"
	setWatch(t, watched)

	out, stderr, code := h.run("log", "--all-orgs")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s\n%v", code, out, stderr, h.paths)
	}
	if n := strings.Count(out, watched); n != 1 {
		t.Fatalf("watched ref printed %d times:\n%s\n%s\n%v", n, out, stderr, h.paths)
	}
	if strings.Index(out, watched+"  watched two") < strings.Index(out, "── beta ──") {
		t.Fatalf("the watched ref is not in its own organisation's block:\n%s", out)
	}
	for i, p := range h.paths {
		if strings.Contains(p, "/repos/beta/") && h.hosts[i] != "127.0.0.1:7202" {
			t.Fatalf("beta's pull request was asked of %s", h.hosts[i])
		}
	}
	if strings.Contains(stderr, "skipping watched") {
		t.Fatalf("a block skipped the watch rather than leaving it to its owner: %s", stderr)
	}
}

// A watch no bound organisation owns is reported once, by the primary's
// block, rather than silently by none or once per block.
func TestLogAllOrgsReportsAnUnboundWatchOnce(t *testing.T) {
	h := duoHarness(t)
	setWatch(t, "gone-jira:ABC-1")
	_, stderr, code := h.run("log", "--all-orgs")
	if code != 0 || strings.Count(stderr, "antler: skipping watched gone-jira:ABC-1 (source gone-jira is not bound here)") != 1 {
		t.Fatalf("code %d: %s", code, stderr)
	}
}

func TestOnlyTheFourListingsOfferAllOrgs(t *testing.T) {
	want := map[string]bool{"issues": true, "mine": true, "pr list": true, "log": true}
	for _, r := range registry(config.Builtin()) {
		name := strings.TrimSpace(r.group + " " + r.spec.Name)
		if r.spec.FansOut != want[name] {
			t.Errorf("%s: FansOut=%v", name, r.spec.FansOut)
		}
		// The flag is the declaration's, never a second fact to keep in step.
		has := false
		for _, f := range r.spec.allFlags() {
			has = has || f.Long == "--all-orgs"
		}
		if has != r.spec.FansOut {
			t.Errorf("%s: --all-orgs offered=%v, FansOut=%v", name, has, r.spec.FansOut)
		}
	}
}

// Review focus 7 for log: two bound organisations sharing one source. A
// watch on it belongs to the first of them in bound order, so it is read in
// one block rather than in both; a watch nobody binds is the primary's to
// report.
func TestAWatchOnASharedSourceBelongsToOneBlock(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"shared","organisations":{"primary":"inhouse","also":["sharer"]}}`))
	env, _, _ := multiorgEnv(t, "")
	sharer, err := env.bound("sharer")
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := sharer.Cfg.Resolution.Source(config.RoleIssues); s.Name != "inhouse-gitlab" {
		t.Fatalf("the fixture no longer shares a source: %+v", s)
	}
	for key, want := range map[string][2]bool{
		"inhouse-gitlab:inhouse/app#1": {true, false},
		"gone-jira:ABC-1":              {true, false},
		"not a ref":                    {true, false},
	} {
		if got := [2]bool{notifBlockOwns(env.boundRoles(), env.Cfg.Resolution, key),
			notifBlockOwns(sharer.boundRoles(), sharer.Cfg.Resolution, key)}; got != want {
			t.Errorf("%s: owned by (inhouse, sharer) = %v, want %v", key, got, want)
		}
	}
}

// One source can fill issues for one bound organisation and code for
// another. A watch is owned by the organisation its ROLE routes to: a merge
// request there is the code organisation's, an issue the tracker's -- not
// both the first organisation's because it happens to use the source.
func TestAWatchIsOwnedByTheOrganisationItsRoleRoutesTo(t *testing.T) {
	const mixa = `{"schema":"3.3","name":"mixa","sources":{` +
		`"mix-gitlab":{"kind":"gitlab","host":"gitlab.mix.example","credentialKey":"mix-gitlab-pat"}},` +
		`"organisations":{"mixa":{"roles":{"issues":"mix-gitlab"},"trace":"tracked"}}}`
	const mixb = `{"schema":"3.3","name":"mixb",` +
		`"organisations":{"mixb":{"roles":{"code":"mix-gitlab"},"trace":"tracked"}}}`
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"mixed","organisations":{"primary":"mixa","also":["mixb"]}}`, mixa, mixb))
	env, _, _ := multiorgEnv(t, "")
	b, err := env.bound("mixb")
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := b.Cfg.Resolution.Source(config.RoleCode); s.Name != "mix-gitlab" {
		t.Fatalf("the fixture no longer shares the source across roles: %+v", s)
	}
	for key, want := range map[string][2]bool{
		"mix-gitlab:grp/app!5": {false, true}, // a merge request: mixb's code role
		"mix-gitlab:grp/app#5": {true, false}, // a GitLab issue: mixa's tracker
	} {
		if got := [2]bool{notifBlockOwns(env.boundRoles(), env.Cfg.Resolution, key),
			notifBlockOwns(b.boundRoles(), b.Cfg.Resolution, key)}; got != want {
			t.Errorf("%s: owned by (mixa, mixb) = %v, want %v", key, got, want)
		}
	}
}

// Each block's summary counts the watches that block read, and its hint
// carries --all-orgs: --seen alone would mark only the primary's block.
func TestALogBlockCountsItsOwnWatchesAndHintsAtTheFanOut(t *testing.T) {
	h := duoHarness(t)
	setWatch(t, "beta-github:beta/app#2")
	out, stderr, code := h.run("log", "--all-orgs")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, stderr)
	}
	beta := strings.Index(out, "── beta ──")
	if !strings.Contains(out[:beta], "0 in scope, 0 watched") || !strings.Contains(out[beta:], "1 in scope, 1 watched") {
		t.Fatalf("a block counted another's watches:\n%s", out)
	}
	if !strings.Contains(out[beta:], "mark seen with:  antler log --seen --all-orgs") {
		t.Fatalf("the hint drops --all-orgs:\n%s", out)
	}
	if out, _, _ := h.run("log"); !strings.Contains(out, "mark seen with:  antler log --seen\n") {
		t.Fatalf("without the fan-out the hint changed:\n%s", out)
	}
}

// --seen under --all-orgs marks every block's rows -- each once, in its own
// block's save -- and the ledger is whole afterwards.
func TestLogAllOrgsSeenMarksEveryBlocksRows(t *testing.T) {
	one := func(key string) http.HandlerFunc {
		return answer(`{"total":1,"issues":[{"key":"` + key + `","fields":{"summary":"s","status":{"name":"Open"},` +
			`"updated":"2026-10-01T00:00:00.000+0000"}}]}`)
	}
	h := duoHarnessWith(t, `["beta"]`, map[string]http.HandlerFunc{
		"127.0.0.1:7101 POST /rest/api/2/search": one("ALPHA-1"),
		"127.0.0.1:7201 POST /rest/api/2/search": one("BETA-1"),
	})
	setWatch(t, "beta-github:beta/app#2")
	out, stderr, code := h.run("log", "--all-orgs", "--seen")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, stderr)
	}
	if strings.Count(out, "marked 1 entity seen") != 1 || strings.Count(out, "marked 2 entities seen") != 1 {
		t.Fatalf("each block did not mark its own rows:\n%s", out)
	}
	raw, err := os.ReadFile(state.Path())
	if err != nil || !json.Valid(raw) {
		t.Fatalf("the ledger is not valid JSON after the fan-out: %v\n%s", err, raw)
	}
	seen := state.Load(state.Path(), io.Discard).Seen()
	for _, k := range []string{"alpha-jira:ALPHA-1", "beta-jira:BETA-1", "beta-github:beta/app#2"} {
		if _, ok := seen[k]; !ok {
			t.Errorf("%s was not marked: %v", k, seen)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("marks: %v", seen)
	}
	// Marked, so a second run reports nothing new in either block.
	out, _, _ = h.run("log", "--all-orgs")
	if strings.Count(out, "(nothing new)") != 2 {
		t.Fatalf("a mark did not take:\n%s", out)
	}
}

// log --all-orgs --json: each group's "watching" is the watch list that
// block read, not the whole ledger's -- a key repeated in every group would
// count each watch once per bound organisation for a consumer that sums them.
func TestLogAllOrgsJSONGroupsListOnlyTheirOwnWatches(t *testing.T) {
	h := duoHarnessWith(t, `["beta"]`, map[string]http.HandlerFunc{
		"127.0.0.1:7102 GET /repos/alpha/app/pulls/1": answer(`{"number":1,"title":"watched one","state":"open",` +
			`"user":{"login":"alpha.me"},"html_url":"https://example.invalid/1","updated_at":"2026-10-01T00:00:00Z",` +
			`"head":{"ref":"f"},"base":{"ref":"main"}}`),
	})
	setWatch(t, "alpha-github:alpha/app#1", "beta-github:beta/app#2")
	out, stderr, code := h.run("--json", "log", "--all-orgs")
	var doc struct {
		Organisations []struct {
			Organisation string `json:"organisation"`
			Result       struct {
				Watching []string `json:"watching"`
			} `json:"result"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 {
		t.Fatalf("exit %d %v\n%s\n%s", code, err, out, stderr)
	}
	want := map[string][]string{"alpha": {"alpha-github:alpha/app#1"}, "beta": {"beta-github:beta/app#2"}}
	total := 0
	for _, g := range doc.Organisations {
		total += len(g.Result.Watching)
		if !reflect.DeepEqual(g.Result.Watching, want[g.Organisation]) {
			t.Errorf("%s watching %v, want %v", g.Organisation, g.Result.Watching, want[g.Organisation])
		}
	}
	if total != 2 {
		t.Fatalf("watching summed to %d across groups, want 2:\n%s", total, out)
	}
	// An unfanned run still lists the whole ledger.
	out, _, _ = h.run("--json", "log")
	if !strings.Contains(out, `"alpha-github:alpha/app#1"`) || !strings.Contains(out, `"beta-github:beta/app#2"`) {
		t.Fatalf("the unfanned document lost a watch:\n%s", out)
	}
}
