package cli

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

func defaultsWith(t *testing.T, h *writeHarness) create.PRDefaults {
	t.Helper()
	w, _, _, err := h.env.codeWriterWithGate(config.RoleCode, write.Gate{DryRun: true, Stdout: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return h.env.prCreateDefaults(context.Background(), w, forge.ParseRepoRef("PROJ/repo-one"), "feature/x")
}

func TestTheDefaultsAreWhatThePlanWouldPick(t *testing.T) {
	routes := prPlanRoutes("develop", "[]")
	h := newWriteHarness(t, routes)
	withDefaultReviewers(t, routes, h.me, "c.dev")
	routes["GET /rest/api/1.0/projects/PROJ/repos/repo-one/settings/reviewer-groups"] = serve(
		[]byte(`[{"name":"core","users":[{"name":"a"},{"name":"b"}]}]`))
	d := defaultsWith(t, h)
	if d.Target != "develop" {
		t.Fatalf("target = %q", d.Target)
	}
	if !d.ReviewersKnown || len(d.Reviewers) != 1 || d.Reviewers[0] != "c.dev" {
		t.Fatalf("reviewers = %v known=%v; the caller must not be pre-filled as their own reviewer", d.Reviewers, d.ReviewersKnown)
	}
	if !d.HasGroups || len(d.Groups) != 1 || d.Groups[0].Name != "core" {
		t.Fatalf("groups = %+v has=%v", d.Groups, d.HasGroups)
	}
	if len(d.Problems) != 0 {
		t.Fatalf("problems = %v", d.Problems)
	}
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Fatalf("reading the defaults sent a %s %s", r.Method, r.Path)
		}
	}
	if h.stdout.Len() != 0 || h.stderr.Len() != 0 {
		t.Fatalf("reading the defaults printed:\n%q\n%q", h.stdout, h.stderr)
	}
}

func TestAFailedDefaultBranchReadIsAProblemNotAFailure(t *testing.T) {
	routes := prPlanRoutes("develop", "")
	delete(routes, "GET /rest/api/1.0/projects/PROJ/repos/repo-one/branches/default")
	h := newWriteHarness(t, routes)
	d := defaultsWith(t, h)
	if d.Target != "" || len(d.Problems) == 0 || !strings.HasPrefix(d.Problems[0], "the default branch") {
		t.Fatalf("defaults = %+v", d)
	}
	// The default reviewers depend on the target, so they are unknown too,
	// and the template must leave their line out rather than write "nobody".
	if d.ReviewersKnown {
		t.Fatalf("reviewers claimed known with no target: %+v", d)
	}
}

// A default branch answered as "" with no error is still no target: it must
// read as a problem, never as a template aimed at an empty branch name.
func TestADefaultBranchTheServerLeftEmptyIsAProblem(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("", ""))
	d := defaultsWith(t, h)
	if d.Target != "" || len(d.Problems) == 0 || d.Problems[0] != "the default branch: the server named none" {
		t.Fatalf("defaults = %+v", d)
	}
	if d.ReviewersKnown {
		t.Fatalf("reviewers claimed known with no target: %+v", d)
	}
}

// The CLI's warning moved into a function that returns it; what it prints
// must not change by a byte, and the TUI's plan must carry the same text.
func TestTheTUIsPlanCarriesTheReviewerWarningAndPrintsNothing(t *testing.T) {
	h := newWriteHarness(t, prPlanRoutes("develop", ""))
	p, err := h.env.tuiPlanPRCreate(context.Background(), create.PRRequest{
		Repo: forge.ParseRepoRef("PROJ/repo-one"), Source: "feature/x",
		Reviewers: []string{"nobody.here"}, NoDefaultReviewers: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Warning, "warning: 1 reviewer login(s) the directory does not confirm") ||
		!strings.Contains(p.Warning, "nobody.here") {
		t.Fatalf("warning = %q", p.Warning)
	}
	if h.stdout.Len() != 0 || h.stderr.Len() != 0 {
		t.Fatalf("the TUI's plan printed:\n%q\n%q", h.stdout, h.stderr)
	}
	var cli strings.Builder
	h.env.Stderr = &cli
	h.env.warnReviewers(context.Background(), []string{"nobody.here"})
	if cli.String() != p.Warning {
		t.Fatalf("the CLI prints\n%q\nbut the TUI shows\n%q", cli.String(), p.Warning)
	}
}
