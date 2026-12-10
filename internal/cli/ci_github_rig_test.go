package cli

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// ghWriteRig is D1's two-source GitHub organisation -- the code role and the
// ci role on one host, one credential -- served by httptest from the
// tests/fixtures/github-actions documents, recording every request. The
// write tests and the read tests (ci_github_test.go) share it.
type ghWriteRig struct {
	env  *Env
	out  *bytes.Buffer
	host string
	mu   sync.Mutex
	reqs []ciWrite // every request; method GET included
	// clients counts the clients the command line built, through the one
	// seam every client passes (Env.newClient's aimClientAtTest).
	clients int
	// override answers a request before the rig's own routes; ok false
	// falls through to them.
	override func(method, path string, q map[string][]string) (code int, body string, ok bool)
}

var ghFixtureDir, _ = filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "github-actions"))

func ghFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ghFixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	ghRepo        = "/repos/octo-org/repo-one"
	ghDoneRun     = ghRepo + "/actions/runs/30433650"
	ghRunningRun  = ghRepo + "/actions/runs/30433651"
	ghDispatchYML = `on:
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
`
)

// ghContents is a contents-API answer holding src.
func ghContents(path, src string) string {
	return `{"type":"file","encoding":"base64","path":"` + path + `","content":"` +
		base64.StdEncoding.EncodeToString([]byte(src)) + `"}`
}

// newGHWriteRig builds the rig. settings is the project's settings; inRepo
// puts them in the clone's own .antler/project.json, an untrusted layer.
//
// Every repository the rig is asked about is served the same documents, with
// octo-org/repo-one in them renamed to the repository asked for, so a second
// owner's same-named repository (other-org/repo-one) answers as its own.
func newGHWriteRig(t *testing.T, settings string, inRepo bool) *ghWriteRig {
	t.Helper()
	r := &ghWriteRig{out: &bytes.Buffer{}}
	// The run was created an hour ago, wherever the suite's clock is, so the
	// 30-day window never closes on this test.
	created := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	done := strings.Replace(ghFixture(t, "run-completed.json"), `"created_at": "2026-11-17T11:00:00Z"`, `"created_at": "`+created+`"`, 1)
	running := strings.NewReplacer(`"status": "completed"`, `"status": "in_progress"`, `"conclusion": "failure"`, `"conclusion": null`,
		"30433650", "30433651").Replace(done)
	dispatch := ghContents(".github/workflows/ci.yml", ghDispatchYML)
	noDispatch := ghContents(".github/workflows/lint.yml", ghFixture(t, "workflow-no-dispatch.yml"))
	route := func(method, rest string, q map[string][]string) (int, string) {
		get := func(k string) string {
			if v := q[k]; len(v) > 0 {
				return v[0]
			}
			return ""
		}
		if method == "POST" {
			switch rest {
			case "/actions/runs/30433650/rerun":
				return 201, ""
			case "/actions/runs/30433651/cancel":
				return 202, "{}"
			case "/actions/workflows/ci.yml/dispatches":
				return 204, ""
			}
			return 404, `{"message":"Not Found"}`
		}
		switch rest {
		case "":
			return 200, ghFixture(t, "repo.json")
		case "/actions/workflows":
			return 200, ghFixture(t, "workflows.json")
		case "/actions/workflows/ci.yml":
			return 200, ghFixture(t, "workflow-ci.json")
		case "/actions/workflows/lint.yml":
			return 200, ghFixture(t, "workflow-disabled.json")
		case "/actions/workflows/ci.yml/runs":
			return 200, ghFixture(t, "runs-workflow.json")
		case "/actions/runs":
			switch {
			case get("event") == "pull_request":
				return 200, ghFixture(t, "runs-pr.json")
			case get("branch") == "main":
				return 200, ghFixture(t, "runs-branch-main.json")
			case get("branch") != "":
				return 200, `{"total_count":0,"workflow_runs":[]}`
			}
			return 200, ghFixture(t, "runs-repo.json")
		case "/actions/runs/30433650":
			return 200, done
		case "/actions/runs/30433651":
			return 200, running
		case "/actions/runs/30433651/jobs":
			// One job still running, whose log GitHub does not serve yet: its
			// logs request falls through to the 404 below.
			return 200, `{"total_count":1,"jobs":[{"id":399444700,"run_id":30433651,"name":"publish",` +
				`"status":"in_progress","conclusion":null,"started_at":"2026-11-17T11:07:15Z","steps":[]}]}`
		case "/actions/runs/30433660":
			return 200, ghFixture(t, "run-other-workflow.json")
		case "/actions/runs/30433650/jobs", "/actions/runs/610/jobs":
			return 200, ghFixture(t, "jobs.json")
		case "/actions/jobs/399444497":
			return 200, ghFixture(t, "job-399444497.json")
		case "/actions/jobs/399444600":
			return 200, ghFixture(t, "job-399444600.json")
		case "/actions/jobs/399444496/logs":
			return 200, ghFixture(t, "job-log-build.txt")
		case "/actions/jobs/399444497/logs":
			return 200, ghFixture(t, "job-log-test.txt")
		case "/branches":
			return 200, ghFixture(t, "branches.json")
		case "/branches/main":
			return 200, ghFixture(t, "branch-main.json")
		case "/pulls":
			// The code role's listing, for --key: pull request 12 is open.
			if get("state") == "open" {
				return 200, "[" + ghFixture(t, "pull-12.json") + "]"
			}
			return 200, "[]"
		case "/pulls/12":
			return 200, ghFixture(t, "pull-12.json")
		case "/pulls/13":
			return 200, ghFixture(t, "pull-13-fork.json")
		case "/contents/.github/workflows/ci.yml":
			// The dispatch reads its file at the branch it runs on; ci params
			// on the workflow reads it at the default branch, with no ref.
			if ref := get("ref"); ref == "" || ref == "refs/heads/main" {
				return 200, dispatch
			}
		case "/contents/.github/workflows/lint.yml":
			return 200, noDispatch
		}
		// A head commit with no statuses or check runs, so antler pr's checks line is
		// quiet rather than a 404 nobody asserts on.
		if strings.HasPrefix(rest, "/commits/") && strings.HasSuffix(rest, "/status") {
			return 200, `{"state":"pending","total_count":0,"statuses":[]}`
		}
		if strings.HasPrefix(rest, "/commits/") && strings.HasSuffix(rest, "/check-runs") {
			return 200, `{"total_count":0,"check_runs":[]}`
		}
		return 404, `{"message":"Not Found"}`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		p := req.URL.EscapedPath()
		r.mu.Lock()
		r.reqs = append(r.reqs, ciWrite{"gh", req.Method, p, req.Header.Get("Content-Type"), string(body)})
		override := r.override
		r.mu.Unlock()
		code, out, ok := 0, "", false
		if override != nil {
			code, out, ok = override(req.Method, p, req.URL.Query())
		}
		if !ok {
			code, out = 404, `{"message":"Not Found"}`
			// /repos/{owner}/{repo}{rest}
			if parts := strings.SplitN(strings.TrimPrefix(p, "/repos/"), "/", 3); strings.HasPrefix(p, "/repos/") && len(parts) >= 2 {
				rest := ""
				if len(parts) == 3 {
					rest = "/" + parts[2]
				}
				code, out = route(req.Method, rest, req.URL.Query())
				if full := parts[0] + "/" + parts[1]; full != "octo-org/repo-one" {
					out = strings.ReplaceAll(out, "octo-org/repo-one", full)
				}
			}
		}
		if strings.HasPrefix(out, "{") || strings.HasPrefix(out, "[") {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	r.host = strings.TrimPrefix(srv.URL, "http://")
	profile := `{"schema":"3.6","name":"ghci",` +
		`"sources":{"ghci-code":{"kind":"github","host":"` + r.host + `","credentialKey":"ghci-cred"},` +
		`"ghci-actions":{"kind":"github","host":"` + r.host + `","credentialKey":"ghci-cred","contract":"github-actions-saas-v3"}},` +
		`"organisations":{"ghci":{"roles":{"code":"ghci-code","ci":"ghci-actions"},"trace":"tracked","defaults":{}}}}`
	doc := `{"schema":"3.3","name":"ghproj","organisations":{"primary":"ghci"},"settings":` + settings + `}`
	var root string
	if inRepo {
		root = cliRepoFileClone(t, doc, profile)
	} else {
		root = cliProjectClone(t, doc, profile)
	}
	t.Chdir(root)
	env := envHere(t)
	env.Store = secret.Fake{"ghci-cred": "tok"}
	env.Stdin = strings.NewReader("")
	env.Stdout = r.out
	env.aimClientAtTest = func(c *transport.Client) {
		r.mu.Lock()
		r.clients++
		r.mu.Unlock()
		c.SetSchemeForTest("http", srv.Client())
	}
	r.env = env
	return r
}

func (r *ghWriteRig) run(reg registration, args ...string) (string, error) {
	r.out.Reset()
	err := runOn(r.env, reg, args...)
	return r.out.String(), err
}

func (r *ghWriteRig) writes() []ciWrite {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []ciWrite
	for _, q := range r.reqs {
		if q.method != "GET" {
			out = append(out, q)
		}
	}
	return out
}

// asked is every request's method and path, in order, and forget clears it.
func (r *ghWriteRig) asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, q := range r.reqs {
		out = append(out, q.method+" "+q.path)
	}
	return out
}

func (r *ghWriteRig) forget() {
	r.mu.Lock()
	r.reqs = nil
	r.mu.Unlock()
}

const ghCentral = `{"github":{"repos":["octo-org/repo-one"]}}`
