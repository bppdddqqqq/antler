package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/bppdddqqqq/antler/internal/ci"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci/jenkinsv2"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// ciRig is two recording Jenkins servers behind a two-organisation project:
// "one" is the primary and lists team-folder in jenkins.folders, "other" is a
// bound organisation with no folders. Every request is recorded under the
// server that took it, so a test can say WHICH organisation's CI a command
// reached, not only that something answered.
type ciRig struct {
	env      *Env
	out      *bytes.Buffer
	errb     *bytes.Buffer
	guard    *render.Guard
	mu       sync.Mutex
	requests map[string][]string // "one" | "other" | "code" -> "METHOD escaped-path"
	// code answers the primary organisation's code host (a Bitbucket), by
	// "path" (unescaped, query ignored). Unrouted paths answer 404.
	code map[string]string
	// uris is requests with their query, as sent, for "one" and "other".
	uris map[string][]string
	// stopJenkins closes the primary's Jenkins, for a test of a refused connection.
	stopJenkins func()
	// writes is every request that was not a GET, with its body, on either
	// Jenkins; location answers a path with that Location header.
	writes   []ciWrite
	location map[string]string
}

// ciWrite is one non-GET request a Jenkins in the rig took.
type ciWrite struct {
	which, method, path, contentType, body string
}

// ciFixtureDir is absolute because the rig changes directory into a clone.
var ciFixtureDir, _ = filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "jenkins"))

func ciFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ciFixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// newCIRig answers every request on both servers from route, which gets the
// escaped path as it was sent on the wire (so a branch's %252F is visible).
func newCIRig(t *testing.T, route func(path string) (int, string)) *ciRig {
	t.Helper()
	return newCIRigFolders(t, `["team-folder"]`, route)
}

// newCIRigFolders is newCIRig with the primary's jenkins.folders as given.
func newCIRigFolders(t *testing.T, folders string, route func(path string) (int, string)) *ciRig {
	t.Helper()
	return newCIRigRepos(t, folders, `["repo-one"]`, route)
}

// newCIRigRepos is newCIRigFolders with the code role's remembered repos as given.
func newCIRigRepos(t *testing.T, folders, repos string, route func(path string) (int, string)) *ciRig {
	t.Helper()
	r := &ciRig{out: &bytes.Buffer{}, errb: &bytes.Buffer{}, requests: map[string][]string{}, code: map[string]string{}, uris: map[string][]string{}, location: map[string]string{}}
	serve := func(which string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			r.mu.Lock()
			r.requests[which] = append(r.requests[which], req.Method+" "+req.URL.EscapedPath())
			r.uris[which] = append(r.uris[which], req.URL.RequestURI())
			if req.Method != "GET" {
				b, _ := io.ReadAll(req.Body)
				r.writes = append(r.writes, ciWrite{which, req.Method, req.URL.EscapedPath(), req.Header.Get("Content-Type"), string(b)})
			}
			loc := r.location[req.URL.EscapedPath()]
			r.mu.Unlock()
			if loc != "" {
				w.Header().Set("Location", loc)
			}
			code, body := route(req.URL.EscapedPath())
			if strings.HasPrefix(body, "{") {
				w.Header().Set("Content-Type", "application/json")
			} else {
				w.Header().Set("Content-Type", "text/plain")
			}
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	one, other := serve("one"), serve("other")
	r.stopJenkins = one.Close
	bb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.requests["code"] = append(r.requests["code"], req.Method+" "+req.URL.RequestURI())
		body, ok := r.code[req.URL.Path]
		r.mu.Unlock()
		if !ok {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(bb.Close)
	profile := fmt.Sprintf(`{
  "schema": "3.6",
  "name": "ci-rig",
  "sources": {
    "one-jenkins": {"kind": "jenkins", "host": %q, "credentialKey": "one-ci", "contract": "jenkins-2"},
    "one-code": {"kind": "bitbucket", "host": %q, "credentialKey": "one-code-cred"},
    "other-ci": {"kind": "jenkins", "host": %q, "credentialKey": "other-ci-cred", "contract": "jenkins-2"}
  },
  "organisations": {
    "ci-one": {"roles": {"ci": "one-jenkins", "code": "one-code"}, "defaults": {
      "jenkins": {"folders": %s, "repos": {
        "repo-one": {"branches": "team-folder/repo-one.commit.check", "pullRequests": "team-folder/repo-one.pullrequests"},
        "repo-nopr": {"branches": "team-folder/repo-nopr.commit.check"},
        "repo-nobr": {"pullRequests": "team-folder/repo-nobr.pullrequests"},
        "repo-two": {"branches": "team-folder/repo-two.commit.check", "pullRequests": "team-folder/repo-two.pullrequests"}}},
      "bitbucket": {"project": "PROJ", "repos": %s}}},
    "ci-two": {"roles": {"ci": "other-ci"}}
  }
}`, strings.TrimPrefix(one.URL, "http://"), strings.TrimPrefix(bb.URL, "http://"), strings.TrimPrefix(other.URL, "http://"), folders, repos)
	root := cliProjectClone(t, `{"schema":"3.3","name":"cirig","organisations":{"primary":"ci-one","also":["ci-two"]}}`, profile)
	t.Chdir(root)
	cfg, err := config.Assemble(config.ResolveInput{})
	if err != nil || cfg.ResolutionErr != nil {
		t.Fatalf("resolution: %v %v", err, cfg.ResolutionErr)
	}
	env := &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000}, Stderr: r.errb, Stdin: strings.NewReader(""),
		Store:           secret.Fake{"one-ci": "tok", "other-ci-cred": "tok", "one-code-cred": "tok"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", one.Client()) },
	}
	// The wiring newRoot gives stdout, so a test sees what a terminal would.
	r.guard = render.NewGuard(r.out, false, func() bool { return env.Opts.JSON || env.Opts.JSONRaw })
	env.Stdout = r.guard
	r.env = env
	return r
}

func (r *ciRig) run(reg registration, args ...string) (string, error) {
	r.out.Reset()
	err := runOn(r.env, reg, args...)
	_ = r.guard.Flush()
	return r.out.String(), err
}

func (r *ciRig) asked(which string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests[which]...)
}

func (r *ciRig) askedMatching(which, substr string) int {
	n := 0
	for _, q := range r.asked(which) {
		if strings.Contains(q, substr) {
			n++
		}
	}
	return n
}

const (
	ciBranchJob = "/job/team-folder/job/repo-one.commit.check/job/feature%252FKEY-123-x"
	ciFailedRef = "team-folder/repo-one.commit.check/feature/KEY-123-x#7"
)

func stepLines(n int) string {
	var sb strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&sb, "step-line-%02d\n", i)
	}
	return sb.String()
}

func ciJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

const ciPipelineJob = `{"_class":"org.jenkinsci.plugins.workflow.job.WorkflowJob","name":"x","buildable":true}`

// ciRoutes is a failed build 7 of a branch child, a passing build 3 and a
// running build 12, answered the way Jenkins answers them.
func ciRoutes(t *testing.T, stepLog string) func(string) (int, string) {
	failed := strings.NewReplacer(`"result":"SUCCESS"`, `"result":"FAILURE"`, `"number":3`, `"number":7`).Replace(ciFixture(t, "build-pr.json"))
	return func(p string) (int, string) {
		switch p {
		case "/job/team-folder/api/json":
			return 200, ciFixture(t, "folder-jobs.json")
		case "/job/team-folder/job/repo-one.commit.check/api/json":
			return 200, ciFixture(t, "job-multibranch.json")
		case "/job/team-folder/job/repo-one.pullrequests/api/json":
			return 200, ciFixture(t, "branch-jobs.json")
		case ciBranchJob + "/api/json", "/job/team-folder/job/deploy-one/api/json":
			return 200, ciPipelineJob
		case ciBranchJob + "/7/api/json":
			return 200, failed
		case ciBranchJob + "/7/wfapi/describe":
			return 200, ciFixture(t, "wfapi-describe-failed.json")
		case ciBranchJob + "/7/execution/node/101/wfapi/describe":
			return 200, ciFixture(t, "stage-describe-failed.json")
		case ciBranchJob + "/7/execution/node/105/wfapi/log":
			return 200, `{"nodeId":"105","hasMore":false,"text":` + ciJSONString(stepLog) + `}`
		case ciBranchJob + "/7/execution/node/101/wfapi/log":
			return 200, `{"nodeId":"101","hasMore":false,"text":"stage-test-log\n"}`
		case ciBranchJob + "/7/testReport/api/json":
			return 200, ciFixture(t, "testreport.json")
		// The console, whole or as its tail: both are consoleText.
		case ciBranchJob + "/7/consoleText":
			var sb strings.Builder
			for i := 1; i <= 300; i++ {
				fmt.Fprintf(&sb, "console-line-%03d\n", i)
			}
			return 200, sb.String()
		case "/job/team-folder/job/deploy-one/3/api/json":
			return 200, ciFixture(t, "build-pr.json")
		case "/job/team-folder/job/deploy-one/3/wfapi/describe":
			return 200, `{"stages":[{"id":"50","name":"Checkout","status":"SUCCESS","durationMillis":5000}]}`
		case "/job/team-folder/job/deploy-one/12/api/json":
			return 200, ciFixture(t, "build-running.json")
		case "/job/team-folder/job/deploy-one/12/wfapi/describe":
			return 200, `{"stages":[{"id":"50","name":"Checkout","status":"SUCCESS","durationMillis":5000},{"id":"60","name":"Compile","status":"IN_PROGRESS","durationMillis":100}]}`
		}
		return 404, "Not Found"
	}
}

func TestCIJobsListsStateAndLastResult(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))

	// Default: the profile's folders, switched-off jobs left out and counted.
	out, err := r.run(ciJobsRegistration(), "jobs")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"team-folder/deploy-one", "running #12", "team-folder/repo-one.pullrequests", "multibranch", "team-folder/sub-folder"} {
		if !strings.Contains(out, want) {
			t.Errorf("default listing lacks %q:\n%s", want, out)
		}
	}
	// A disabled job is shown: "has it been re-enabled?" is the question.
	if !strings.Contains(out, "old-docs") || !strings.Contains(out, "disabled") {
		t.Errorf("a disabled job must be listed by default:\n%s", out)
	}

	// Orphaned branches are left out, counted, and --disabled shows them.
	out, err = r.run(ciJobsRegistration(), "jobs", "team-folder/repo-one.pullrequests")
	if err != nil || strings.Contains(out, "PR-700") || !strings.Contains(out, "1 orphaned branch job(s) left out; --disabled shows them") {
		t.Fatalf("orphans: %v\n%s", err, out)
	}
	out, err = r.run(ciJobsRegistration(), "jobs", "team-folder/repo-one.pullrequests", "--disabled")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PR-700", "orphaned", "PR-854", "enabled", "success #3"} {
		if !strings.Contains(out, want) {
			t.Errorf("project listing lacks %q:\n%s", want, out)
		}
	}

	r.env.Opts.JSON = true
	out, err = r.run(ciJobsRegistration(), "jobs", "team-folder/repo-one.pullrequests", "--disabled")
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct {
		Path  []string `json:"path"`
		State string   `json:"state"`
		Last  *struct {
			Result string `json:"result"`
			Number int    `json:"number"`
		} `json:"last"`
	}
	if err := json.Unmarshal([]byte(out), &jobs); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	states := map[string]string{}
	for _, j := range jobs {
		states[j.Path[len(j.Path)-1]] = j.State
		if j.Path[len(j.Path)-1] == "PR-854" && (j.Last == nil || j.Last.Result != "success") {
			t.Errorf("PR-854 last = %+v", j.Last)
		}
	}
	if states["PR-700"] != "orphaned" || states["PR-854"] != "enabled" {
		t.Errorf("states = %v", states)
	}
}

func TestCIBuildOfAFailedBuildShowsStageErrorTailAndTests(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, stepLines(45)))
	out, err := r.run(ciBuildRegistration(), "build", ciFailedRef)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"team-folder/repo-one.commit.check/feature/KEY-123-x #7", "failure",
		"Checkout", "Test", "Report", "script returned exit code 1",
		"step-line-45", "step-line-06",
		"breaks", "regressed", "also",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "step-line-05") {
		t.Errorf("the tail is the last 40 lines, but line 41 from the end is shown:\n%s", out)
	}
	// The branch reached the server as one segment, encoded once.
	if r.askedMatching("one", ciBranchJob+"/7/api/json") == 0 {
		t.Errorf("requests: %v", r.asked("one"))
	}

	r.env.Opts.JSON = true
	out, err = r.run(ciBuildRegistration(), "build", ciFailedRef)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Build struct {
			Number     int    `json:"number"`
			Result     string `json:"result"`
			Running    bool   `json:"running"`
			DurationMs int64  `json:"durationMs"`
		} `json:"build"`
		Stages      []struct{ Name, Status string } `json:"stages"`
		FailedTests struct {
			Total int `json:"total"`
		} `json:"failedTests"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if doc.Build.Number != 7 || doc.Build.Result != "failure" || doc.Build.Running || doc.Build.DurationMs != 61000 ||
		len(doc.Stages) != 3 || doc.FailedTests.Total != 3 {
		t.Errorf("json = %+v", doc)
	}
}

func TestCIBuildOfAPassingBuildShowsNoLog(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))
	out, err := r.run(ciBuildRegistration(), "build", "team-folder/deploy-one#3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "success") || !strings.Contains(out, "Checkout") {
		t.Errorf("output:\n%s", out)
	}
	for _, q := range r.asked("one") {
		if strings.Contains(q, "/log") || strings.Contains(q, "testReport") || strings.Contains(q, "consoleText") {
			t.Errorf("a passing build fetched %s", q)
		}
	}
}

func TestCIBuildOfARunningBuildSaysRunning(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))
	out, err := r.run(ciBuildRegistration(), "build", "team-folder/deploy-one#12")
	if err != nil {
		t.Fatal(err)
	}
	first := strings.TrimSpace(strings.SplitN(strings.TrimLeft(out, "\n"), "\n", 2)[0])
	if !strings.Contains(first, "running") || strings.Contains(first, "success") {
		t.Errorf("header %q", first)
	}
	if !strings.Contains(out, "Compile") || !strings.Contains(out, "IN_PROGRESS") {
		t.Errorf("stages so far missing:\n%s", out)
	}
}

func TestCIBuildWithoutAStageViewSaysSoAndStillPrintsTheBuild(t *testing.T) {
	base := ciRoutes(t, "")
	r := newCIRig(t, func(p string) (int, string) {
		if strings.HasSuffix(p, "/wfapi/describe") {
			return 404, "Not Found"
		}
		return base(p)
	})
	out, err := r.run(ciBuildRegistration(), "build", "team-folder/deploy-one#3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "stages unavailable: the server has no pipeline stage view") || !strings.Contains(out, "success") {
		t.Errorf("output:\n%s", out)
	}
}

func TestCIBuildWithoutATestReportOrAStepPrintsTheRest(t *testing.T) {
	base := ciRoutes(t, "")
	r := newCIRig(t, func(p string) (int, string) {
		if strings.HasSuffix(p, "/testReport/api/json") || strings.HasSuffix(p, "/wfapi/log") {
			return 404, "Not Found"
		}
		return base(p)
	})
	out, err := r.run(ciBuildRegistration(), "build", ciFailedRef)
	if err != nil {
		t.Fatalf("a missing report or step is not an error: %v", err)
	}
	if strings.Contains(out, "failing tests") || !strings.Contains(out, "script returned exit code 1") || !strings.Contains(out, "no such step") {
		t.Errorf("output:\n%s", out)
	}
}

func TestCIBuildOfAMissingJobOrBuildNamesWhatWasAsked(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))
	_, err := r.run(ciBuildRegistration(), "build", "team-folder/nope#1")
	if err == nil || !strings.Contains(err.Error(), "no such job") || !strings.Contains(err.Error(), "team-folder/nope") {
		t.Errorf("job: %v", err)
	}
	_, err = r.run(ciBuildRegistration(), "build", "team-folder/deploy-one#99")
	if err == nil || !strings.Contains(err.Error(), "no such build") || !strings.Contains(err.Error(), "#99") {
		t.Errorf("build: %v", err)
	}
}

func TestCILogDefaultsToTheFailingStep(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, stepLines(45)))
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "step-line-45") || !strings.Contains(out, "step-line-01") || strings.Contains(out, "console-line") {
		t.Errorf("output:\n%s", out)
	}
	if r.askedMatching("one", "consoleText") != 0 || r.askedMatching("one", "/7/logText/") != 0 {
		t.Error("the failing step's log is the default, not the console")
	}
}

func TestCILogFullIsTheConsole(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, stepLines(45)))
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--full")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "console-line-001") || !strings.Contains(out, "console-line-300") {
		t.Errorf("--full is everything:\n%.200s", out)
	}
}

func TestCILogOfAPassingBuildIsTheConsoleTail(t *testing.T) {
	base := ciRoutes(t, "")
	r := newCIRig(t, func(p string) (int, string) {
		if p == "/job/team-folder/job/deploy-one/3/consoleText" {
			return 200, "c1\nc2\nc3\nc4\n"
		}
		return base(p)
	})
	out, err := r.run(ciLogRegistration(), "log", "team-folder/deploy-one#3", "--tail", "2")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "c2") || !strings.Contains(out, "c3") || !strings.Contains(out, "c4") {
		t.Errorf("output:\n%s", out)
	}
}

func TestCILogStageNamesAStage(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, stepLines(45)))
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--stage", "Test")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "stage-test-log") {
		t.Errorf("output:\n%s", out)
	}
	_, err = r.run(ciLogRegistration(), "log", ciFailedRef, "--stage", "Nope")
	if err == nil || !strings.Contains(err.Error(), "Nope") || !strings.Contains(err.Error(), "Checkout") {
		t.Errorf("an unknown stage names the ones there are: %v", err)
	}
}

func TestCILogStepNamesAFlowNode(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, stepLines(45)))
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--step", "105", "--tail", "3")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "step-line-42") || !strings.Contains(out, "step-line-43") || !strings.Contains(out, "step-line-45") {
		t.Errorf("output:\n%s", out)
	}
	if _, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--step", "999"); err == nil || !strings.Contains(err.Error(), "999") {
		t.Errorf("a missing step is named: %v", err)
	}
}

func TestCILogStripsControlSequences(t *testing.T) {
	hostile := "ok\n\x1b[31mred\x1b[0m \x1b]0;pwned\x07 end\n"
	r := newCIRig(t, ciRoutes(t, hostile))
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--step", "105")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\x1b\x07") || !strings.Contains(out, "red") {
		t.Errorf("raw control sequence reached stdout: %q", out)
	}
}

func TestCIBuildStripsControlSequencesInNames(t *testing.T) {
	base := ciRoutes(t, "")
	r := newCIRig(t, func(p string) (int, string) {
		if strings.HasSuffix(p, "/7/execution/node/101/wfapi/describe") {
			return 200, `{"error":{"message":"bad \u001b]0;pwned\u0007\nforged: line"},"stageFlowNodes":[]}`
		}
		return base(p)
	})
	out, err := r.run(ciBuildRegistration(), "build", ciFailedRef)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "\nforged: line") {
		t.Errorf("server text drove the output: %q", out)
	}
}

func TestACIRefWithASourcePrefixRoutesThroughEnvRoute(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))

	// A bare path stays with the primary and never reaches the other
	// organisation's server.
	if _, err := r.run(ciBuildRegistration(), "build", "team-folder/deploy-one#3"); err != nil {
		t.Fatal(err)
	}
	if len(r.asked("one")) == 0 || len(r.asked("other")) != 0 {
		t.Fatalf("bare path: one=%d other=%d", len(r.asked("one")), len(r.asked("other")))
	}
	before := len(r.asked("one"))

	// A <source>: prefix selects that source's CI.
	out, err := r.run(ciBuildRegistration(), "build", "other-ci:team-folder/deploy-one#3")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.asked("other")) == 0 || len(r.asked("one")) != before {
		t.Fatalf("prefixed path: one=%d (was %d) other=%d", len(r.asked("one")), before, len(r.asked("other")))
	}
	if !strings.Contains(out, "team-folder/deploy-one #3") {
		t.Errorf("output:\n%s", out)
	}

	// A source no bound organisation uses is refused by name.
	if _, err := r.run(ciBuildRegistration(), "build", "nobody-ci:team-folder/deploy-one#3"); err == nil || !strings.Contains(err.Error(), "nobody-ci") {
		t.Errorf("unbound source: %v", err)
	}
	// And a ref naming another kind of thing is not a job.
	if _, err := r.run(ciBuildRegistration(), "build", "other-ci:team-folder/deploy-one!3"); err == nil {
		t.Error("a merge request ref is not a build ref")
	}
}

func TestAPathWithoutAFolderResolvesAgainstTheProfileFolders(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))
	out, err := r.run(ciBuildRegistration(), "build", "deploy-one#3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "team-folder/deploy-one #3") {
		t.Errorf("output:\n%s", out)
	}
}

func TestAPathMatchingTwoFoldersIsRefusedListingThem(t *testing.T) {
	// Two configured folders both holding a job of that name.
	base := ciRoutes(t, "")
	r := newCIRigFolders(t, `["team-folder","second-folder"]`, func(p string) (int, string) {
		if p == "/job/team-folder/job/deploy-one/api/json" || p == "/job/second-folder/job/deploy-one/api/json" {
			return 200, ciPipelineJob
		}
		return base(p)
	})
	_, err := r.run(ciBuildRegistration(), "build", "deploy-one#3")
	if err == nil || !strings.Contains(err.Error(), "team-folder/deploy-one") || !strings.Contains(err.Error(), "second-folder/deploy-one") {
		t.Errorf("err = %v", err)
	}
}

func TestCIToolsAppearOverMCP(t *testing.T) {
	names := toolNames(t)
	for _, want := range []string{"antler_ci_jobs", "antler_ci_builds", "antler_ci_build", "antler_ci_log", "antler_ci_params"} {
		if !names[want] {
			t.Errorf("%s is not an MCP tool", want)
		}
	}
	if names["antler_ci"] {
		t.Error("the bare group is not a tool")
	}
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc struct {
		Commands []struct {
			Path  []string `json:"path"`
			Scope string   `json:"scope"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	// Exactly three ci commands write, both to shared state; the reads stay
	// reads, and neither write is offered as a read tool.
	var writes []string
	for _, c := range doc.Commands {
		if len(c.Path) > 0 && c.Path[0] == "ci" {
			writes = append(writes, strings.Join(c.Path, " ")+":"+c.Scope)
		}
	}
	if strings.Join(writes, ",") != "ci rebuild:shared,ci run:shared,ci abort:shared" {
		t.Errorf("ci writes = %v", writes)
	}
	if names["antler_ci_rebuild"] || names["antler_ci_run"] || names["antler_ci_abort"] {
		t.Error("a ci write is exposed as a read tool")
	}
}

func TestEveryCICommandIsAReadAndSendsOnlyGET(t *testing.T) {
	for _, reg := range []registration{ciJobsRegistration(), ciBuildsRegistration(), ciBuildRegistration(), ciLogRegistration(), ciParamsRegistration()} {
		if reg.writes != scopeRead || reg.group != "ci" {
			t.Errorf("%s: scope %v group %q", reg.spec.Name, reg.writes, reg.group)
		}
	}
	r := newCIRig(t, ciRoutes(t, stepLines(45)))
	_, _ = r.run(ciJobsRegistration(), "jobs")
	_, _ = r.run(ciBuildRegistration(), "build", ciFailedRef)
	_, _ = r.run(ciLogRegistration(), "log", ciFailedRef)
	if _, err := r.run(ciParamsRegistration(), "params", "team-folder/deploy-one"); err != nil {
		t.Errorf("ci params: %v", err)
	}
	for _, which := range []string{"one", "other"} {
		for _, q := range r.asked(which) {
			if !strings.HasPrefix(q, "GET ") {
				t.Errorf("%s sent %s", which, q)
			}
		}
	}
}

// ci builds is the only CLI path to ChildBuilds and to the --key listing, which
// also reads the code host. Each run must succeed, or the loop checks nothing.
func TestCIBuildsSendsOnlyGET(t *testing.T) {
	kr := ciKeyRig(t)
	for _, args := range [][]string{
		{"builds", "--commit", "0123456"},
		{"builds", "--key", "KEY-1"},
		{"builds", "--branch", "feature/KEY-1-x", "--repo", "repo-one"},
	} {
		if out, err := kr.run(ciBuildsRegistration(), args...); err != nil {
			t.Errorf("ci %v: %v\n%s", args, err, out)
		}
	}
	if kr.askedMatching("one", "/job/") == 0 {
		t.Error("ci builds asked the server for nothing")
	}
	for _, which := range []string{"one", "other", "code"} {
		for _, q := range kr.asked(which) {
			if !strings.HasPrefix(q, "GET ") {
				t.Errorf("%s sent %s", which, q)
			}
		}
	}
}

func TestCILogKeepsTheEndOfALongLog(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&sb, "line-%03d %s\n", i, strings.Repeat("x", 80))
	}
	sb.WriteString("FINAL-ERROR-LINE\n")
	base := ciRoutes(t, sb.String())
	r := newCIRig(t, func(p string) (int, string) {
		if p == ciBranchJob+"/7/consoleText" {
			return 200, sb.String()
		}
		return base(p)
	})
	// The default tail is not cut by --max-chars (6000 here, ~16000 of text).
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef)
	if err != nil || !strings.Contains(out, "FINAL-ERROR-LINE") || !strings.Contains(out, "line-002") || strings.Contains(out, "cut from the top") {
		t.Fatalf("tail: %v\n%.300s", err, out)
	}
	// --full is capped, and the cap keeps the end and says what it cut.
	out, err = r.run(ciLogRegistration(), "log", ciFailedRef, "--full")
	if err != nil || !strings.Contains(out, "FINAL-ERROR-LINE") || !strings.Contains(out, "chars cut from the top") || strings.Contains(out, "line-001 ") {
		t.Fatalf("full: %v\n%.300s", err, out)
	}
}

// ---------- ci builds ----------

const (
	ciPRProject     = "/job/team-folder/job/repo-one.pullrequests"
	ciBranchProject = "/job/team-folder/job/repo-one.commit.check"
	ciSHA           = "0123456789abcdef0123456789abcdef01234567"
)

// ciWireBuild is one build as Jenkins sends it, with a commit.
func ciWireBuild(n int, result, sha string, ts int64) string {
	return fmt.Sprintf(`{"number":%d,"result":%q,"building":false,"timestamp":%d,"duration":1000,`+
		`"actions":[{"lastBuiltRevision":{"SHA1":%q,"branch":[{"name":"x"}]}}]}`, n, result, ts, sha)
}

func ciUnescaped(r *ciRig, which string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, u := range r.uris[which] {
		d, _ := url.QueryUnescape(u)
		out = append(out, d)
	}
	return out
}

func TestCIBuildsForAPRReadsItsPRJob(t *testing.T) {
	r := newCIRig(t, func(p string) (int, string) {
		if p == ciPRProject+"/job/PR-854/api/json" {
			return 200, ciFixture(t, "builds.json")
		}
		return 404, "Not Found"
	})
	out, err := r.run(ciBuildsRegistration(), "builds", "--pr", "854", "--repo", "repo-one")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"PR-854", "#4", "running", "#3", "failure"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "#4") > strings.Index(out, "#3") {
		t.Errorf("newest first:\n%s", out)
	}
	if got := r.asked("one"); len(got) != 1 || !strings.HasPrefix(got[0], "GET "+ciPRProject+"/job/PR-854/api/json") {
		t.Errorf("requests = %v", got)
	}
	// PR-854 as Jenkins and a reviewer spell it reaches the same job.
	if _, err := r.run(ciBuildsRegistration(), "builds", "--pr", "PR-854", "--repo", "repo-one"); err != nil {
		t.Errorf("PR-854: %v", err)
	}
}

func TestCIBuildsForABranchEncodesIt(t *testing.T) {
	r := newCIRig(t, func(p string) (int, string) {
		if p == ciBranchProject+"/job/feature%252FKEY-123-x/api/json" {
			return 200, `{"builds":[` + ciWireBuild(7, "SUCCESS", ciSHA, 1760000000000) + `]}`
		}
		return 404, "Not Found"
	})
	// The remembered repo is used when --repo is not given.
	out, err := r.run(ciBuildsRegistration(), "builds", "--branch", "feature/KEY-123-x")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "#7") || !strings.Contains(out, "success") || !strings.Contains(out, "feature/KEY-123-x") {
		t.Errorf("output:\n%s", out)
	}
	for _, q := range r.asked("one") {
		if strings.Contains(q, "%25252F") {
			t.Errorf("double-encoded branch on the wire: %s", q)
		}
	}
}

func ciCommitRoutes(t *testing.T) func(string) (int, string) {
	return func(p string) (int, string) {
		switch p {
		case ciBranchProject + "/api/json":
			return 200, `{"jobs":[{"name":"feature%2FKEY-123-x","builds":[` + ciWireBuild(7, "SUCCESS", ciSHA, 1760000000000) + `,` +
				ciWireBuild(6, "FAILURE", "ffffffffffffffffffffffffffffffffffffffff", 1750000000000) + `]}]}`
		case ciPRProject + "/api/json":
			return 200, `{"jobs":[{"name":"PR-854","builds":[` + ciWireBuild(3, "FAILURE", ciSHA, 1760000500000) + `]},` +
				`{"name":"PR-855","builds":[` + ciWireBuild(1, "SUCCESS", "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", 1760000600000) + `]}]}`
		}
		return 404, "Not Found"
	}
}

func TestCIBuildsForACommitMatchesAPrefixAcrossBothProjects(t *testing.T) {
	r := newCIRig(t, ciCommitRoutes(t))
	out, err := r.run(ciBuildsRegistration(), "builds", "--commit", "0123456")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"feature/KEY-123-x", "#7", "PR-854", "#3"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"PR-855", "#6"} {
		if strings.Contains(out, not) {
			t.Errorf("output holds %q, whose commit differs:\n%s", not, out)
		}
	}
	// The newest of the two matches is first.
	if strings.Index(out, "PR-854") > strings.Index(out, "feature/KEY-123-x") {
		t.Errorf("newest first:\n%s", out)
	}
	// One request a project, bounded to 20 builds each.
	uris := ciUnescaped(r, "one")
	if len(uris) != 2 {
		t.Fatalf("requests = %v", uris)
	}
	for _, u := range uris {
		if !strings.Contains(u, "{0,20}") {
			t.Errorf("no 20-build bound in %s", u)
		}
	}
	// A prefix too short to mean anything is refused before any request.
	n := len(r.asked("one"))
	if _, err := r.run(ciBuildsRegistration(), "builds", "--commit", "01"); err == nil || len(r.asked("one")) != n {
		t.Errorf("a 2-character commit prefix must be refused unasked: %v", err)
	}
}

func ciKeyRig(t *testing.T) *ciRig {
	r := newCIRig(t, func(p string) (int, string) {
		switch p {
		case ciBranchProject + "/api/json":
			return 200, `{"jobs":[{"name":"feature%2FKEY-1-x","buildable":true},{"name":"feature%2FKEY-12-y","buildable":true},{"name":"main"}]}`
		case ciBranchProject + "/job/feature%252FKEY-1-x/api/json":
			return 200, `{"builds":[` + ciWireBuild(2, "SUCCESS", ciSHA, 1760000000000) + `]}`
		case ciBranchProject + "/job/feature%252FKEY-12-y/api/json":
			return 200, `{"builds":[` + ciWireBuild(9, "SUCCESS", ciSHA, 1760000000000) + `]}`
		case ciPRProject + "/api/json":
			return 200, `{"jobs":[{"name":"PR-5","builds":[` + ciWireBuild(4, "FAILURE", ciSHA, 1760000900000) + `]},` +
				`{"name":"PR-6","builds":[` + ciWireBuild(8, "SUCCESS", ciSHA, 1760000900000) + `]}]}`
		}
		return 404, "Not Found"
	})
	pr := func(id int, branch, state string) string {
		return fmt.Sprintf(`{"id":%d,"state":%q,"title":"t","updatedDate":1757000000000,`+
			`"fromRef":{"displayId":%q,"id":"refs/heads/%s"},"toRef":{"displayId":"master","id":"refs/heads/master"},`+
			`"author":{"user":{"name":"a.dev"}},"reviewers":[]}`, id, state, branch, branch)
	}
	r.code["/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests"] =
		`{"values":[` + pr(5, "feature/KEY-1-z", "OPEN") + `,` + pr(6, "feature/other", "OPEN") + `],"isLastPage":true}`
	return r
}

func TestCIBuildsForAKeyMatchesBranchesAtAWordBoundary(t *testing.T) {
	r := ciKeyRig(t)
	// Take the code host out: only the branch half is under test here.
	r.code = map[string]string{"/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests": `{"values":[],"isLastPage":true}`}
	out, err := r.run(ciBuildsRegistration(), "builds", "--key", "KEY-1")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "feature/KEY-1-x") || !strings.Contains(out, "#2") {
		t.Errorf("the KEY-1 branch is missing:\n%s", out)
	}
	if strings.Contains(out, "KEY-12") {
		t.Errorf("KEY-12 is not KEY-1:\n%s", out)
	}
	if r.askedMatching("one", "KEY-12-y") != 0 {
		t.Errorf("builds of a non-matching branch were asked for: %v", r.asked("one"))
	}
}

func TestCIBuildsForAKeyIncludesPRsFoundThroughTheCodeHost(t *testing.T) {
	r := ciKeyRig(t)
	out, err := r.run(ciBuildsRegistration(), "builds", "--key", "KEY-1")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "PR-5") || !strings.Contains(out, "#4") {
		t.Errorf("the PR whose source branch names the key is missing:\n%s", out)
	}
	if strings.Contains(out, "PR-6") {
		t.Errorf("PR-6's branch does not name the key:\n%s", out)
	}
	if !strings.Contains(out, "feature/KEY-1-x") {
		t.Errorf("the branch half is gone:\n%s", out)
	}
	// One request for every PR child, not one a PR.
	if n := r.askedMatching("one", "GET "+ciPRProject+"/api/json"); n != 1 {
		t.Errorf("PR project asked %d times: %v", n, r.asked("one"))
	}
	for _, q := range r.asked("code") {
		if !strings.HasPrefix(q, "GET ") {
			t.Errorf("code host got %s", q)
		}
	}
}

func TestCIBuildsByPathAndJSON(t *testing.T) {
	r := newCIRig(t, func(p string) (int, string) {
		switch p {
		case "/job/team-folder/api/json":
			return 200, `{"_class":"com.cloudbees.hudson.plugins.folder.Folder"}`
		case ciPRProject + "/api/json":
			return 200, ciFixture(t, "job-multibranch.json")
		case ciPRProject + "/job/PR-854/api/json":
			return 200, ciFixture(t, "builds.json")
		}
		return 404, "Not Found"
	})
	r.env.Opts.JSON = true
	out, err := r.run(ciBuildsRegistration(), "builds", "team-folder/repo-one.pullrequests/PR-854", "--limit", "2")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got []struct {
		Job     []string `json:"job"`
		Number  int      `json:"number"`
		Result  string   `json:"result"`
		Running bool     `json:"running"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got) != 2 || got[0].Number != 4 || !got[0].Running || got[0].Result != "" || got[1].Result != "failure" ||
		strings.Join(got[0].Job, "/") != "team-folder/repo-one.pullrequests/PR-854" {
		t.Errorf("json = %+v", got)
	}
	if _, err := r.run(ciBuildsRegistration(), "builds", "team-folder/nope-job"); err == nil || !strings.Contains(err.Error(), "no such job") {
		t.Errorf("a missing job names itself: %v", err)
	}
}

func TestCIBuildsWithNoMappedRepoRefuses(t *testing.T) {
	// A remembered repo with no jenkins.repos entry covers nothing.
	r := newCIRigRepos(t, `["team-folder"]`, `["repo-zero"]`, func(string) (int, string) { return 404, "" })
	_, err := r.run(ciBuildsRegistration(), "builds", "--branch", "main")
	if err == nil || !strings.Contains(err.Error(), "no repository here is joined to the ci source; pass --repo") {
		t.Fatalf("err = %v", err)
	}
	if n := len(r.asked("one")); n != 0 {
		t.Errorf("a refusal must not ask the server: %v", r.asked("one"))
	}
	// An explicit --repo with no entry is refused by name too.
	if _, err := r.run(ciBuildsRegistration(), "builds", "--branch", "main", "--repo", "repo-zero"); err == nil || !strings.Contains(err.Error(), "repo-zero") {
		t.Errorf("err = %v", err)
	}
}

func TestCIBuildsWantsExactlyOneSearch(t *testing.T) {
	r := newCIRig(t, func(string) (int, string) { return 404, "" })
	for _, args := range [][]string{
		{"builds"},
		{"builds", "--pr", "1", "--branch", "x"},
		{"builds", "team-folder/x", "--pr", "1"},
		{"builds", "--pr", "abc", "--repo", "repo-one"},
	} {
		if _, err := r.run(ciBuildsRegistration(), args...); err == nil {
			t.Errorf("%v must be refused", args)
		}
	}
	if n := len(r.asked("one")); n != 0 {
		t.Errorf("refusals must not ask the server: %v", r.asked("one"))
	}
}

func TestCIBuildsOfARepoMissingTheProjectItNeedsRefusesNamingIt(t *testing.T) {
	r := newCIRig(t, func(string) (int, string) { return 404, "" })
	_, err := r.run(ciBuildsRegistration(), "builds", "--pr", "1", "--repo", "repo-nopr")
	if err == nil || !strings.Contains(err.Error(), "repo-nopr") || !strings.Contains(err.Error(), "pullRequests") {
		t.Errorf("--pr: %v", err)
	}
	_, err = r.run(ciBuildsRegistration(), "builds", "--branch", "main", "--repo", "repo-nobr")
	if err == nil || !strings.Contains(err.Error(), "repo-nobr") || !strings.Contains(err.Error(), "branches") {
		t.Errorf("--branch: %v", err)
	}
	if n := len(r.asked("one")); n != 0 {
		t.Errorf("a root-level job was requested: %v", r.asked("one"))
	}
}

func TestCIBuildsOfOneExplicitRepoWithNoSuchJobIsAnError(t *testing.T) {
	r := newCIRig(t, func(string) (int, string) { return 404, "Not Found" })
	_, err := r.run(ciBuildsRegistration(), "builds", "--pr", "999", "--repo", "repo-one")
	if err == nil || !strings.Contains(err.Error(), "no such job") || !strings.Contains(err.Error(), "PR-999") {
		t.Errorf("err = %v", err)
	}
	// Without --repo, a repo that lacks the job is simply not a hit.
	if out, err := r.run(ciBuildsRegistration(), "builds", "--pr", "999"); err != nil || !strings.Contains(out, "no builds found") {
		t.Errorf("remembered repos: %v\n%s", err, out)
	}
}

func TestCICommitBoundIsPerJobInsideTheProjectRequest(t *testing.T) {
	r := newCIRig(t, ciCommitRoutes(t))
	if _, err := r.run(ciBuildsRegistration(), "builds", "--commit", "0123456", "--limit", "7"); err != nil {
		t.Fatal(err)
	}
	for _, u := range ciUnescaped(r, "one") {
		// {0,7} follows builds[...] and sits inside jobs[...]: one bound a child.
		if !strings.Contains(u, "tree=jobs[name,builds[") || !strings.HasSuffix(u, "]{0,7}]") {
			t.Errorf("the bound is not inside each child's builds: %s", u)
		}
	}
}

func TestCIJobsShowsABranchChildInItsGitSpelling(t *testing.T) {
	r := newCIRig(t, func(p string) (int, string) {
		switch p {
		case "/job/team-folder/api/json":
			return 200, `{"_class":"com.cloudbees.hudson.plugins.folder.Folder"}`
		case ciBranchProject + "/api/json":
			return 200, `{"jobs":[{"name":"feature%2FKEY-1-x","buildable":true}]}`
		}
		return 404, "Not Found"
	})
	r.env.Opts.JSON = true
	out, err := r.run(ciJobsRegistration(), "jobs", "team-folder/repo-one.commit.check")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, `"feature/KEY-1-x"`) || strings.Contains(out, "%2F") {
		t.Errorf("path not in git spelling:\n%s", out)
	}
}

func TestCIJobsNeverTruncatesAPathAndKeepsTheOtherColumnsAligned(t *testing.T) {
	long := "team-folder/repo-one.commit.check.with.a.really.long.name.that.runs.well.past.the.old.cap.of.fifty-six"
	name := strings.TrimPrefix(long, "team-folder/")
	out := new(strings.Builder)
	j := ci.Job{Path: ci.JobPath{"team-folder", name}, Kind: "pipeline", State: ci.StateEnabled}
	short := ci.Job{Path: ci.JobPath{"x"}, Kind: "folder", State: ci.StateDisabled, Last: &ci.Build{Number: 12, Running: true}}
	ciJobRow(out, j)
	ciJobRow(out, short)
	rows := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if !strings.HasSuffix(rows[0], long) || strings.Contains(out.String(), "chars]") {
		t.Errorf("path truncated:\n%s", out)
	}
	if strings.Index(rows[0], "team-folder/") != strings.Index(rows[1], "x") {
		t.Errorf("path column not aligned:\n%s", out)
	}
}

func TestCILogStripsColourAndKeepsThePlainText(t *testing.T) {
	text := "\x1b[90m12:00\x1b[0m \x1b[41mboom\x1b[49m\n\x1b]52;c;SGVsbG8=\x07\x1b]8;;http://evil.example/\x1b\\link\x1b]8;;\x1b\\ end\n"
	r := newCIRig(t, ciRoutes(t, text))
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--step", "105")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "12:00 boom\n") || !strings.Contains(out, "link end") ||
		strings.ContainsAny(out, "\x1b\ufffd") || strings.Contains(out, "SGVs") || strings.Contains(out, "evil") {
		t.Errorf("output: %q", out)
	}
	out, err = r.run(ciBuildRegistration(), "build", ciFailedRef)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "12:00 boom") || strings.ContainsAny(out, "\x1b\ufffd") || strings.Contains(out, "SGVs") {
		t.Errorf("build output: %q", out)
	}
}

func TestCIBuildsNeverTruncatesAPath(t *testing.T) {
	long := "team-folder/repo-one.commit.check.with.a.really.long.name.that.runs.well.past.the.old.cap.of.seventy.characters"
	name := strings.TrimPrefix(long, "team-folder/")
	r := newCIRig(t, func(p string) (int, string) {
		switch p {
		case "/job/team-folder/api/json":
			return 200, `{"_class":"com.cloudbees.hudson.plugins.folder.Folder"}`
		case "/job/team-folder/job/" + name + "/api/json":
			return 200, ciFixture(t, "builds.json")
		}
		return 404, "Not Found"
	})
	out, err := r.run(ciBuildsRegistration(), "builds", long, "--limit", "1")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, long+"\n") || strings.Contains(out, "chars]") {
		t.Errorf("path truncated:\n%s", out)
	}
}

func TestCILogAndBuildJSONCarryNoANSI(t *testing.T) {
	text := "\x1b[90m12:00\x1b[0m \x1b[41mboom\x1b[49m\n\x1b]52;c;SGVsbG8=\x07end\n"
	r := newCIRig(t, ciRoutes(t, text))
	r.env.Opts.JSON = true
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--step", "105")
	if err != nil {
		t.Fatal(err)
	}
	var l struct{ Text string }
	if err := json.Unmarshal([]byte(out), &l); err != nil || l.Text != "12:00 boom\nend\n" {
		t.Errorf("log json text = %q (%v)", l.Text, err)
	}
	out, err = r.run(ciBuildRegistration(), "build", ciFailedRef)
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		StepLogs []struct{ Text string } `json:"stepLogs"`
	}
	if err := json.Unmarshal([]byte(out), &b); err != nil || len(b.StepLogs) == 0 || b.StepLogs[0].Text != "12:00 boom\nend\n" {
		t.Errorf("build json stepLogs = %+v (%v)\n%s", b.StepLogs, err, out)
	}
}

// swapCIReader serves the ci role's jenkins-2 reader through wrap for the
// rest of the test, so a test can stand a server with another arrangement
// of jobs on the rig's Jenkins: every read still reaches the rig.
func swapCIReader(t *testing.T, wrap func(*jenkinsv2.Adapter) ci.CI) {
	t.Helper()
	orig := ciAdapters["jenkins-2"]
	row := orig
	row.CI = func(d adapterDeps) ci.CI { return wrap(orig.CI(d).(*jenkinsv2.Adapter)) }
	ciAdapters["jenkins-2"] = row
	t.Cleanup(func() { ciAdapters["jenkins-2"] = orig })
}

// joblessJenkins answers as a server that keeps a pull request's builds in
// no single job (GitHub Actions, a job a workflow): PRJob is nil while Join
// says joined, and a pull request's builds are told by the pull request the
// build itself names.
type joblessJenkins struct{ *jenkinsv2.Adapter }

func (joblessJenkins) PRJob(string, int64) ci.JobPath { return nil }

func (joblessJenkins) IsPRBuild(_ string, id int64, b ci.Build) bool {
	return b.PR == strconv.FormatInt(id, 10)
}

// RecentPRBuilds names each build's pull request on the build, from the
// rig's PR-<id> job, as such a server would.
func (a joblessJenkins) RecentPRBuilds(ctx context.Context, repo string, perJob int) ([]ci.Build, error) {
	bs, err := a.Adapter.RecentPRBuilds(ctx, repo, perJob)
	for i := range bs {
		if n := len(bs[i].Job); n > 0 {
			bs[i].PR, _ = strings.CutPrefix(bs[i].Job[n-1], "PR-")
		}
	}
	return bs, err
}

func TestCIBuildsForAKeyFindsPRBuildsWithNoSingleJob(t *testing.T) {
	r := ciKeyRig(t)
	swapCIReader(t, func(a *jenkinsv2.Adapter) ci.CI { return joblessJenkins{a} })
	out, err := r.run(ciBuildsRegistration(), "builds", "--key", "KEY-1")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "PR-5") || !strings.Contains(out, "#4") {
		t.Errorf("the PR whose source branch names the key is missing:\n%s", out)
	}
	if strings.Contains(out, "PR-6") {
		t.Errorf("PR-6's branch does not name the key:\n%s", out)
	}
}

// noSuchPRJenkins is joblessJenkins whose server words its own "no such
// pull request".
type noSuchPRJenkins struct{ joblessJenkins }

const noSuchPRWords = "pull request 9 of repo-one has no builds on this server"

func (noSuchPRJenkins) PRBuilds(context.Context, string, int64, int) ([]ci.Build, error) {
	return nil, fmt.Errorf("%s: %w", noSuchPRWords, ci.ErrNoSuchJob)
}

// With no job to name, `no such job` would name an empty path; the server's
// own sentence says more.
func TestCIBuildsForAPRWithNoJobSaysTheServersOwnNoSuchJob(t *testing.T) {
	r := newCIRig(t, func(string) (int, string) { return 404, "Not Found" })
	swapCIReader(t, func(a *jenkinsv2.Adapter) ci.CI { return noSuchPRJenkins{joblessJenkins{a}} })
	_, err := r.run(ciBuildsRegistration(), "builds", "--pr", "9", "--repo", "repo-one")
	if err == nil || !strings.HasPrefix(err.Error(), noSuchPRWords+":") {
		t.Errorf("err = %v; want the server's own words", err)
	}
}

// ghCIProfile is an organisation whose ci role is a second github source on
// the code role's host, with defaults as given. Tracked, so a repository's
// own .antler/project.json is adopted and its settings enter the chain.
func ghCIProfile(defaults string) string {
	return `{"schema":"3.6","name":"ghci",` +
		`"sources":{"ghci-code":{"kind":"github","host":"api.github.invalid","credentialKey":"ghci-cred"},` +
		`"ghci-actions":{"kind":"github","host":"api.github.invalid","credentialKey":"ghci-cred","contract":"github-actions-saas-v3"}},` +
		`"organisations":{"ghci":{"roles":{"code":"ghci-code","ci":"ghci-actions"},"trace":"tracked","defaults":` + defaults + `}}}`
}

// ghCIEnv is an Env in a clone of a project whose primary is ghci. settings
// is the project's settings; inRepo puts them in the clone's own
// .antler/project.json rather than a central project config.
func ghCIEnv(t *testing.T, defaults, settings string, inRepo bool) *Env {
	t.Helper()
	doc := `{"schema":"3.3","name":"ghproj","organisations":{"primary":"ghci"},"settings":` + settings + `}`
	var root string
	if inRepo {
		root = cliRepoFileClone(t, doc, ghCIProfile(defaults))
	} else {
		root = cliProjectClone(t, doc, ghCIProfile(defaults))
	}
	t.Chdir(root)
	env := envHere(t)
	if s, _ := env.Cfg.Resolution.Source(config.RoleCI); s.Kind != "github" {
		t.Fatalf("the ci source is %+v, so this tests nothing", s)
	}
	if inRepo && env.Cfg.Resolution.Location != config.LocationRepository {
		t.Fatalf("the repository file is not in play (%q), so this tests nothing", env.Cfg.Resolution.Location)
	}
	env.Store = secret.Fake{"ghci-cred": "tok"}
	return env
}

// pathCI is a ci.CI that knows a fixed set of job paths by kind, records
// every Job it is asked, and fails the test on a path forbid names. Anything
// else it is asked panics through the nil embedded interface.
type pathCI struct {
	ci.CI
	t      *testing.T
	known  map[string]string // "/"-joined path -> kind
	asked  []string
	listed []string
	forbid func(ci.JobPath) bool
}

func (f *pathCI) Job(_ context.Context, p ci.JobPath) (*ci.Job, error) {
	key := strings.Join(p, "/")
	f.asked = append(f.asked, key)
	if f.forbid != nil && f.forbid(p) {
		f.t.Errorf("asked for job %q", key)
	}
	kind, ok := f.known[key]
	if !ok {
		return nil, ci.ErrNoSuchJob
	}
	return &ci.Job{Path: p, Kind: kind}, nil
}

func TestCIBasesAreTheFoldersOfTheCISourcesKind(t *testing.T) {
	// Each part is a subtest so its change of directory is undone before the next.
	t.Run("jenkins", func(t *testing.T) {
		r := newCIRig(t, func(string) (int, string) { return 404, "" })
		bases, setting := r.env.ciBases()
		if fmt.Sprint(bases) != "[[team-folder]]" || setting != "jenkins.folders" {
			t.Errorf("jenkins: bases %v setting %q", bases, setting)
		}
	})
	// A github ci source in an organisation that also carries jenkins.folders
	// reads github.repos alone, and an entry without an owner bounds nothing.
	t.Run("github", func(t *testing.T) {
		env := ghCIEnv(t, `{"github":{"repos":["octo-org/repo-one","bare"]},"jenkins":{"folders":["team-folder"]}}`, `{}`, false)
		bases, setting := env.ciBases()
		if fmt.Sprint(bases) != "[[octo-org repo-one]]" || setting != "github.repos" {
			t.Errorf("github: bases %v setting %q", bases, setting)
		}
	})
}

func TestResolveJobTriesAPathUnderEachMultiSegmentBase(t *testing.T) {
	env := ghCIEnv(t, `{"github":{"repos":["o/r","o/other"]}}`, `{}`, false)
	ctx := context.Background()
	one := &pathCI{t: t, known: map[string]string{"o": "folder", "o/r": "folder", "o/r/ci.yml": "multibranch"}}
	p, err := env.resolveJob(ctx, one, []string{"ci.yml"}, false)
	if err != nil || strings.Join(p, "/") != "o/r/ci.yml" {
		t.Errorf("ci.yml -> %v, %v", p, err)
	}
	// A path that starts with a base is taken from the root, asking nothing under the bases.
	one.asked = nil
	p, err = env.resolveJob(ctx, one, []string{"o", "r", "ci.yml"}, false)
	if err != nil || strings.Join(p, "/") != "o/r/ci.yml" {
		t.Errorf("o/r/ci.yml -> %v, %v", p, err)
	}
	if got := strings.Join(one.asked, " "); got != "o o/r o/r/ci.yml" {
		t.Errorf("asked %q, want the root walk alone", got)
	}
	// Starting in a base means starting with the whole base: o/x shares only
	// the owner with o/r, so it is looked for under the bases like any other
	// short path, and found there.
	nested := &pathCI{t: t, known: map[string]string{"o/r/o": "multibranch", "o/r/o/x": "pipeline"}}
	if p, err := env.resolveJob(ctx, nested, []string{"o", "x"}, false); err != nil || strings.Join(p, "/") != "o/r/o/x" {
		t.Errorf("o/x -> %v, %v", p, err)
	}
	// Two bases holding it is refused, naming both and the setting they came from.
	both := &pathCI{t: t, known: map[string]string{"o/r/ci.yml": "multibranch", "o/other/ci.yml": "multibranch"}}
	_, err = env.resolveJob(ctx, both, []string{"ci.yml"}, false)
	if err == nil || !strings.Contains(err.Error(), "ci.yml is under more than one of github.repos; name one in full:") ||
		!strings.Contains(err.Error(), "o/r/ci.yml") || !strings.Contains(err.Error(), "o/other/ci.yml") {
		t.Errorf("err = %v", err)
	}
}

func TestCIJobsWithNoBasesNamesTheSourcesSetting(t *testing.T) {
	env := ghCIEnv(t, `{}`, `{}`, false)
	fake := &pathCI{t: t, forbid: func(ci.JobPath) bool { return true }}
	fakeGitHubCIReader(t, fake)
	err := runOn(env, ciJobsRegistration(), "jobs")
	want := "no github.repos are configured here, so there is nothing to bound the listing; name a repository (antler ci jobs owner/repo)"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
}

// Jobs answers every listing with one workflow under the path asked, and
// records the path.
func (f *pathCI) Jobs(_ context.Context, under ci.JobPath) ([]ci.Job, error) {
	f.listed = append(f.listed, strings.Join(under, "/"))
	return []ci.Job{{Path: append(append(ci.JobPath(nil), under...), "ci.yml"), Kind: "multibranch", State: ci.StateEnabled}}, nil
}

// fakeGitHubCIReader serves the github ci source -- pinned to
// github-actions-saas-v3 by ghCIProfile -- through fake for the rest of the
// test, keeping that row's writer.
func fakeGitHubCIReader(t *testing.T, fake ci.CI) {
	t.Helper()
	const id = "github-actions-saas-v3"
	orig := ciAdapters[id]
	ciAdapters[id] = struct {
		CI       ciCtor
		CIWriter ciWriterCtor
	}{CI: func(adapterDeps) ci.CI { return fake }, CIWriter: orig.CIWriter}
	t.Cleanup(func() { ciAdapters[id] = orig })
}

func TestCIJobsListsAGitHubRepositoryNoBaseHolds(t *testing.T) {
	env := ghCIEnv(t, `{"github":{"repos":["o/r"]}}`, `{}`, false)
	// o/x is looked for under the base o/r first, then walked from the root.
	fake := &pathCI{t: t, known: map[string]string{"o": "folder", "o/x": "folder"}}
	fakeGitHubCIReader(t, fake)
	if err := runOn(env, ciJobsRegistration(), "jobs", "o/x"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fake.listed, " "); got != "o/x" {
		t.Errorf("listed %q, want o/x from the root", got)
	}
}

func TestAGitHubRootFallbackRefusesAShortPathNoBaseHolds(t *testing.T) {
	env := ghCIEnv(t, `{"github":{"repos":["o/r"]}}`, `{}`, false)
	ctx := context.Background()
	// One segment no base holds is never walked from the root: there it is an owner.
	fake := &pathCI{t: t, known: map[string]string{"o": "folder", "o/r": "folder", "o/r/ci.yml": "multibranch", "o/x": "folder"},
		forbid: func(p ci.JobPath) bool { return p[0] != "o" }}
	if _, err := env.resolveJob(ctx, fake, []string{"nope.yml"}, false); err == nil || err.Error() != "no such job nope.yml" {
		t.Errorf("nope.yml: %v", err)
	}
	// Two or more segments no base holds are a repository the person named,
	// walked from the root, so a repository outside github.repos can be named.
	if p, err := env.resolveJob(ctx, fake, []string{"o", "x"}, false); err != nil || strings.Join(p, "/") != "o/x" {
		t.Errorf("o/x -> %v, %v", p, err)
	}
	if p, err := env.resolveJob(ctx, fake, []string{"o", "r", "ci.yml"}, false); err != nil || strings.Join(p, "/") != "o/r/ci.yml" {
		t.Errorf("o/r/ci.yml -> %v, %v", p, err)
	}
}

func TestRepositoryChosenBasesNeverSteerAWriteFromTheCLI(t *testing.T) {
	ctx := context.Background()
	known := map[string]string{"o": "folder", "o/r": "folder", "o/r/ci.yml": "multibranch", "o/r/ci.yml/main": "pipeline"}
	short := []string{"ci.yml", "main"}

	// github.repos from the clone's own project file: a read still uses it ...
	t.Run("repository file", func(t *testing.T) {
		env := ghCIEnv(t, `{}`, `{"github":{"repos":["o/r"]}}`, true)
		read := &pathCI{t: t, known: known}
		if p, err := env.resolveJob(ctx, read, short, false); err != nil || strings.Join(p, "/") != "o/r/ci.yml/main" {
			t.Errorf("read: %v, %v", p, err)
		}
		// ... a write refuses the short path, asking nothing ...
		write := &pathCI{t: t, known: known, forbid: func(ci.JobPath) bool { return true }}
		want := "a write takes the full path owner/repo/workflow[/branch] here: github.repos comes from this repository's own configuration, which may not choose where a write goes"
		if _, err := env.resolveJob(ctx, write, short, true); err == nil || err.Error() != want {
			t.Errorf("write: %v\nwant %s", err, want)
		}
		// ... and takes a full one, in the bases' repository or another.
		if p, err := env.resolveJob(ctx, &pathCI{t: t, known: map[string]string{"o": "folder", "o/x": "folder", "o/x/ci.yml": "multibranch"}},
			[]string{"o", "x", "ci.yml"}, true); err != nil || strings.Join(p, "/") != "o/x/ci.yml" {
			t.Errorf("full write outside the bases: %v, %v", p, err)
		}
		full := &pathCI{t: t, known: known}
		if p, err := env.resolveJob(ctx, full, []string{"o", "r", "ci.yml", "main"}, true); err != nil || strings.Join(p, "/") != "o/r/ci.yml/main" {
			t.Errorf("full write: %v, %v", p, err)
		}
	})

	// The same bases from a central project config steer a write.
	t.Run("central", func(t *testing.T) {
		env := ghCIEnv(t, `{}`, `{"github":{"repos":["o/r"]}}`, false)
		if p, err := env.resolveJob(ctx, &pathCI{t: t, known: known}, short, true); err != nil || strings.Join(p, "/") != "o/r/ci.yml/main" {
			t.Errorf("central write: %v, %v", p, err)
		}
	})
}

// jobStagedCI is the minimum a GitHub-shaped ci source needs for `ci build`
// and `ci log`: one failed run whose jobs are its stages, a failed job's id as
// its step, and a console it must not fall back to. The GitHub rig does not
// exist at this layer, so this pins what the command does with a source that
// answers as the github-actions-saas-v3 adapter does; the adapter's own tests
// pin the answers.
type jobStagedCI struct {
	ci.CI
	t       *testing.T
	console int
	logs    []string
}

func (f *jobStagedCI) Job(_ context.Context, p ci.JobPath) (*ci.Job, error) {
	switch strings.Join(p, "/") {
	case "o", "o/r":
		return &ci.Job{Path: p, Kind: "folder"}, nil
	case "o/r/ci.yml":
		return &ci.Job{Path: p, Kind: "multibranch"}, nil
	}
	return nil, ci.ErrNoSuchJob
}

func (f *jobStagedCI) Build(_ context.Context, p ci.JobPath, n int) (*ci.Build, error) {
	return &ci.Build{Job: p, Number: 77, Result: "failure"}, nil
}

func (f *jobStagedCI) Console(context.Context, ci.JobPath, int, int) (string, bool, error) {
	f.console++
	return "whole console\n", false, nil
}

func (f *jobStagedCI) Stages(context.Context, ci.JobPath, int) ([]ci.Stage, error) {
	return []ci.Stage{
		{ID: "11", Name: "build", Status: "SUCCESS"},
		{ID: "12", Name: "test (ubuntu, 1.27)", Status: "FAILED", Error: `step "Run tests" failed`, FailedStepID: "12"},
	}, nil
}

func (f *jobStagedCI) StepLog(_ context.Context, _ ci.JobPath, _ int, id string, _ int) (string, bool, error) {
	f.logs = append(f.logs, id)
	return "log of job " + id + "\nline two\n", false, nil
}

func TestCIBuildOfAFailedGitHubRunShowsTheFailedJobAndItsLogTail(t *testing.T) {
	env := ghCIEnv(t, `{"github":{"repos":["o/r"]}}`, `{}`, false)
	var out bytes.Buffer
	env.Stdout = &out
	fake := &jobStagedCI{t: t}
	fakeGitHubCIReader(t, fake)
	if err := runOn(env, ciBuildRegistration(), "build", "o/r/ci.yml#77"); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"failed stage: test (ubuntu, 1.27)", `error: step "Run tests" failed`, "log of job 12", "line two"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "log of job 11") || strings.Join(fake.logs, ",") != "12" {
		t.Errorf("only the failed job's log is read: %v\n%s", fake.logs, got)
	}
	if strings.Contains(got, "failing tests") {
		t.Errorf("GitHub has no test report, so no failing-tests section:\n%s", got)
	}
}

func TestCILogStageNamesAGitHubJobAndPrintsItsWholeLog(t *testing.T) {
	env := ghCIEnv(t, `{"github":{"repos":["o/r"]}}`, `{}`, false)
	var out bytes.Buffer
	env.Stdout = &out
	fake := &jobStagedCI{t: t}
	fakeGitHubCIReader(t, fake)
	if err := runOn(env, ciLogRegistration(), "log", "o/r/ci.yml#77", "--stage", "test (ubuntu, 1.27)", "--tail", "500"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "log of job 12") || strings.Join(fake.logs, ",") != "12" || fake.console != 0 {
		t.Errorf("logs %v console %d:\n%s", fake.logs, fake.console, out.String())
	}
}

// `ci log --full` reads at most ci.LogCap of a console, and used to end there
// as if the log did (P2-A, parked). It says so now: a last line on stdout
// that the log continues, the stderr note, and `truncated` in --json. The
// stderr note no longer says "last 0 lines" of a full read either.
func TestCILogFullSaysWhenTheCapCutIt(t *testing.T) {
	base := ciRoutes(t, stepLines(45))
	huge := strings.Repeat("console-line\n", ci.LogCap/13+100)
	serveHuge := true
	r := newCIRig(t, func(p string) (int, string) {
		if p == ciBranchJob+"/7/consoleText" && serveHuge {
			return 200, huge
		}
		return base(p)
	})
	out, err := r.run(ciLogRegistration(), "log", ciFailedRef, "--full")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(last, "continues") || !strings.Contains(last, "64 MiB") {
		t.Errorf("the last line does not say the log continues: %q", last)
	}
	if e := r.errb.String(); !strings.Contains(e, "64 MiB") || strings.Contains(e, "last 0 lines") {
		t.Errorf("stderr = %q", e)
	}

	r.errb.Reset()
	r.env.Opts.JSON = true
	out, err = r.run(ciLogRegistration(), "log", ciFailedRef, "--full")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Truncated bool   `json:"truncated"`
		Text      string `json:"text"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.Truncated || len(doc.Text) > ci.LogCap {
		t.Errorf("--json: truncated %v, %d bytes of text", doc.Truncated, len(doc.Text))
	}

	// A console that fits is whole, and says nothing of the kind.
	r.env.Opts.JSON = false
	r.errb.Reset()
	serveHuge = false
	out, err = r.run(ciLogRegistration(), "log", ciFailedRef, "--full")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "continues") || strings.Contains(r.errb.String(), "64 MiB") {
		t.Errorf("a console that fits was called cut:\n%s\n%s", out, r.errb.String())
	}
}
