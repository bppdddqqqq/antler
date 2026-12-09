package tui

import (
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The Overview caches its own reads of every organisation's pull requests --
// Needs you and My work -- and each row carries its approvals ("2/3 ✓") and
// whether it still waits on the viewer. A write that changes a pull request's
// standing has to forget them, or the Overview a person returns to after an
// approve still lists the pull request as needing them, with the old count,
// until the refetch timer or `r`.
func TestAStandingWriteForgetsTheOverviewsReads(t *testing.T) {
	for _, action := range []string{"approve", "needs-work", "unapprove", "merge", "decline", "publish"} {
		m := newModel(Options{})
		m.cache.put(overviewNeedsKey(""), NotificationReport{})
		m.cache.put(overviewWorkKey(""), OverviewWork{})
		spec := approveSpec()
		spec.Action = action
		m.invalidate(spec)
		for _, k := range []cacheKey{overviewNeedsKey(""), overviewWorkKey("")} {
			if _, _, ok := m.cache.get(k); ok {
				t.Errorf("%s left %s cached", action, k.joined)
			}
		}
	}
}

// A pull request's activity lists its reviews and its comments, so a write
// that adds either makes it stale the way it makes the pull request stale.
func TestAReviewOrCommentForgetsThePullRequestsActivity(t *testing.T) {
	repo := forge.ParseRepoRef("PROJ/repo-one")
	for _, action := range []string{"approve", "needs-work", "unapprove", "merge", "decline", "comment"} {
		m := newModel(Options{})
		k := prActivityKey("", repo, "823")
		m.cache.put(k, "old activity")
		spec := approveSpec()
		spec.Action = action
		m.invalidate(spec)
		if _, _, ok := m.cache.get(k); ok {
			t.Errorf("%s left the pull request's activity cached", action)
		}
	}
}

// Scoped like every other drop: a write on one organisation's row leaves the
// other organisation's Overview reads alone.
func TestAWriteForgetsOnlyItsOwnOrganisationsOverviewReads(t *testing.T) {
	m := newModel(Options{})
	m.cache.put(overviewNeedsKey(""), NotificationReport{})
	m.cache.put(overviewNeedsKey("public"), NotificationReport{})
	spec := approveSpec()
	spec.Org = "public"
	m.invalidate(spec)
	if _, _, ok := m.cache.get(overviewNeedsKey("public")); ok {
		t.Error("public's Needs you survived an approve on public's row")
	}
	if _, _, ok := m.cache.get(overviewNeedsKey("")); !ok {
		t.Error("the acting organisation's Needs you was dropped by an approve on public's row")
	}
}

// My work lists the pull requests the viewer opened and the issues assigned to
// them, so a create or an assign changes it as an approve changes Needs you.
func TestACreateOrAssignForgetsMyWork(t *testing.T) {
	for _, action := range []string{"create", "create-issue", "assign"} {
		m := newModel(Options{})
		m.cache.put(overviewWorkKey(""), OverviewWork{})
		spec := approveSpec()
		spec.Action = action
		m.invalidate(spec)
		if _, _, ok := m.cache.get(overviewWorkKey("")); ok {
			t.Errorf("%s left My work cached", action)
		}
	}
}
