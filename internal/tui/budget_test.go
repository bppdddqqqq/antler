package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// These count requests, because under a request budget a redundant one is
// not free: it is a later, wanted one delayed.

func budgetPRs() []forge.PullRequest {
	return []forge.PullRequest{
		{ID: 7, Title: "first", State: "open", Description: "the first one"},
		{ID: 8, Title: "second", State: "open", Description: "the second one"},
	}
}

// A pull-request list's response already carries everything the overview
// shows -- every adapter decodes a list item and a single pull request with
// the same function -- so resting on a row asks the server nothing.
func TestAPullRequestRowsOverviewComesFromTheListItself(t *testing.T) {
	code := &fakeCode{prs: budgetPRs(), me: "someone"}
	repo := forge.ParseRepoRef("PROJ/repo-one")
	opts := Options{Code: code, Repo: repo, selectDebounce: time.Nanosecond}
	s := newSession(t, opts, 120, 30)
	s.send(pushMsg{screen: prsScreen(s.m.cache, opts, repo, "open")})
	s.press("j", "k", "j")
	if code.prCalls != 0 {
		t.Fatalf("resting on rows the list already described cost %d requests, want 0", code.prCalls)
	}
	if got := s.m.text.Title; got != "#8" {
		t.Fatalf("detail pane shows %q, want the second row's overview", got)
	}
}

// The dashboard's code sections carry the same pull requests, so their rows
// are free too.
func TestADashboardPullRequestRowsOverviewComesFromTheSection(t *testing.T) {
	opts := dashOptions(t, mineSection)
	opts.selectDebounce = time.Nanosecond
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 120, 30)
	s.press("j")
	if code.prCalls != 0 {
		t.Fatalf("resting on a dashboard row cost %d requests, want 0", code.prCalls)
	}
}

// The branch list's annotation is the pull-request list under that list's own
// key. Visiting branches after the list is cached asks for it again no more
// than the list itself would, and the identity is asked for once a session.
func TestBranchesReuseACachedPullRequestListAndIdentity(t *testing.T) {
	code := &fakeCode{prs: budgetPRs(), me: "someone", branches: []forge.Branch{{Display: "feature/x"}}}
	repo := forge.ParseRepoRef("PROJ/repo-one")
	opts := Options{Code: code, Repo: repo, selectDebounce: time.Nanosecond}
	s := newSession(t, opts, 120, 30)
	s.send(pushMsg{screen: prsScreen(s.m.cache, opts, repo, "all-open")})
	listCalls, meCalls := code.calls, code.meCalls
	s.send(pushMsg{screen: branchesScreen(s.m.cache, opts, repo)})
	if code.calls != listCalls {
		t.Fatalf("branches re-fetched a pull-request list already cached (%d more)", code.calls-listCalls)
	}
	if code.meCalls != meCalls {
		t.Fatalf("branches asked who the viewer is again (%d more)", code.meCalls-meCalls)
	}
	if code.branchCalls != 1 {
		t.Fatalf("branches fetched %d times, want 1", code.branchCalls)
	}
}

// combinedIssues is a tracker offering the one-request detail, the way the
// Data Center adapter does.
type combinedIssues struct {
	*fakeIssues
	combinedCalls int
	// combinedErr fails the combined read alone, leaving the list's search
	// standing.
	combinedErr error
}

func (f *combinedIssues) Capabilities() tracker.Capabilities {
	return tracker.Capabilities{Features: []string{tracker.FeatureIssueWithComments}}
}

func (f *combinedIssues) IssueWithComments(_ context.Context, key string) (*tracker.Issue, []tracker.Comment, int, error) {
	f.combinedCalls++
	if f.combinedErr != nil {
		return nil, nil, 0, f.combinedErr
	}
	return f.issue, f.comments, len(f.comments), nil
}

// An issue row's detail is one request where the tracker can answer it in
// one, and it renders the comments it carried.
func TestAnIssueRowsDetailIsOneRequestWhereTheTrackerOffersIt(t *testing.T) {
	src := &combinedIssues{fakeIssues: &fakeIssues{
		issues:   []tracker.Issue{issueFor("PROJ-1", "one", "Open", "", "")},
		issue:    &tracker.Issue{Key: "PROJ-1", Summary: "one"},
		comments: []tracker.Comment{{ID: "10", Author: tracker.User{DisplayName: "Commenter"}}},
	}}
	opts := jiraOpts(src.fakeIssues)
	opts.Issues = src
	opts.selectDebounce = time.Nanosecond
	s := newSession(t, opts, 120, 30)
	s.send(pushMsg{screen: myIssuesScreen(s.m.cache, opts)})
	if src.combinedCalls != 1 || len(src.gotCtx) != 0 || src.commentCalls != 0 {
		t.Fatalf("the detail cost %d combined, %d issue and %d comment requests; want 1, 0 and 0",
			src.combinedCalls, len(src.gotCtx), src.commentCalls)
	}
	if !strings.Contains(strings.Join(s.m.text.Lines, "\n"), "Commenter") {
		t.Fatalf("the detail pane does not show the comment it was handed:\n%s", strings.Join(s.m.text.Lines, "\n"))
	}
}

// When that one request fails, the comments are not asked for on their own:
// they come with the issue or not at all, and a failure is the issue's to
// report and `r` to retry.
func TestAFailedCombinedDetailDoesNotAskForTheCommentsAlone(t *testing.T) {
	src := &combinedIssues{fakeIssues: &fakeIssues{
		issues: []tracker.Issue{issueFor("PROJ-1", "one", "Open", "", "")},
	}}
	opts := jiraOpts(src.fakeIssues)
	opts.Issues = src
	opts.selectDebounce = time.Nanosecond
	src.combinedErr = errTest
	s := newSession(t, opts, 120, 30)
	s.send(pushMsg{screen: myIssuesScreen(s.m.cache, opts)})
	if src.commentCalls != 0 || len(src.gotCtx) != 0 {
		t.Fatalf("after the combined read failed, %d comment and %d issue requests followed; want none",
			src.commentCalls, len(src.gotCtx))
	}
	if src.combinedCalls != 1 {
		t.Fatalf("combined read made %d times, want 1", src.combinedCalls)
	}
}

// Having the method is not enough: a tracker that has not declared the one
// request measured keeps its two, so that a comments failure costs the
// comments and not the description. jirav2 on Cloud is that case.
type undeclaredCombined struct{ *combinedIssues }

func (undeclaredCombined) Capabilities() tracker.Capabilities { return tracker.Capabilities{} }

func TestAnUndeclaredOneRequestDetailIsNotUsed(t *testing.T) {
	inner := &combinedIssues{fakeIssues: &fakeIssues{
		issues: []tracker.Issue{issueFor("PROJ-1", "one", "Open", "", "")},
		issue:  &tracker.Issue{Key: "PROJ-1", Summary: "one"},
	}}
	opts := jiraOpts(inner.fakeIssues)
	opts.Issues = undeclaredCombined{inner}
	opts.selectDebounce = time.Nanosecond
	s := newSession(t, opts, 120, 30)
	s.send(pushMsg{screen: myIssuesScreen(s.m.cache, opts)})
	if inner.combinedCalls != 0 || len(inner.gotCtx) != 1 || inner.commentCalls != 1 {
		t.Fatalf("an undeclared tracker cost %d combined, %d issue and %d comment requests; want 0, 1 and 1",
			inner.combinedCalls, len(inner.gotCtx), inner.commentCalls)
	}
}

// One refused identity lookup at launch must not cost the badges for the
// whole session: a cached failure is asked again on the next list.
func TestAFailedIdentityIsAskedAgainOnTheNextList(t *testing.T) {
	code := &fakeCode{prs: budgetPRs(), meErr: errTest}
	repo := forge.ParseRepoRef("PROJ/repo-one")
	opts := Options{Code: code, Repo: repo, selectDebounce: time.Nanosecond}
	s := newSession(t, opts, 120, 30)
	s.send(pushMsg{screen: prsScreen(s.m.cache, opts, repo, "open")})
	first := code.meCalls
	code.meErr, code.me = nil, "someone"
	s.send(pushMsg{screen: prsScreen(s.m.cache, opts, repo, "merged")})
	if code.meCalls != first+1 {
		t.Fatalf("after a failed lookup the next list asked %d more times, want 1", code.meCalls-first)
	}
	if me, _ := meFromCache(s.m.cache, ""); me != "someone" {
		t.Fatalf("the login is %q after the retry, want someone", me)
	}
	s.send(pushMsg{screen: prsScreen(s.m.cache, opts, repo, "declined")})
	if code.meCalls != first+1 {
		t.Fatal("a login already known was asked for again")
	}
}
