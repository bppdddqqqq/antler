package conformance

import (
	"strings"
	"testing"
)

// realTreeDirs is every package that builds a REST path.
//
// internal/cli is here because it builds 29 of them DIRECTLY --
// /rest/api/2/issue/{}/watchers, /rest/api/1.0/users, and every Bitbucket path
// `pr create` consults. The design said to walk the adapter packages; doing
// only that would miss 29 of 72 call sites and produce a report that passes
// while grading none of the code it names, which is the failure mode this
// repo's handover records twice.
func realTreeDirs() []string {
	return []string{
		"../../internal/cli",
		"../../internal/jira",
		"../../pkg/forge/bitbucketv1",
		"../../pkg/tracker/jirav2",
		"../../pkg/wiki/confluencev1",
		"../../pkg/forge/githubv3",
		"../../pkg/tracker/githubv3",
		// pkg/forge/gitlabv4 and pkg/tracker/gitlabv4 are
		// deliberately absent: D10 vendors no GitLab specification, because
		// its published document declares zero /discussions paths while the
		// adapter calls them four times. There is nothing to match against.
	}
}

// TestTheInventoryReconstructsEachCallShape covers the three shapes measured
// in the real tree. The helper case is the one that matters: bitbucket.Base
// returns a Sprintf'd constant, and treating it as an opaque wildcard would
// collapse about twenty Bitbucket sites to "{}/pull-requests" -- matching
// nothing, and reporting twenty correct call sites as violations.
func TestTheInventoryReconstructsEachCallShape(t *testing.T) {
	sites, err := Inventory([]string{"testdata/shapes"})
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	want := map[string]bool{
		"/rest/api/2/issue/{}/comment":                             false,
		"/rest/api/1.0/projects/{}/repos/{}/pull-requests":         false,
		"/rest/api/1.0/projects/{}/repos/{}/pull-requests/{}/diff": false,
	}
	dynamic := 0
	for _, s := range sites {
		if s.Dynamic {
			dynamic++
			continue
		}
		if _, ok := want[s.Template]; ok {
			want[s.Template] = true
		}
	}
	for tmpl, seen := range want {
		if !seen {
			t.Errorf("template %q was never reconstructed; got %v", tmpl, sites)
		}
	}
	if dynamic != 1 {
		t.Errorf("found %d dynamic sites in the fixture, want exactly 1", dynamic)
	}
}

// TestTheInventoryFailsLoudlyOnZeroTemplates is the liveness check, and it is
// the one thing here allowed to fail a build. A variable parses as an
// *ast.Ident exactly as a literal does, so a scanner can report "0 call sites"
// and look green while checking nothing.
func TestTheInventoryFailsLoudlyOnZeroTemplates(t *testing.T) {
	_, err := Inventory([]string{"testdata/empty"})
	if err == nil {
		t.Fatal("a package with no reconstructible template must be an error, not an empty slice")
	}
	if !strings.Contains(err.Error(), "stopped seeing call sites") {
		t.Errorf("the error should say the walk stopped working, not merely that it found nothing: %v", err)
	}
}

// TestTheInventoryReadsTheRealTree is the one that would notice the walk
// silently losing a package. It asserts shape, not a golden: the count moves
// whenever a command is added, and a golden here would be regenerated without
// being read.
func TestTheInventoryReadsTheRealTree(t *testing.T) {
	sites, err := Inventory(realTreeDirs())
	if err != nil {
		t.Fatalf("Inventory over the real tree: %v", err)
	}
	if len(sites) < 40 {
		t.Fatalf("only %d call sites found across %d packages; the walk is missing some",
			len(sites), len(realTreeDirs()))
	}

	// Specific templates that must be present, each chosen because losing it
	// would be silent under a count-based check alone. A first version of this
	// test asserted only a floor, and dropping `send` from the entry points --
	// which makes all ten Bitbucket writes invisible -- sailed straight
	// through it. A plant that passes means the test is weak, so here is what
	// the plant now hits.
	byTemplate := map[string]bool{}
	for _, s := range sites {
		byTemplate[s.Template] = true
	}
	for _, want := range []string{
		// Reads, through three different resolution paths: a plain literal,
		// a cross-package helper, and a helper bound to a local first.
		"/rest/api/2/issue/{}/watchers",
		"/rest/api/1.0/projects/{}/repos/{}/pull-requests",
		// Writes. These are reachable ONLY because the adapters' own `send`
		// wrapper is an entry point; without it the walk sees the one-line
		// funnel that forwards them and nothing else.
		"/rest/api/1.0/projects/{}/repos/{}/pull-requests/{}/merge",
		"/rest/api/1.0/projects/{}/repos/{}/pull-requests/{}/watch",
	} {
		if !byTemplate[want] {
			t.Errorf("template %q is absent from the inventory; the walk cannot see that call site", want)
		}
	}
	// Partial sites are pinned at the count that was measured, for the reason
	// exemptFixtures is pinned at its: a gap that can grow silently is a gap
	// that will. These two take their path prefix
	// as a FUNCTION PARAMETER, so a parse-only walk cannot see what the caller
	// passed -- fetchPRPage(ctx, base, ...) and its write-side counterpart.
	var partial []string
	for _, s := range sites {
		if s.Partial {
			partial = append(partial, s.String())
		}
	}
	// Eight, and the split is worth knowing because six of them share one
	// cause that is fixable and two do not.
	//
	// Two take their path prefix as a FUNCTION PARAMETER -- fetchPRPage(ctx,
	// base, ...) and its write-side counterpart -- which no parse-only walk
	// can resolve.
	//
	// The other six take it from a STRUCT FIELD set at construction, from
	// confluencev1.basePathFor(host) and transport's equivalent: "/rest/api" on
	// Data Center, "/wiki/rest/api" on Cloud. That is genuinely two values,
	// so there is no single template to reconstruct -- but it is the same
	// question the contract table already answers declaratively, with
	// contract.BasePath. Converging the two would make these six resolvable
	// AND remove a host-suffix heuristic that three behaviours currently hang
	// off. See the follow-up note in the handover.
	// The sixth is a page's attachment list (#225).
	if len(partial) != 8 {
		t.Errorf("%d partially-resolved sites, expected exactly 8:\n  %s",
			len(partial), strings.Join(partial, "\n  "))
	}
	// And the dynamic ones likewise: one attachment stream, whose path the
	// server hands back.
	dyn := 0
	for _, s := range sites {
		if s.Dynamic {
			dyn++
		}
	}
	if dyn != 1 {
		t.Errorf("%d fully dynamic sites, expected exactly 1", dyn)
	}
}
