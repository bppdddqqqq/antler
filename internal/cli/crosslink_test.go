package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func TestAPullRequestsIssueIsItsBranchsKeyElseItsTitles(t *testing.T) {
	prefixes := []string{"PROJ", "IPROJ"}
	for _, c := range []struct {
		name, branch, title string
		want                []string
	}{
		{"branch wins over title", "feature/PROJ-12-grid", "PROJ-99: related", []string{"PROJ-12"}},
		{"title when the branch names none", "feature/grid", "PROJ-7: grid paging", []string{"PROJ-7"}},
		{"several keys, first seen first, no repeats", "fix/PROJ-3-and-PROJ-4-PROJ-3", "", []string{"PROJ-3", "PROJ-4"}},
		// Go counts _ as a word character, so \b refused this one.
		{"an underscore after the key", "feature/PROJ-12_fix", "", []string{"PROJ-12"}},
		{"an underscore before the key", "fix_PROJ-12", "", []string{"PROJ-12"}},
		// Lower case is not read as a key: release-2 is not a ticket.
		{"lower case is no key", "release-2", "hotfix-12", nil},
		{"a key must end on a boundary", "feature/PROJ-12x", "", nil},
		{"a key must start on a boundary", "feature/xPROJ-12", "", nil},
		// The shape alone reads these as tickets; the prefixes do not.
		{"look-alikes in the title are no key", "fix/export", "Fix UTF-8 decoding, CVE-2024-1234, AES-256", nil},
		{"a look-alike branch falls back to the title", "fix/UTF-8-export", "PROJ-7: export", []string{"PROJ-7"}},
		{"a prefix is a whole project key", "feature/IPROJ-5", "", []string{"IPROJ-5"}},
		{"nothing at all", "master", "Tidy", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			pr := forge.PullRequest{Title: c.title, Source: forge.Ref{Display: c.branch}}
			if got := pkgclient.PRIssueKeys(pr, prefixes); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("prIssueKeys = %v, want %v", got, c.want)
			}
		})
	}
}

// An organisation that has declared no project keys keeps the shape match,
// rather than an answer that is always empty.
func TestNoPrefixesKeepsEveryKeyTheShapeFinds(t *testing.T) {
	pr := forge.PullRequest{Source: forge.Ref{Display: "fix/UTF-8-and-PROJ-7"}}
	if got, want := pkgclient.PRIssueKeys(pr, nil), []string{"UTF-8", "PROJ-7"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("prIssueKeys = %v, want %v", got, want)
	}
}

// From the ticket's side the title counts even when the branch names another
// ticket, and PROJ-1 must not match PROJ-12.
func TestAPullRequestMentionsAnIssueInItsBranchOrItsTitle(t *testing.T) {
	pr := forge.PullRequest{Title: "PROJ-99: follow-up", Source: forge.Ref{Display: "feature/PROJ-12-grid"}}
	for key, want := range map[string]bool{"PROJ-12": true, "PROJ-99": true, "PROJ-1": false} {
		if got := pkgclient.PRMentionsIssue(pr, key); got != want {
			t.Errorf("pkgclient.PRMentionsIssue(%s) = %v, want %v", key, got, want)
		}
	}
}

func onePRServer(branch, title string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id": 932, "state": "OPEN", "title": %q,
		  "fromRef": {"displayId": %q, "id": "refs/heads/x"},
		  "toRef": {"displayId": "master", "id": "refs/heads/master"},
		  "author": {"user": {"name": "a.dev", "displayName": "A Dev"}}, "reviewers": []}`, title, branch)
	}
}

func TestPRIssuePrintsTheKeyAndAsksForNoMergeCheck(t *testing.T) {
	var paths []string
	srv := onePRServer("feature/PROJ-12-grid", "Wire the grid")
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		srv(w, r)
	})
	out := h.run(t, prRegistration(), "pr", "932", "--issue")
	if out != "PROJ-12\n" {
		t.Fatalf("stdout = %q, want %q", out, "PROJ-12\n")
	}
	for _, p := range paths {
		if strings.HasSuffix(p, "/merge") {
			t.Fatalf("--issue asked for the merge check: %v", paths)
		}
	}
}

func TestPRIssueJSONIsThePRAndItsKeys(t *testing.T) {
	h := newModelHarness(t, onePRServer("feature/grid", "PROJ-7: grid"))
	out := h.run(t, prRegistration(), "pr", "932", "--issue", "--json")
	var d prIssueJSON
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if d.PR != 932 || !reflect.DeepEqual(d.Issues, []string{"PROJ-7"}) {
		t.Fatalf("got %+v", d)
	}
}

func TestPRIssueSkipsALookAlikeForTheTitlesKey(t *testing.T) {
	h := newModelHarness(t, onePRServer("fix/UTF-8-export", "PROJ-7: export"))
	if out := h.run(t, prRegistration(), "pr", "932", "--issue"); out != "PROJ-7\n" {
		t.Fatalf("stdout = %q, want %q", out, "PROJ-7\n")
	}
}

func TestPRIssueRefusesByNameWhenNothingNamesAKey(t *testing.T) {
	h := newModelHarness(t, onePRServer("feature/grid", "Wire the grid"))
	err := h.try(prRegistration(), "pr", "932", "--issue")
	if err == nil || !strings.Contains(err.Error(), "names no issue key") {
		t.Fatalf("err = %v, want a refusal naming the missing key", err)
	}
}

func TestIssuePRPrintsEveryPRNamingTheKeyInAnyState(t *testing.T) {
	var query string
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"isLastPage": true, "values": [
		  {"id": 3, "state": "OPEN", "title": "Unrelated", "fromRef": {"displayId": "feature/PROJ-120"}, "toRef": {"displayId": "master"}, "author": {"user": {"name": "a"}}, "reviewers": []},
		  {"id": 2, "state": "MERGED", "title": "PROJ-12: follow-up", "fromRef": {"displayId": "fix/tidy"}, "toRef": {"displayId": "master"}, "author": {"user": {"name": "a"}}, "reviewers": []},
		  {"id": 1, "state": "DECLINED", "title": "First go", "fromRef": {"displayId": "feature/PROJ-12-grid"}, "toRef": {"displayId": "master"}, "author": {"user": {"name": "a"}}, "reviewers": []}
		]}`))
	})
	out := h.run(t, issueRegistration(h.env.Cfg), "issue", "proj-12", "--pr")
	if out != "2\n1\n" {
		t.Fatalf("stdout = %q, want %q", out, "2\n1\n")
	}
	if !strings.Contains(query, "state=ALL") {
		t.Fatalf("asked %q, want every state", query)
	}
}

func TestIssuePRRefusesJSONRaw(t *testing.T) {
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("--json-raw was refused too late: %s was asked", r.URL.Path)
	})
	err := h.try(issueRegistration(h.env.Cfg), "issue", "PROJ-12", "--pr", "--json-raw")
	if err == nil || !strings.Contains(err.Error(), "--json-raw") {
		t.Fatalf("err = %v, want a --json-raw refusal", err)
	}
}

// A GitLab issue is #12 within a repository, so neither lookup has a key
// shape to read there; both refuse by naming the tracker, before any request.
func TestBothLookupsRefuseANonJiraTrackerByName(t *testing.T) {
	profiles := t.TempDir()
	if err := os.WriteFile(filepath.Join(profiles, "p.json"), []byte(`{
	  "schema": 2, "name": "crosslink-gitlab", "description": "placeholder",
	  "sources": {"ex-gitlab": {"kind": "gitlab", "host": "gitlab.example", "credentialKey": "ex-gitlab"}},
	  "organisations": {"crosslink-example": {
	    "roles": {"issues": "ex-gitlab", "code": "ex-gitlab", "wiki": "ex-gitlab"},
	    "defaults": {"gitlab": {"repos": ["acme/widgets"]}}
	  }},
	  "projects": {"crosslink-gitlab": {"organisation": "crosslink-example", "roots": ["/nowhere/crosslink-gitlab"]}}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(user, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("ANTLER_CONFIG", user)
	t.Setenv("ANTLER_PROJECT", "")
	cfg, err := config.Assemble(config.ResolveInput{For: "crosslink-example", SkipMarker: true})
	if err != nil || cfg.Resolution == nil {
		t.Fatalf("the test organisation did not resolve: %v %v", err, cfg.ResolutionErr)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a request was sent before the refusal: %s", r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	h := &modelHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr, Stdin: strings.NewReader(""),
		Store:           secret.Fake{"ex-gitlab": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	for _, c := range []struct {
		reg  registration
		verb string
		args []string
	}{
		{prRegistration(), "pr", []string{"12", "--issue"}},
		{issueRegistration(cfg), "issue", []string{"PROJ-12", "--pr"}},
	} {
		err := h.try(c.reg, c.verb, c.args...)
		if err == nil || !strings.Contains(err.Error(), "the issues role here is gitlab") {
			t.Errorf("%s %v: err = %v, want a refusal naming gitlab", c.verb, c.args, err)
		}
	}
}
