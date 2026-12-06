package githubv3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// routedHarness answers by path+page and records every path?query asked.
func routedHarness(t *testing.T, routes map[string]string, next map[string]bool) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := r.URL.EscapedPath()
		if p := r.URL.Query().Get("page"); p != "" {
			k += "?page=" + p
		}
		asked = append(asked, k)
		body, ok := routes[k]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if next[k] {
			w.Header().Set("Link", `<https://api.example.invalid/x?page=2>; rel="next"`)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "gh", Kind: "github", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "github.com", "gh"), &asked
}

func TestCommitChecksMergesStatusesAndCheckRunsAcrossPages(t *testing.T) {
	const p = "/repos/o/r/commits/abc"
	a, asked := routedHarness(t, map[string]string{
		p + "/status": `{"statuses":[{"context":"ci/jenkins","state":"error","description":"broke","target_url":"https://ci.example.invalid/1","updated_at":"2026-11-13T10:00:00Z"}]}`,
		p + "/check-runs": `{"check_runs":[
		  {"name":"build","status":"in_progress","conclusion":null,"html_url":"https://x.invalid/1","started_at":"2026-11-13T09:00:00Z"},
		  {"name":"queued","status":"queued","conclusion":null}]}`,
		p + "/check-runs?page=2": `{"check_runs":[
		  {"name":"lint","status":"completed","conclusion":"timed_out","details_url":"https://x.invalid/2","completed_at":"2026-11-13T11:00:00Z","output":{"title":"too slow"}},
		  {"name":"docs","status":"completed","conclusion":"neutral"}]}`,
	}, map[string]bool{p + "/check-runs": true})
	got, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("o/r"), "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ key, kind, state, raw string }{
		{"ci/jenkins", "status", forge.CheckFailure, "error"},
		{"build", "check-run", forge.CheckRunning, "in_progress"},
		{"queued", "check-run", forge.CheckPending, "queued"},
		{"lint", "check-run", forge.CheckFailure, "timed_out"},
		{"docs", "check-run", forge.CheckSkipped, "neutral"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d checks, want %d: %+v (asked %v)", len(got), len(want), got, *asked)
	}
	for i, w := range want {
		g := got[i]
		if g.Key != w.key || g.Kind != w.kind || g.State != w.state || g.RawState != w.raw {
			t.Errorf("check %d = %+v, want %+v", i, g, w)
		}
	}
	if got[3].URL != "https://x.invalid/2" || got[3].Description != "too slow" || got[3].Updated.IsZero() {
		t.Errorf("lint lost its details_url fallback, title or completion time: %+v", got[3])
	}
	if got[1].Updated.IsZero() {
		t.Errorf("a running check's started_at was not used: %+v", got[1])
	}
}

// A workflow run by both push and pull_request reports each job twice under
// one name, in two check suites; it counts once, as its newest run.
func TestCommitChecksCountsAJobFromTwoSuitesOnce(t *testing.T) {
	const p = "/repos/o/r/commits/abc"
	a, _ := routedHarness(t, map[string]string{
		p + "/status": `{"statuses":[]}`,
		p + "/check-runs": `{"check_runs":[
		  {"id":20,"name":"build","status":"completed","conclusion":"success"},
		  {"id":5,"name":"lint","status":"completed","conclusion":"success"},
		  {"id":10,"name":"build","status":"completed","conclusion":"failure"},
		  {"id":30,"name":"lint","status":"in_progress","conclusion":null}]}`,
	}, nil)
	got, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("o/r"), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Key != "build" || got[0].State != forge.CheckSuccess ||
		got[1].Key != "lint" || got[1].State != forge.CheckRunning {
		t.Fatalf("got %+v, want build success (id 20) then lint running (id 30)", got)
	}
}

// A run whose status is not completed has no verdict, whatever its
// conclusion field says.
func TestACheckRunNotCompletedIsNeverSuccess(t *testing.T) {
	for _, st := range []string{"in_progress", "queued", "requested", "waiting", "pending", "something"} {
		if s, _ := checkRunState(st, "success"); s == forge.CheckSuccess {
			t.Errorf("status %q with conclusion success read as success", st)
		}
	}
}

func TestCommitChecksWithNothingReportedIsAnEmptyNonNilList(t *testing.T) {
	const p = "/repos/o/r/commits/abc"
	a, _ := routedHarness(t, map[string]string{p + "/status": `{"statuses":[]}`, p + "/check-runs": `{"check_runs":[]}`}, nil)
	got, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("o/r"), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("got %#v, want a non-nil empty slice", got)
	}
}

func TestCommitChecksRefusesPastItsPageBound(t *testing.T) {
	const p = "/repos/o/r/commits/abc"
	routes := map[string]string{p + "/status": `{"statuses":[]}`, p + "/check-runs": `{"check_runs":[]}`}
	next := map[string]bool{p + "/check-runs": true}
	for i := 2; i <= checkPages; i++ {
		k := p + "/check-runs?page=" + strconv.Itoa(i)
		routes[k] = `{"check_runs":[]}`
		next[k] = true
	}
	a, _ := routedHarness(t, routes, next)
	_, err := a.CommitChecks(context.Background(), forge.ParseRepoRef("o/r"), "abc")
	if _, ok := err.(*forge.TooManyChecksError); !ok {
		t.Fatalf("err = %v, want TooManyChecksError rather than a partial list", err)
	}
}
