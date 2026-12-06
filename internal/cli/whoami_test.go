package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// identifyHarness starts a server that answers every request with body, and
// returns a *transport.Client aimed at it -- the same shape jirav2's own harness
// uses, so identify()'s jira arm is exercised the way the adapter itself is.
func identifyHarness(t *testing.T, body string) (*transport.Client, config.Target) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	target := config.Target{
		Name: "t", Kind: "jira",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
	}
	c, err := transport.New(target, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return c, target
}

// identify()'s jira arm now goes through jirav2.Adapter.Me rather than a
// direct c.JSON call. This pins that the visible column is unchanged: the
// login up front, the display name reordered by person() in parentheses --
// exactly what the retired-then-golden whoami case has always shown.
func TestIdentifyJiraGoesThroughTheTrackerAdapter(t *testing.T) {
	c, target := identifyHarness(t, `{"name":"a.person","displayName":"Doe, Jane"}`)
	_, got, err := identify(context.Background(), c, target)
	if err != nil {
		t.Fatal(err)
	}
	if want := "a.person (Jane Doe)"; got != want {
		t.Fatalf("identify() = %q, want %q", got, want)
	}
}

// whose() still refuses an empty identifying string, and identify() must
// surface that refusal rather than paper over it -- the same rail that once
// caught a dead VPN reading as a working setup.
func TestIdentifyJiraRefusesAnEmptyName(t *testing.T) {
	c, target := identifyHarness(t, `{}`)
	if _, _, err := identify(context.Background(), c, target); err == nil {
		t.Fatal("expected an error for a response that identifies nobody")
	}
}

// No longer "matches Python": the second column was one of three fixed
// product names and now carries a role plus the name of the source filling
// it, because with two deployments configured "jira" says nothing about WHICH
// one answered. A deliberate divergence -- the whoami parity case is retired
// and this is what pins the format instead.
func TestWhoamiRowFormat(t *testing.T) {
	got := whoamiRow("OK", "issues", "acme-jira", "jira.example.invalid", "someone (Some One)")
	want := "  OK    issues  acme-jira       jira.example.invalid           someone (Some One)"
	if got != want {
		t.Fatalf("\ngot  %q\nwant %q", got, want)
	}
}

func TestWhoamiFailureRowSaysSeeErrorAbove(t *testing.T) {
	got := whoamiRow("FAIL", "code", "acme-code", "bb.example.invalid", "see error above")
	if !strings.Contains(got, "FAIL ") || !strings.HasSuffix(got, "see error above") {
		t.Fatalf("got %q", got)
	}
}

// loadConfigWithBitbucket writes a user config file with a "bitbucket"
// section and loads it, so the returned Config's Eff carries it the way a
// real one would -- whoamiFooter reads Eff, never the typed Bitbucket
// fields, so a test exercising it has to populate Eff rather than the struct
// literal directly.
func loadConfigWithBitbucket(t *testing.T, project string, repos []string) *config.Config {
	t.Helper()
	bb := map[string]any{"project": project}
	if repos != nil {
		bb["repos"] = repos
	}
	raw, err := json.Marshal(map[string]any{"bitbucket": bb})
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
	return c
}

func TestWhoamiFooterMarksAnAbsentConfig(t *testing.T) {
	c := loadConfigWithBitbucket(t, "PROJ", []string{"a", "b"})
	got := whoamiFooter(c, "/nope/config.json", false)
	want := "  config: /nope/config.json  (not present; using built-in defaults)\n  repos:  PROJ/a, b"
	if got != want {
		t.Fatalf("\ngot  %q\nwant %q", got, want)
	}
}

func TestWhoamiFooterWithNoReposSaysNone(t *testing.T) {
	c := loadConfigWithBitbucket(t, "PROJ", nil)
	if got := whoamiFooter(c, "/x.json", true); !strings.HasSuffix(got, "PROJ/(none)") {
		t.Fatalf("got %q", got)
	}
}

// The typed Bitbucket fields used to be trusted whenever nothing resolved a
// non-Bitbucket code source, which meant anything that populated them
// separately from the effective view -- rather than through Assemble's own
// "fill only when empty" convenience -- could make the footer print a repo
// list the effective config disagrees with. whoamiFooter must read the
// effective view unconditionally instead.
func TestWhoamiFooterReadsTheEffectiveViewNotTheTypedBitbucketFields(t *testing.T) {
	c := loadConfigWithBitbucket(t, "SCOPED", []string{"scoped-repo"})
	// Simulate the typed fields disagreeing with Eff -- what the deleted
	// special case trusted unconditionally.
	c.Bitbucket = config.Bitbucket{Project: "OTHER", Repos: []string{"repo-one", "repo-two"}}

	got := whoamiFooter(c, "/x.json", true)
	want := "  config: /x.json\n  repos:  SCOPED/scoped-repo"
	if got != want {
		t.Fatalf("\ngot  %q\nwant %q", got, want)
	}
}

// person() reorders "Surname, Given (ND)" and is the difference between the
// two implementations printing the same display name or not. The cases are
// lifted from the Python docstring plus the shapes the fixtures actually use.
func TestPersonMatchesThePythonReordering(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Kolacek, Petr (ND)", "Petr Kolacek (ND)"},
		{"Quinn Fixture", "Quinn Fixture"},
		{"Doe, Jane", "Jane Doe"},
		{"  Doe, Jane  ", "Jane Doe"},
		// A display name is one line: the CRLF used to pass through and
		// print a second line under a row's author, until render.Line.
		{"Sam Fixture\r\nSecond line", "Sam Fixture Second line"},
		{"(ND)", "(ND)"},
		{"", ""},
	} {
		if got := person(tc.in); got != tc.want {
			t.Fatalf("person(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// identifyPathHarness is identifyHarness plus the paths the server was asked
// for. The paths are the point: the gitlab and github arms exist precisely so
// a BITBUCKET path is not sent to them, and only the request says whether
// that is still true. A body-only assertion passes either way, because the
// harness answers every path with the same body.
func identifyPathHarness(t *testing.T, kind, body string) (*transport.Client, config.Target, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	target := config.Target{
		Name: "t", Kind: kind,
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
	}
	c, err := transport.New(target, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return c, target, &paths
}

// github had no arm at all, so it fell through to bbUsername and asked
// api.github.com for /rest/api/1.0/projects -- a Bitbucket Data Center path.
// Both toolchain roles reported FAIL for a credential that was fine, which is
// the same defect the gitlab arm was added to fix, one kind later.
//
// GitHub's field for the login is `login`; `name` is the display name.
func TestIdentifyGitHubAsksGitHubsOwnEndpoint(t *testing.T) {
	c, target, paths := identifyPathHarness(t, "github", `{"login":"octocat","name":"The Octocat"}`)
	_, got, err := identify(context.Background(), c, target)
	if err != nil {
		t.Fatalf("identify() failed for a github source: %v", err)
	}
	if want := "octocat (The Octocat)"; got != want {
		t.Errorf("identify() = %q, want %q", got, want)
	}
	for _, p := range *paths {
		if strings.Contains(p, "/rest/api/") {
			t.Errorf("a Bitbucket path was sent to a github source: %q", p)
		}
	}
}

// Confluence Cloud serves /wiki/rest/api, and identify() reads that prefix off
// Target.BasePath. The field is filled from the contract by Env.target, and
// whoami was building its targets with the bare Source.Target() instead --
// so a Cloud wiki row asked the Data Center path and reported FAIL for a
// working credential.
//
// Asserted on the REQUEST, because the failure is which URL was sent.
func TestIdentifyConfluenceUsesTheContractsBasePath(t *testing.T) {
	c, target, paths := identifyPathHarness(t, "confluence", `{"accountId":"557058:x","displayName":"Doe, Jane"}`)
	target.BasePath = "/wiki/rest/api"
	if _, _, err := identify(context.Background(), c, target); err != nil {
		t.Fatalf("identify() failed: %v", err)
	}
	if len(*paths) == 0 {
		t.Fatal("no request was made")
	}
	if want := "/wiki/rest/api/user/current"; (*paths)[0] != want {
		t.Errorf("asked %q, want %q", (*paths)[0], want)
	}
}

// whoami must build its targets through Env.target, which fills Deployment
// and BasePath from the contract, and never through the bare Source.Target().
// The bare one leaves both empty, which reads as Data Center -- so a Cloud
// Confluence row asked /rest/api/user/current and reported FAIL for a
// credential that was fine, and Env.target's own comment ("every transport.New in
// this package goes through it") was untrue of the one command whose whole
// job is to check credentials.
//
// Checked on the SOURCE rather than through behaviour, because the difference
// is which constructor was called: both return a config.Target, and a test
// reading the rendered row would pass with either.
func TestWhoamiBuildsItsTargetsThroughTheEnrichingHelper(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "whoami.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Target" {
			return true
		}
		found++
		t.Errorf("whoami.go calls .Target() at %s -- use pkgclient.Target(src), which fills "+
			"Deployment and BasePath from the contract", fset.Position(call.Pos()))
		return true
	})
	if found == 0 {
		t.Log("no bare .Target() call in whoami.go, as required")
	}
}

// A GitHub account often has no display name at all -- `name` is optional and
// frequently null -- so "(%s)" with an empty one renders `bppdddqqqq ()` for
// the common case rather than the rare one. The login alone is the whole
// answer when there is nothing to put beside it.
func TestIdentifyGitHubOmitsEmptyParentheses(t *testing.T) {
	c, target, _ := identifyPathHarness(t, "github", `{"login":"octocat","name":""}`)
	_, got, err := identify(context.Background(), c, target)
	if err != nil {
		t.Fatal(err)
	}
	if want := "octocat"; got != want {
		t.Errorf("identify() = %q, want %q", got, want)
	}
}

// TestWhoamiJSONEmitsTheRowsLoginIncluded is the reason for this task:
// `--json` used to be silently accepted and ignored, so a script had to
// scrape the login out of a text column that moved when the Go binary
// inserted a source-name column. Run against the fixture profile (never the
// shipped one) through $ANTLER_HTTP_REPLAY, the same seam
// TestWhoamiShowsRolesAndTheResolution uses for the text golden -- no VPN,
// no credentials, no network.
func TestWhoamiJSONEmitsTheRowsLoginIncluded(t *testing.T) {
	replay := t.TempDir()
	rec := `{"status":200,"body":{"name":"a.dev","displayName":"Dev, A"}}`
	if err := os.WriteFile(filepath.Join(replay, "GET_rest_api_2_myself_.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", fixtureProfileDir(t, "example.json"))
	t.Setenv("ANTLER_HTTP_REPLAY", replay)
	t.Setenv("ANTLER_PROJECT", "example-project")

	var out, errOut bytes.Buffer
	if code := Execute([]string{"whoami", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut.String())
	}
	if dropSeamNotice(errOut.String()) != "" {
		t.Fatalf("stderr should be empty for a working credential: %s", errOut.String())
	}

	var doc whoamiDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "organisation example") && strings.Contains(out.String(), "  OK   ") {
		t.Fatalf("stdout still looks like the text table:\n%s", out.String())
	}
	if len(doc.Rows) != 1 {
		t.Fatalf("rows = %+v, want exactly one (the fixture profile has one role)", doc.Rows)
	}
	if doc.Rows[0].Login != "a.dev" {
		t.Errorf("rows[0].login = %q, want %q", doc.Rows[0].Login, "a.dev")
	}
	if doc.Rows[0].Role != "issues" {
		t.Errorf("rows[0].role = %q, want %q", doc.Rows[0].Role, "issues")
	}
	if doc.Rows[0].Status != "OK" {
		t.Errorf("rows[0].status = %q, want OK", doc.Rows[0].Status)
	}
	if want := "a.dev (A Dev)"; doc.Rows[0].Display != want {
		t.Errorf("rows[0].display = %q, want %q -- the text row's format must be unchanged", doc.Rows[0].Display, want)
	}
}

// jenkinsIdentify asks identify() about a jenkins target served by body.
func jenkinsIdentify(t *testing.T, body string) (string, string, error) {
	t.Helper()
	c, target := identifyHarness(t, body)
	target.Kind = "jenkins"
	return identify(context.Background(), c, target)
}

func TestWhoamiJenkinsReportsTheUserID(t *testing.T) {
	login, display, err := jenkinsIdentify(t, `{"id":"user-0000","fullName":"Sample, Pat"}`)
	if err != nil {
		t.Fatal(err)
	}
	if login != "user-0000" || display != "user-0000 (Pat Sample)" {
		t.Errorf("login %q display %q", login, display)
	}
}

func TestWhoamiJenkinsFullNameCannotForgeALine(t *testing.T) {
	_, display, err := jenkinsIdentify(t, `{"id":"user-0000","fullName":"Pat\nforged: line"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(display, "\n") {
		t.Errorf("display = %q", display)
	}
}

// Jenkins answers 200 with id "anonymous" for a credential it did not accept,
// so a status check alone would report a dead token as working.
func TestWhoamiJenkinsAnonymousIsAFailure(t *testing.T) {
	_, _, err := jenkinsIdentify(t, `{"id":"anonymous"}`)
	if err == nil || !strings.Contains(err.Error(), "anonymous") || !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("err = %v, want a not-accepted (anonymous) failure", err)
	}
}

// W4. One source filling two roles -- the GitHub corpus's issues and code --
// failed with the same error once per role, and whoami exited 0 over the FAIL
// rows, which a script checking a setup read as a working one. The failure is
// printed once, every row still prints, and the run exits 1, under --json too.
func TestWhoamiPrintsAFailureOnceAndExitsNonZero(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "replay-github"))
	t.Setenv("ANTLER_PROJECT", "walk-github")
	// A replay directory with no recording: every row fails, in one sentence.
	t.Setenv("ANTLER_HTTP_REPLAY", t.TempDir())
	for _, args := range [][]string{{"whoami"}, {"whoami", "--json"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Execute(args, &out, &errOut)
			stderr := dropSeamNotice(errOut.String())
			if code != 1 {
				t.Errorf("exit %d, want 1 with FAIL rows", code)
			}
			if n := strings.Count(stderr, "has no recording"); n != 1 {
				t.Errorf("the shared failure is printed %d times:\n%s", n, stderr)
			}
			if !strings.Contains(stderr, "antler: 2 of 2 roles could not be checked: issues, code; the error is above") {
				t.Errorf("stderr does not end naming the failed roles:\n%s", stderr)
			}
			if n := strings.Count(out.String(), "FAIL"); n != 2 {
				t.Errorf("%d FAIL rows, want 2:\n%s", n, out.String())
			}
		})
	}
}

// The exit code is 3 when any failed row could not reach its host, as for
// every other read, whichever row failed first.
func TestWhoamiExitsThreeWhenAFailedRowWasUnreachable(t *testing.T) {
	var f failedRoles
	f.add("issues", errors.New("the token was rejected"))
	f.add("code", fmt.Errorf("host unreachable: code.example.invalid: %w", transport.ErrUnreachable))
	f.of = 2
	if code := exitStatus(f.err(), io.Discard); code != 3 {
		t.Errorf("exit %d with an unreachable row, want 3", code)
	}
	var g failedRoles
	g.add("issues", errors.New("the token was rejected"))
	g.of = 2
	if code := exitStatus(g.err(), io.Discard); code != 1 {
		t.Errorf("exit %d with a rejected token, want 1", code)
	}
	var none failedRoles
	if err := none.err(); err != nil {
		t.Errorf("no failed row, err = %v", err)
	}
}
