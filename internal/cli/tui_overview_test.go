package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/ci/jenkinsv2"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/forge/bitbucketv1"
	"github.com/bppdddqqqq/antler/pkg/forge/githubv3"
	"github.com/bppdddqqqq/antler/pkg/forge/gitlabv4"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// needsReplay points ANTLER_HTTP_REPLAY at a copy of the notif-wait
// recording that also answers at notifDefaultLimit, which is what the
// Overview's seam asks for -- the recording was made at -n 5. Each answer is
// the -n 5 one: the fixture holds fewer rows than either limit, so a server
// asked for 30 gives the same list. The search's key is a digest of its body,
// so its new name is spelled out; a request that changed shape fails naming
// the key it wanted, which is the replay seam's own contract.
func needsReplay(t *testing.T) string {
	t.Helper()
	src := filepath.Join("..", "..", "tests", "fixtures", "replay", "notif-wait")
	dir := t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		raw, err := os.ReadFile(filepath.Join(src, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		names := []string{ent.Name()}
		switch {
		case strings.Contains(ent.Name(), "limit=5&"):
			names = append(names, strings.Replace(ent.Name(), "limit=5&", "limit=30&", 1))
		case strings.HasPrefix(ent.Name(), "POST_rest_api_2_search_"):
			names = append(names, "POST_rest_api_2_search_b3192fd069ca741ac.json")
		}
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(dir, n), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("ANTLER_HTTP_REPLAY", dir)
	return dir
}

// needsRow is a scan row as notifCollect would have built it, with only the
// fields notifNeeds reads set.
func needsRow(key, kind, ball string, updated, newestNotMine int64, author string) *notifRow {
	r := &notifRow{key: key, kind: kind, label: key, title: "t " + key, ball: ball,
		updated: updated, newestNotMine: newestNotMine, me: "me",
		doc: newOrdered().set("detail", "d")}
	if kind == "pr" {
		r.pr = &forge.PullRequest{ID: 1, Author: forge.User{Name: author}}
		r.repo = forge.ParseRepoRef("PROJ/app")
	}
	return r
}

// needsScan is one of everything notifNeeds tells apart, each keyed by what
// it should be classified as.
func needsScan() *notifScan {
	review := needsRow("c:PROJ/app#1", "pr", "me", 100, 300, "them")
	reply := needsRow("c:PROJ/app#2", "pr", "them", 50, 200, "me")
	mineQuiet := needsRow("c:PROJ/app#3", "pr", "them", 50, 0, "me")
	assigned := needsRow("i:PROJ-1", "jira", "", 400, 0, "")
	marked := needsRow("i:PROJ-2", "jira", "", 400, 0, "")
	watched := needsRow("i:PROJ-3", "jira", "", 400, 0, "")
	watched.watchedOnly = true
	foreign := needsRow("i:BETA-1", "jira", "", 400, 0, "")
	foreign.org = orgEnv("beta")
	foreignReview := needsRow("g:public/antler#1", "pr", "me", 400, 0, "them")
	foreignReview.org = orgEnv("public")
	order := []*notifRow{review, reply, mineQuiet, assigned, marked, watched, foreign, foreignReview}
	seen := map[string]int64{reply.key: 100, mineQuiet.key: 100, marked.key: 1}
	return &notifScan{order: order, seen: seen}
}

func TestNeedsYouIsReviewsRepliesAndNewlyAssignedIssues(t *testing.T) {
	scan := needsScan()
	want := map[string][2]any{
		"c:PROJ/app#1":      {"review", int64(300)},
		"c:PROJ/app#2":      {"reply", int64(200)},
		"c:PROJ/app#3":      {"", int64(0)},
		"i:PROJ-1":          {"assigned", int64(400)},
		"i:PROJ-2":          {"", int64(0)},
		"i:PROJ-3":          {"", int64(0)},
		"i:BETA-1":          {"", int64(0)},
		"g:public/antler#1": {"", int64(0)},
	}
	for _, r := range scan.order {
		needs, since := notifNeeds(r, scan.seen)
		w := want[r.key]
		if needs != w[0] || (needs != "" && since != w[1]) {
			t.Errorf("%s: notifNeeds = %q since %d, want %q since %d", r.key, needs, since, w[0], w[1])
		}
	}
	// When updated is the later clock, a review's since is updated.
	r := needsRow("c:PROJ/app#9", "pr", "me", 500, 300, "them")
	if _, since := notifNeeds(r, nil); since != 500 {
		t.Errorf("review since = %d, want updated (500) when it is the later", since)
	}

	rep := needsYouReport(scan, true)
	var got []string
	for _, n := range rep.Rows {
		got = append(got, n.Needs+" "+n.Label)
	}
	if strings.Join(got, "|") != "review c:PROJ/app#1|reply c:PROJ/app#2|assigned i:PROJ-1" {
		t.Fatalf("rows = %q", got)
	}
	for _, n := range rep.Rows {
		// The report is built through the organisation's own Env, so its own
		// rows keep Org "": internal/tui labels, routes and freshens them by
		// the key the report was loaded under. Stamping a name here would
		// route a bound organisation's own row through forOrg(name) from the
		// root's options, which is not where its report came from.
		if n.Org != "" {
			t.Errorf("%s carries Org %q; an organisation's own row keeps Org empty", n.Label, n.Org)
		}
		if n.Since.IsZero() || len(n.Why) != 1 {
			t.Errorf("%s: since %v why %q", n.Label, n.Since, n.Why)
		}
	}
	if rep.Rows[0].Reason != "YOU" || rep.Rows[0].PR == nil {
		t.Errorf("a review row: reason %q PR %v, want YOU and its pull request", rep.Rows[0].Reason, rep.Rows[0].PR)
	}
	if !rep.Rows[1].Since.Equal(time.UnixMilli(200)) {
		t.Errorf("reply since = %v", rep.Rows[1].Since)
	}
	if rep.Rows[2].PR != nil {
		t.Errorf("an assigned row named a pull request: %+v", rep.Rows[2])
	}
}

func TestNeedsYouIsOrderedByKindThenNewestFirst(t *testing.T) {
	// Built in the reverse of the wanted order, so a stable pass-through fails.
	a1 := needsRow("i:PROJ-1", "jira", "", 100, 0, "")
	a2 := needsRow("i:PROJ-2", "jira", "", 900, 0, "")
	p1 := needsRow("c:PROJ/app#1", "pr", "them", 10, 50, "me")
	p2 := needsRow("c:PROJ/app#2", "pr", "them", 10, 70, "me")
	v1 := needsRow("c:PROJ/app#3", "pr", "me", 5, 0, "them")
	v2 := needsRow("c:PROJ/app#4", "pr", "me", 6, 0, "them")
	scan := &notifScan{order: []*notifRow{a1, a2, p1, p2, v1, v2},
		seen: map[string]int64{p1.key: 1, p2.key: 1, v1.key: 1, v2.key: 1}}
	var got []string
	for _, n := range needsYouReport(scan, true).Rows {
		got = append(got, n.Label)
	}
	want := "c:PROJ/app#4|c:PROJ/app#3|c:PROJ/app#2|c:PROJ/app#1|i:PROJ-2|i:PROJ-1"
	if strings.Join(got, "|") != want {
		t.Fatalf("order = %q, want %q", strings.Join(got, "|"), want)
	}
}

func TestWithoutAFeedNeedsYouSaysSoAndHasNoReplies(t *testing.T) {
	if rep := needsYouReport(needsScan(), false); !rep.NoFeed {
		t.Error("a report built without a feed did not say so")
	}
	if rep := needsYouReport(needsScan(), true); rep.NoFeed {
		t.Error("a report built with a feed said it had none")
	}
	env, _, _ := notifSectionEnv(t, inboxBlock, notifSectionState)
	needsReplay(t)
	issues := tuiStubIssues{}
	for name, tc := range map[string]struct {
		code   forge.Code
		noFeed bool
	}{
		"no feed": {tuiStubCode{}, true},
		"a feed":  {activityStubCode{}, false},
	} {
		seam := env.tuiOverviewNeeds(tc.code, issues)
		if seam == nil {
			t.Fatalf("%s: no seam for an organisation with both adapters", name)
		}
		rep, err := seam(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if rep.NoFeed != tc.noFeed {
			t.Errorf("%s: NoFeed = %v, want %v", name, rep.NoFeed, tc.noFeed)
		}
		if len(rep.Notes) == 0 || !strings.Contains(rep.Notes[0], "GONE-1") {
			t.Errorf("%s: notes %q; the unreadable watched issue should be one", name, rep.Notes)
		}
	}
	if !hasActivityFeed(activityStubCode{}) || hasActivityFeed(tuiStubCode{}) {
		t.Error("hasActivityFeed does not answer the ActivityReader question")
	}
}

// Review Focus 4: a ledger with no marks makes every issue "assigned", and
// the report has to say why rather than read as a busy day.
func TestNoSeenMarksIsSaid(t *testing.T) {
	scan := needsScan()
	scan.seen = map[string]int64{}
	if !needsYouReport(scan, true).NoMarks {
		t.Error("an empty ledger was not reported as one")
	}
	if needsYouReport(needsScan(), true).NoMarks {
		t.Error("a ledger holding marks was reported as holding none")
	}
}

// The Overview reads the seen marks and must never move one: asserted on the
// state file's bytes, with a terminal on both ends, after three loads -- the
// notifications section's own test, for the same rail.
func TestTheOverviewsNeedsReadLeavesTheStateFileAlone(t *testing.T) {
	env, statePath, opts := notifSectionEnv(t, "", notifSectionState)
	needsReplay(t)
	if err := runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatal(err)
	}
	if opts.OverviewNeeds == nil {
		t.Fatal("the program was handed no Needs-you reader")
	}
	for i := 0; i < 3; i++ {
		rep, err := opts.OverviewNeeds(context.Background())
		if err != nil {
			t.Fatalf("load %d: %v", i+1, err)
		}
		needs := map[string]int{}
		for _, n := range rep.Rows {
			needs[n.Needs]++
		}
		// Something has to be classified, or an unchanged file proves nothing.
		if needs["review"] == 0 || needs["assigned"] == 0 {
			t.Fatalf("load %d classified %v", i+1, needs)
		}
		after, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != notifSectionState {
			t.Fatalf("load %d of Needs you changed the state file:\n before %s\n after  %s", i+1, notifSectionState, after)
		}
	}
	if s := env.Stderr.(interface{ String() string }).String(); s != "" {
		t.Errorf("a Needs-you load wrote to stderr: %q", s)
	}
}

func TestAnOrganisationWithoutCodeOrIssuesHasNoNeedsSeam(t *testing.T) {
	e := &Env{}
	var issues tracker.Issues = tuiStubIssues{}
	if e.tuiOverviewNeeds(nil, issues) != nil {
		t.Error("an organisation with no code host has a Needs-you seam")
	}
	if e.tuiOverviewNeeds(activityStubCode{}, nil) != nil {
		t.Error("an organisation with no tracker has a Needs-you seam")
	}
	if e.tuiOverviewNeeds(activityStubCode{}, issues) == nil {
		t.Error("an organisation with a code host and a tracker has no Needs-you seam")
	}
}

// feedCode is a code host whose activity feed answers from a table, or
// fails, and counts what it was asked.
type feedCode struct {
	tuiStubCode
	acts  map[string][]forge.Activity
	fail  bool
	asked []string
}

func (f *feedCode) Activities(_ context.Context, repo forge.RepoRef, id string, _ int) ([]forge.Activity, error) {
	f.asked = append(f.asked, repo.String()+"#"+id)
	if f.fail {
		return nil, errors.New("refused by the test")
	}
	return f.acts[repo.String()+"#"+id], nil
}

// skippedScan is my own pull request, marked at 100, whose own stamp a push
// moved to 200 -- the row notifBaselines does not ask about -- beside a
// newly assigned issue that must survive whatever the fetch does.
func skippedScan() *notifScan {
	mine := needsRow("c:PROJ/app#2", "pr", "them", 200, 0, "me")
	issue := needsRow("i:PROJ-1", "jira", "", 400, 0, "")
	return &notifScan{order: []*notifRow{mine, issue}, seen: map[string]int64{mine.key: 100}}
}

func at(ms int64) time.Time { return time.UnixMilli(ms) }

// The ruling on Task 4's review: a reviewer's comment after my own push is a
// reply, though notifBaselines skipped the row its push moved past the mark.
func TestAReplyAfterMyOwnPushStillNeedsMe(t *testing.T) {
	code := &feedCode{acts: map[string][]forge.Activity{"PROJ/app#2": {
		{When: at(200), Actor: forge.User{Name: "me"}, Kind: "rescoped"},
		{When: at(150), Actor: forge.User{Name: "them"}, Kind: "comment"},
	}}}
	scan := skippedScan()
	needsMissedReplies(context.Background(), code, scan)
	rep := needsYouReport(scan, true)
	if len(rep.Rows) != 2 || rep.Rows[0].Needs != "reply" || !rep.Rows[0].Since.Equal(at(150)) {
		t.Fatalf("rows %+v: want the reply (since 150) then the issue", rep.Rows)
	}
	if len(code.asked) != 1 {
		t.Errorf("the feed was asked %q, want once, for the skipped pull request", code.asked)
	}
}

func TestMyOwnPushIsNotAReply(t *testing.T) {
	code := &feedCode{acts: map[string][]forge.Activity{"PROJ/app#2": {
		{When: at(200), Actor: forge.User{Name: "me"}, Kind: "rescoped"},
		{When: at(50), Actor: forge.User{Name: "them"}, Kind: "comment"},
	}}}
	scan := skippedScan()
	needsMissedReplies(context.Background(), code, scan)
	for _, n := range needsYouReport(scan, true).Rows {
		if n.Needs == "reply" {
			t.Fatalf("my own push made a reply: %+v", n)
		}
	}
}

func TestAFeedThatFailsCostsTheReplyAndNothingElse(t *testing.T) {
	code := &feedCode{fail: true}
	scan := skippedScan()
	needsMissedReplies(context.Background(), code, scan)
	rep := needsYouReport(scan, true)
	if len(code.asked) != 1 {
		t.Fatalf("the feed was asked %q", code.asked)
	}
	if len(rep.Rows) != 1 || rep.Rows[0].Needs != "assigned" {
		t.Fatalf("rows %+v: want the assigned issue alone", rep.Rows)
	}
}

// Only the rows notifBaselines skipped are asked about: not an unmarked pull
// request, not one already fetched, not one somebody else wrote, not another
// organisation's, not one whose stamp is still under its mark -- and not on a
// host with no feed at all.
func TestOnlyTheRowsTheBaselineSkippedAreAskedAbout(t *testing.T) {
	unmarked := needsRow("c:PROJ/app#3", "pr", "them", 200, 0, "me")
	fetched := needsRow("c:PROJ/app#4", "pr", "them", 200, 0, "me")
	fetched.acts = []forge.Activity{}
	theirs := needsRow("c:PROJ/app#5", "pr", "them", 200, 0, "someone")
	foreign := needsRow("c:PROJ/app#6", "pr", "them", 200, 0, "me")
	foreign.org = orgEnv("beta")
	under := needsRow("c:PROJ/app#7", "pr", "them", 50, 0, "me")
	scan := &notifScan{order: []*notifRow{unmarked, fetched, theirs, foreign, under},
		seen: map[string]int64{fetched.key: 100, theirs.key: 100, foreign.key: 100, under.key: 100}}
	code := &feedCode{}
	needsMissedReplies(context.Background(), code, scan)
	if len(code.asked) != 0 {
		t.Errorf("asked about %q", code.asked)
	}
	needsMissedReplies(context.Background(), tuiStubCode{}, skippedScan())
}

// notifCollect flags a row it added from the watch list alone, and only
// that row: an entity both watched and in scope keeps watchedOnly false, or
// a watched pull request I review would drop out of Needs you.
func TestOnlyARowTheWatchListAloneAddedIsWatchedOnly(t *testing.T) {
	ledger := `{"version":2,"seen":{},"watch":["example-issues:PROJ-455","example-issues:WATCH-9"],"ping":{}}`
	env, _, _ := notifSectionEnv(t, inboxBlock, ledger)
	dir := needsReplay(t)
	issue := `{"status":200,"body":{"key":"WATCH-9","fields":{"summary":"watched","status":{"name":"Open"},` +
		`"updated":"2026-11-01T10:00:00.000+0000"}}}`
	if err := os.WriteFile(filepath.Join(dir, "GET_rest_api_2_issue_WATCH-9_fields=summary%2Cstatus%2Cupdated.json"),
		[]byte(issue), 0o600); err != nil {
		t.Fatal(err)
	}
	scan, warnings, err := env.tuiNotifScan(context.Background(), notifDefaultLimit)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range scan.order {
		got[r.key] = r.watchedOnly
	}
	only, ok := got["example-issues:WATCH-9"]
	if !ok {
		t.Fatalf("the watched issue was not read (%q); rows %v", warnings, got)
	}
	if !only {
		t.Error("a row the watch list alone added is not watchedOnly")
	}
	if inScope, ok := got["example-issues:PROJ-455"]; !ok || inScope {
		t.Errorf("PROJ-455, watched and assigned: present %v watchedOnly %v; want present and false", ok, inScope)
	}
	for _, n := range needsYouReport(scan, true).Rows {
		if n.Label == "WATCH-9" {
			t.Error("a watched-only issue reached Needs you")
		}
	}
}

// The seam itself asks: my pull request #932, marked long before its own
// stamp, is answered on the recorded feed and becomes a reply -- and the
// state file is still untouched.
func TestTheNeedsSeamAsksAboutAPullRequestMyPushMovedPastItsMark(t *testing.T) {
	ledger := strings.Replace(notifSectionState, `"example-code:OTHER/repo-one#932":9999999999999`,
		`"example-code:OTHER/repo-one#932":1`, 1)
	env, statePath, _ := notifSectionEnv(t, inboxBlock, ledger)
	needsReplay(t)
	// The real recorded adapter, as tuiOrgOptions hands it over: the seam
	// asks the adapter it was given, so a stub here would answer nothing.
	code, _, err := env.code(config.RoleCode)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := env.tuiOverviewNeeds(code, tuiStubIssues{})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range rep.Rows {
		got = append(got, n.Needs+" "+n.Label)
	}
	if !slices.Contains(got, "reply PR #932") {
		t.Fatalf("rows %q: want PR #932 as a reply", got)
	}
	if after, _ := os.ReadFile(statePath); string(after) != ledger {
		t.Fatalf("the state file changed:\n%s", after)
	}
}

// ---------- the Work seam: My PRs, My issues, CI ----------

// workPR is one listed pull request as statusPRList hands it over.
func workPR(repo string, id int64, author, head string, reviewers ...forge.Reviewer) listedPR {
	return listedPR{Repo: forge.ParseRepoRef("PROJ/" + repo), PR: forge.PullRequest{
		ID: id, Title: fmt.Sprintf("PR %d", id), Author: forge.User{Name: author},
		Source: forge.Ref{Display: fmt.Sprintf("feature/%d", id), Commit: head}, Reviewers: reviewers,
	}}
}

func workBuild(job ci.JobPath, n int, commit, result string, running bool, startedMin int) ci.Build {
	return ci.Build{Job: job, Number: n, Commit: commit, Result: result, Running: running,
		Started: time.UnixMilli(1_760_000_000_000 + int64(startedMin)*60000)}
}

var (
	workPRProject     = ci.JobPath{"team-folder", "repo-one.pullrequests"}
	workBranchProject = ci.JobPath{"team-folder", "repo-one.commit.check"}
)

func workPRJob(id int) ci.JobPath {
	return append(append(ci.JobPath(nil), workPRProject...), fmt.Sprintf("PR-%d", id))
}

// workJoined is repo-one's jenkins.repos entry on an adapter with no client,
// so the rules overviewWorkFrom is handed are the adapter's own, not a copy
// of them written here.
var workJoined = jenkinsv2.NewJoined(nil, map[string]jenkinsv2.Repo{"repo-one": {
	Branches: strings.Join(workBranchProject, "/"), PullRequests: strings.Join(workPRProject, "/"),
}})

// workPROf and workBranchOf are overviewWorkFrom's prOf and branchOf for
// repo-one, as tuiOverviewWork builds them from rb.
func workPROf(rb ci.RepoBuilds) map[string]func(int64, ci.Build) bool {
	return map[string]func(int64, ci.Build) bool{
		"repo-one": func(id int64, b ci.Build) bool { return rb.IsPRBuild("PROJ/repo-one", id, b) },
	}
}

func workBranchOf(rb ci.RepoBuilds) map[string]func(string, ci.Build) bool {
	return map[string]func(string, ci.Build) bool{
		"repo-one": func(branch string, b ci.Build) bool { return rb.IsBranchBuild("PROJ/repo-one", branch, b) },
	}
}

// jobless is a server that keeps a pull request's and a branch's builds in
// no single job -- GitHub Actions, where each workflow is its own -- and so
// names the pull request and the branch on the build instead. Only the
// configuration half is answered; overviewWorkFrom reads nothing.
type jobless struct{ ci.RepoBuilds }

func (jobless) PRJob(string, int64) ci.JobPath      { return nil }
func (jobless) BranchJob(string, string) ci.JobPath { return nil }
func (jobless) IsPRBuild(_ string, id int64, b ci.Build) bool {
	return b.PR == strconv.FormatInt(id, 10)
}
func (jobless) IsBranchBuild(_, branch string, b ci.Build) bool { return b.Branch == branch }

func TestMyPRsAreMineWithApprovalsAndAJudgedCIState(t *testing.T) {
	approved := forge.Reviewer{User: forge.User{Name: "a"}, Approved: true, Status: "approved"}
	pending := forge.Reviewer{User: forge.User{Name: "b"}, Status: "unapproved"}
	needsWork := forge.Reviewer{User: forge.User{Name: "c"}, Status: "needs-work"}
	listed := []listedPR{
		workPR("repo-one", 1, "me", "abc", approved, pending),
		workPR("repo-one", 2, "someone", "abc"),
		workPR("repo-one", 4, "me", "zzz", needsWork),
		workPR("repo-unmapped", 5, "me", "abc", approved),
	}
	prBuilds := map[string][]ci.Build{"repo-one": {
		// Older first on the wire: the judging must not take the first one.
		workBuild(workPRJob(1), 2, "def", "success", false, 1),
		workBuild(workPRJob(1), 3, "abc", "failure", false, 2),
		// Another PR's build of the same commit is not #1's.
		workBuild(workPRJob(2), 9, "abc", "success", false, 3),
		workBuild(workPRJob(4), 1, "yyy", "success", false, 1),
	}}
	got := overviewWorkFrom("me", "PR", listed, nil, prBuilds, nil, nil,
		workPROf(workJoined), nil)
	var ids []int64
	for _, p := range got.PRs {
		ids = append(ids, p.PR.ID)
	}
	if !slices.Equal(ids, []int64{1, 4, 5}) {
		t.Fatalf("My PRs %v, want mine in listing order [1 4 5]", ids)
	}
	want := []struct {
		approvals string
		needsWork bool
		ci        string
	}{
		{"1/2 ✓", false, "failed"},
		// No build of #4's head: a verdict on an older commit is not one on
		// this one, so the column says nothing (Review Focus 5).
		{"0/1 ✓", true, ""},
		// An unmapped repository has no PR project to judge in.
		{"1/1 ✓", false, ""},
	}
	for i, w := range want {
		p := got.PRs[i]
		if p.Approvals != w.approvals || p.NeedsWork != w.needsWork || p.CI != w.ci {
			t.Errorf("PR #%d: approvals %q needsWork %v CI %q, want %q %v %q",
				p.PR.ID, p.Approvals, p.NeedsWork, p.CI, w.approvals, w.needsWork, w.ci)
		}
		if p.Repo.String() != listed[[]int{0, 2, 3}[i]].Repo.String() {
			t.Errorf("PR #%d carries repo %s", p.PR.ID, p.Repo)
		}
	}
	if text, nw := overviewApprovals(nil); text != "" || nw {
		t.Errorf("no reviewers: %q %v, want \"\" false", text, nw)
	}
}

func TestOverviewCIWordJudgesOnlyAVerdictOnTheHead(t *testing.T) {
	for _, c := range []struct {
		b    *prBuild
		want string
	}{
		{nil, ""},
		{&prBuild{State: "running"}, "running"},
		{&prBuild{State: "current", Result: "success"}, "passed"},
		{&prBuild{State: "current", Result: "failure"}, "failed"},
		{&prBuild{State: "current", Result: "unstable"}, "failed"},
		{&prBuild{State: "current", Result: "aborted"}, "aborted"},
		{&prBuild{State: "current"}, "no result"},
		{&prBuild{State: "stale", Last: &prBuildLast{Result: "success"}}, ""},
		{&prBuild{State: "gone"}, ""},
	} {
		if got := overviewCIWord(c.b); got != c.want {
			t.Errorf("overviewCIWord(%+v) = %q, want %q", c.b, got, c.want)
		}
	}
}

func TestTheCIWidgetIsMyFailingAndRunningPRBuildsThenEachMainBranch(t *testing.T) {
	listed := []listedPR{
		workPR("repo-one", 1, "me", "aaa"),
		workPR("repo-one", 2, "me", "bbb"),
		workPR("repo-one", 3, "me", "ccc"),
		// Not mine: its failing build is somebody else's to look at.
		workPR("repo-one", 6, "someone", "fff"),
	}
	prBuilds := map[string][]ci.Build{"repo-one": {
		workBuild(workPRJob(1), 4, "aaa", "", true, 5),
		workBuild(workPRJob(2), 7, "bbb", "failure", false, 4),
		workBuild(workPRJob(3), 2, "ccc", "success", false, 3),
		workBuild(workPRJob(6), 1, "fff", "failure", false, 3),
	}}
	branch := func(name string, n, min int) ci.Build {
		return workBuild(append(append(ci.JobPath(nil), workBranchProject...), name), n, "m", "success", false, min)
	}
	branchBuilds := map[string][]ci.Build{"repo-one": {
		branch("main", 9, 1), branch("main", 10, 2), branch("feature%2Fx", 11, 3),
	}}
	got := overviewWorkFrom("me", "PR", listed, nil, prBuilds, branchBuilds,
		map[string]string{"repo-one": "main"}, workPROf(workJoined), workBranchOf(workJoined))
	var rows []string
	for _, b := range got.Builds {
		rows = append(rows, fmt.Sprintf("%s #%d", b.Subject, b.Build.Number))
		status, _, commit, job := ciBuildCells(b.Build)
		if b.Status != status || b.Commit != commit || b.Job != job {
			t.Errorf("%s cells %q/%q/%q, want ciBuildCells' %q/%q/%q", b.Subject, b.Status, b.Commit, b.Job, status, commit, job)
		}
		if b.Org != "" {
			t.Errorf("%s carries Org %q; a bound organisation's own row keeps \"\"", b.Subject, b.Org)
		}
	}
	if want := []string{"PR #2 #7", "PR #1 #4", "main #10"}; !slices.Equal(rows, want) {
		t.Errorf("CI widget %v, want %v", rows, want)
	}
}

func TestMyIssuesAreInWorkflowOrder(t *testing.T) {
	is := []tracker.Issue{
		{Key: "P-1", Status: "Done", StatusCategory: "done"},
		{Key: "P-2", Status: "In Progress", StatusCategory: "indeterminate"},
		{Key: "P-3", Status: "To Do", StatusCategory: "new"},
		{Key: "P-4", Status: "Blocked", StatusCategory: "indeterminate"},
		{Key: "P-5", Status: "Odd", StatusCategory: ""},
		{Key: "P-6", Status: "In Progress", StatusCategory: "indeterminate"},
	}
	overviewIssueOrder(is)
	var keys []string
	for _, i := range is {
		keys = append(keys, i.Key)
	}
	if want := []string{"P-3", "P-4", "P-2", "P-6", "P-5", "P-1"}; !slices.Equal(keys, want) {
		t.Errorf("order %v, want %v", keys, want)
	}
}

// workCode is a code host that answers Me, lists one pull request of mine
// in every repository, and counts the default-branch reads.
type workCode struct {
	tuiStubCode
	mu       sync.Mutex
	branches map[string]int
	listed   int
}

func (c *workCode) Me(context.Context) (forge.User, error) { return forge.User{Name: "me"}, nil }

func (c *workCode) PRs(_ context.Context, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, error) {
	c.mu.Lock()
	c.listed++
	c.mu.Unlock()
	if f.State != "draft+open" {
		return nil, fmt.Errorf("state %q, want antler status's draft+open", f.State)
	}
	return []forge.PullRequest{{ID: 1, Author: forge.User{Name: "me"}, Source: forge.Ref{Commit: "abc"}}}, nil
}

func (c *workCode) DefaultBranch(_ context.Context, repo forge.RepoRef) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.branches == nil {
		c.branches = map[string]int{}
	}
	c.branches[repo.String()]++
	return "main", nil
}

func (c *workCode) defaultBranchReads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, v := range c.branches {
		n += v
	}
	return n
}

func emptyProjectsRig(t *testing.T) *ciRig {
	t.Helper()
	return newCIRigRepos(t, `["team-folder"]`, `["repo-one","repo-two"]`, func(p string) (int, string) {
		for _, project := range ciSeamProjects {
			if p == project+"/api/json" {
				return 200, `{"jobs":[]}`
			}
		}
		return 404, "Not Found"
	})
}

func TestTheWorkSeamReadsEachProjectOnceAndTheDefaultBranchOncePerRun(t *testing.T) {
	r := emptyProjectsRig(t)
	src, note := r.env.openTUICI()
	if src == nil || note != "" {
		t.Fatalf("openTUICI: %v %q", src, note)
	}
	code := &workCode{}
	seam := r.env.tuiOverviewWork(code, nil, src)
	if seam == nil {
		t.Fatal("no Work seam for an organisation with a code host")
	}
	for load, want := range []struct{ requests, branches int }{{4, 2}, {8, 2}} {
		w, err := seam(context.Background())
		if err != nil {
			t.Fatalf("load %d: %v", load+1, err)
		}
		if w.BuildsErr != "" || w.PRsErr != "" || w.IssuesErr != "" {
			t.Errorf("load %d errors: %+v", load+1, w)
		}
		asked := r.asked("one")
		if len(asked) != want.requests {
			t.Errorf("after load %d: %d Jenkins requests %v, want %d -- one ChildBuilds a project", load+1, len(asked), asked, want.requests)
		}
		if got := code.defaultBranchReads(); got != want.branches {
			t.Errorf("after load %d: %d default-branch reads, want %d -- once a repository a run", load+1, got, want.branches)
		}
	}
	for _, project := range ciSeamProjects {
		if n := r.askedMatching("one", "GET "+project+"/api/json"); n != 2 {
			t.Errorf("%s asked %d times in two loads, want 2", project, n)
		}
	}
	for _, u := range ciUnescaped(r, "one") {
		if !strings.Contains(u, fmt.Sprintf("{0,%d}", prBuildsScanned)) {
			t.Errorf("no %d-build bound in %s", prBuildsScanned, u)
		}
	}
	if o := r.asked("other"); len(o) != 0 {
		t.Errorf("the seam reached another organisation's CI: %v", o)
	}
}

func TestNoCIRoleMeansNoBuildsAndNoCIColumnData(t *testing.T) {
	w := overviewWorkFrom("me", "PR", []listedPR{workPR("repo-one", 1, "me", "abc")}, nil, nil, nil, nil, nil, nil)
	if w.Builds != nil || len(w.PRs) != 1 || w.PRs[0].CI != "" {
		t.Errorf("pure: Builds %v, PRs %+v", w.Builds, w.PRs)
	}
	r := emptyProjectsRig(t)
	seam := r.env.tuiOverviewWork(&workCode{}, nil, nil)
	got, err := seam(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Builds != nil || got.BuildsErr != "" || len(got.PRs) != 2 {
		t.Errorf("seam: Builds %v BuildsErr %q, %d PRs (want 2, one a repository)", got.Builds, got.BuildsErr, len(got.PRs))
	}
	for _, p := range got.PRs {
		if p.CI != "" {
			t.Errorf("PR %s#%d has CI %q with no CI source", p.Repo, p.PR.ID, p.CI)
		}
	}
	if a := r.asked("one"); len(a) != 0 {
		t.Errorf("no CI source, yet Jenkins was asked: %v", a)
	}
}

func TestAFailingIssueSearchCostsOnlyMyIssues(t *testing.T) {
	routes := map[string]http.HandlerFunc{}
	h := newWriteHarness(t, routes)
	for k, v := range waitingRoutes(h.me) {
		routes[k] = v
	}
	answerIssues(t, h, routes)
	if !h.env.roleFilled(config.RoleIssues) {
		t.Fatal("the harness fills no issues role")
	}
	routes["POST /rest/api/2/search"] = func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"errorMessages":["refused by the test"]}`, http.StatusInternalServerError)
	}
	code, _, err := h.env.code(config.RoleCode)
	if err != nil {
		t.Fatal(err)
	}
	issues, _, err := h.env.issues(config.RoleIssues)
	if err != nil {
		t.Fatal(err)
	}
	w, err := h.env.tuiOverviewWork(code, issues, nil)(context.Background())
	if err != nil {
		t.Fatalf("one failed read failed the whole load: %v", err)
	}
	if w.IssuesErr == "" || w.Issues != nil {
		t.Errorf("IssuesErr %q, Issues %v; want the failure said and no rows", w.IssuesErr, w.Issues)
	}
	if w.PRsErr != "" || len(w.PRs) != 1 || w.PRs[0].PR.ID != 1 {
		t.Errorf("PRs %+v (err %q), want my #1 alone", w.PRs, w.PRsErr)
	}
}

func TestEveryReadFailingFailsTheLoad(t *testing.T) {
	routes := map[string]http.HandlerFunc{}
	h := newWriteHarness(t, routes)
	answerIssues(t, h, routes)
	routes["POST /rest/api/2/search"] = func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{}`, http.StatusInternalServerError)
	}
	code, _, err := h.env.code(config.RoleCode)
	if err != nil {
		t.Fatal(err)
	}
	issues, _, err := h.env.issues(config.RoleIssues)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.env.tuiOverviewWork(code, issues, nil)(context.Background()); err == nil {
		t.Error("every read failed, and the load said nothing")
	}
}

func TestAnOrganisationWithoutCodeOrIssuesHasNoWorkSeam(t *testing.T) {
	e := &Env{}
	if e.tuiOverviewWork(nil, nil, nil) != nil {
		t.Error("an organisation with neither role has a Work seam")
	}
	if e.tuiOverviewWork(nil, tuiStubIssues{}, nil) == nil || e.tuiOverviewWork(&workCode{}, nil, nil) == nil {
		t.Error("an organisation with one of the two roles has no Work seam")
	}
}

func TestTheCISourceIsOpenedOncePerOrganisation(t *testing.T) {
	r := ciSeamRig(t)
	var opts tui.Options
	var ran bool
	ciSeamTUI(r, &opts, &ran)
	opened := 0
	r.env.tuiCI = func(string) (ci.CI, error) {
		opened++
		c, _, err := r.env.ciFor(config.RoleCI)
		return c, err
	}
	ot, err := r.env.tuiOrgOptions()
	if err != nil {
		t.Fatal(err)
	}
	if opened != 1 {
		t.Errorf("the CI source was opened %d times for one organisation, want 1", opened)
	}
	if ot.opts.CIBuilds == nil || ot.opts.OverviewWork == nil {
		t.Errorf("CIBuilds set %v, OverviewWork set %v; want both from the one source",
			ot.opts.CIBuilds != nil, ot.opts.OverviewWork != nil)
	}
}

// An issues role whose adapter could not be opened has no My issues: the
// work seam is handed a nil adapter, and must not go round it to read the
// issue search through the Env anyway -- a read the TUI already failed to
// open would be attempted on every load, and a failure the widget was told
// nothing about would surface as an error row.
func TestAnIssuesAdapterThatFailedToOpenIsNotRead(t *testing.T) {
	routes := map[string]http.HandlerFunc{}
	h := newWriteHarness(t, routes)
	for k, v := range waitingRoutes(h.me) {
		routes[k] = v
	}
	answerIssues(t, h, routes)
	searched := 0
	routes["POST /rest/api/2/search"] = func(w http.ResponseWriter, _ *http.Request) {
		searched++
		w.Write([]byte(`{"issues":[],"total":0}`))
	}
	if !h.env.roleFilled(config.RoleIssues) {
		t.Fatal("the harness fills no issues role")
	}
	code, _, err := h.env.code(config.RoleCode)
	if err != nil {
		t.Fatal(err)
	}
	w, err := h.env.tuiOverviewWork(code, nil, nil)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if searched != 0 {
		t.Errorf("the issue search was sent %d times with no issues adapter", searched)
	}
	if w.IssuesErr != "" || w.Issues != nil {
		t.Errorf("IssuesErr %q, Issues %v; want no My issues part at all", w.IssuesErr, w.Issues)
	}
}

// A job segment is the branch name as Jenkins puts it in a URL, so a default
// branch with a slash in it -- release/1.0 -- is "release%2F1.0" there, and
// must be compared unescaped.
func TestAMainBranchWithASlashIsStillFound(t *testing.T) {
	branch := func(name string, n int) ci.Build {
		return workBuild(append(append(ci.JobPath(nil), workBranchProject...), name), n, "m", "failure", false, n)
	}
	got := overviewWorkFrom("me", "PR", nil, nil, nil,
		map[string][]ci.Build{"repo-one": {branch("release%2F1.0", 3), branch("main", 4)}},
		map[string]string{"repo-one": "release/1.0"}, nil, workBranchOf(workJoined))
	if len(got.Builds) != 1 || got.Builds[0].Subject != "release/1.0" || got.Builds[0].Build.Number != 3 {
		t.Errorf("CI widget %+v, want release/1.0's #3 alone", got.Builds)
	}
}

// A server with no single pull-request job still gives a pull request its CI
// word: the builds are picked out by the adapter's IsPRBuild, not by a job.
func TestAPRWithNoSingleJobStillGetsItsCIWord(t *testing.T) {
	wf := func(file string) ci.JobPath { return ci.JobPath{"octo-org", "repo-one", file} }
	pr := func(file string, n int, id, result string) ci.Build {
		return ci.Build{Job: wf(file), Number: n, Commit: "abc", Result: result, PR: id}
	}
	prBuilds := map[string][]ci.Build{"repo-one": {
		pr("ci.yml", 30, "1", "success"),
		pr("lint.yml", 20, "1", "failure"),
		// Another pull request's failure of the same commit is not #1's.
		pr("ci.yml", 40, "2", "failure"),
	}}
	got := overviewWorkFrom("me", "PR", []listedPR{workPR("repo-one", 1, "me", "abc")}, nil, prBuilds, nil, nil,
		workPROf(jobless{}), nil)
	if len(got.PRs) != 1 || got.PRs[0].CI != "failed" {
		t.Fatalf("PRs %+v, want #1 failed by lint.yml", got.PRs)
	}
	if len(got.Builds) != 1 || got.Builds[0].Build.Number != 20 {
		t.Errorf("CI widget %+v, want lint.yml's #20", got.Builds)
	}
}

// A server that keeps a branch's builds in one job a workflow still gives the
// main branch its row: the worst workflow's newest build of it.
func TestTheMainBranchRowIsTheWorstWorkflowsNewestBuild(t *testing.T) {
	wf := func(file string, n int, branch, result string) ci.Build {
		return ci.Build{Job: ci.JobPath{"octo-org", "repo-one", file}, Number: n, Branch: branch, Result: result}
	}
	branchBuilds := map[string][]ci.Build{"repo-one": {
		wf("ci.yml", 50, "main", "success"),
		wf("lint.yml", 40, "main", "failure"),
		wf("lint.yml", 30, "main", "success"),
		wf("ci.yml", 60, "feature/x", "failure"),
	}}
	got := overviewWorkFrom("me", "PR", nil, nil, nil, branchBuilds,
		map[string]string{"repo-one": "main"}, nil, workBranchOf(jobless{}))
	if len(got.Builds) != 1 || got.Builds[0].Subject != "main" || got.Builds[0].Build.Number != 40 {
		t.Errorf("CI widget %+v, want main's lint.yml #40 alone", got.Builds)
	}
}

// Now that the worst of each job's newest build decides, another pull
// request's failure of the same head would fail mine if the adapter's
// IsPRBuild let it through: it is another job, so not an older build of mine.
func TestAnotherPRsFailureOfMyHeadIsNotMine(t *testing.T) {
	prBuilds := map[string][]ci.Build{"repo-one": {
		workBuild(workPRJob(1), 3, "abc", "success", false, 2),
		workBuild(workPRJob(2), 9, "abc", "failure", false, 3),
	}}
	got := overviewWorkFrom("me", "PR", []listedPR{workPR("repo-one", 1, "me", "abc")}, nil, prBuilds, nil, nil,
		workPROf(workJoined), nil)
	if len(got.PRs) != 1 || got.PRs[0].CI != "passed" || len(got.Builds) != 0 {
		t.Errorf("PRs %+v, Builds %+v; want #1 passed by its own #3, and no failing row", got.PRs, got.Builds)
	}
}

// A GitLab merge request was "PR #5" in Needs you and in the CI widget (P4-D's
// follow-up): the TUI names the pull request in the host's own word
// (forge.Words.PR), "MR" on GitLab. `antler log`'s own label, which --json
// carries, is unchanged.
func TestTheOverviewNamesAPullRequestInItsHostsWord(t *testing.T) {
	for _, c := range []struct {
		code forge.Code
		want string
	}{
		{gitlabv4.New(nil, "gitlab.invalid", "lab"), "MR"},
		{githubv3.New(nil, "api.github.invalid", "hub"), "PR"},
		{bitbucketv1.New(nil, "code.invalid", "bb"), "PR"},
		{&tuiStubCode{}, "PR"}, // no Vocabulary: this package's own word
	} {
		if got := prNoun(c.code); got != c.want {
			t.Errorf("%T's word for a pull request is %q, want %q", c.code, got, c.want)
		}
	}

	r := needsRow("c:PROJ/app#7", "pr", "me", 100, 300, "them")
	r.pr.ID, r.label, r.noun = 7, "PR #7", "MR"
	if n := notifTUIRow(r, "YOU", "why"); n.Label != "MR #7" {
		t.Errorf("a merge request's row is labelled %q, want %q", n.Label, "MR #7")
	}
	if r.label != "PR #7" {
		t.Errorf("antler log's own label moved to %q", r.label)
	}

	prBuilds := map[string][]ci.Build{"repo-one": {{Job: ci.JobPath{"app", "PR-1"}, Number: 3, Commit: "abc", Result: "failure", PR: "1"}}}
	got := overviewWorkFrom("me", "MR", []listedPR{workPR("repo-one", 1, "me", "abc")}, nil, prBuilds, nil, nil,
		workPROf(jobless{}), nil)
	if len(got.Builds) != 1 || got.Builds[0].Subject != "MR #1" {
		t.Errorf("the CI widget's row is %+v, want it to name MR #1", got.Builds)
	}
}
