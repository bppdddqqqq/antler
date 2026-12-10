package githubv3

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// sent is one request as the server saw it.
type sent struct {
	method, path, query, contentType, body string
}

// directSender is the Sender with the gate taken out: it sends through the
// real client's SendReply, so the test sees the wire, or under dry sends
// nothing at all, as the gate's --dry-run does. calls counts every request a
// writer handed it, so a writer that reached the server some other way is
// caught by the count, not only by the server's log.
type directSender struct {
	c     *transport.Client
	dry   bool
	calls int
}

func (s *directSender) SendReply(ctx context.Context, method, path string, q url.Values, body any) (ci.Reply, bool, error) {
	s.calls++
	if s.dry {
		return ci.Reply{}, false, nil
	}
	r, err := s.c.SendReply(ctx, method, path, q, body)
	if err != nil {
		return ci.Reply{}, false, err
	}
	return ci.Reply{Status: r.Status, Location: r.Header.Get("Location"), Body: r.Body}, true, nil
}

type answer struct {
	code int
	body string
}

// testNow is the writer's clock in these tests: a day after run-completed.json
// was created.
var testNow = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

// writeRig answers from route(method, escaped path, raw query) and records
// every request.
func writeRig(t *testing.T, dry bool, route func(method, path, query string) answer) (*Writer, *directSender, *[]sent) {
	t.Helper()
	var got []sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, sent{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Content-Type"), string(b)})
		a := route(r.Method, r.URL.EscapedPath(), r.URL.RawQuery)
		if strings.HasPrefix(a.body, "{") {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(a.code)
		_, _ = w.Write([]byte(a.body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "github",
	}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	s := &directSender{c: c, dry: dry}
	w := NewWriter(c, []string{"octo-org/repo-one"}, s)
	w.now = func() time.Time { return testNow }
	return w, s, &got
}

func posts(got []sent) []sent {
	var out []sent
	for _, s := range got {
		if s.method != "GET" {
			out = append(out, s)
		}
	}
	return out
}

const runID = 30433650

var runPath = repoPath + "/actions/runs/" + strconv.Itoa(runID)

// runningRun is run-completed.json still in progress.
func runningRun(t *testing.T) string {
	r := strings.Replace(fixture(t, "run-completed.json"), `"status": "completed"`, `"status": "in_progress"`, 1)
	return strings.Replace(r, `"conclusion": "failure"`, `"conclusion": null`, 1)
}

// rebuildRig serves the run as body, and answers the rerun with code.
func rebuildRig(t *testing.T, dry bool, body string, code int, reply string) (*Writer, *directSender, *[]sent) {
	return writeRig(t, dry, func(m, p, _ string) answer {
		switch {
		case m == "GET" && p == runPath:
			return answer{200, body}
		case m == "POST" && p == runPath+"/rerun":
			return answer{code, reply}
		}
		return answer{404, `{"message":"Not Found"}`}
	})
}

func TestPlanRebuildOfAFinishedRunSendsNoParametersAndSaysWhatGitHubCarries(t *testing.T) {
	w, s, _ := rebuildRig(t, false, fixture(t, "run-completed.json"), 201, "")
	plan, err := w.PlanRebuild(context.Background(), wfP, runID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Params == nil || len(plan.Params) != 0 {
		t.Errorf("params = %#v, want empty and non-nil", plan.Params)
	}
	if plan.Build.Number != runID || plan.Build.URL != "https://github.invalid/octo-org/repo-one/actions/runs/30433650" {
		t.Errorf("build = %+v", plan.Build)
	}
	want := "re-runs every job of run #30433650 as its next attempt, on the same commit, ref and event payload; " +
		"secrets and variables are read again, and antler sends no parameters"
	if plan.Note != want {
		t.Errorf("note:\n%q\nwant\n%q", plan.Note, want)
	}
	if s.calls != 0 {
		t.Errorf("planning sent %d requests", s.calls)
	}
}

func TestPlanRebuildRefusesARunThatHasNotFinished(t *testing.T) {
	w, s, got := rebuildRig(t, false, runningRun(t), 201, "")
	_, err := w.PlanRebuild(context.Background(), wfP, runID)
	if err == nil || !strings.Contains(err.Error(), "GitHub re-runs only a finished run") {
		t.Errorf("err = %v", err)
	}
	if s.calls != 0 || len(posts(*got)) != 0 {
		t.Errorf("sent %+v", posts(*got))
	}
}

func TestPlanRebuildRefusesARunOlderThanThirtyDays(t *testing.T) {
	w, s, got := rebuildRig(t, false, fixture(t, "run-completed.json"), 201, "")
	// run-completed.json was created 2026-11-17T11:00Z.
	w.now = func() time.Time { return time.Date(2026, 12, 17, 11, 0, 1, 0, time.UTC) }
	_, err := w.PlanRebuild(context.Background(), wfP, runID)
	if err == nil || !strings.Contains(err.Error(), "GitHub re-runs a run only within 30 days of its creation") {
		t.Errorf("err = %v", err)
	}
	if s.calls != 0 || len(posts(*got)) != 0 {
		t.Errorf("sent %+v", posts(*got))
	}
	// A second inside the boundary is planned.
	w.now = func() time.Time { return time.Date(2026, 12, 17, 10, 59, 59, 0, time.UTC) }
	if _, err := w.PlanRebuild(context.Background(), wfP, runID); err != nil {
		t.Errorf("inside 30 days: %v", err)
	}
}

func TestRebuildPostsTheRerunWithNoBodyAndAnswersWithTheRunPage(t *testing.T) {
	w, s, got := rebuildRig(t, false, fixture(t, "run-completed.json"), 201, "")
	ctx := context.Background()
	plan, err := w.PlanRebuild(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}, runID)
	if err != nil {
		t.Fatal(err)
	}
	q, err := w.Rebuild(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	if q == nil || q.QueueURL != "https://github.invalid/octo-org/repo-one/actions/runs/30433650" {
		t.Errorf("queued = %+v", q)
	}
	ps := posts(*got)
	if s.calls != 1 || len(ps) != 1 || ps[0].method != "POST" || ps[0].path != runPath+"/rerun" || ps[0].body != "" || ps[0].query != "" {
		t.Errorf("calls %d, posts %+v", s.calls, ps)
	}
}

func TestRebuildUnderDryRunSendsNothingAndReportsNothing(t *testing.T) {
	w, s, got := rebuildRig(t, true, fixture(t, "run-completed.json"), 201, "")
	ctx := context.Background()
	plan, err := w.PlanRebuild(ctx, wfP, runID)
	if err != nil {
		t.Fatal(err)
	}
	q, err := w.Rebuild(ctx, plan)
	if q != nil || err != nil {
		t.Errorf("dry: %+v %v", q, err)
	}
	if s.calls != 1 || len(posts(*got)) != 0 {
		t.Errorf("calls %d posts %+v", s.calls, posts(*got))
	}
}

func TestRebuildAnsweredOtherwiseSaysItMayHaveTakenEffect(t *testing.T) {
	w, _, _ := rebuildRig(t, false, fixture(t, "run-completed.json"), 200, "<html>portal</html>")
	ctx := context.Background()
	plan, err := w.PlanRebuild(ctx, wfP, runID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Rebuild(ctx, plan)
	if err == nil || !strings.Contains(err.Error(), "The request reached the server, so it may have taken effect") ||
		!strings.Contains(err.Error(), "GitHub answered 200") {
		t.Errorf("err = %v", err)
	}
}

func TestAbortPostsTheCancel(t *testing.T) {
	cancel := 202
	w, s, got := writeRig(t, false, func(m, p, _ string) answer {
		if m == "POST" && p == runPath+"/cancel" {
			return answer{cancel, "{}"}
		}
		return answer{404, `{"message":"Not Found"}`}
	})
	ctx := context.Background()
	ok, err := w.Abort(ctx, wfP, runID)
	if !ok || err != nil {
		t.Errorf("abort: %v %v", ok, err)
	}
	ps := posts(*got)
	if s.calls != 1 || len(ps) != 1 || ps[0].path != runPath+"/cancel" || ps[0].body != "" {
		t.Errorf("calls %d posts %+v", s.calls, ps)
	}

	cancel = 409
	ok, err = w.Abort(ctx, wfP, runID)
	want := "GitHub says the run can no longer be cancelled; it may have just finished -- check with antler ci build"
	if ok || err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("409: %v %v", ok, err)
	}

	*got, s.calls = nil, 0
	if ok, err := w.Abort(ctx, wfP, 0); ok || err == nil || !strings.Contains(err.Error(), "internal") {
		t.Errorf("number 0: %v %v", ok, err)
	}
	if s.calls != 0 || len(*got) != 0 {
		t.Errorf("number 0 sent %+v", *got)
	}
}

// The workflow file a dispatch is planned from. Every input resolves with
// --param ticket=X, so the body carries all of them.
const dispatchYML = `on:
  workflow_dispatch:
    inputs:
      target:
        type: string
        default: staging
      dry_run:
        type: boolean
        default: true
      level:
        type: choice
        options: [info, debug]
        default: debug
      ticket:
        required: true
      notify:
        type: boolean
        default: false
`

var branchP = ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}

// dispatchRig serves the workflow (as workflow), its file holding yml at
// refs/heads/main, and answers the dispatch with code and reply.
func dispatchRig(t *testing.T, workflow, yml string, code int, reply string) (*Writer, *directSender, *[]sent) {
	return writeRig(t, false, func(m, p, q string) answer {
		switch {
		case m == "GET" && p == repoPath+"/actions/workflows/ci.yml":
			return answer{200, workflow}
		case m == "GET" && p == contentsPath && q == "ref=refs%2Fheads%2Fmain":
			return answer{200, contents(t, yml)}
		case m == "POST" && p == repoPath+"/actions/workflows/ci.yml/dispatches":
			return answer{code, reply}
		}
		return answer{404, `{"message":"Not Found"}`}
	})
}

func TestRunDispatchesEveryInputAsAStringOnTheFullyQualifiedBranch(t *testing.T) {
	// html_url names the file at the default branch, here trunk; the dispatch
	// is on main.
	wf := strings.Replace(fixture(t, "workflow-ci.json"), "/blob/main/", "/blob/trunk/", 1)
	w, s, got := dispatchRig(t, wf, dispatchYML, 204, "")
	ctx := context.Background()
	plan, err := w.PlanRun(ctx, branchP, 0, []ci.Override{{Name: "ticket", Value: "KEY-1"}, {Name: "notify", Value: "true"}})
	if err != nil {
		t.Fatal(err)
	}
	// The link is the file the inputs were read from: at the branch, not at
	// the default branch html_url names.
	if want := "https://github.invalid/octo-org/repo-one/blob/" + strings.Join(branchP[3:], "/") + "/.github/workflows/ci.yml"; plan.JobURL != want || len(plan.Params) != 5 {
		t.Errorf("plan = %+v, want JobURL %s", plan, want)
	}
	q, err := w.Run(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	if q == nil || q.QueueURL != "" {
		t.Errorf("a 204 names no queue item: %+v", q)
	}
	ps := posts(*got)
	if s.calls != 1 || len(ps) != 1 {
		t.Fatalf("calls %d posts %+v", s.calls, ps)
	}
	// Every input, defaults included, each a string; the ref fully qualified
	// so a tag of the branch's name cannot be what runs.
	want := `{"ref":"refs/heads/main","inputs":{"dry_run":"true","level":"debug","notify":"true","target":"staging","ticket":"KEY-1"}}`
	if ps[0].body != want || ps[0].contentType != "application/json" {
		t.Errorf("body %s (%s)\nwant %s", ps[0].body, ps[0].contentType, want)
	}
}

func TestRunAnsweredWithTheRunPageUsesIt(t *testing.T) {
	w, _, _ := dispatchRig(t, fixture(t, "workflow-ci.json"), "on: workflow_dispatch\n", 200,
		`{"workflow_run_id":1,"html_url":"https://github.invalid/octo-org/repo-one/actions/runs/1"}`)
	ctx := context.Background()
	plan, err := w.PlanRun(ctx, branchP, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	q, err := w.Run(ctx, plan)
	if err != nil || q == nil || q.QueueURL != "https://github.invalid/octo-org/repo-one/actions/runs/1" {
		t.Errorf("%+v %v", q, err)
	}
}

func TestPlanRunRefusesWhatGitHubCannotDispatch(t *testing.T) {
	ctx := context.Background()
	w, s, got := dispatchRig(t, fixture(t, "workflow-ci.json"), dispatchYML, 204, "")

	// Before any request: the branch, and --from.
	_, err := w.PlanRun(ctx, wfP, 0, nil)
	if err == nil || !strings.Contains(err.Error(), "name the branch to run on: octo-org/repo-one/ci.yml/<branch>") {
		t.Errorf("three segments: %v", err)
	}
	_, err = w.PlanRun(ctx, branchP, 4, nil)
	if err == nil || !strings.Contains(err.Error(), "GitHub does not report the inputs a run was dispatched with") {
		t.Errorf("--from: %v", err)
	}
	if len(*got) != 0 {
		t.Errorf("asked %+v before refusing", *got)
	}

	// The inputs, through ci.ResolveRun.
	for name, c := range map[string]struct {
		yml       string
		overrides []ci.Override
		words     string
	}{
		"required":   {dispatchYML, nil, "the job gives no default for it; set it with --param ticket=VALUE"},
		"bad choice": {dispatchYML, []ci.Override{{Name: "ticket", Value: "x"}, {Name: "level", Value: "trace"}}, `"trace" is not one of its choices: "info", "debug"`},
		"number":     {"on:\n  workflow_dispatch:\n    inputs:\n      n:\n        type: number\n        default: 3\n", nil, "not a type antler can send"},
	} {
		w, s, got := dispatchRig(t, fixture(t, "workflow-ci.json"), c.yml, 204, "")
		_, err := w.PlanRun(ctx, branchP, 0, c.overrides)
		if !errors.Is(err, ci.ErrRunRefused) || !strings.Contains(err.Error(), c.words) {
			t.Errorf("%s: %v", name, err)
		}
		if s.calls != 0 || len(posts(*got)) != 0 {
			t.Errorf("%s: sent", name)
		}
	}
	// A disabled workflow, and one with no workflow_dispatch.
	w, _, _ = dispatchRig(t, fixture(t, "workflow-disabled.json"), dispatchYML, 204, "")
	_, err = w.PlanRun(ctx, branchP, 0, nil)
	if err == nil || !strings.Contains(err.Error(), `"disabled_manually"`) {
		t.Errorf("disabled: %v", err)
	}
	w, _, _ = dispatchRig(t, fixture(t, "workflow-ci.json"), "on: push\n", 204, "")
	_, err = w.PlanRun(ctx, branchP, 0, nil)
	if err == nil || !strings.Contains(err.Error(), "no workflow_dispatch trigger") {
		t.Errorf("no dispatch: %v", err)
	}
	if s.calls != 0 {
		t.Errorf("sent %d", s.calls)
	}
}

// A secondary rate limit on a write is worded and sent once: a retry of a
// secondary limit is what GitHub says extends it.
func TestASecondaryRateLimitOnAWriteIsWordedAndSentOnce(t *testing.T) {
	const limit = `{"message":"You have exceeded a secondary rate limit. Please wait a few minutes before you try again."}`
	w, s, got := writeRig(t, false, func(m, p, q string) answer {
		switch {
		case m == "GET" && p == runPath:
			return answer{200, fixture(t, "run-completed.json")}
		case m == "GET" && p == repoPath+"/actions/workflows/ci.yml":
			return answer{200, fixture(t, "workflow-ci.json")}
		case m == "GET" && p == contentsPath:
			return answer{200, contents(t, "on: workflow_dispatch\n")}
		case m == "POST":
			return answer{403, limit}
		}
		return answer{404, `{"message":"Not Found"}`}
	})
	ctx := context.Background()
	check := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "GitHub's secondary rate limit") || !strings.Contains(err.Error(), "nothing was retried") {
			t.Errorf("%s: %v", name, err)
		}
		if n := len(posts(*got)); n != 1 {
			t.Errorf("%s: sent %d times", name, n)
		}
		*got = nil
	}
	rp, err := w.PlanRebuild(ctx, wfP, runID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Rebuild(ctx, rp)
	check("rebuild", err)
	_, err = w.Abort(ctx, wfP, runID)
	check("abort", err)
	plan, err := w.PlanRun(ctx, branchP, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Run(ctx, plan)
	check("run", err)
	if s.calls != 3 {
		t.Errorf("calls %d", s.calls)
	}
}

// TestTheWriterIsTheOnlyWayToAPost: the reader holds no Sender, so nothing
// built by New can send anything but a GET (TestTheAdapterSendsOnlyGET walks
// it); only a Writer, built with the gate's Sender, reaches a POST.
func TestTheWriterIsTheOnlyWayToAPost(t *testing.T) {
	sender := reflect.TypeOf((*ci.Sender)(nil)).Elem()
	at := reflect.TypeOf(Adapter{})
	for i := 0; i < at.NumField(); i++ {
		f := at.Field(i)
		if f.Type.Implements(sender) || (f.Type.Kind() == reflect.Interface && sender.Implements(f.Type)) {
			t.Errorf("Adapter.%s can hold a ci.Sender", f.Name)
		}
	}
	var _ ci.Writer = (*Writer)(nil)
	var _ ci.CI = (*Adapter)(nil)
	if _, ok := any(New(nil, nil)).(ci.Writer); ok {
		t.Error("the reader is a ci.Writer")
	}
}

func TestFileAtBranchEscapesEachSegmentAndKeepsAnUnknownShape(t *testing.T) {
	w := wireWorkflow{Path: ".github/workflows/ci.yml", HTMLURL: "https://github.invalid/o/r/blob/main/.github/workflows/ci.yml"}
	if got := fileAtBranch(w, "probe/a b#1"); got != "https://github.invalid/o/r/blob/probe/a%20b%231/.github/workflows/ci.yml" {
		t.Errorf("got %s", got)
	}
	odd := wireWorkflow{Path: "dynamic/x", HTMLURL: "https://github.invalid/o/r/actions/workflows/x"}
	if got := fileAtBranch(odd, "main"); got != odd.HTMLURL {
		t.Errorf("got %s", got)
	}
}
