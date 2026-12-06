package cli

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// What "needs you" means is decided here, from `antler log`'s own scan and
// the seen marks it read, and internal/tui only draws it (Plan 3, decision
// 3): a second definition in the TUI would drift from the command a person
// can run to check it.

// The three reasons a row needs you, in the order Needs you lists them.
const (
	needsReview   = "review"
	needsReply    = "reply"
	needsAssigned = "assigned"
)

var needsRank = map[string]int{needsReview: 0, needsReply: 1, needsAssigned: 2}

// notifNeeds is why a scan row needs me, and since when (epoch ms), or ""
// when it needs nothing.
//
// A watched-only row is left out: a watch asks to hear when something
// moves, it does not say the thing waits on me. So is a row another bound
// organisation answered: that organisation's own Needs you reads it through
// its own Env, and listing it here too would count it twice.
//
// A reply is judged on newestNotMine, the activity clock notifBaselines
// fills only for a pull request whose own stamp has not outrun its mark --
// and only on a host with a feed. A host without one never yields a reply,
// which the report says (NoFeed) rather than letting silence pass for it.
func notifNeeds(r *notifRow, seen map[string]int64) (needs string, since int64) {
	if r.watchedOnly || r.org != nil {
		return "", 0
	}
	if r.kind == "pr" {
		switch {
		case r.ball == "me":
			return needsReview, max(r.updated, r.newestNotMine)
		case r.pr != nil && r.pr.Author.Name == r.me && r.newestNotMine > seen[r.key]:
			return needsReply, r.newestNotMine
		}
		return "", 0
	}
	if _, marked := seen[r.key]; !marked {
		return needsAssigned, r.updated
	}
	return "", 0
}

// needsYouReport is the Needs-you widget's rows: reviews, then replies, then
// newly assigned issues, newest first within each.
//
// It stamps no Org on a row. Every row it keeps is the scanning
// organisation's own (notifNeeds drops the rest), and internal/tui files the
// report under that organisation's key and labels, routes and freshens its
// rows by it -- naming the organisation here would send a bound
// organisation's own row through forOrg from the root's options.
func needsYouReport(scan *notifScan, feed bool) tui.NotificationReport {
	type kept struct {
		r     *notifRow
		needs string
		since int64
	}
	var rows []kept
	for _, r := range scan.order {
		if needs, since := notifNeeds(r, scan.seen); needs != "" {
			rows = append(rows, kept{r, needs, since})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if a, b := needsRank[rows[i].needs], needsRank[rows[j].needs]; a != b {
			return a < b
		}
		return rows[i].since > rows[j].since
	})
	rep := tui.NotificationReport{NoMarks: len(scan.seen) == 0, NoFeed: !feed}
	for _, k := range rows {
		reason := k.r.change
		if k.needs == needsReview {
			reason = "YOU"
		}
		n := notifTUIRow(k.r, reason, changedLine(k.r))
		n.Needs = k.needs
		if k.since > 0 {
			n.Since = time.UnixMilli(k.since)
		}
		rep.Rows = append(rep.Rows, n)
	}
	return rep
}

// needsMissedReplies asks the activity feed about the rows notifBaselines
// skipped that could still be replies: my own marked pull request whose own
// stamp has moved past its mark. notifBaselines skips such a row because the
// change list claims it anyway, so for `antler log` asking would buy nothing.
// Needs you is different. A push or a retitle moves the stamp (Bitbucket bumps
// it, #91), and a reviewer's comment after my push would then never be a
// reply. So the Overview asks, once per such row, here and not in
// notifBaselines: `antler log` and its --json stay exactly what they were.
//
// Only newestNotMine is filled -- the one field notifNeeds reads -- and only
// on this load's own scan. Nothing reaches the state file. A failed fetch
// leaves the row as it was: bookkeeping never fails a read.
func needsMissedReplies(ctx context.Context, code forge.Code, scan *notifScan) {
	reader, ok := code.(forge.ActivityReader)
	if !ok {
		return
	}
	for _, r := range scan.order {
		mark, marked := scan.seen[r.key]
		if r.kind != "pr" || r.org != nil || r.pr == nil || r.pr.Author.Name != r.me ||
			!marked || r.acts != nil || r.updated <= mark {
			continue
		}
		id, err := ref.Parse(r.key)
		if err != nil {
			continue
		}
		acts, err := reader.Activities(ctx, forge.ParseRepoRef(id.Path), id.ID, notifActivityLimit)
		if err != nil {
			continue
		}
		_, r.newestNotMine = prLastActivity(acts, r.me)
	}
}

// hasActivityFeed is whether a code host keeps an activity feed antler can
// read -- without one a reply cannot be told from silence.
func hasActivityFeed(code forge.Code) bool {
	_, ok := code.(forge.ActivityReader)
	return ok
}

// tuiOverviewNeeds is the Overview's Needs-you seam for this organisation,
// nil when it fills neither the code nor the issues role -- `antler log`
// needs both. It is the READ half of `antler log` and nothing else, through
// tuiNotifScan: a load that marked or pruned would change what the next
// `antler log` says, from a screen nobody asked to mark anything.
func (e *Env) tuiOverviewNeeds(code forge.Code, issues tracker.Issues) func(context.Context) (tui.NotificationReport, error) {
	if code == nil || issues == nil {
		return nil
	}
	feed := hasActivityFeed(code)
	return func(ctx context.Context) (tui.NotificationReport, error) {
		scan, warnings, err := e.tuiNotifScan(ctx, notifDefaultLimit)
		if err != nil {
			return tui.NotificationReport{}, err
		}
		needsMissedReplies(ctx, code, scan)
		rep := needsYouReport(scan, feed)
		rep.Notes = append(rep.Notes, tuiNotes(warnings)...)
		return rep, nil
	}
}

// ---------- the Work seam: My PRs, My issues, CI ----------

// overviewFetchLimit is how many rows each of the Work seam's listings asks
// for: `antler status`'s own --limit default, so My PRs and My issues read
// what `antler status` with no flags reads.
const overviewFetchLimit = 20

// overviewCategoryRank is a status category's place in the workflow: what
// has not started, then what is under way, then anything a tracker does not
// categorise, then what is finished.
var overviewCategoryRank = map[string]int{"new": 0, "indeterminate": 1, "done": 3}

// overviewIssueOrder sorts my issues in workflow order, by status within a
// category -- the shape of the day, as `antler status` sorts its own section
// by status, with the category put first so To Do never trails Done.
func overviewIssueOrder(is []tracker.Issue) {
	rank := func(i tracker.Issue) int {
		if r, ok := overviewCategoryRank[i.StatusCategory]; ok {
			return r
		}
		return 2
	}
	sort.SliceStable(is, func(a, b int) bool {
		if ra, rb := rank(is[a]), rank(is[b]); ra != rb {
			return ra < rb
		}
		return is[a].Status < is[b].Status
	})
}

// overviewApprovals is a pull request's approvals as My PRs shows them, and
// whether any reviewer asked for work. Counted as approvalText counts them,
// so the widget and `antler status` agree on a number.
func overviewApprovals(rs []forge.Reviewer) (text string, needsWork bool) {
	if len(rs) == 0 {
		return "", false
	}
	approved := 0
	for _, r := range rs {
		switch r.Status {
		case "approved":
			approved++
		case "needs-work":
			needsWork = true
		}
	}
	return fmt.Sprintf("%d/%d ✓", approved, len(rs)), needsWork
}

// overviewCIWord is a judged build in the one word My PRs' CI column shows.
// Only a verdict on the head says anything: a stale line's last build was of
// an older commit, and showing its result there would be the newest build's
// result passing for the head's -- what judgeBuilds exists to refuse.
func overviewCIWord(b *prBuild) string {
	if b == nil {
		return ""
	}
	switch b.State {
	case "running":
		return "running"
	case "current":
		switch b.Result {
		case "success":
			return "passed"
		case "failure", "unstable":
			return "failed"
		}
		return ciStatus(ci.Build{Result: b.Result})
	}
	return ""
}

// listedSlug is the repository slug a listed pull request belongs to, as the
// ci source keys a repository (jenkins.repos on Jenkins) -- prBuilds' own rule.
func listedSlug(l listedPR) string {
	if s := l.PR.Repository.Slug; s != "" {
		return s
	}
	return l.Repo.Slug()
}

// overviewCIRow is a build as the CI widget lists it, with the cells
// `antler ci builds` prints. Org stays "": the TUI files the report under the
// organisation it loaded it for.
func overviewCIRow(b ci.Build, subject string) tui.OverviewBuild {
	status, _, commit, job := ciBuildCells(b)
	return tui.OverviewBuild{CIBuild: tui.CIBuild{Build: b, Status: status, Commit: commit, Job: job}, Subject: subject}
}

// overviewWorkFrom is the Work report from what the seam read. It asks
// nothing of any server, so every rule here is tested without one. The maps
// are keyed by repository slug: prBuilds and branchBuilds are the recent
// builds of each repository's pull requests and branches, mainOf its default
// branch, prOf whether a build is one pull request's
// (ci.RepoBuilds.IsPRBuild), present only for a repository with pull-request
// builds, and branchOf whether a build is one branch's
// (ci.RepoBuilds.IsBranchBuild), present only for one with branch builds.
//
// A PR's CI is judged by judgeBuilds, `antler pr`'s own rule, on its own
// builds alone: each job's newest build OF the head, the worst of them
// deciding, and none of it says nothing. A main branch's row is the same
// choice among its builds (judgedBuild), so on a server that keeps each
// workflow apart it is the worst workflow's newest build, and on Jenkins,
// one job, the newest. judgeBuilds is handed no client, so it reads no stage
// view -- one word needs no failed stage, and a request per PR would be one
// per PR against a Jenkins the whole company shares.
func overviewWorkFrom(me, noun string, listed []listedPR, issues []tracker.Issue,
	prBuilds, branchBuilds map[string][]ci.Build, mainOf map[string]string,
	prOf map[string]func(int64, ci.Build) bool, branchOf map[string]func(string, ci.Build) bool) tui.OverviewWork {
	w := tui.OverviewWork{Issues: issues}
	var failed, running []tui.OverviewBuild
	for _, l := range listed {
		if l.PR.Author.Name != me {
			continue
		}
		approvals, needsWork := overviewApprovals(l.PR.Reviewers)
		p := tui.OverviewPR{Repo: l.Repo, PR: l.PR, Approvals: approvals, NeedsWork: needsWork}
		slug := listedSlug(l)
		if isPR, ok := prOf[slug]; ok {
			var builds []ci.Build
			for _, b := range prBuilds[slug] {
				if isPR(l.PR.ID, b) {
					builds = append(builds, b)
				}
			}
			// Newest first by number: within one job Jenkins numbers in
			// order, and a queued build's start time can be missing.
			sort.SliceStable(builds, func(i, j int) bool { return builds[i].Number > builds[j].Number })
			judged := judgeBuilds(context.Background(), nil, builds, l.PR.Source.Commit)
			p.CI = overviewCIWord(judged)
			// The CI widget lists the judged build itself, and only when it
			// needs a look: a failing or running build of my head.
			if i := slices.IndexFunc(builds, func(b ci.Build) bool { return b.Number == judged.Number }); i >= 0 {
				row := overviewCIRow(builds[i], noun+" #"+strconv.FormatInt(l.PR.ID, 10))
				switch p.CI {
				case "failed":
					failed = append(failed, row)
				case "running":
					running = append(running, row)
				}
			}
		}
		w.PRs = append(w.PRs, p)
	}
	w.Builds = append(failed, running...)
	// Each repository's main branch, by slug so the order is the same on
	// every load: a map has none of its own.
	slugs := make([]string, 0, len(mainOf))
	for slug := range mainOf {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	for _, slug := range slugs {
		main := mainOf[slug]
		if main == "" {
			continue
		}
		isBranch, ok := branchOf[slug]
		if !ok {
			continue
		}
		var builds []ci.Build
		for _, b := range branchBuilds[slug] {
			if isBranch(main, b) {
				builds = append(builds, b)
			}
		}
		// Newest first by number, as the per-PR filter sorts: within one job
		// the server numbers in order, and judgedBuild takes the first of
		// each job as its newest.
		sort.SliceStable(builds, func(i, j int) bool { return builds[i].Number > builds[j].Number })
		if b, ok := judgedBuild(builds); ok {
			w.Builds = append(w.Builds, overviewCIRow(b, main))
		}
	}
	return w
}

// tuiOverviewWork is the Overview's Work seam for this organisation: My PRs,
// My issues and CI. nil when it fills neither the code nor the issues role.
//
// It reads `antler status`'s own lists (statusIssueList, statusPRList), so
// the widgets never disagree with the command, and for CI exactly one
// ci.RepoBuilds recent read per joined half of each covered repository per
// load -- RecentPRBuilds and RecentBranchBuilds, on Jenkins one request a
// project -- because Jenkins is shared
// company-wide: no request per pull request, and no stage view. A
// repository's default branch is asked once per run and remembered, success
// or failure, since it does not move while the program runs.
//
// Each part's failure is its own field, and costs that widget only; the
// load fails only when every read it attempted failed.
func (e *Env) tuiOverviewWork(code forge.Code, issues tracker.Issues, src *tuiCISource) func(context.Context) (tui.OverviewWork, error) {
	if code == nil && issues == nil {
		return nil
	}
	var mu sync.Mutex
	defaults := map[string]string{} // slug -> default branch, "" when it could not be read
	return func(ctx context.Context) (tui.OverviewWork, error) {
		// attempted counts the reads this load tried, so the load fails only
		// when every one of them did.
		attempted := 0
		var errs []error
		var iss []tracker.Issue
		var issuesErr string
		// issues is nil when the role is filled but its adapter failed to
		// open: that failure was already said when the board opened, and
		// reading round it through the Env would retry it on every load.
		if issues != nil && e.roleFilled(config.RoleIssues) {
			attempted++
			if _, got, err := e.statusIssueList(ctx, overviewFetchLimit); err != nil {
				issuesErr, errs = err.Error(), append(errs, err)
			} else {
				iss = got
				overviewIssueOrder(iss)
			}
		}
		var me, prsErr string
		var listed []listedPR
		if code != nil {
			attempted++
			m, l, err := e.statusPRList(ctx, code, flagLookup{}, overviewFetchLimit)
			if err != nil {
				prsErr, errs = err.Error(), append(errs, err)
			} else {
				me, listed = m, l
			}
		}
		var prBuilds, branchBuilds map[string][]ci.Build
		var mainOf map[string]string
		var prOf map[string]func(int64, ci.Build) bool
		var branchOf map[string]func(string, ci.Build) bool
		var buildsErr string
		// Without a code host there is no PR to judge and no default branch
		// to look for, so Jenkins is not asked at all.
		if src != nil && code != nil {
			attempted++
			prBuilds, branchBuilds = map[string][]ci.Build{}, map[string][]ci.Build{}
			prOf, branchOf, mainOf = map[string]func(int64, ci.Build) bool{}, map[string]func(string, ci.Build) bool{}, map[string]string{}
			for _, repo := range src.repos {
				slug := repo[strings.LastIndex(repo, "/")+1:]
				j, err := src.rb.Join(repo)
				if err != nil {
					continue
				}
				if j.PullRequests {
					bs, err := ciRecentOf(ctx, src.rb.RecentPRBuilds, repo, prBuildsScanned)
					if err != nil {
						buildsErr, errs = err.Error(), append(errs, err)
						break
					}
					prBuilds[slug] = bs
					prOf[slug] = func(id int64, b ci.Build) bool { return src.rb.IsPRBuild(repo, id, b) }
				}
				if j.Branches {
					bs, err := ciRecentOf(ctx, src.rb.RecentBranchBuilds, repo, prBuildsScanned)
					if err != nil {
						buildsErr, errs = err.Error(), append(errs, err)
						break
					}
					branchBuilds[slug] = bs
					branchOf[slug] = func(branch string, b ci.Build) bool { return src.rb.IsBranchBuild(repo, branch, b) }
					mainOf[slug] = e.overviewDefaultBranch(ctx, code, &mu, defaults, repo, slug)
				}
			}
			if buildsErr != "" {
				// A half-read CI judges nothing: no verdict beats a wrong one.
				prBuilds, branchBuilds, mainOf, prOf, branchOf = nil, nil, nil, nil, nil
			}
		}
		if attempted > 0 && len(errs) == attempted {
			return tui.OverviewWork{}, errs[0]
		}
		w := overviewWorkFrom(me, prNoun(code), listed, iss, prBuilds, branchBuilds, mainOf, prOf, branchOf)
		w.IssuesErr, w.PRsErr, w.BuildsErr = issuesErr, prsErr, buildsErr
		return w, nil
	}
}

// overviewDefaultBranch is repo's default branch, asked of the code host once
// per run and remembered under mu, a failure included: the answer does not
// move while the program runs, and asking again every load would be a
// request per repository per refresh for nothing. "" is no branch -- a host
// that cannot say, or did not -- and the CI widget then lists no main build
// for that repository rather than guessing one.
func (e *Env) overviewDefaultBranch(ctx context.Context, code forge.Code, mu *sync.Mutex, known map[string]string, repo, slug string) string {
	mu.Lock()
	defer mu.Unlock()
	if b, ok := known[slug]; ok {
		return b
	}
	known[slug] = ""
	dbr, ok := code.(forge.DefaultBranchReader)
	if !ok {
		return ""
	}
	ref, err := e.codeRepoRefForRepo(flagLookup{}, repo)
	if err != nil {
		return ""
	}
	if b, err := dbr.DefaultBranch(ctx, ref); err == nil {
		known[slug] = b
	}
	return known[slug]
}
