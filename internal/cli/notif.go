package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/state"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

func notifRegistration() registration {
	return registration{
		spec: Spec{
			Name:    "log",
			FansOut: true,
			// Both: a block's run asks the tracker for my issues and the
			// code host for my pull requests, and cannot run without either.
			Reads:     []config.Role{config.RoleIssues, config.RoleCode},
			OwnIssues: true,
			Flags: append(bbFlags(),
				Flag{Long: "--seen", Kind: Bool, Mutates: true, MutatesScope: scopeLocal,
					Help: "mark everything in scope as seen (writes local state, not the server)"},
				Flag{Long: "--stale", Kind: Float,
					Help: "hours of silence before a row counts as waiting (overrides both config defaults)"},
				Flag{Long: "--limit", Short: "-n", Kind: Int, DefInt: notifDefaultLimit, Help: "at most N items per source"},
			),
		},
		help: "what changed since you last looked (my issues, my PRs, watched)",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec,
				"what changed since you last looked (my issues, my PRs, watched)", runNotif)
		},
	}
}

// notifDefaultLimit is `-n`'s default, named once because a TUI notifications
// section with no limit of its own asks for the same number (#127).
const notifDefaultLimit = 30

// notifRow is one entity in scope. The field order is the on-disk and on-wire
// order Python builds them in, which --json reproduces.
type notifRow struct {
	change  string
	notes   []string
	doc     *ordered
	key     string
	kind    string
	label   string
	title   string
	url     string
	ref     string
	ball    string
	updated int64
	quiet   int64
	pinged  int64
	// newest and newestNotMine are the activity clock (#91): when anything
	// last happened on this pull request, and when anything last happened
	// that was not my own doing. Zero means "not asked" -- a Jira row, a row
	// already in the change list, a forge with no activity stream, or a
	// fetch that failed -- and every reader falls back to updated for it.
	newest        int64
	newestNotMine int64
	// acts is what notifBaselines fetched, kept so notifEnrich can read the
	// comment threads out of the same response instead of asking again.
	acts []forge.Activity
	// pr and repo are the pull request this row was built from, nil and zero
	// on a Jira row. Nothing in the CLI report reads them; they are kept so a
	// TUI notifications section can seed each row's overview from the answer
	// that listed it, rather than paying a request per row the cursor rests
	// on -- the rule prSeeds follows for every other pull-request list.
	pr   *forge.PullRequest
	repo forge.RepoRef
	// org is the bound organisation whose server this row was read from,
	// nil for the acting one, and me is the login its ball was decided by.
	// A watched pull request on another organisation's code host is that
	// host's: its activity and comments are asked of it, and "is that me"
	// is answered by its own account, never by the acting host's login.
	org *Env
	me  string
	// noun is the code host's word for a pull request (prNoun), which the
	// TUI's label for this row is in; label stays `antler log`'s own.
	noun string
	// watchedOnly is a row notifCollect added from the watch list alone:
	// nothing assigned it to me and I neither wrote nor review it. The
	// Overview's Needs you leaves such a row out -- watching something is
	// asking to hear when it moves, not saying it waits on me.
	watchedOnly bool
}

// notifIssueRow builds one issue row, for whichever tracker fills the role,
// from the adapter's own model rather than a decoded server payload -- Task
// 11 moves this read behind tracker.Issues, leaving the merge, the badges and
// the seen-state writes exactly as they were. Status is iss.Status directly: the adapter has already unwrapped
// Jira's {"status":{"name":...}} shape into a plain string.
//
// The row is labelled with the SOURCE's kind, not with "jira": GitLab and
// GitHub issues come through here too, and a consumer of `log --json` would
// otherwise be told a GitLab issue is Jira's. Jira's own bytes are unchanged.
// Internally nothing reads the value but a comparison against "pr", which no
// source kind equals.
func (e *Env) notifIssueRow(src config.Source, iss tracker.Issue) *notifRow {
	updated := state.Epoch(iss.Updated)
	url := e.jiraURL(iss.Key)
	key := issueRefKey(src, iss.Key)
	d := newOrdered().
		set("key", key).
		set("kind", src.Kind).
		set("label", iss.Key).
		set("title", iss.Summary).
		set("detail", iss.Status).
		set("updated", isoMillis(updated)).
		set("url", url)
	return &notifRow{doc: d, key: key, kind: src.Kind, label: iss.Key,
		title: iss.Summary, url: url, updated: updated}
}

// prBall is who owes the next move on a pull request. Everything comes off the
// payload notif already fetched, so it costs no request. NEEDS_WORK and APPROVED
// both mean I have played my move -- they owe fixes, or they owe the remaining
// approvals and a merge -- which is why only a reviewer who has said nothing yet
// counts as owing one.
func prBall(pr forge.PullRequest, me string) (ball, who string) {
	if pr.Author.Name == me {
		return "them", "reviewers"
	}
	status := ""
	found := false
	for _, r := range pr.Reviewers {
		if r.User.Name == me {
			found = true
			status = r.Status
			if status == "" {
				status = "unapproved"
			}
		}
	}
	// The branch is the original's, unchanged: needs-work and approved both
	// mean I have played my move -- they owe fixes, or they owe the remaining
	// approvals and a merge -- so only a reviewer who has said nothing yet owes
	// one. What moved is that the statuses are the NORMALISED words, so a
	// GitLab merge request answers the same question.
	if !found || status == "approved" || status == "needs-work" {
		return "them", pr.Author.Name
	}
	return "me", pr.Author.Name
}

func (e *Env) notifPRRow(src config.Source, repo forge.RepoRef, pr forge.PullRequest, me, noun string) *notifRow {
	ball, who := prBall(pr, me)
	key := prRefKey(src, repo.String(), pr.ID)
	draft := ""
	if pr.Draft {
		draft = " · DRAFT"
	}
	detail := fmt.Sprintf("%s · %s%s", repo.Slug(), approvalText(pr.Reviewers), draft)
	updated := pr.Updated.UnixMilli()
	label := fmt.Sprintf("PR #%d", pr.ID)
	ref := fmt.Sprintf("%s/%d", repo.Slug(), pr.ID)
	// The document's key ORDER is the on-wire contract --json reproduces, so
	// it is the order it always was.
	d := newOrdered().
		set("key", key).
		set("kind", "pr").
		set("label", label).
		set("title", pr.Title).
		set("detail", detail).
		set("updated", isoMillis(updated)).
		set("url", pr.URL).
		set("ball", ball).
		set("who", who).
		set("ref", ref)
	return &notifRow{doc: d, key: key, kind: "pr", label: label,
		title: pr.Title, url: pr.URL, ref: ref, ball: ball, updated: updated,
		pr: &pr, repo: repo, me: me, noun: noun}
}

// approvalText summarises a pull request's reviewers from the normalised model.
//
// bitbucket.ApprovalText read a raw reviewer payload, which is why a GitLab
// merge request could never have had one. Status is already normalised to
// approved / needs-work / unapproved, so this counts rather than interprets.
func approvalText(reviewers []forge.Reviewer) string {
	if len(reviewers) == 0 {
		return "no reviewers"
	}
	approved, needs := 0, 0
	for _, r := range reviewers {
		switch r.Status {
		case "approved":
			approved++
		case "needs-work":
			needs++
		}
	}
	out := fmt.Sprintf("%d/%d approved", approved, len(reviewers))
	if needs > 0 {
		out += fmt.Sprintf(", %d needs-work", needs)
	}
	return out
}

// staleMS is the waiting threshold per ball, in milliseconds.
//
// The user config is shallow-merged, so a partial notif block replaces the
// built-in one wholesale -- which is why each key falls back on its own rather
// than the block being taken or left as a unit.
func (e *Env) staleMS(flags flagLookup) (map[string]int64, error) {
	builtin := map[string]float64{"them": 48, "me": 24}
	if section, ok := e.Cfg.Eff.Section("notif")["staleHours"].(map[string]any); ok {
		for _, ball := range []string{"them", "me"} {
			if v, ok := section[ball]; ok {
				if f, err := toFloat(v); err == nil {
					builtin[ball] = f
				}
			}
		}
	}
	out := map[string]int64{}
	if flags.Changed("stale") {
		f := flags.Float("stale")
		if f < 0 {
			return nil, fmt.Errorf("--stale must not be negative, got %s", render.PyFloat(f))
		}
		for _, ball := range []string{"them", "me"} {
			out[ball] = int64(f * 3600000)
		}
		return out, nil
	}
	for _, ball := range []string{"them", "me"} {
		out[ball] = int64(builtin[ball] * 3600000)
	}
	return out, nil
}

func toFloat(v any) (float64, error) {
	switch n := v.(type) {
	case json.Number:
		return n.Float64()
	case float64:
		return n, nil
	}
	return 0, fmt.Errorf("not a number")
}

// notifCollect is everything in scope, keyed and deduped: auto first, then the
// watched extras.
//
// limit is a parameter rather than read off flags so a TUI section can hand
// over its own; flags then carries only --project and --repo, which a caller
// with none passes as the zero flagLookup to get the configured ones.
func (e *Env) notifCollect(ctx context.Context, flags flagLookup, limit int, watch []string, me string) ([]*notifRow, map[string]*notifRow, error) {
	var order []*notifRow
	rows := map[string]*notifRow{}
	add := func(r *notifRow) {
		if r == nil {
			return
		}
		if _, seen := rows[r.key]; !seen {
			order = append(order, r)
		}
		rows[r.key] = r
	}

	// searchIssues is the same adapter-backed call antler mine uses
	// (internal/cli/jira_lists.go) -- notif's own --json/--json-raw split needs
	// neither the tracker.Issues value nor a raw-bytes escape hatch, because
	// notif has always emitted its own merged document rather than passing a
	// server response through, so both are discarded here.
	//
	// The worklist is antler mine's own (pkg/client's MineFilter): JQL on a tracker that
	// speaks it -- the very string this used to send -- and the structured
	// "mine, open, newest first" filter on one that does not, which each
	// adapter answers in its own terms (GitLab's assignee_username, GitHub's
	// assignee, every configured repository through tracker.SearchEach). A
	// tracker that cannot express it refuses in its own words, and under
	// --all-orgs only its own block fails.
	_, iss, _, _, err := e.searchIssues(ctx, pkgclient.MineFilter(false, "", ""), limit)
	if err != nil {
		return nil, nil, err
	}
	isrc, err := e.issuesSource()
	if err != nil {
		return nil, nil, err
	}
	for _, i := range iss {
		add(e.notifIssueRow(isrc, i))
	}

	project := e.bbProject(flags.String("project"))
	repos, err := e.bbRepos(flags)
	if err != nil {
		return nil, nil, err
	}
	// Resolved once, here, rather than inside the row builder: a state key
	// names the SOURCE, and a loop that re-resolved per row would be asking
	// the same question for every pull request it saw.
	src, err := e.codeSource()
	if err != nil {
		return nil, nil, err
	}
	code, _, err := e.code(config.RoleCode)
	if err != nil {
		return nil, nil, err
	}
	for _, repo := range repos {
		ref := forge.ParseRepoRef(repoLabel(project, repo))
		prs, err := code.PRs(ctx, ref, forge.PRFilter{State: "open", Limit: limit})
		if err != nil {
			return nil, nil, err
		}
		for _, pr := range prs {
			mine := pr.Author.Name == me
			for _, r := range pr.Reviewers {
				if r.User.Name == me {
					mine = true
				}
			}
			if !mine {
				continue
			}
			add(e.notifPRRow(src, ref, pr, me, prNoun(code)))
		}
	}

	logins := e.notifLogins(me)
	for _, key := range watch {
		if _, seen := rows[key]; seen {
			continue
		}
		r := e.notifFetchOneAs(ctx, key, logins)
		if r != nil {
			r.watchedOnly = true
		}
		add(r)
	}
	return order, rows, nil
}

// notifBlockOwns is whether the --all-orgs block of `antler log` acting as
// res.Org reads this watched key (ruling 11), so no watched entity is read,
// or printed, once per block. The owner is the organisation the read would
// route to: the first bound organisation, in bound order, filling the ROLE
// the key is read through with its source -- the role, because one source
// can fill issues for one organisation and code for another, and a merge
// request there is the second one's. A key nobody owns -- unparseable, or
// naming a source nothing here binds -- belongs to the primary's block,
// which reports the skip once.
func notifBlockOwns(t boundRoles, res *config.Resolution, key string) bool {
	if res == nil {
		return true
	}
	owner := res.Primary
	if parsed, err := ref.Parse(key); err == nil {
		role, _ := t.notifRole(parsed)
		if o, ok := t.owner[role][parsed.Source]; ok {
			owner = o
		}
	}
	return owner == res.Org
}

// notifBlockWatch is the part of the watch list e's --all-orgs block owns,
// or all of it outside a fan-out.
func (e *Env) notifBlockWatch(watch []string) []string {
	if !e.refRows {
		return watch
	}
	t := e.boundRoles()
	// Empty rather than nil once there is a ledger to read, so a block
	// owning none of it says [] under --json, as an unfanned run with an
	// empty watch list does -- never null beside a sibling's list.
	var own []string
	if watch != nil {
		own = []string{}
	}
	for _, key := range watch {
		if notifBlockOwns(t, e.Cfg.Resolution, key) {
			own = append(own, key)
		}
	}
	return own
}

// narrowIssueReader is an escape hatch alongside tracker.Issues, the same
// idea LastRaw() is for --json-raw (see emitModelOrRaw in jira_lists.go):
// tracker.Issues.Issue's own field list is additive-only, so a caller that
// reads only a few of an issue's fields has no way to ask it for fewer
// without widening every other caller's request too -- and this plan has
// already extended that interface four times over. notifFetchOneAs's
// watched-issue refresh is the one caller that reads three of Issue's
// eighteen fields; a source offering this narrower entry point is asked for
// exactly those three, and a source without one (or a kind with no such
// concept) falls back to Issue and pays for its baseline, same as before
// IssueWithFields existed.
type narrowIssueReader interface {
	IssueWithFields(ctx context.Context, key, fields string) (*tracker.Issue, error)
}

// notifWatchedIssueFields is the exact three fields notifIssueRow reads off a
// Jira row (key rides along on every response for free). Naming it once is
// what keeps notifFetchOneAs's request and its own doc comment from drifting
// apart if a fourth field is ever added to one but not the other.
const notifWatchedIssueFields = "summary,status,updated"

// notifLogins is "who am I" per bound organisation for one scan: the acting
// organisation's login, already asked, and every other one's asked of its
// own code host the first time a watched pull request there needs it -- one
// request per foreign organisation, not one per row.
type notifLogins struct {
	acting string
	me     string
	others map[string]notifLogin
}

type notifLogin struct {
	name string
	err  error
}

func (e *Env) notifLogins(me string) *notifLogins {
	l := &notifLogins{me: me, others: map[string]notifLogin{}}
	if r := e.Cfg.Resolution; r != nil {
		l.acting = r.Org
	}
	return l
}

// of is te's login: the acting one's as given, any other's from te's own
// code host's Me, memoised under te's organisation.
func (l *notifLogins) of(ctx context.Context, te *Env) (string, error) {
	org := ""
	if r := te.Cfg.Resolution; r != nil {
		org = r.Org
	}
	if org == l.acting {
		return l.me, nil
	}
	if got, ok := l.others[org]; ok {
		return got.name, got.err
	}
	var got notifLogin
	code, _, err := te.code(config.RoleCode)
	if err == nil {
		var who forge.User
		who, err = code.Me(ctx)
		got.name = who.Name
	}
	got.err = err
	l.others[org] = got
	return got.name, got.err
}

// notifFetchOneAs reads one watched entity, judging a pull request by the
// scan's logins. A read errors on a 404 and a watched entity can be deleted
// or moved out of reach; one gone entry must not take the whole report down
// with it, so the error is swallowed into a stderr notice rather than
// propagated.
func (e *Env) notifFetchOneAs(ctx context.Context, key string, logins *notifLogins) *notifRow {
	// Dispatched on the ref's KIND, not on a prefix compared to "jira". The
	// prefix names the source now, so an organisation with two Jiras no longer
	// has two entities wearing one key -- which is the whole reason phase 2
	// exists.
	//
	// And the read goes to THAT source (ruling 15). It used to go to the
	// acting organisation's, whatever the ref named, so a watch on another
	// server's ABC-1 was refreshed from this one's ABC-1 -- another entity,
	// silently. A ref whose source no bound organisation uses (a watch kept
	// from a project that bound it, which unwatch may still remove) is
	// skipped by name rather than read from anywhere.
	r, parseErr := ref.Parse(key)
	if parseErr == nil && e.Cfg.Resolution != nil {
		role, local := e.notifRole(r)
		te, err := e.routeRef(role, r.Source)
		var unbound *unboundSourceError
		if errors.As(err, &unbound) {
			fmt.Fprintf(e.Stderr, "antler: skipping watched %s (source %s is not bound here)\n",
				config.ShowValue(key), config.ShowValue(r.Source))
			return nil
		}
		if err == nil {
			row, err := te.notifReadOne(ctx, role, r, local, logins)
			if row != nil {
				if te != e {
					row.org = te
				}
				return row
			}
			// The entity was read; who you are on its host was not, so
			// which court the ball is in cannot be said. That is not
			// "cannot read it", and saying so would send a person looking
			// at the wrong thing.
			var anon *unknownLoginError
			if errors.As(err, &anon) {
				fmt.Fprintf(e.Stderr, "antler: skipping watched %s (cannot tell who you are on %s)\n",
					config.ShowValue(key), config.ShowValue(anon.host))
				return nil
			}
		}
	}
	fmt.Fprintf(e.Stderr, "antler: skipping watched %s (cannot read it)\n", key)
	return nil
}

// unknownLoginError is a watched pull request that was read, on a host
// whose answer to "who am I" was not: its ball cannot be decided.
type unknownLoginError struct {
	host string
	err  error
}

func (e *unknownLoginError) Error() string {
	return fmt.Sprintf("cannot tell who you are on %s: %v", e.host, e.err)
}

func (e *unknownLoginError) Unwrap() error { return e.err }

// notifRole is the role a watched ref is read through, and the key that
// role's adapter takes. An issue ref is the tracker's. So is <path>#<n> on
// a source whose tracker is GitLab, where that is an issue and a merge
// request is <path>!<n> (issueRefOnGitLab's reading, asked of every bound
// organisation rather than only the acting one); everything else is a pull
// request, read by inferRole's rule.
func (e *Env) notifRole(r ref.Ref) (config.Role, string) { return e.boundRoles().notifRole(r) }

func (t boundRoles) notifRole(r ref.Ref) (config.Role, string) {
	switch {
	case r.Kind == ref.Issue:
		return config.RoleIssues, r.ID
	case r.Kind == ref.PR && r.Path != "" && t.fills(config.RoleIssues, r.Source) && t.kind[r.Source] == "gitlab":
		return config.RoleIssues, r.Path + "#" + r.ID
	}
	role := t.inferRole(r)
	if role == config.RoleIssues && r.Kind == ref.PR {
		return role, r.Path + "#" + r.ID
	}
	return role, r.ID
}

// notifReadOne reads one watched entity through e's own adapters -- e being
// the organisation route chose for the ref's source -- and nil when it
// cannot. The error says why only where the caller words it differently: an
// *unknownLoginError, when the pull request was read and its host's login
// was not.
func (e *Env) notifReadOne(ctx context.Context, role config.Role, r ref.Ref, local string, logins *notifLogins) (*notifRow, error) {
	switch role {
	case config.RoleIssues:
		issues, isrc, err := e.issues(config.RoleIssues)
		if err != nil {
			return nil, err
		}
		if nr, ok := issues.(narrowIssueReader); ok {
			iss, err := nr.IssueWithFields(ctx, local, notifWatchedIssueFields)
			if err != nil {
				return nil, err
			}
			return e.notifIssueRow(isrc, *iss), nil
		}
		iss, err := issues.Issue(ctx, local, nil)
		if err != nil {
			return nil, err
		}
		return e.notifIssueRow(isrc, *iss), nil
	case config.RoleCode:
		// The sigil already separated the id, and the whole path goes to the
		// adapter -- which is what makes a nested GitLab namespace readable
		// here. Nothing splits it any more.
		code, src, err := e.code(config.RoleCode)
		if err != nil {
			return nil, err
		}
		repo := forge.ParseRepoRef(r.Path)
		pr, _, err := code.PR(ctx, repo, local, false)
		if err != nil {
			return nil, err
		}
		// After the read: a pull request that cannot be read costs no
		// login request on its host.
		me, err := logins.of(ctx, e)
		if err != nil {
			return nil, &unknownLoginError{host: src.Host, err: err}
		}
		return e.notifPRRow(src, repo, *pr, me, prNoun(code)), nil
	}
	return nil, nil
}

// notifLatest is when this row last moved by any reckoning: the server's own
// stamp, or an activity newer than it.
//
// Both are read because Bitbucket's updatedDate answers a narrower question
// than its name suggests -- it is bumped by a push or a retitle, and not by a
// comment or a reviewer's verdict (#91). A row is "in the change list" on this
// maximum, so the two halves of the report cannot both claim it.
func notifLatest(r *notifRow) int64 {
	if r.newest > r.updated {
		return r.newest
	}
	return r.updated
}

// prQuietSince is when a pull request waiting on `on` went quiet, and how long
// it has been quiet at now. It is the one rule `antler log` and `antler status`
// share.
//
// For a pull request waiting on THEM, quiet runs from the newest activity by
// anybody: their silence started when the last thing happened, whoever did
// it. For one waiting on ME, it runs from the newest activity that is not
// mine -- my own last move cannot make their question fresher, and measuring
// from it would let a reply of mine silence a debt I have not settled.
//
// A chase only moves the stamp for what THEY owe -- it must not silence
// "waiting on you", which no out-of-band ping can settle.
//
// A zero activity stamp means nothing was asked or the fetch failed, and the
// fallback is the server's own updated.
func prQuietSince(on string, updated, newest, newestNotMine, pinged, now int64) (since, quiet int64) {
	activity := newest
	if on == "me" {
		activity = newestNotMine
	}
	since = updated
	if activity > since {
		since = activity
	}
	if on == "them" && pinged > since {
		since = pinged
	}
	return since, now - since
}

// prLastActivity reads one activity page down to the two stamps quiet time is
// measured from: the newest activity by anybody, and the newest by somebody
// other than me. Zero means nothing answered.
func prLastActivity(acts []forge.Activity, me string) (newest, newestNotMine int64) {
	for _, a := range acts {
		if a.When.IsZero() {
			continue
		}
		ms := a.When.UnixMilli()
		if ms > newest {
			newest = ms
		}
		// An activity the server named no user for cannot be shown to be
		// somebody else's, and reading it as theirs would let it reset a
		// clock that measures how long they have waited on me.
		if a.Actor.Name != "" && a.Actor.Name != me && ms > newestNotMine {
			newestNotMine = ms
		}
	}
	return newest, newestNotMine
}

// notifWaiting is the rows nothing has happened on for too long, worst first.
//
// A row still in the change list is not waiting on anybody: it moved, and
// reading it is the next move. Two thresholds, because you should answer faster
// than you can expect somebody else to. Jira is deliberately out of scope -- a
// backlog ticket assigned to you is quiet by nature, not stalled, and telling
// the two apart needs statusCategory.
func notifWaiting(order []*notifRow, seen, ping map[string]int64, nowMS int64, stale map[string]int64) []*notifRow {
	var out []*notifRow
	for _, r := range order {
		if r.kind != "pr" || r.updated == 0 {
			continue
		}
		// Read off the activity clock as well as the server's stamp, for the
		// reason the baseline below is: Bitbucket does not bump updatedDate
		// for a comment, so a row discussed since you last looked has a
		// stamp that says it has not moved. Judging the skip on updated
		// alone would leave such a row in "waiting" while the change list
		// -- which reads the same maximum -- had already claimed it, and it
		// would be reported twice.
		if notifLatest(r) > seen[r.key] {
			continue
		}
		pinged := ping[r.key]
		_, quiet := prQuietSince(r.ball, r.updated, r.newest, r.newestNotMine, pinged, nowMS)
		if quiet < stale[r.ball] {
			continue
		}
		e := *r
		e.doc = cloneOrdered(r.doc).set("quiet_ms", quiet).set("pinged", isoMillis(pinged))
		e.quiet, e.pinged = quiet, pinged
		out = append(out, &e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].quiet > out[j].quiet })
	return out
}

func cloneOrdered(o *ordered) *ordered {
	c := newOrdered()
	for _, k := range o.Keys() {
		raw, _ := o.Raw(k)
		c.setRaw(k, raw)
	}
	return c
}

// prunePings drops marks whose entity has moved since: the chase worked, or it
// is moot. Only rows in scope can be judged -- a mark on something notif is not
// looking at is not stale, it is unobserved -- so an out-of-scope key is left.
func prunePings(ping map[string]int64, rows map[string]*notifRow) []string {
	var dead []string
	for k, when := range ping {
		if r, ok := rows[k]; ok && r.updated > when {
			dead = append(dead, k)
		}
	}
	for _, k := range dead {
		delete(ping, k)
	}
	return dead
}

// threadStats counts a pull request's open threads by who is on the hook.
//
// Resolution is a disjunction: Bitbucket splits it across state and
// threadResolved and the two disagree in the wild, so both are read. A thread of
// mine counts as answered the moment anybody else speaks anywhere in it, at any
// depth -- answered is not the same as correct, but a report cannot judge that,
// and a chase line must not claim a silence that is not there.
func threadStats(comments []forge.Comment, me string) (mine, blockers, theirs int) {
	for _, c := range comments {
		// Resolution was a disjunction here -- Bitbucket splits it across
		// `state` and `threadResolved` and the two disagree in the wild. The
		// adapter collapses both into Resolved, which is where that knowledge
		// belongs: it is a fact about one server's payload.
		if c.Resolved {
			continue
		}
		if c.Author.Name != me {
			theirs++
			continue
		}
		// Answered is not the same as correct, but a report cannot judge that
		// -- and a chase line must not claim a silence that is not there. Any
		// depth counts, which is why this recurses rather than reading the
		// first level.
		if repliedToByAnyoneElse(c.Replies, me) {
			continue
		}
		mine++
		if c.Severity == "BLOCKER" {
			blockers++
		}
	}
	return mine, blockers, theirs
}

// repliedToByAnyoneElse reports whether anybody other than me has spoken
// anywhere beneath this comment, at any depth.
func repliedToByAnyoneElse(replies []forge.Comment, me string) bool {
	for _, r := range replies {
		if r.Author.Name != "" && r.Author.Name != me {
			return true
		}
		if repliedToByAnyoneElse(r.Replies, me) {
			return true
		}
	}
	return false
}

func notifNotes(mine, blockers, theirs int, ball string) []string {
	plural := func(n int) string {
		if n == 1 {
			return ""
		}
		return "s"
	}
	if ball == "them" {
		if blockers > 0 {
			return []string{fmt.Sprintf("%d blocker%s of yours unanswered", blockers, plural(blockers))}
		}
		if mine > 0 {
			return []string{fmt.Sprintf("%d thread%s of yours unanswered", mine, plural(mine))}
		}
		return nil
	}
	if theirs > 0 {
		return []string{fmt.Sprintf("%d open thread%s from others", theirs, plural(theirs))}
	}
	return nil
}

// notifActivityLimit is one page of a pull request's activity feed. One page
// only: a long pull request undercounts, biasing toward "nothing open" -- and
// the baseline reads the same page, so raising it here raises both.
const notifActivityLimit = 100

// notifBaselines fills in the activity clock on every row that needs one.
//
// Only the candidates: a row whose own updated already outruns its mark is in
// the change list whatever the activity says, so asking would buy nothing and
// cost a request per row. What is left is exactly the set notifWaiting is about
// to judge, which is what keeps this bounded by the scope rather than by a cap
// somebody has to choose. The trade-off: a skipped row has no activity clock,
// so --seen marks it at updated, and if it was pushed to AND then commented on
// it is reported once more before the next --seen writes the activity stamp.
//
// A forge with no activity stream, or a fetch that fails, leaves the clock at
// zero and every reader falls back to updated -- the report is then exactly
// what it was before this existed. A baseline is not worth failing a read for.
func (e *Env) notifBaselines(ctx context.Context, rows []*notifRow, seen map[string]int64, me string) {
	codes := notifCodes{}
	for _, r := range rows {
		if r.kind != "pr" || r.updated == 0 || r.updated > seen[r.key] {
			continue
		}
		code := codes.of(e, r)
		if code == nil {
			continue
		}
		reader, ok := code.(forge.ActivityReader)
		if !ok {
			continue
		}
		pr, err := ref.Parse(r.key)
		if err != nil {
			continue
		}
		acts, err := reader.Activities(ctx, forge.ParseRepoRef(pr.Path), pr.ID, notifActivityLimit)
		if err != nil {
			continue
		}
		r.acts = acts
		r.newest, r.newestNotMine = prLastActivity(acts, r.login(me))
		// After the keys the document has always carried, so a consumer
		// reading by position is unaffected; omitted entirely when nothing
		// answered, because a zero here would read as the epoch.
		if r.newest != 0 {
			r.doc.set("activity", isoMillis(r.newest))
		}
	}
}

// notifCodes is one code adapter per organisation a scan's rows were read
// from, opened the first time a row of that organisation needs one. A row
// read from another bound organisation's host is asked about on that host:
// the acting host holds a different pull request under the same number.
//
// Keyed by the organisation's NAME, not by its *Env: bound() hands out a
// fresh copy per call, so two rows of one organisation carry two pointers,
// and a pointer key would open an adapter per row.
type notifCodes map[string]forge.Code

func (c notifCodes) of(acting *Env, r *notifRow) forge.Code {
	e := acting
	if r.org != nil {
		e = r.org
	}
	org := ""
	if res := e.Cfg.Resolution; res != nil {
		org = res.Org
	}
	if code, ok := c[org]; ok {
		return code
	}
	code, _, err := e.code(config.RoleCode)
	if err != nil {
		code = nil
	}
	c[org] = code
	return code
}

// login is the account a row's activity is measured against: its own
// host's, when it was read from another organisation's.
func (r *notifRow) login(acting string) string {
	if r.org != nil {
		return r.me
	}
	return acting
}

// notifEnrich fills in the notes on waiting rows.
//
// It costs no request of its own: notifBaselines already fetched every
// candidate's activity feed, and the comment threads are the COMMENTED subset
// of it. A row that has none -- a forge with no activity stream, or a fetch
// that failed -- falls back to asking for the comments directly, which is what
// this always did. That fallback is the one path that still costs requests:
// one per waiting row, uncapped since the cap of eight went, so a forge
// without an activity feed pays a request for every row past the threshold
// rather than for the worst eight. A failure is not an error: the row is still
// right about its bucket, it just says less, so the fetch degrades in silence.
func (e *Env) notifEnrich(ctx context.Context, rows []*notifRow, me string) {
	codes := notifCodes{}
	for _, r := range rows {
		if r.kind != "pr" {
			continue
		}
		comments := forge.CommentsOf(r.acts)
		if r.acts == nil {
			pr, err := ref.Parse(r.key)
			if err != nil {
				continue
			}
			code := codes.of(e, r)
			if code == nil {
				continue
			}
			comments, err = code.Comments(ctx, forge.ParseRepoRef(pr.Path), pr.ID, notifActivityLimit)
			if err != nil {
				continue
			}
		}
		mine, blockers, theirs := threadStats(comments, r.login(me))
		notes := notifNotes(mine, blockers, theirs, r.ball)
		if notes == nil {
			// Set even when empty: Python assigns the list unconditionally, so
			// an enriched row carries the key and an unreachable one does not.
			notes = []string{}
		}
		r.notes = notes
		r.doc.set("notes", notes)
	}
}

// notifScan is one reading of everything `antler log` reports on, with NOTHING
// written: the state as loaded, every row in scope, and the two halves of the
// report already decided.
//
// It is the half of runNotif a TUI notifications section shares (#127), split
// out so the section is this report rather than a second implementation of it.
// What it leaves to runNotif is everything that writes -- pruning a ping whose
// entity has moved, and --seen -- because a notifications section is the one
// screen whose whole content IS the marks: if loading it pruned or marked, one
// visit would change what the next `antler log` says.
type notifScan struct {
	st      *state.State
	path    string
	order   []*notifRow
	rows    map[string]*notifRow
	seen    map[string]int64
	ping    map[string]int64
	changed []*notifRow
	waiting []*notifRow
	// watching is the watch list this scan read: all of it, or -- in an
	// --all-orgs block -- the part that block owns.
	watching []string
}

// them and mine are the waiting rows split by who owes the next move.
func (s *notifScan) them() []*notifRow { return s.byBall("them") }
func (s *notifScan) mine() []*notifRow { return s.byBall("me") }

func (s *notifScan) byBall(ball string) []*notifRow {
	var out []*notifRow
	for _, r := range s.waiting {
		if r.ball == ball {
			out = append(out, r)
		}
	}
	return out
}

// notifRead is notifScan's constructor. Every read goes through loadState, so
// a v1 ledger migrates in memory exactly as it does for a plain run -- and
// reaches disk only if the caller saves, which this never does.
func (e *Env) notifRead(ctx context.Context, flags flagLookup, limit int, stale map[string]int64) (*notifScan, error) {
	path := state.Path()
	st := e.loadState(path)
	// Who "me" is, is the adapter's question: Bitbucket has no /myself and
	// reads the login off a response header, GitLab has /user. bbUsername knew
	// the first and only the first, which is half of why #57 was open.
	code, _, err := e.code(config.RoleCode)
	if err != nil {
		return nil, err
	}
	who, err := code.Me(ctx)
	me := who.Name
	if err != nil {
		return nil, err
	}
	watching := e.notifBlockWatch(st.Watch())
	order, rows, err := e.notifCollect(ctx, flags, limit, watching, me)
	if err != nil {
		return nil, err
	}
	seen := st.Seen()
	// Before the change list, not after it: what the activity clock decides
	// is which of the two halves of this report a row belongs to, and the
	// change list is the first of them to ask. It reads only the rows the
	// change list would otherwise drop, so a busy day costs no more requests
	// than the waiting section used to.
	e.notifBaselines(ctx, order, seen, me)

	var changed []*notifRow
	for _, r := range order {
		mark, known := seen[r.key]
		switch {
		case !known:
			r.change = "NEW"
		case notifLatest(r) > mark:
			r.change = "UPD"
		default:
			continue
		}
		r.doc.set("change", r.change)
		changed = append(changed, r)
	}
	// Sorted on the clock the row was CLAIMED by, not on the server's stamp:
	// a row listed because of this morning's comment belongs at the top of
	// what changed, not at the bottom under a pull request pushed to last
	// week. The document's own `updated` key is untouched and stays the
	// server's.
	sort.SliceStable(changed, func(i, j int) bool { return notifLatest(changed[i]) > notifLatest(changed[j]) })

	nowMS := time.Now().UnixMilli()
	ping := st.Ping()
	waiting := notifWaiting(order, seen, ping, nowMS, stale)
	if len(waiting) > 0 {
		e.notifEnrich(ctx, waiting, me)
	}
	return &notifScan{st: st, path: path, order: order, rows: rows, seen: seen, ping: ping,
		changed: changed, waiting: waiting, watching: watching}, nil
}

func runNotif(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	// Validated -- and able to fail on a bad --stale -- before any request.
	stale, err := env.staleMS(flags)
	if err != nil {
		return err
	}
	scan, err := env.notifRead(ctx, flags, flags.Int("limit"), stale)
	if err != nil {
		return err
	}
	st, path, order, rows, seen, ping := scan.st, scan.path, scan.order, scan.rows, scan.seen, scan.ping
	changed, waiting := scan.changed, scan.waiting
	them, mine := scan.them(), scan.mine()

	// A mark whose entity has since moved has done its job; drop it before the
	// ledger accumulates. This is the only write on a plain antler log run,
	// and it takes the seen marks' isatty gate (#253): a piped or --json run
	// is a program -- a poller reads it this way -- and pruning there
	// consumed the person's "tell me when this moves" before they had read
	// it. Delaying the prune costs nothing; the next terminal run does it.
	if dead := prunePings(ping, rows); len(dead) > 0 && env.IsTTY {
		for _, k := range dead {
			st.DeletePing(k)
		}
		st.Save(path, env.Stderr)
	}

	// --seen is an explicit instruction, so unlike MarkSeen it applies whatever
	// the output is going to be -- including --json and a pipe.
	if flags.Bool("seen") {
		for _, r := range order {
			// Python assigns max(existing, updated) for every key in scope,
			// which adds one that was never marked even when its stamp is
			// lower than nothing.
			//
			// The stamp written is notifLatest, NOT updated: the change list
			// claims a row on that same maximum, so marking the server's
			// stamp would leave a row made UPD by a comment above its own
			// mark for ever -- --seen would print "marked 8 entities seen"
			// and the very next run would report it again, with no way out
			// short of the pull request being pushed to.
			if latest := notifLatest(r); latest > seen[r.key] {
				st.SetSeen(r.key, latest)
			} else if _, known := seen[r.key]; !known {
				st.SetSeen(r.key, r.updated)
			}
		}
		st.Save(path, env.Stderr)
	}

	if env.Opts.JSON {
		hours := newOrdered()
		for _, ball := range []string{"them", "me"} {
			hours.set(ball, rawFloat(render.PyFloat(float64(stale[ball])/3600000.0)))
		}
		payload := newOrdered().
			set("changed", docsOf(changed)).
			set("waiting", docsOf(waiting)).
			set("in_scope", len(order)).
			// The block's own watches under --all-orgs, and the whole list
			// otherwise: the same list the summary line counts, so a
			// consumer summing it across groups counts each watch once.
			set("watching", scan.watching).
			set("state", path).
			set("stale_hours", hours)
		body, err := payload.MarshalJSON()
		if err != nil {
			return err
		}
		if handled, err := render.EmitRaw(env.Stdout, body, true); handled {
			return err
		}
	}

	out, p := env.Stdout, env.painter()
	fmt.Fprintf(out, "\n%d change(s) since last seen; %d on others, %d on you; %d in scope, %d watched\n",
		len(changed), len(them), len(mine), len(order), len(scan.watching))
	if len(changed) == 0 {
		fmt.Fprintf(out, "\n  (nothing new)\n")
	}
	for _, r := range changed {
		colour := "yellow"
		if r.change == "NEW" {
			colour = "green"
		}
		fmt.Fprintf(out, "\n  %s %-13s %s\n",
			p.Paint(fmt.Sprintf("%-4s", r.change), colour), r.label, env.notifTitle(r))
		// Ago on the same clock as the sort, for the same reason: "12d ago"
		// beside a row listed for today's comment is a wrong answer with no
		// error.
		fmt.Fprintf(out, "       %-13s %s\n", "", changedLine(r))
		fmt.Fprintf(out, "       %-13s %s\n", "", r.url)
	}

	printWaiting(out, p, "waiting on others", "WAIT", "yellow", them, stale["them"], env.notifTitle)
	printWaiting(out, p, "waiting on you", "YOU", "red", mine, stale["me"], env.notifTitle)

	if flags.Bool("seen") {
		word := "ies"
		if len(order) == 1 {
			word = "y"
		}
		fmt.Fprintf(out, "\n  marked %d entit%s seen\n", len(order), word)
	} else if len(changed) > 0 {
		// Under --all-orgs the hint repeats it: --seen alone marks only the
		// primary's block, which is not what was just read.
		if env.refRows {
			fmt.Fprintf(out, "\n  mark seen with:  antler log --seen --all-orgs\n")
		} else {
			fmt.Fprintf(out, "\n  mark seen with:  antler log --seen\n")
		}
	}
	if len(them) > 0 {
		// <slug>/<id> is the chase as one organisation types it. With more
		// than one bound, every organisation's code host could claim it and
		// the line would print a command that is refused as ambiguous, so it
		// names the row's ref -- the one spelling that routes.
		chase := them[0].ref
		if r := env.Cfg.Resolution; env.refRows || them[0].org != nil || (r != nil && len(r.Bound) > 1) {
			chase = them[0].key
		}
		fmt.Fprintf(out, "\n  chase one with:  antler log ping %s\n", render.Line(chase))
	}
	return nil
}

// printWaiting is one bucket of the waiting report. Silent when it is empty.
func printWaiting(out interface{ Write([]byte) (int, error) }, p render.Painter,
	heading, badge, colour string, rows []*notifRow, staleMS int64, title func(*notifRow) string) {
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(out, "\n  %s (quiet > %sh)\n", heading, trimFloat(float64(staleMS)/3600000.0))
	for _, r := range rows {
		fmt.Fprintf(out, "  %s %-13s %s\n",
			p.Paint(fmt.Sprintf("%-4s", badge), colour), r.label, title(r))
		fmt.Fprintf(out, "       %-13s %s\n", "", waitingLine(r))
		fmt.Fprintf(out, "       %-13s %s\n", "", r.url)
	}
}

// notifTitle is a row's title as its first line prints it. In an
// --all-orgs block, or on a row read from another organisation's server --
// a watch naming its source -- it follows the row's key, which is already a
// ref: the label beside it ("PR #7", "ABC-1") does not say which server it
// is on.
func (e *Env) notifTitle(r *notifRow) string {
	title := render.Trunc(render.Line(r.title), 58)
	if !e.refRows && r.org == nil {
		return title
	}
	return render.Line(r.key) + "  " + title
}

// waitingLine is the second line of a waiting row -- who, how long, the thread
// notes and the chase -- shared with the TUI's notifications section so the
// two say it in the same words.
func waitingLine(r *notifRow) string {
	bits := []string{str(rawString(r.doc, "who")), "quiet " + render.Dur(r.quiet)}
	bits = append(bits, r.notes...)
	if r.pinged != 0 {
		bits = append(bits, "pinged "+render.Ago(r.pinged))
	} else {
		bits = append(bits, "never pinged")
	}
	var kept []string
	for _, b := range bits {
		if b != "" {
			kept = append(kept, b)
		}
	}
	return strings.Join(kept, " · ")
}

// changedLine is a changed row's second line, shared the same way. Ago is on
// the clock the row was claimed by, for the reason runNotif gives.
func changedLine(r *notifRow) string {
	return fmt.Sprintf("%s · %s", str(rawString(r.doc, "detail")), render.Ago(notifLatest(r)))
}

// trimFloat is Python's "%g", which the heading uses so 48 does not print as
// 48.0 there while stale_hours in --json does.
func trimFloat(v float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%g", v), ".0")
}

func docsOf(rows []*notifRow) []*ordered {
	out := make([]*ordered, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.doc)
	}
	return out
}

func rawString(o *ordered, key string) any {
	raw, ok := o.Raw(key)
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
