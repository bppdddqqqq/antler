package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// prPlanRoutes is the Bitbucket a create plans against: develop is the
// default branch, feature/x is pushed, and defaults is what the
// default-reviewers plugin answers ("" leaves its routes out, so they 404 the
// way they do where the plugin is not installed).
func prPlanRoutes(defaultBranch, defaults string) map[string]http.HandlerFunc {
	routes := map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects": serve([]byte(`{"values":[]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches/default": serve(
			[]byte(`{"id":"refs/heads/` + defaultBranch + `","displayId":"` + defaultBranch + `"}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches": serve(
			[]byte(`{"values":[{"displayId":"feature/x","id":"refs/heads/feature/x"}]}`)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups": serve([]byte(`[]`)),
	}
	if defaults != "" {
		routes["GET /rest/api/1.0/projects/PROJ/repos/repo-one"] = serve([]byte(`{"id": 1234567, "slug": "repo-one"}`))
		routes[defaultReviewersRoute] = serve([]byte(defaults))
	}
	return routes
}

// defaultReviewersRoute is where the default-reviewers plugin answers, named
// once so a test can re-aim it after the harness exists.
const defaultReviewersRoute = "GET /rest/default-reviewers/1.0/projects/PROJ/repos/repo-one/reviewers"

// withDefaultReviewers re-aims the default-reviewers route at names. It runs
// after newWriteHarness because the caller's login is the harness's h.me,
// which does not exist until the harness does; the server reads routes at
// request time, so the change is what the next request sees.
func withDefaultReviewers(t *testing.T, routes map[string]http.HandlerFunc, names ...string) {
	t.Helper()
	users := make([]map[string]string, len(names))
	for i, n := range names {
		users[i] = map[string]string{"name": n}
	}
	b, err := json.Marshal(users)
	if err != nil {
		t.Fatal(err)
	}
	routes[defaultReviewersRoute] = serve(b)
}

// planWith plans against the harness's server through the same adapter
// `antler pr create` uses. The gate is a dry-run one writing nowhere: planning
// must not reach it at all, and if it did nothing would be sent.
func planWith(t *testing.T, h *writeHarness, r create.PRRequest) (create.PRPlan, error) {
	t.Helper()
	w, _, _, err := h.env.codeWriterWithGate(config.RoleCode, write.Gate{DryRun: true, Stdout: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return h.env.planPRCreate(context.Background(), w, r)
}

func TestThePlanIsWhatPrCreateWouldSend(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("develop", `[{"name": "c.dev"}]`))
	p, err := planWith(t, h, create.PRRequest{
		Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x", Body: "why",
	})
	if err != nil {
		t.Fatal(err)
	}
	in := p.Intent
	if in.Source != "refs/heads/feature/x" || in.Target != "refs/heads/develop" {
		t.Fatalf("refs = %q -> %q, want refs/heads/feature/x -> refs/heads/develop", in.Source, in.Target)
	}
	if in.Title != "feature/x" || in.Description != "why" {
		t.Fatalf("title/body = %q/%q", in.Title, in.Description)
	}
	if len(in.Reviewers) != 1 || in.Reviewers[0] != "c.dev" {
		t.Fatalf("reviewers = %v, want the default reviewer c.dev", in.Reviewers)
	}
	if !strings.Contains(p.Summary, "feature/x -> develop") || !strings.Contains(p.Summary, "reviewers: c.dev") {
		t.Fatalf("summary does not say what will be created:\n%s", p.Summary)
	}
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Fatalf("planning sent a %s %s; it must only read", r.Method, r.Path)
		}
	}
}

func TestThePlanRemovesTheCallerFromDefaultReviewers(t *testing.T) {
	routes := prPlanRoutes("develop", `[]`)
	h := newWriteHarness(t, routes)
	withDefaultReviewers(t, routes, h.me, "c.dev")
	p, err := planWith(t, h, create.PRRequest{Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Intent.Reviewers) != 1 || p.Intent.Reviewers[0] != "c.dev" {
		t.Fatalf("reviewers = %v; the caller must not be their own reviewer", p.Intent.Reviewers)
	}
}

func TestThePlanSurvivesNoDefaultReviewersPlugin(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("develop", ""))
	p, err := planWith(t, h, create.PRRequest{Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x"})
	if err != nil {
		t.Fatalf("a missing default-reviewers plugin must not fail the plan: %v", err)
	}
	if len(p.Intent.Reviewers) != 0 {
		t.Fatalf("reviewers = %v, want none", p.Intent.Reviewers)
	}
}

func TestThePlanHonoursNoDefaultReviewers(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("develop", `[{"name": "c.dev"}]`))
	p, err := planWith(t, h, create.PRRequest{
		Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x", NoDefaultReviewers: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Intent.Reviewers) != 0 {
		t.Fatalf("reviewers = %v, want none under NoDefaultReviewers", p.Intent.Reviewers)
	}
}

func TestThePlanRefusesSourceEqualToTarget(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("feature/x", ""))
	_, err := planWith(t, h, create.PRRequest{Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x"})
	if err == nil || !strings.Contains(err.Error(), "source and target are both") {
		t.Fatalf("err = %v, want the same-branch refusal", err)
	}
}

func TestThePlanRefusesAnUnpushedBranch(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("develop", ""))
	_, err := planWith(t, h, create.PRRequest{Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/y"})
	if err == nil || !strings.Contains(err.Error(), "is not on the server") {
		t.Fatalf("err = %v, want the unpushed-branch refusal", err)
	}
}

// The TUI runs the planner under the alt screen, where one line on stderr
// scribbles over the frame. The reviewer warning is the CLI's to print.
func TestThePlanPrintsNothing(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("develop", `[{"name": "c.dev"}]`))
	if _, err := planWith(t, h, create.PRRequest{
		Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x", Reviewers: []string{"nobody.here"},
	}); err != nil {
		t.Fatal(err)
	}
	if h.stdout.Len() != 0 || h.stderr.Len() != 0 {
		t.Fatalf("planning printed:\nstdout: %q\nstderr: %q", h.stdout, h.stderr)
	}
}

// The whole TUI chain on the wire: the seam the TUI is handed plans, and the
// writer the TUI is handed sends that plan. Before the planner, this POST
// carried an empty toRef, a bare fromRef and no reviewers.
func TestTheTUIsCreateSendsWhatPrCreateWould(t *testing.T) {
	routes := prPlanRoutes("develop", `[]`)
	routes["POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests"] = serve([]byte(`{"id":856,"version":0,"state":"OPEN","title":"t","draft":false,
		  "fromRef":{"displayId":"feature/x","id":"refs/heads/feature/x"},"toRef":{"displayId":"develop","id":"refs/heads/develop"},
		  "author":{"user":{"name":"pat.sample"}},"reviewers":[{"user":{"name":"c.dev"},"status":"UNAPPROVED"}],"links":{"self":[{"href":"http://x/pr/856"}]}}`))
	h := newWriteHarness(t, routes)
	// The caller is among the defaults so the exclusion the spec requires is
	// graded on the POST itself, not only on the plan.
	withDefaultReviewers(t, routes, h.me, "c.dev")
	repo := forge.ParseRepoRef("PROJ/repo-one")
	ctx := context.Background()

	p, err := h.env.tuiPlanPRCreate(ctx, create.PRRequest{Repo: repo, Source: "feature/x", Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := h.env.newTUICodeWriter(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.CreatePR(ctx, repo, p.Intent); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
		t.Fatal(err)
	}
	if asMap(body["fromRef"])["id"] != "refs/heads/feature/x" || asMap(body["toRef"])["id"] != "refs/heads/develop" {
		t.Fatalf("refs on the wire: %v -> %v", body["fromRef"], body["toRef"])
	}
	if names := reviewerNames(t, body); len(names) != 1 || names[0] != "c.dev" {
		t.Fatalf("reviewers on the wire: %v, want the default reviewer without the caller", names)
	}
	if h.stdout.Len() != 0 || h.stderr.Len() != 0 {
		t.Fatalf("the TUI's create printed to the terminal:\n%q\n%q", h.stdout, h.stderr)
	}
}

func TestTheTUIsPlanRefusesTheDefaultBranchAsSource(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("feature/x", ""))
	_, err := h.env.tuiPlanPRCreate(context.Background(),
		create.PRRequest{Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x"})
	if err == nil || !strings.Contains(err.Error(), "source and target are both") {
		t.Fatalf("err = %v", err)
	}
	for _, r := range h.requests {
		if r.Method == "POST" {
			t.Fatal("a refused plan sent a POST")
		}
	}
}
