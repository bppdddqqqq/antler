package jenkinsv2

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type req struct{ method, uri string }

// serve answers each request from route(path), recording every one so a test
// can assert on method and wire path.
func serve(t *testing.T, route func(path string) (int, string)) (*Adapter, *[]req) {
	t.Helper()
	var asked []req
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, req{r.Method, r.URL.RequestURI()})
		code, body := route(r.URL.EscapedPath())
		if strings.HasPrefix(body, "<") {
			w.Header().Set("Content-Type", "text/html")
		} else if strings.HasPrefix(body, "{") {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", Kind: "jenkins",
	}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c), &asked
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "fixtures", "jenkins", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func byName(jobs []ci.Job) map[string]ci.Job {
	m := map[string]ci.Job{}
	for _, j := range jobs {
		m[j.Path[len(j.Path)-1]] = j
	}
	return m
}

func TestJobsMarksADeadBranchOrphaned(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 200, fixture(t, "branch-jobs.json") })
	jobs, err := a.Jobs(context.Background(), ci.JobPath{"team-folder", "repo-one.pullrequests"})
	if err != nil {
		t.Fatal(err)
	}
	m := byName(jobs)
	if m["PR-700"].State != ci.StateOrphaned {
		t.Errorf("dead branch state = %q, want orphaned", m["PR-700"].State)
	}
	if m["PR-854"].State != ci.StateEnabled {
		t.Errorf("live branch state = %q, want enabled", m["PR-854"].State)
	}
	if l := m["PR-854"].Last; l == nil || l.Result != "success" || l.Number != 3 {
		t.Errorf("last build = %+v", l)
	}
}

func TestJobsMarksASwitchedOffJobDisabled(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 200, fixture(t, "folder-jobs.json") })
	jobs, err := a.Jobs(context.Background(), ci.JobPath{"team-folder"})
	if err != nil {
		t.Fatal(err)
	}
	m := byName(jobs)
	if m["old-docs"].State != ci.StateDisabled || m["old-docs"].Kind != "freestyle" {
		t.Errorf("old-docs = %+v", m["old-docs"])
	}
	if m["sub-folder"].Kind != "folder" || m["deploy-one"].Kind != "pipeline" {
		t.Errorf("kinds: %q %q", m["sub-folder"].Kind, m["deploy-one"].Kind)
	}
	if got := fmt.Sprint(m["old-docs"].Path); got != "[team-folder old-docs]" {
		t.Errorf("path = %s", got)
	}
}

func TestAMultibranchProjectWithoutDisabledIsEnabled(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 200, fixture(t, "job-multibranch.json") })
	j, err := a.Job(context.Background(), ci.JobPath{"team-folder", "repo-one.pullrequests"})
	if err != nil {
		t.Fatal(err)
	}
	if j.State != ci.StateEnabled || j.Kind != "multibranch" || !j.Buildable {
		t.Errorf("job = %+v", j)
	}
}

// TestAnOrganisationFolderIsAFolder pins the kind of a GitHub Organization or
// Bitbucket Team/Project folder. The class name jenkins.branch.OrganizationFolder
// is the Jenkins branch-api plugin's and was NOT measured: no organisation
// folder exists on either server antler is checked against (2026-12-07), so
// the case rests on the plugin's own class name, not on a server's answer.
func TestAnOrganisationFolderIsAFolder(t *testing.T) {
	cases := map[string]string{
		"jenkins.branch.OrganizationFolder":                                     "folder",
		"com.cloudbees.hudson.plugins.folder.Folder":                            "folder",
		"org.jenkinsci.plugins.workflow.multibranch.WorkflowMultiBranchProject": "multibranch",
	}
	for class, want := range cases {
		if got := kindOf(class); got != want {
			t.Errorf("kindOf(%q) = %q, want %q", class, got, want)
		}
	}
}

func TestARunningBuildIsNotASuccess(t *testing.T) {
	a, _ := serve(t, func(p string) (int, string) {
		if strings.HasSuffix(p, "/12/api/json") {
			return 200, fixture(t, "build-running.json")
		}
		return 200, fixture(t, "folder-jobs.json")
	})
	b, err := a.Build(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 12)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Running || b.Result != "" {
		t.Errorf("build = %+v", b)
	}
	jobs, _ := a.Jobs(context.Background(), ci.JobPath{"team-folder"})
	if l := byName(jobs)["deploy-one"].Last; l == nil || !l.Running || l.Result != "" {
		t.Errorf("job's last build = %+v", l)
	}
}

func TestBuildsNewestFirstAndLimited(t *testing.T) {
	a, asked := serve(t, func(string) (int, string) { return 200, fixture(t, "builds.json") })
	bs, err := a.Builds(context.Background(), ci.JobPath{"team-folder", "repo-one.pullrequests", "PR-854"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 2 || bs[0].Number != 4 || !bs[0].Running || bs[1].Result != "failure" {
		t.Errorf("builds = %+v", bs)
	}
	if bs[0].Cause != "Branch indexing" {
		t.Errorf("cause = %q", bs[0].Cause)
	}
	if dec, _ := url.QueryUnescape((*asked)[0].uri); !strings.HasSuffix(dec, "{0,2}") {
		t.Errorf("limit missing from %s", dec)
	}
}

func TestBuildCarriesCommitAndPR(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 200, fixture(t, "build-pr.json") })
	b, err := a.Build(context.Background(), ci.JobPath{"team-folder", "repo-one.pullrequests", "PR-854"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if b.Commit != "0123456789abcdef0123456789abcdef01234567" || b.PR != "854" {
		t.Errorf("commit/pr = %q %q", b.Commit, b.PR)
	}
	if b.Result != "success" || b.Duration.Seconds() != 61 || b.Started.UnixMilli() != 1760000000000 {
		t.Errorf("build = %+v", b)
	}
}

func TestBuildZeroIsTheLastBuild(t *testing.T) {
	a, asked := serve(t, func(string) (int, string) { return 200, fixture(t, "build-pr.json") })
	if _, err := a.Build(context.Background(), ci.JobPath{"team-folder", "repo-one"}, 0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*asked)[0].uri, "/lastBuild/api/json") {
		t.Errorf("uri = %s", (*asked)[0].uri)
	}
}

func consoleOf(n int) string {
	var sb strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	return sb.String()
}

func TestConsoleTailReturnsTheLastLines(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 200, consoleOf(500) })
	text, truncated, err := a.Console(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 12, 200)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) != 200 || lines[0] != "line 301" || lines[199] != "line 500" || !truncated {
		t.Errorf("got %d lines, first %q, truncated %v", len(lines), lines[0], truncated)
	}
	all, truncated, err := a.Console(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 12, 0)
	if err != nil || truncated || strings.Count(all, "\n") != 500 {
		t.Errorf("full console: truncated=%v err=%v", truncated, err)
	}
}

func TestTheAdapterSendsOnlyGET(t *testing.T) {
	a, asked := serve(t, func(p string) (int, string) {
		switch {
		case strings.HasSuffix(p, "consoleText"):
			return 200, consoleOf(3)
		case strings.HasSuffix(p, "/7/wfapi/describe"):
			return 200, fixture(t, "wfapi-describe-failed.json")
		case strings.HasSuffix(p, "/execution/node/101/wfapi/describe"):
			return 200, fixture(t, "stage-describe-failed.json")
		case strings.HasSuffix(p, "/wfapi/describe"):
			return 200, fixture(t, "stage-describe-ok.json")
		case strings.HasSuffix(p, "/node/106/wfapi/log"):
			return 200, `{"nodeId":"106","hasMore":false,"text":"a\nb\n"}`
		case strings.HasSuffix(p, "/wfapi/log"):
			return 200, fixture(t, "wfapi-log-truncated.json")
		case strings.HasSuffix(p, "/execution/node/105/log/logText/progressiveText"):
			return 200, fixture(t, "node-log.txt")
		case strings.HasSuffix(p, "/testReport/api/json"):
			return 200, fixture(t, "testreport.json")
		case strings.Contains(p, "/builds") || strings.HasSuffix(p, "/api/json") && strings.Contains(p, "PR-854"):
			return 200, fixture(t, "builds.json")
		}
		return 200, fixture(t, "folder-jobs.json")
	})
	ctx := context.Background()
	p := ci.JobPath{"team-folder", "deploy-one"}
	stagePath := ci.JobPath{"team-folder", "repo-one.commit.check"}
	must := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := a.Jobs(ctx, nil)
	must("Jobs(root)", err)
	_, err = a.Jobs(ctx, p)
	must("Jobs", err)
	_, err = a.Job(ctx, p)
	must("Job", err)
	_, err = a.Builds(ctx, p, 5)
	must("Builds", err)
	_, err = a.Build(ctx, p, 0)
	must("Build(0)", err)
	_, err = a.Build(ctx, p, 3)
	must("Build(3)", err)
	_, _, err = a.Console(ctx, p, 0, 10)
	must("Console", err)
	_, err = a.Stages(ctx, stagePath, 7)
	must("Stages", err)
	// wfapi/log says hasMore, so this takes the /log fallback too.
	_, _, err = a.StepLog(ctx, stagePath, 7, "105", 2)
	must("StepLog (fallback)", err)
	_, _, err = a.StepLog(ctx, stagePath, 7, "106", 0)
	must("StepLog", err)
	_, _, err = a.FailedTests(ctx, p, 7, 5)
	must("FailedTests", err)
	_, err = a.ChildBuilds(ctx, stagePath, 5)
	must("ChildBuilds", err)
	_, err = a.Params(ctx, p)
	must("Params", err)
	if len(*asked) < 14 {
		t.Fatalf("only %d requests recorded", len(*asked))
	}
	sawLog, sawTests := false, false
	for _, r := range *asked {
		if r.method != "GET" {
			t.Errorf("%s %s", r.method, r.uri)
		}
		sawLog = sawLog || strings.Contains(r.uri, "/execution/node/105/log")
		sawTests = sawTests || strings.Contains(r.uri, "/testReport/")
	}
	if !sawLog || !sawTests {
		t.Errorf("the /log fallback (%v) or the test report (%v) was not exercised", sawLog, sawTests)
	}
}

func TestBuildFieldsAskForTheBranchOfTheRevision(t *testing.T) {
	a, asked := serve(t, func(string) (int, string) {
		return 200, `{"number":3,"result":"SUCCESS","building":false,"timestamp":1,"duration":1,` +
			`"actions":[{"lastBuiltRevision":{"SHA1":"abc","branch":[{"name":"origin/feature/x"}]}}]}`
	})
	b, err := a.Build(context.Background(), ci.JobPath{"j"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if dec, _ := url.QueryUnescape((*asked)[0].uri); !strings.Contains(dec, "lastBuiltRevision[SHA1,branch[name]]") {
		t.Errorf("tree does not ask for the branch: %s", dec)
	}
	if b.Branch != "origin/feature/x" {
		t.Errorf("Branch = %q", b.Branch)
	}
}

func TestAJobThatDoesNotExistIsErrNoSuchJob(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) {
		return 404, "<html><body>Not Found</body></html>"
	})
	ctx := context.Background()
	p := ci.JobPath{"team-folder", "nope"}
	if _, err := a.Job(ctx, p); !errors.Is(err, ci.ErrNoSuchJob) {
		t.Errorf("Job: %v", err)
	}
	if _, err := a.Jobs(ctx, p); !errors.Is(err, ci.ErrNoSuchJob) {
		t.Errorf("Jobs: %v", err)
	}
	if _, err := a.Builds(ctx, p, 5); !errors.Is(err, ci.ErrNoSuchJob) {
		t.Errorf("Builds: %v", err)
	}
	if _, err := a.Build(ctx, p, 7); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("Build: %v", err)
	}
	if _, _, err := a.Console(ctx, p, 7, 0); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("Console: %v", err)
	}
}

func TestJobURLEscapesEachSegmentOnce(t *testing.T) {
	if got := jobURL(ci.JobPath{"team-folder", "a b"}); got != "/job/team-folder/job/a%20b" {
		t.Errorf("got %s", got)
	}
	if got := jobURL(nil); got != "" {
		t.Errorf("empty = %q", got)
	}
}

func TestStagesOfAFailedBuild(t *testing.T) {
	a, _ := serve(t, func(p string) (int, string) {
		switch {
		case strings.HasSuffix(p, "/7/wfapi/describe"):
			return 200, fixture(t, "wfapi-describe-failed.json")
		case strings.HasSuffix(p, "/execution/node/101/wfapi/describe"):
			return 200, fixture(t, "stage-describe-failed.json")
		}
		return 200, fixture(t, "stage-describe-ok.json")
	})
	st, err := a.Stages(context.Background(), ci.JobPath{"team-folder", "repo-one.commit.check"}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 3 || st[0].Status != "SUCCESS" || st[1].Status != "FAILED" || st[2].Status != "UNSTABLE" {
		t.Fatalf("stages = %+v", st)
	}
	if st[1].Error != "script returned exit code 1" || st[1].FailedStepID != "105" {
		t.Errorf("failed stage = %+v", st[1])
	}
	if st[0].FailedStepID != "" || st[0].Error != "" {
		t.Errorf("ok stage = %+v", st[0])
	}
}

func TestStepLogFallsBackToTheFullNodeLogWhenTruncated(t *testing.T) {
	a, asked := serve(t, func(p string) (int, string) {
		if strings.HasSuffix(p, "/wfapi/log") {
			return 200, fixture(t, "wfapi-log-truncated.json")
		}
		return 200, fixture(t, "node-log.txt")
	})
	text, trunc, err := a.StepLog(context.Background(), ci.JobPath{"team-folder", "repo-one.commit.check"}, 7, "105", 2)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture is CRLF-ended, as the server's is: no \r may survive.
	if text != "\x1b[31mfour\x1b[0m\nfive\n" || !trunc || strings.Contains(text, "\r") {
		t.Errorf("text=%q trunc=%v", text, trunc)
	}
	last := (*asked)[len(*asked)-1].uri
	if !strings.HasSuffix(last, "/7/execution/node/105/log/logText/progressiveText?start=0") {
		t.Errorf("last request %s", last)
	}
}

func TestStepLogUsesTheShortTextWhenComplete(t *testing.T) {
	a, asked := serve(t, func(string) (int, string) {
		return 200, `{"nodeId":"105","hasMore":false,"text":"a\nb\n"}`
	})
	text, trunc, err := a.StepLog(context.Background(), ci.JobPath{"j"}, 7, "105", 0)
	if err != nil || text != "a\nb\n" || trunc || len(*asked) != 1 {
		t.Errorf("%q %v %v %d", text, trunc, err, len(*asked))
	}
}

func TestFailedTestsAreCappedWithATotal(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 200, fixture(t, "testreport.json") })
	shown, total, err := a.FailedTests(context.Background(), ci.JobPath{"j"}, 7, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(shown) != 2 || total != 3 {
		t.Fatalf("shown=%d total=%d", len(shown), total)
	}
	if shown[0] != (ci.TestFailure{Class: "repo.AlphaTest", Name: "breaks", Message: "expected 1 but was 2"}) {
		t.Errorf("first = %+v", shown[0])
	}
	if shown[1].Name != "regressed" {
		t.Errorf("regression not counted: %+v", shown[1])
	}
}

func TestABranchWithSlashesIsEncodedOnce(t *testing.T) {
	a, asked := serve(t, func(string) (int, string) { return 200, `{"stages":[]}` })
	_, err := a.Stages(context.Background(), ci.JobPath{"team-folder", "repo-one.commit.check", "feature/KEY-123-x"}, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := "/job/team-folder/job/repo-one.commit.check/job/feature%252FKEY-123-x/7/wfapi/describe"
	if got := (*asked)[0].uri; got != want {
		t.Errorf("wire path %s, want %s", got, want)
	}
}

func TestAServerWithoutStageViewIsNotAStageReader(t *testing.T) {
	a, _ := serve(t, func(p string) (int, string) {
		if strings.HasSuffix(p, "/wfapi/describe") {
			return 404, "Not Found"
		}
		return 200, `{"number":7}`
	})
	_, err := a.Stages(context.Background(), ci.JobPath{"j"}, 7)
	if !errors.Is(err, ci.ErrNoStageView) {
		t.Errorf("err = %v", err)
	}
}

func TestStagesOfANonexistentBuildIsErrNoSuchBuild(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 404, "Not Found" })
	if _, err := a.Stages(context.Background(), ci.JobPath{"j"}, 9); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("err = %v", err)
	}
}

func TestAMissingStageViewOnAnExistingBuildProbesTheBuild(t *testing.T) {
	a, _ := serve(t, func(p string) (int, string) {
		if strings.HasSuffix(p, "/wfapi/describe") {
			return 404, "Not Found"
		}
		return 200, `{"number":7}`
	})
	if _, err := a.Stages(context.Background(), ci.JobPath{"j"}, 7); !errors.Is(err, ci.ErrNoStageView) {
		t.Errorf("err = %v", err)
	}
}

func TestAMissingTestReportIsErrNoTestReport(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 404, "Not Found" })
	if _, _, err := a.FailedTests(context.Background(), ci.JobPath{"j"}, 7, 5); !errors.Is(err, ci.ErrNoTestReport) {
		t.Errorf("err = %v", err)
	}
}

func TestAMissingStepIsErrNoSuchStep(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 404, "Not Found" })
	if _, _, err := a.StepLog(context.Background(), ci.JobPath{"j"}, 7, "999", 5); !errors.Is(err, ci.ErrNoSuchStep) {
		t.Errorf("err = %v", err)
	}
}

func TestChildBuildsIsOneRequestWithTheLimitAndDecodedChildNames(t *testing.T) {
	body := `{"jobs":[{"name":"feature%2FKEY-123-x","builds":[{"number":2,"result":"SUCCESS","building":false,"timestamp":1760000000000,"duration":1000,"actions":[{"lastBuiltRevision":{"SHA1":"abc"}}]}]},{"name":"main","builds":[]}]}`
	a, asked := serve(t, func(string) (int, string) { return 200, body })
	bs, err := a.ChildBuilds(context.Background(), ci.JobPath{"team-folder", "repo-one.commit.check"}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 {
		t.Fatalf("requests = %d, want 1", len(*asked))
	}
	if dec, _ := url.QueryUnescape((*asked)[0].uri); !strings.Contains(dec, "builds[") || !strings.HasSuffix(dec, "{0,20}]") {
		t.Errorf("limit missing from %s", dec)
	}
	if len(bs) != 1 || bs[0].Commit != "abc" || strings.Join(bs[0].Job, "|") != "team-folder|repo-one.commit.check|feature/KEY-123-x" {
		t.Errorf("builds = %+v", bs)
	}
}

func TestJobsDecodesABranchChildsName(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) {
		return 200, `{"jobs":[{"name":"feature%2FKEY-1-x"},{"name":"PR-1"}]}`
	})
	jobs, err := a.Jobs(context.Background(), ci.JobPath{"team-folder", "repo-one.commit.check"})
	if err != nil || len(jobs) != 2 {
		t.Fatalf("%v %+v", err, jobs)
	}
	if got := jobs[0].Path[2]; got != "feature/KEY-1-x" {
		t.Errorf("name = %q", got)
	}
	if jobs[1].Path[2] != "PR-1" {
		t.Errorf("plain name changed: %q", jobs[1].Path[2])
	}
}

func TestStepLogUnescapesTheHTMLWfapiLogReturns(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) {
		return 200, `{"nodeId":"105","hasMore":false,"text":"a &gt; b &amp;&amp; c\n"}`
	})
	text, _, err := a.StepLog(context.Background(), ci.JobPath{"j"}, 7, "105", 0)
	if err != nil || text != "a > b && c\n" {
		t.Errorf("%q %v", text, err)
	}
}
