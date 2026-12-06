package conformance

import (
	"strings"
	"testing"
)

const specDir = "../../tests/fixtures/specs"

// TestAnUnmatchedPathIsReportedNotFailed is D9's revision made executable.
//
// A gate here would PASS a call to /rest/api/3/search, which answers HTTP 410
// Gone on two tenants, and FAIL a legitimate /rest/api/2 call on Cloud, which
// the document does not list at all. Neither sound nor complete, on the two
// endpoints phase 7 most depends on -- so it reports.
func TestAnUnmatchedPathIsReportedNotFailed(t *testing.T) {
	rep, err := Match([]Site{{File: "f.go", Line: 1, Template: "/rest/api/2/nonesuch"}}, specDir)
	if err != nil {
		t.Fatalf("an unmatched path must not be an error: %v", err)
	}
	if len(rep.Unmatched) != 1 {
		t.Fatalf("got %d unmatched, want 1", len(rep.Unmatched))
	}
	if rep.Unmatched[0].File != "f.go" || rep.Unmatched[0].Line != 1 {
		t.Error("the report must name file:line so somebody can go and look")
	}
}

// TestAMissingSpecIsAnError is the second liveness condition. A report
// generated against specifications that are not there grades nothing and says
// so in green, which is the failure this package exists to prevent.
func TestAMissingSpecIsAnError(t *testing.T) {
	if _, err := Match(nil, "testdata/no-such-dir"); err == nil {
		t.Fatal("a missing spec directory must be an error")
	}
}

func TestBitbucketsLatestNormalisesToThePinnedVersion(t *testing.T) {
	got := normaliseSpecTemplate("/api/latest/projects/{projectKey}/repos/{repositorySlug}")
	want := "/api/1.0/projects/{}/repos/{}"
	if got != want {
		t.Errorf("normalise gave %q, want %q", got, want)
	}
}

// TestNoAdapterCallsAFloatingLatestPath. `latest` resolves to whatever the
// server has after an upgrade, so such a call silently changes contract the
// moment the deployment moves -- precisely the failure this work exists to
// make visible. Our adapters call the pinned /rest/api/1.0/, which is right
// regardless of how the document renders itself.
func TestNoAdapterCallsAFloatingLatestPath(t *testing.T) {
	sites, err := Inventory(realTreeDirs())
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	for _, s := range sites {
		if strings.Contains(s.Template, "/latest/") {
			t.Errorf("%s calls a floating latest path", s)
		}
	}
}

// TestTheRealTreeMatchesMostlyCleanly is the report itself, asserted loosely
// on purpose. The exact unmatched count is a fact about Atlassian's
// documentation as much as about this code, and pinning it would turn every
// spec refresh into a golden update nobody reads. What IS pinned is that the
// bulk matches -- if that collapses, base-path handling has broken rather than
// the documentation having drifted.
func TestTheRealTreeMatchesMostlyCleanly(t *testing.T) {
	sites, err := Inventory(realTreeDirs())
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	rep, err := Match(sites, specDir)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	t.Log("\n" + rep.String())
	total := len(rep.Matched) + len(rep.Unmatched)
	if total == 0 {
		t.Fatal("nothing was matchable at all")
	}
	if len(rep.Matched)*2 < total {
		t.Errorf("only %d of %d matchable sites matched; base-path handling has probably broken",
			len(rep.Matched), total)
	}
}

// TestTheKnownUnmatchedSetIsExactlyWhatWasMeasured records the sites that
// do not match, each with its reason, and fails when the set CHANGES in either
// direction.
//
// It exists to stop two opposite mistakes. The first is somebody "fixing" the
// unmatched Bitbucket diff calls by editing working code to match an
// incomplete document -- that endpoint is what `antler pr diff` runs on. The
// second is a genuinely new unmatched path arriving unnoticed among four that
// are expected, which is how a report becomes wallpaper.
//
// Each entry is evidence about a VENDOR's documentation, not about this code:
//
//   - /api/v4/user is GitLab's, and D10 vendors no GitLab specification,
//     because its published document declares zero /discussions paths while
//     the adapter calls them four times. Nothing to match against.
//   - /me/api/json is Jenkins's, which publishes no specification to vendor,
//     so there is nothing to match against, for the same reason as GitLab's.
//   - the three pull-requests/{}/diff sites are Bitbucket's under-inclusive
//     half. The document carries /pull-requests/{id}/diff/{path} and
//     /pull-requests/{id}.diff but not the bare /pull-requests/{id}/diff we
//     call. That is a third independent documentation defect, after Atlassian
//     listing a /search that answers 410 and omitting the /rest/api/2 Cloud
//     serves -- and it is why D9 reports rather than gates.
//   - /rest/api/2/project/search is that omission met again: the project
//     list `antler setup` offers on Jira Cloud. The vendored Cloud document
//     is v3 only and carries /rest/api/3/project/search; Cloud serves the v2
//     path the jirav2 adapter speaks (pkg/client's jira-cloud row), and Data
//     Center has no /project/search at all, so neither document lists it.
//
// The agile API's quickfilter path was here until it was measured
// (2026-11-12): jira-dc-11.json lists no /rest/agile/1.0/board/{}/quickfilter,
// and the live Data Center server answered it 404, so this time the document
// was right and the request went -- the board reader now refuses quick filters
// by name instead (tracker.ErrNoQuickFilters).
func TestTheKnownUnmatchedSetIsExactlyWhatWasMeasured(t *testing.T) {
	sites, err := Inventory(realTreeDirs())
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	rep, err := Match(sites, specDir)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	want := map[string]int{
		"/api/v4/user": 1,
		"/me/api/json": 1,
		"/rest/api/1.0/projects/{}/repos/{}/pull-requests/{}/diff": 3,
		"/rest/api/2/project/search":                               1,
	}
	got := map[string]int{}
	for _, s := range rep.Unmatched {
		got[s.Template]++
	}
	for tmpl, n := range want {
		if got[tmpl] != n {
			t.Errorf("template %q: %d unmatched sites, expected %d", tmpl, got[tmpl], n)
		}
		delete(got, tmpl)
	}
	for tmpl, n := range got {
		t.Errorf("NEW unmatched template %q (%d sites). Either a path was built wrong, "+
			"or a vendor's document is missing another endpoint -- decide which before adding it here.",
			tmpl, n)
	}
}

// TestTheInventoryActuallyBites plants each defect the report claims to catch
// and requires it to be caught.
//
// TestTheBoundaryScannerActuallyBites and TestTheFrameCheckActuallyBites exist
// for the same reason: an assertion nobody has watched fail might be checking
// nothing. This repo's handover records two plants that were no-ops and a
// third that did not compile, so the plants here are chosen to be ones the
// vendored corpus actually exercises -- each uses a path template that really
// is, or really is not, in a spec that really is vendored.
func TestTheInventoryActuallyBites(t *testing.T) {
	for _, c := range []struct {
		name, template string
		wantUnmatched  bool
	}{
		// A real Jira DC path, present in jira-dc-11.json. If this reports
		// unmatched, base-path stripping has broken and every other case
		// below is meaningless.
		{"a path that exists", "/rest/api/2/issue/{}/comment", false},
		// One character wrong. This is the drift the report exists to catch.
		{"a typo in a segment", "/rest/api/2/isue/{}/comment", true},
		// Right endpoint, wrong API version: /rest/api/1.0 is Bitbucket's.
		{"the wrong base", "/rest/api/1.0/issue/{}/comment", true},
		// A floating latest, which no adapter may call.
		{"a floating latest", "/rest/api/latest/issue/{}/comment", true},
		// A segment lost from the end.
		{"a lost segment", "/rest/api/2/issue/{}/comme", true},
		// A real Bitbucket write, reachable only because the adapters' own
		// send wrapper is an entry point.
		{"a real bitbucket write", "/rest/api/1.0/projects/{}/repos/{}/pull-requests/{}/merge", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep, err := Match([]Site{{File: "plant.go", Line: 1, Template: c.template}}, specDir)
			if err != nil {
				t.Fatalf("Match: %v", err)
			}
			got := len(rep.Unmatched) == 1
			if got != c.wantUnmatched {
				t.Errorf("template %q: unmatched = %v, want %v -- the plant graded nothing",
					c.template, got, c.wantUnmatched)
			}
		})
	}
}

// TestTheLivenessChecksAreTheOnlyThingsThatFail states the contract of this
// package in one assertion: a mismatch never fails a build, and a broken
// CHECK always does.
func TestTheLivenessChecksAreTheOnlyThingsThatFail(t *testing.T) {
	// A wholly bogus path: reported, not an error.
	if _, err := Match([]Site{{Template: "/nowhere/at/all"}}, specDir); err != nil {
		t.Errorf("an unmatched path must never be an error: %v", err)
	}
	// Specs absent: an error, because the report would otherwise grade
	// nothing and say so in green.
	if _, err := Match(nil, "testdata/no-such-dir"); err == nil {
		t.Error("a missing spec directory must be an error")
	}
	// A package the walk can no longer read: an error, for the same reason.
	if _, err := Inventory([]string{"testdata/empty"}); err == nil {
		t.Error("a package yielding no template must be an error")
	}
}
