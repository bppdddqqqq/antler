package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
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

// `antler status` is where things stand. `antler log` is what changed since you last
// looked. Both exist because they answer different questions, and a reader who
// wants one and is handed the other is reading a report that cannot answer
// them.
//
// **It never marks anything seen.** That is the seen_badges rule stated for a
// new command: a list says a thing moved, opening it says you read it. status
// is a list of lists, so it badges and does not write -- and because it never
// writes, it needs no isatty gate at all.

func statusRegistration() registration {
	return registration{
		spec: Spec{
			Name: "status",
			Flags: append(bbFlags(),
				Flag{Long: "--limit", Short: "-n", Kind: Int, DefInt: 20, Help: "at most N rows per section"},
				Flag{Long: "--waiting", Kind: Bool, Help: "add who each pull request waits on and how long it has been quiet (one request per pull request)"},
			),
		},
		help: "where things stand, across every role this organisation fills",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec,
				"where things stand, across every role this organisation fills", runStatus)
		},
	}
}

// statusSection is one heading and its rows. A section whose role this
// organisation does not fill is never built, rather than built empty: the
// role-driven rule from phase 1, applied to a command.
//
// Error is set when the read was ATTEMPTED and failed, and Rows is then empty:
// "could not ask" and "nothing for you" are different answers, and a report
// that drops the section reads as the second when it is the first. It is the
// server's own text, which the text report prints through render.Line.
type statusSection struct {
	Title string      `json:"title"`
	Rows  []statusRow `json:"rows"`
	Error string      `json:"error,omitempty"`
}

const statusIssuesTitle = "my open issues"

// statusCodeTitle heads the one section a failed code read becomes: the three
// code sections come off a single fetch, so when it fails none of them can say
// which of the three the failure belongs to.
const statusCodeTitle = "pull requests and reviews"

type statusRow struct {
	Key string `json:"key"`
	// Updated feeds the badge and nothing else: Badges compares it against the
	// mark, and a row with no timestamp badges as unchanged rather than as new.
	// Epoch milliseconds in here; --json writes it as ISO 8601 (MarshalJSON).
	Updated int64  `json:"updated"`
	Label   string `json:"label"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	URL     string `json:"url"`
	Badge   string `json:"badge,omitempty"`
	// Draft marks a draft pull request (#207), which status lists like any
	// other open one: "my open pull requests" leaving out the one being
	// written is the list being wrong, not tidy.
	Draft bool `json:"draft,omitempty"`
	// Waiting is set only under --waiting, and only on a pull-request row in
	// one of the code sections. A pointer, so every other row carries no key.
	Waiting *statusWaiting `json:"waiting,omitempty"`
}

// statusWaiting is who a pull request waits on and how long it has been quiet,
// by the rule `antler log` uses (prQuietSince). On is the value `log --json`
// calls `ball`. SinceMs and PingedMs are epoch milliseconds in here and
// QuietMs and StaleAfterMs durations; --json writes the first two as ISO 8601
// under `since` and `pinged` (MarshalJSON).
type statusWaiting struct {
	On           string `json:"on"`
	Who          string `json:"who,omitempty"`
	SinceMs      int64  `json:"sinceMs"`
	QuietMs      int64  `json:"quietMs"`
	PingedMs     int64  `json:"pingedMs,omitempty"`
	StaleAfterMs int64  `json:"staleAfterMs"`
}

// MarshalJSON writes the row's times as ISO 8601; see isoMillis. The wire
// struct repeats the fields in the order the document has always had them. It
// is a copy rather than an embedding because an embedded field's key would
// stay where it was declared and the shadowing field would land at the end.
func (r statusRow) MarshalJSON() ([]byte, error) {
	return marshalPlain(statusRowWire{r.Key, isoMillis(r.Updated), r.Label, r.Title, r.Detail, r.URL, r.Badge, r.Draft, r.Waiting})
}

// UnmarshalJSON reads MarshalJSON's document back, for the tests that decode
// what the command printed.
func (r *statusRow) UnmarshalJSON(b []byte) error {
	var w struct {
		statusRowWire
		Updated *string `json:"updated"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*r = statusRow{Key: w.Key, Label: w.Label, Title: w.Title, Detail: w.Detail, URL: w.URL, Badge: w.Badge, Draft: w.Draft, Waiting: w.Waiting}
	if w.Updated != nil {
		r.Updated = parseISOMillis(*w.Updated)
	}
	return nil
}

type statusRowWire struct {
	Key     string         `json:"key"`
	Updated any            `json:"updated"`
	Label   string         `json:"label"`
	Title   string         `json:"title"`
	Detail  string         `json:"detail"`
	URL     string         `json:"url"`
	Badge   string         `json:"badge,omitempty"`
	Draft   bool           `json:"draft,omitempty"`
	Waiting *statusWaiting `json:"waiting,omitempty"`
}

// MarshalJSON writes since and pinged as ISO 8601 where they were sinceMs and
// pingedMs, epoch numbers; quietMs and staleAfterMs are durations and keep
// their names and their numbers.
func (w statusWaiting) MarshalJSON() ([]byte, error) {
	out := statusWaitingWire{On: w.On, Who: w.Who, Since: isoMillis(w.SinceMs), QuietMs: w.QuietMs, StaleAfterMs: w.StaleAfterMs}
	if w.PingedMs != 0 {
		out.Pinged = isoMillis(w.PingedMs)
	}
	return marshalPlain(out)
}

func (w *statusWaiting) UnmarshalJSON(b []byte) error {
	var in struct {
		On           string  `json:"on"`
		Who          string  `json:"who"`
		Since        *string `json:"since"`
		QuietMs      int64   `json:"quietMs"`
		Pinged       *string `json:"pinged"`
		StaleAfterMs int64   `json:"staleAfterMs"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	*w = statusWaiting{On: in.On, Who: in.Who, QuietMs: in.QuietMs, StaleAfterMs: in.StaleAfterMs}
	if in.Since != nil {
		w.SinceMs = parseISOMillis(*in.Since)
	}
	if in.Pinged != nil {
		w.PingedMs = parseISOMillis(*in.Pinged)
	}
	return nil
}

type statusWaitingWire struct {
	On           string `json:"on"`
	Who          string `json:"who,omitempty"`
	Since        any    `json:"since"`
	QuietMs      int64  `json:"quietMs"`
	Pinged       any    `json:"pinged,omitempty"`
	StaleAfterMs int64  `json:"staleAfterMs"`
}

func runStatus(env *Env, spec Spec, flags flagLookup, args []string) error {
	// Before anything is read: with nothing resolved every section is left
	// out as "not filled", and the report used to say the organisation fills
	// no role and exit 0 -- on a machine with no organisation at all (E2).
	if env.Cfg.Resolution == nil {
		return resolutionFailure(env.Cfg)
	}
	ctx := context.Background()
	limit := flags.Int("limit")
	waiting := flags.Bool("waiting")
	var stale map[string]int64
	if waiting {
		// Read before any request, as `antler log` does.
		s, err := env.staleMS(flags)
		if err != nil {
			return err
		}
		stale = s
	}
	// Empty, not nil, so --json prints [] for an organisation with no
	// section rather than null (#208).
	sections := []statusSection{}
	// shown collects every row key a section above "watched" has already
	// printed, so a pinned PR or issue that is also open above never prints
	// twice -- the C2 finding. Built as sections are appended, never after,
	// which is what makes "the sections above" mean exactly that rather than
	// every section regardless of order.
	shown := map[string]bool{}
	addShown := func(sec *statusSection) {
		if sec == nil {
			return
		}
		sections = append(sections, *sec)
		for _, r := range sec.Rows {
			shown[r.Key] = true
		}
	}

	// failed is the titles of the sections whose read was attempted and did
	// not answer, kept to say so in the exit status once the report is out.
	var failed []string
	var firstErr error
	fail := func(title string, err error) {
		addShown(&statusSection{Title: title, Rows: []statusRow{}, Error: err.Error()})
		failed = append(failed, title)
		if firstErr == nil {
			firstErr = err
		}
	}
	if sec, err := env.statusIssues(ctx, limit); err != nil {
		fail(statusIssuesTitle, err)
	} else {
		addShown(sec)
	}
	if mine, reviews, reviewed, err := env.statusCode(ctx, flags, limit, waiting, stale); err != nil {
		fail(statusCodeTitle, err)
	} else {
		addShown(mine)
		addShown(reviews)
		addShown(reviewed)
	}
	if sec := env.statusWatched(shown); sec != nil {
		sections = append(sections, *sec)
	}

	// Badged from the marks, in ONE state read for the whole report -- and
	// never written back. state.Badges reads; (*Env).markSeen is the one
	// that writes, and this command does not call it.
	badgeAll(env, sections)

	// A section with nothing in it is built with nil rows, which marshal as
	// null; every other list antler emits is [], because an agent's .rows[]
	// errors on null (#208).
	for i := range sections {
		if sections[i].Rows == nil {
			sections[i].Rows = []statusRow{}
		}
	}

	// The report prints whole whatever failed, and the exit status then says
	// it was partial -- the rule --all-orgs follows for one organisation
	// failing -- because an agent reads the exit code, and a zero beside a
	// section that never answered is the silence this exists to end. It wraps
	// the first failure, so an unreachable host still exits 3.
	var incomplete error
	if firstErr != nil {
		incomplete = &statusIncompleteError{titles: failed, err: firstErr}
	}
	if handled, err := render.Emit(env.Stdout, sections, env.Opts.JSON); handled {
		if err != nil {
			return err
		}
		return incomplete
	}
	if len(sections) == 0 {
		// Not a failure -- the organisation is fine, there is just nothing
		// here status reads -- but not a dead end either: it names the fix.
		fmt.Fprintf(env.Stdout, "\nthis organisation fills no role status can report on: status reads the issues and code roles\n"+
			"  %-40s antler context\n  %-40s antler setup\n",
			"see what it fills:", "connect a tracker or a code host to it:")
		return nil
	}
	for _, s := range sections {
		fmt.Fprintf(env.Stdout, "\n%s\n\n", s.Title)
		if s.Error != "" {
			fmt.Fprintf(env.Stdout, "  could not be read: %s\n", render.Line(s.Error))
			continue
		}
		if len(s.Rows) == 0 {
			fmt.Fprintln(env.Stdout, "  (nothing)")
			continue
		}
		for _, r := range s.Rows {
			badge := "    "
			if r.Badge != "" {
				badge = fmt.Sprintf("%-4s", r.Badge)
			}
			fmt.Fprintf(env.Stdout, "  %s %-14s %s\n", badge, r.Label, render.Trunc(render.Line(r.Title), 58))
			detail := r.Detail
			if r.Waiting != nil {
				detail += " · quiet " + render.Dur(r.Waiting.QuietMs)
			}
			fmt.Fprintf(env.Stdout, "       %-14s %s\n", "", detail)
		}
	}
	fmt.Fprintf(env.Stdout, "\n  what changed since you last looked:  antler log\n")
	return incomplete
}

// statusIncompleteError is the exit status of a report with a section that
// could not be read. Unwrap hands back the first failure so exitStatus still
// tells an unreachable host (3) from any other (1).
type statusIncompleteError struct {
	titles []string
	err    error
}

func (e *statusIncompleteError) Error() string {
	return "status is incomplete: could not read " + strings.Join(e.titles, ", ")
}

func (e *statusIncompleteError) Unwrap() error { return e.err }

// roleFilled is whether this organisation fills a role at all. It is the one
// line between "not configured", which status leaves out without a word, and
// a read that was attempted: source() answers an unfilled role with an
// untyped error, so a caller deciding by err != nil would take every failure
// for an absence.
func (e *Env) roleFilled(role config.Role) bool {
	if e.Cfg.Resolution == nil {
		return false
	}
	_, ok := e.Cfg.Resolution.Source(role)
	return ok
}

// statusIssues is my open issues, by status. nil when this organisation fills
// no issues role.
func (e *Env) statusIssues(ctx context.Context, limit int) (*statusSection, error) {
	if !e.roleFilled(config.RoleIssues) {
		return nil, nil
	}
	src, iss, err := e.statusIssueList(ctx, limit)
	if err != nil {
		return nil, err
	}
	sec := &statusSection{Title: statusIssuesTitle}
	for _, i := range iss {
		sec.Rows = append(sec.Rows, statusRow{
			Key:     issueRefKey(src, i.Key),
			Label:   i.Key,
			Title:   i.Summary,
			Detail:  i.Status,
			URL:     e.jiraURL(i.Key),
			Updated: state.Epoch(i.Updated),
		})
	}
	// By status, so the shape of the day is readable at a glance rather than
	// by date order nobody asked for.
	sort.SliceStable(sec.Rows, func(a, b int) bool { return sec.Rows[a].Detail < sec.Rows[b].Detail })
	return sec, nil
}

// statusIssueList is the read half of statusIssues: my open issues, as the
// tracker returned them, and the source their keys belong to. The TUI's
// Overview reads its My issues through this, so the widget and `antler
// status` can never list different issues.
func (e *Env) statusIssueList(ctx context.Context, limit int) (config.Source, []tracker.Issue, error) {
	src, err := e.issuesSource()
	if err != nil {
		return config.Source{}, nil, err
	}
	// antler mine's own worklist (pkg/client's MineFilter): the same JQL as ever on a
	// tracker that speaks it, and the structured "mine, open" filter on a
	// GitLab or GitHub one, which used to be refused and the section dropped.
	_, iss, _, _, err := e.searchIssues(ctx, pkgclient.MineFilter(false, "", ""), limit)
	if err != nil {
		return config.Source{}, nil, err
	}
	return src, iss, nil
}

// statusCode is my pull requests and the reviews waiting on me: two sections
// from one fetch, because both come off the same listing. Under --waiting it
// is three, the third being the reviews I have played my move on, and every
// row it lists carries a waiting object -- one activity request each.
func (e *Env) statusCode(ctx context.Context, flags flagLookup, limit int, waiting bool, stale map[string]int64) (*statusSection, *statusSection, *statusSection, error) {
	if !e.roleFilled(config.RoleCode) {
		return nil, nil, nil, nil
	}
	src, err := e.codeSource()
	if err != nil {
		return nil, nil, nil, err
	}
	code, _, err := e.code(config.RoleCode)
	if err != nil {
		return nil, nil, nil, err
	}
	me, listed, err := e.statusPRList(ctx, code, flags, limit)
	if err != nil {
		return nil, nil, nil, err
	}

	mine := &statusSection{Title: "my open pull requests"}
	reviews := &statusSection{Title: "reviews waiting on me"}
	var reviewed *statusSection
	var reader forge.ActivityReader
	var pings map[string]int64
	now := time.Now().UnixMilli()
	if waiting {
		reviewed = &statusSection{Title: "reviewed, waiting on them"}
		// No feed is not an error: the quiet time falls back to updated.
		reader, _ = code.(forge.ActivityReader)
		// A read through the one migration funnel; status never writes.
		pings = e.loadState(state.Path()).Ping()
	}
	for _, l := range listed {
		ref, pr := l.Repo, l.PR
		ball, who := prBall(pr, me)
		detail := fmt.Sprintf("%s · %s · %s", ref.Slug(), approvalText(pr.Reviewers), ballText(ball, who))
		if pr.Draft {
			detail = "draft · " + detail
		}
		row := statusRow{
			Key:     prRefKey(src, ref.String(), pr.ID),
			Label:   fmt.Sprintf("PR #%d", pr.ID),
			Title:   pr.Title,
			Detail:  detail,
			URL:     pr.URL,
			Updated: pr.Updated.UnixMilli(),
			Draft:   pr.Draft,
		}
		var sec *statusSection
		switch {
		case pr.Author.Name == me:
			sec = mine
		case ball == "me":
			// Not mine, and the ball is with me: that is a review waiting.
			sec = reviews
		case waiting && prHasReviewer(pr, me):
			// Not mine, I review it, and I have played my move.
			sec = reviewed
		default:
			continue
		}
		if waiting {
			row.Waiting = statusWaitingFor(ctx, reader, ref, pr, ball, who, me, pings[row.Key], now, stale[ball])
		}
		sec.Rows = append(sec.Rows, row)
	}
	return mine, reviews, reviewed, nil
}

// listedPR is one pull request statusPRList listed, and the repository it
// was listed from.
type listedPR struct {
	Repo forge.RepoRef
	PR   forge.PullRequest
}

// statusPRList is the read half of statusCode: who I am, and every draft or
// open pull request of every repository the code role covers here, in
// listing order. The TUI's Overview reads its My PRs through this, so the
// widget and `antler status` list the same pull requests.
func (e *Env) statusPRList(ctx context.Context, code forge.Code, flags flagLookup, limit int) (me string, listed []listedPR, err error) {
	who, err := code.Me(ctx)
	if err != nil {
		return "", nil, err
	}
	project := e.bbProject(flags.String("project"))
	repos, err := e.bbRepos(flags)
	if err != nil {
		return "", nil, err
	}
	for _, repo := range repos {
		ref := forge.ParseRepoRef(repoLabel(project, repo))
		// draft+open, not open: open excludes drafts on every host, so a draft
		// was never in "my open pull requests", never a review waiting, and
		// never given a waiting clock -- while `pr list --json` listed it (#207).
		prs, err := code.PRs(ctx, ref, forge.PRFilter{State: "draft+open", Limit: limit})
		if err != nil {
			return "", nil, err
		}
		for _, pr := range prs {
			listed = append(listed, listedPR{Repo: ref, PR: pr})
		}
	}
	return who.Name, listed, nil
}

// prHasReviewer is whether me is among a pull request's reviewers. prBall
// cannot say it: it answers "them" both for a reviewer who has played and for
// somebody who is not a reviewer at all.
func prHasReviewer(pr forge.PullRequest, me string) bool {
	for _, r := range pr.Reviewers {
		if r.User.Name == me {
			return true
		}
	}
	return false
}

// statusWaitingFor is one row's waiting object. It costs one activity request
// when the code host has a feed; a host without one, or a fetch that fails,
// falls back to updated, as `antler log` does -- a quiet time is not worth
// failing a read for.
func statusWaitingFor(ctx context.Context, reader forge.ActivityReader, repo forge.RepoRef, pr forge.PullRequest,
	on, who, me string, pinged, now, staleAfter int64) *statusWaiting {
	var newest, newestNotMine int64
	if reader != nil {
		if acts, err := reader.Activities(ctx, repo, strconv.FormatInt(pr.ID, 10), notifActivityLimit); err == nil {
			newest, newestNotMine = prLastActivity(acts, me)
		}
	}
	since, quiet := prQuietSince(on, pr.Updated.UnixMilli(), newest, newestNotMine, pinged, now)
	return &statusWaiting{On: on, Who: who, SinceMs: since, QuietMs: quiet, PingedMs: pinged, StaleAfterMs: staleAfter}
}

// ballText says whose move it is in words, because "them" is not a name.
func ballText(ball, who string) string {
	if ball == "me" {
		return "your move"
	}
	if who == "" {
		return "their move"
	}
	return who + "'s move"
}

// statusWatched is whatever has been pinned with `antler log watch`, minus
// whatever a section above it already printed -- shown carries every row key
// "my open issues", "my open pull requests", "reviews waiting on me" and
// "reviewed, waiting on them" (present only under --waiting) have already
// shown this run, collected by the caller in that order. A pinned PR
// that is also open there has nothing left to say twice.
//
// A pinned PR that has since merged or been declined is not filtered here:
// this command fetches PRs in the OPEN state alone (statusCode's
// forge.PRFilter), so a merged one is never among the rows shown fetches,
// and re-fetching one PR at a time just to answer "is this still open" is a
// request status must not add. What "shown" already excludes is every open
// PR this run's one listing found -- which is everything status can know
// without asking again.
func (e *Env) statusWatched(shown map[string]bool) *statusSection {
	st := e.loadState(state.Path())
	watched := st.Watch()
	if len(watched) == 0 {
		return nil
	}
	sec := &statusSection{Title: "watched"}
	for _, k := range watched {
		if shown[k] {
			continue
		}
		sec.Rows = append(sec.Rows, statusRow{Key: k, Label: e.watchedLabel(k), Detail: "watched"})
	}
	// Every watched key may have been shown above, or the org may fill no
	// issues/code role at all: either way an empty section here reads as "you
	// watch nothing", which is wrong when the ledger is not empty. Report
	// nothing rather than a hollow section.
	if len(sec.Rows) == 0 {
		return nil
	}
	return sec
}

// watchedLabel names a pinned ref the way a person reads it: a pull request
// or merge request by number and repository path, an issue by its key. A key
// that does not parse -- pinned before internal/ref existed, or hand-edited --
// degrades to the raw key rather than failing the read.
//
// It is a method, not a free function, because a GitLab issue wears the same
// "#" a change request does everywhere else and the grammar alone cannot
// tell them apart -- only the source can. show.go's dispatch on a typed ref
// carries the identical guard for the identical reason; see issueRefOnGitLab.
// Without it, a watched GitLab issue key mints as ref.PR and this prints
// "PR #42 · acme/widgets" for a ticket.
func (e *Env) watchedLabel(key string) string {
	r, err := ref.Parse(key)
	if err != nil {
		return key
	}
	// Asked of every bound organisation, not only the acting one: a watched
	// issue on another organisation's GitLab is an issue too.
	if role, local := e.notifRole(r); role == config.RoleIssues && r.Kind == ref.PR {
		return local
	}
	switch r.Kind {
	case ref.PR:
		return fmt.Sprintf("PR #%s · %s", r.ID, r.Path)
	case ref.MR:
		return fmt.Sprintf("MR !%s · %s", r.ID, r.Path)
	default:
		return r.ID
	}
}

// badgeAll annotates every row from the seen marks, in one state read.
//
// state.Badges READS. (*Env).markSeen writes, and nothing in this file calls
// it -- which is the whole reason status needs no isatty gate. It reads
// through env.loadState rather than state.Load directly, the same as every
// other badge site, so a v1-spelled mark matches the v2-spelled key a row
// mints without status needing its own migration logic.
func badgeAll(env *Env, sections []statusSection) {
	var rows []state.Row
	for _, s := range sections {
		for _, r := range s.Rows {
			rows = append(rows, state.Row{Key: r.Key, Updated: r.Updated})
		}
	}
	if len(rows) == 0 {
		return
	}
	badges := state.Badges(env.loadState(state.Path()), rows)
	i := 0
	for si := range sections {
		for ri := range sections[si].Rows {
			if i < len(badges) {
				sections[si].Rows[ri].Badge = strings.TrimSpace(string(badges[i]))
			}
			i++
		}
	}
}
