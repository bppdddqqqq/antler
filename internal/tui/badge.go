package tui

import (
	"fmt"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// badge is the one thing worth saying about a pull request, as text and a
// style name.
//
// ONE badge, not several: a row has one column for it, and two annotations
// competing in one column is how a row stops being readable at a glance. The
// order below is by how much the pull request wants something FROM YOU -- a
// review you owe outranks a review someone else owes, which outranks the pull
// request not being ready for one at all.
//
// me is allowed to be empty: the identity lookup is a network call and may
// fail, and when it does every badge that does not depend on it must still
// render. What must never happen is the opposite -- guessing that an
// unidentified user is a reviewer would put "review" on someone else's pull
// request.
func badge(pr forge.PullRequest, me string) (text, style string) {
	if awaitsReviewBy(pr, me) {
		return "review", "attention"
	}
	approved, needs, total := approvalSummary(pr)
	if needs > 0 {
		return "needs work", "warn"
	}
	if pr.Draft {
		return "draft", "muted"
	}
	if total == 0 {
		return "", ""
	}
	count := fmt.Sprintf("%d/%d", approved, total)
	if approved == total {
		return count, "ok"
	}
	return count, ""
}

// approvalSummary counts the reviewers who approved, the ones who asked for
// changes, and the total.
//
// It reads forge.Reviewer.Status, which is normalised to approved /
// needs-work / unapproved by each adapter. Reading a server's own vocabulary
// here would be a second answer to a question pkg/forge already
// answers -- and would silently score every GitLab reviewer as unapproved,
// since GitLab cannot express needs-work at all.
func approvalSummary(pr forge.PullRequest) (approved, needsWork, total int) {
	for _, r := range pr.Reviewers {
		total++
		switch r.Status {
		case "approved":
			approved++
		case "needs-work":
			needsWork++
		}
	}
	return approved, needsWork, total
}

// awaitsReviewBy reports whether me is a reviewer who has not reviewed yet.
//
// Matched on the reviewer's login, never on their display name: two
// colleagues can share a display name, and the login is what antler itself
// compares against. A reviewer entry carrying no login matches nothing rather
// than falling back to something looser -- a missing badge is safe, a badge on
// the wrong pull request is not.
func awaitsReviewBy(pr forge.PullRequest, me string) bool {
	if me == "" {
		return false
	}
	want := strings.ToLower(me)
	for _, r := range pr.Reviewers {
		if r.Status != "unapproved" {
			continue
		}
		if r.User.Name != "" && strings.ToLower(r.User.Name) == want {
			return true
		}
	}
	return false
}
