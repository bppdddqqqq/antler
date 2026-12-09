package tui

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
)

// The code-host screens. Every one of them reads forge.Code and renders the
// normalised model, so nothing here can tell a Bitbucket source from a GitLab
// one -- amendment A1. The file is named for the system a person is looking
// at, not for the adapter answering, and the only Bitbucket-shaped thing left
// in it is the vocabulary of PR_STATES, which is the user's own.

// prColumns is a pull-request list: the id, its state, the badge, then the
// title in whatever room is left.
//
// The badge column is automatic -- sized to the widest badge actually in this
// list -- so a list with nothing urgent in it does not spend ten columns
// saying so, and one with a long badge still lines up.
//
// The id carries a MinWidth rather than a Width: `#823` is the one cell a
// reader retypes into `antler pr <id>` or a browser, so a longer id must grow
// the column rather than lose a digit to an ellipsis.
var prColumns = []column{
	{Name: "id", MinWidth: 6},
	{Name: "state", Width: 8},
	{Name: "badge"},
	{Name: "title"},
}

// prRows formats a pull-request list: id, state, badge, title -- plus the
// badge's style.
//
// It formats nothing: it says what is in each cell and prColumns says how wide
// each one is. The truncation that used to live here is renderCells' now,
// which is why the width parameter is gone -- a row cannot know the pane's
// width, and the one caller was passing 0 anyway.
//
// me may be empty: the identity lookup is a network call and is allowed to
// fail. Every badge that does not depend on it still renders; what must never
// happen is the opposite, since guessing that an unidentified user is a
// reviewer would put "review" on someone else's pull request.
func prRows(prs []forge.PullRequest, me string) []listRow {
	if len(prs) == 0 {
		return []listRow{{Cells: []string{"  no pull requests"}, Style: "dim"}}
	}
	out := make([]listRow, 0, len(prs))
	for _, pr := range prs {
		text, styleN := badge(pr, me)
		state := pr.State
		if pr.Draft {
			state = "draft"
		}
		out = append(out, listRow{
			Cells:   []string{fmt.Sprintf("#%d", pr.ID), state, text, pr.Title},
			Payload: pr,
			Style:   styleN,
		})
	}
	return out
}

// ---------- the menu ----------

// bitbucketMenuScreen is the code host's own root: the repositories the
// configuration names, plus a way to list the rest.
//
// The repositories come from Options, resolved by the caller. Discovering them
// here would be a second answer to a question internal/cli already answers
// with a flag > user config > built-in precedence, and the two would disagree
// the first time somebody passed --repo.
func bitbucketMenuScreen(c *cache, opts Options) Screen {
	var rows []listRow
	// A code host naming no repository has no pull-request rows to offer,
	// so its first row says so where they would be, and the cursor lands on
	// it: its detail is the command that configures one (Options.NoRepos).
	// The program used to refuse to start instead, saying "or pass --repo",
	// which antler tui refuses without --pr (E4).
	if opts.NoRepos != "" {
		rows = append(rows, listRow{Cells: []string{"No repository configured"}, Style: "warn", Payload: noReposPick{opts.NoRepos}})
	}
	rows = append(rows, listRow{Cells: []string{"Repos in the project"}, Payload: menuRow{go_: "repos"}})
	for _, r := range opts.Repos {
		rows = append(rows,
			listRow{Cells: []string{"PRs       " + r.String()}, Payload: menuRow{go_: "prs", repo: r}},
			listRow{Cells: []string{"Branches  " + r.String()}, Payload: menuRow{go_: "branches", repo: r}})
	}
	return Screen{
		org:    opts.Org,
		Name:   "bb-menu",
		Title:  hostWords(opts.Code).Product,
		rowsFn: func() []listRow { return rows },
		onSelect: func(payload any, _ int) (detail, detailFetch) {
			if p, ok := payload.(noReposPick); ok {
				return detail{Title: "No repository", Text: noReposDetail(p.command)}, nil
			}
			return detail{}, nil
		},
		onEnter: func(payload any) tea.Cmd {
			// The command on the status line, whole: the pane wraps it at
			// its own width, and `y` copies what the status line offers.
			if p, ok := payload.(noReposPick); ok {
				return say(p.command)
			}
			r, ok := payload.(menuRow)
			if !ok {
				return nil
			}
			switch r.go_ {
			case "repos":
				return push(reposScreen(c, opts))
			case "prs":
				// all-open, not open: a draft is still something you are
				// working on, and a menu that hid them would make the drafts
				// filter the only way to find your own unfinished work.
				return push(prsScreen(c, opts, r.repo, "all-open"))
			case "branches":
				return push(branchesScreen(c, opts, r.repo))
			}
			return nil
		},
	}
}

// menuRow is a static menu row: where it goes, and for which repository.
type menuRow struct {
	go_  string
	repo forge.RepoRef
}

// noReposPick is the code menu's row for a code host naming no repository,
// carrying the command that configures one.
type noReposPick struct{ command string }

// noReposDetail is that row's detail: what is missing, why it matters here,
// and the command, on a line of its own so it can be read whole where the
// pane is wide enough.
func noReposDetail(command string) string {
	return "This organisation's code host is configured, but no repository of it is, " +
		"so there are no pull requests or branches to list. Add one with:\n\n" +
		render.Line(command) + "\n\n" +
		"then start antler tui again. Enter puts the command on the status line, where y copies it."
}

// push, replace and say are the three things a screen callback can ask the
// model to do. They exist as helpers because a callback runs while the model
// is a value being updated and may not mutate it -- so every one of them
// returns a message instead.
func push(s Screen) tea.Cmd    { return func() tea.Msg { return pushMsg{screen: s} } }
func replace(s Screen) tea.Cmd { return func() tea.Msg { return replaceMsg{screen: s} } }
func say(text string) tea.Cmd  { return func() tea.Msg { return statusMsg{text: text} } }

// ---------- repos ----------

// repoColumns is the repository list: the slug, then the human name in
// whatever room is left.
//
// The slug carries a MinWidth rather than a Width: it is the one cell a
// reader retypes into `antler pr` or a browser, and a slug longer than 28 must
// grow the column rather than lose its tail to an ellipsis.
var repoColumns = []column{
	{Name: "slug", MinWidth: 28},
	{Name: "name"},
}

func reposScreen(c *cache, opts Options) Screen {
	if opts.Project == "" {
		return noProjectScreen(opts)
	}
	k := scopedKey(opts.Org, "bb", "repos", opts.Project)
	return Screen{
		org:     opts.Org,
		Name:    "repos",
		Title:   "Repos",
		Key:     k,
		Columns: repoColumns,
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				repos, _ := v.([]forge.Repo)
				if len(repos) == 0 {
					return []listRow{{Cells: []string{"  no repositories"}, Style: "dim"}}
				}
				out := make([]listRow, 0, len(repos))
				for _, r := range repos {
					out = append(out, listRow{
						Cells:   []string{r.Slug, r.Name},
						Payload: r,
					})
				}
				return out
			})
		},
		onEnter: func(payload any) tea.Cmd {
			r, ok := payload.(forge.Repo)
			if !ok {
				return nil
			}
			return push(prsScreen(c, opts, r.Ref, "all-open"))
		},
		load: func() tea.Cmd {
			return func() tea.Msg {
				if opts.Code == nil {
					return loadedMsg{key: k, err: errNoCodeHost}
				}
				repos, err := opts.Code.Repos(context.Background(), opts.Project, repoFetchLimit)
				return loadedMsg{key: k, value: repos, err: err, bound: capBound(len(repos), repoFetchLimit)}
			}
		},
	}
}

// noProjectScreen is "Repos in the project" for a code host whose
// configuration names no project -- no GitHub owner, GitLab group or
// Bitbucket project -- so there is nothing to list the repositories of. It
// asks nothing: every adapter refuses an empty project, GitHub's by telling
// the person to "pass --project <owner>", a flag antler tui has no way to
// take. What it says instead is the command that configures one
// (Options.NoProject, internal/cli's answer), which Enter puts on the status
// line for y to copy, as the code menu's NoRepos row does.
func noProjectScreen(opts Options) Screen {
	command := opts.NoProject
	rows := []listRow{{Cells: []string{"No project configured"}, Style: "warn", Payload: noReposPick{command}}}
	return Screen{
		org:    opts.Org,
		Name:   "repos",
		Title:  "Repos",
		rowsFn: func() []listRow { return rows },
		onSelect: func(any, int) (detail, detailFetch) {
			return detail{Title: "No project", Text: noProjectDetail(hostWords(opts.Code).Product, command)}, nil
		},
		onEnter: func(any) tea.Cmd {
			if command == "" {
				return nil
			}
			return say(command)
		},
	}
}

// noProjectDetail is that screen's detail: what is missing, and how to
// configure it from a shell, since nothing typed here can.
func noProjectDetail(product, command string) string {
	if command == "" {
		return "No project is configured for " + product + ", so there is no project to list the repositories of."
	}
	return "No project is configured for " + product + " -- the owner, group or project whose repositories " +
		"this lists -- so there is nothing to list. Name one with:\n\n" + render.Line(command) + "\n\n" +
		"then start antler tui again. Enter puts the command on the status line, where y copies it."
}

// listPRs is PRs with whether the limit stopped it: the adapter's own word
// where it is a forge.PRPager, else a list that came back full read as "there
// may be more". Never forge.ListTruncation, whose answer is about the last
// call -- and the last call, with lists loading side by side, is anybody's.
func listPRs(ctx context.Context, code forge.Code, repo forge.RepoRef, f forge.PRFilter) ([]forge.PullRequest, bool, error) {
	if p, ok := code.(forge.PRPager); ok {
		prs, b, err := p.PagedPRs(ctx, repo, f)
		return prs, b.Truncated, err
	}
	prs, err := code.PRs(ctx, repo, f)
	return prs, f.Limit > 0 && len(prs) >= f.Limit, err
}

// repoFetchLimit is what the Python TUI's repo screen asked for, kept so the
// same recording answers the same question.
const repoFetchLimit = 100

var errNoCodeHost = errors.New("no code host to read from")

// loadingRows is the placeholder a cache miss renders. One row rather than
// none: an empty list and a list still arriving look the same otherwise, and
// only one of them is worth waiting for.
func loadingRows() []listRow {
	return []listRow{{Cells: []string{"  loading..."}, Style: "dim"}}
}

// cachedRows is the three answers every list screen has to give, in one place:
// nothing has landed yet, the read failed, or here are the rows.
//
// The failure case is not decoration. A dead VPN must not read as "this
// project has no issues" or "there are no spaces" -- an empty list and a
// broken one look identical, and only one of them means what it says.
func cachedRows(c *cache, k cacheKey, rows func(v any) []listRow) []listRow {
	v, _, ok := c.get(k)
	if !ok {
		return loadingRows()
	}
	if err, failed := v.(error); failed {
		return []listRow{{Cells: []string{"  error: " + err.Error()}, Style: "error", Payload: errorView{err}}}
	}
	return rows(v)
}

// ---------- the pull-request list ----------

// prStateOrder is the order `s` steps a pull-request list through. Preferred
// names first so it reads sensibly.
//
// These are forge.PRFilter's user-facing names, not a server's: each adapter
// maps them, which is what lets this list be the same for a Bitbucket source
// and a GitLab one. The aliases ("draft+open", "open+draft") are deliberately
// absent rather than filtered out -- they are three spellings of all-open, and
// cycling through all three would make `s` look like it did nothing twice
// running. internal/cli's TestTheTUIsPRStateCycleNamesOnlyRealStates checks
// every name here against the table that owns them, from the side of the
// import that works.
var prStateOrder = []string{"all-open", "open", "draft", "merged", "declined", "closed", "all"}

func prStateCycle() []string { return prStateOrder }

// PRStateCycle is prStateCycle for internal/cli's test. It cannot live there:
// internal/cli imports this package, so importing it back would be a cycle --
// the same direction problem ActionTemplates solves.
func PRStateCycle() []string { return append([]string(nil), prStateOrder...) }

// nextPRState is `s`. A name outside the cycle -- an alias a caller opened the
// screen with -- restarts it rather than sticking, because a key that does
// nothing is worse than one that goes somewhere sensible.
func nextPRState(state string) string {
	for i, s := range prStateOrder {
		if s == state {
			return prStateOrder[(i+1)%len(prStateOrder)]
		}
	}
	return prStateOrder[0]
}

// prFetchLimit is what the Python TUI's pull-request screen asked for, kept so
// the same fixture directory answers the same question.
//
// It limits what is FETCHED, not what is shown. A Bitbucket draft is an OPEN
// pull request carrying a flag rather than a state of its own, so an adapter
// filtering drafts filters what it fetched -- forge.PRFilter documents the
// same thing, and this is the caller half of it.
const prFetchLimit = 50

// prsScreen is the pull-request list.
//
// It closes over the cache POINTER and a copy of Options, never over *model.
// bubbletea passes the model by value through every Update, so a screen
// holding a *model would be holding the address of whichever copy happened to
// build it -- live for one message and stale forever after. The cache is the
// only mutable thing a screen needs, and a pointer to it survives every copy.
func prsScreen(c *cache, opts Options, repo forge.RepoRef, state string) Screen {
	k := prsKey(opts.Org, repo, state)
	return Screen{
		org:     opts.Org,
		Name:    "prs",
		Title:   fmt.Sprintf("%s  (%s)", repo.String(), state),
		Key:     k,
		Columns: prColumns,
		writes:  []keyHint{{key: "v", does: "approve"}, {key: "c", does: "comment"}},
		repo:    &repo,
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				prs, _ := v.([]forge.PullRequest)
				me, _ := meFromCache(c, opts.Org)
				return prRows(prs, me)
			})
		},
		onSelect: prDetail(c, opts, repo, func(payload any) string {
			pr, ok := payload.(forge.PullRequest)
			if !ok {
				return ""
			}
			return fmt.Sprintf("%d", pr.ID)
		}),
		onEnter: func(payload any) tea.Cmd {
			pr, ok := payload.(forge.PullRequest)
			if !ok {
				return nil
			}
			return push(prScreen(c, opts, repo, fmt.Sprintf("%d", pr.ID)))
		},
		onCycle: func() tea.Cmd {
			// A fresh screen keyed on the new state, so each filter caches
			// separately and cycling back to one you have seen is instant.
			return replace(prsScreen(c, opts, repo, nextPRState(state)))
		},
		onAction: prActions(c, opts, repo, func(payload any) string {
			pr, ok := payload.(forge.PullRequest)
			if !ok {
				return ""
			}
			return fmt.Sprintf("%d", pr.ID)
		}),
		load: func() tea.Cmd {
			// Batched with the identity lookup, which the badges need. They
			// are separate messages so a failed identity costs the badges
			// that depend on it and nothing else -- the list itself still
			// renders.
			return tea.Batch(loadMeOnce(c, opts), func() tea.Msg {
				if opts.Code == nil {
					return loadedMsg{key: k, err: errNoCodeHost}
				}
				// "all-open" is the user-facing state name, not a server's.
				// Mapping it is the adapter's, which is what lets this line
				// be the same for a Bitbucket source and a GitLab one.
				prs, cut, err := listPRs(context.Background(), opts.Code, repo,
					forge.PRFilter{State: state, Limit: prFetchLimit})
				return loadedMsg{key: k, value: prs, err: err, seed: prSeeds(opts.Org, repo, prs), org: opts.Org, repo: repo,
					bound: &listBound{total: -1, more: cut}}
			})
		},
	}
}

// prSeeds files each listed pull request as its own overview.
//
// A list item IS the overview: every forge adapter decodes an item of its
// listing and a single pull request with one function (decodePR, decodeMR,
// toPR), and the overview asks for no merge check, which is the only thing
// the single read adds. So resting on a row the list just described asks the
// server nothing -- which was one request per row, the largest single spend
// of a host's budget in the browser. `r` on the list refreshes both, since a
// fresh list re-seeds every row it carries.
//
// Each seed carries the keys read off its pull request (prReadOff): a fresh
// list is a fresh pull request, and its checks and merge check go with the
// old one.
func prSeeds(org string, repo forge.RepoRef, prs []forge.PullRequest) []seeded {
	out := make([]seeded, 0, len(prs))
	for i := range prs {
		pr := prs[i]
		id := fmt.Sprintf("%d", pr.ID)
		out = append(out, seeded{key: prKey(org, repo, id), value: &pr, with: prReadOff(org, repo, id)})
	}
	return out
}

// prReadOff is what the pull request's own overview reads off it (prOverview):
// its checks and its merge check, which go stale with it.
func prReadOff(org string, repo forge.RepoRef, id string) []cacheKey {
	return []cacheKey{prChecksKey(org, repo, id), prMergeKey(org, repo, id)}
}

func prsKey(org string, repo forge.RepoRef, state string) cacheKey {
	return scopedKey(org, "bb", "prs", repo.String(), state)
}

func prKey(org string, repo forge.RepoRef, id string) cacheKey {
	return scopedKey(org, "bb", "pr", repo.String(), id)
}

// prDetail is the overview pane, shared by the list and the pull-request
// screen so the two cannot drift on what a pull request looks like.
//
// idOf reads the id from the row on a list, and ignores the row on a screen
// that already names one.
func prDetail(c *cache, opts Options, repo forge.RepoRef, idOf func(any) string) func(any, int) (detail, detailFetch) {
	return func(payload any, width int) (detail, detailFetch) {
		id := idOf(payload)
		if id == "" {
			return detail{}, nil
		}
		k := prKey(opts.Org, repo, id)
		// The comments are not drawn here, but they are fetched with the
		// pull request and go stale with it, so they age out together.
		keys := []cacheKey{k, commentsKey(opts.Org, repo, id)}
		if v, _, ok := c.get(k); ok {
			pr, _ := v.(*forge.PullRequest)
			d := renderPR(pr, c.clock())
			d.keys, d.expires = keys, true
			return d, nil
		}
		return detail{Title: "#" + id, Text: "loading...", keys: keys, expires: true}, loadOne(k, func(ctx context.Context) tea.Msg {
			if opts.Code == nil {
				return loadedMsg{key: k, err: errNoCodeHost}
			}
			// withMergeCheck false: the overview shows no merge verdict, and
			// asking for one is a second request per row the cursor passes
			// over. `antler pr` is where that question belongs.
			pr, _, err := opts.Code.PR(ctx, repo, id, false)
			return loadedMsg{key: k, value: pr, err: err, with: prReadOff(opts.Org, repo, id)}
		})
	}
}

// prChecksKey and prMergeKey are the two reads the pull request's own
// overview makes beyond the pull request (G-P4): its CI checks and the
// server's merge check.
func prChecksKey(org string, repo forge.RepoRef, id string) cacheKey {
	return scopedKey(org, "bb", "pr-checks", repo.String(), id)
}

func prMergeKey(org string, repo forge.RepoRef, id string) cacheKey {
	return scopedKey(org, "bb", "pr-merge", repo.String(), id)
}

// prOverview is the overview on the pull request's own screen: prDetail, and
// its CI checks and whether it can merge, read when the screen is opened --
// never from a list, where resting on a row must ask nothing (prSeeds) and
// two more reads per row passed over is the spend seeding removed (G-P4).
//
// Both reads are the ones the command line makes, called rather than
// rewritten: the checks through Options.PRChecks, which is internal/cli's
// readPRChecks, and the merge check through the adapter's own PR with
// withMergeCheck, as `antler pr` asks it. Each is quiet: a failure is the one
// line of the overview it was for, never the banner or a blocked pane. The
// checks are read off the pull request's head, so they wait for it to land;
// a pull request that is not open has no merge question, and none is asked.
func prOverview(c *cache, opts Options, repo forge.RepoRef, id string) func(any, int) (detail, detailFetch) {
	base := prDetail(c, opts, repo, func(any) string { return id })
	return func(payload any, width int) (detail, detailFetch) {
		d, fetch := base(payload, width)
		v, _, ok := c.get(prKey(opts.Org, repo, id))
		pr, _ := v.(*forge.PullRequest)
		if !ok || pr == nil {
			return d, fetch
		}
		ck, mk := prChecksKey(opts.Org, repo, id), prMergeKey(opts.Org, repo, id)
		reads := &prReads{checksAsked: opts.PRChecks != nil, mergeAsked: opts.Code != nil && pr.State == "open"}
		if reads.checksAsked {
			if v, _, ok := c.get(ck); ok {
				reads.checksLanded = true
				reads.checks, _ = v.([]forge.Check)
				reads.checksErr, _ = v.(error)
			} else {
				head := *pr
				fetch = append(fetch, detailLoad{key: ck, run: func(ctx context.Context) tea.Msg {
					checks, err := opts.PRChecks(ctx, repo, &head)
					return loadedMsg{key: ck, value: checks, err: err, quiet: true}
				}})
			}
		}
		if reads.mergeAsked {
			if v, _, ok := c.get(mk); ok {
				reads.mergeLanded = true
				reads.merge, _ = v.(*forge.MergeCheck)
				reads.mergeErr, _ = v.(error)
			} else {
				fetch = append(fetch, detailLoad{key: mk, run: func(ctx context.Context) tea.Msg {
					_, mc, err := opts.Code.PR(ctx, repo, id, true)
					return loadedMsg{key: mk, value: mc, err: err, quiet: true}
				}})
			}
		}
		rd := renderPRWith(pr, c.clock(), reads)
		rd.keys, rd.expires = append(d.keys, ck, mk), true
		return rd, fetch
	}
}

// prReads is what the overview has of its two extra reads: whether each is
// asked at all, whether it has landed, and its answer or failure.
type prReads struct {
	checksAsked, checksLanded bool
	checks                    []forge.Check
	checksErr                 error
	mergeAsked, mergeLanded   bool
	merge                     *forge.MergeCheck
	mergeErr                  error
}

// checksText is the Checks line: the summary `antler pr checks` prints, or
// why there is none.
func (r *prReads) checksText() string {
	switch {
	case !r.checksAsked:
		return ""
	case !r.checksLanded:
		return "loading..."
	case r.checksErr != nil:
		// The reason gets a section of its own below: a value too long for
		// its row wraps, and the wrap collapses the padding that lines the
		// values up.
		return "could not be read (below)"
	}
	return forge.CheckSummary(r.checks)
}

// mergeText is the Merge line, in the words `antler pr`'s mergeable line
// stands for: whether it can merge, a conflict, or a server still deciding.
// "" for a pull request with no merge question (not open, or the host asked
// none).
func (r *prReads) mergeText() string {
	switch {
	case !r.mergeAsked:
		return ""
	case !r.mergeLanded:
		return "loading..."
	case r.mergeErr != nil:
		return "could not be read (below)"
	case r.merge == nil:
		return ""
	case r.merge.CanMerge:
		return "can merge"
	case r.merge.Conflicted:
		return "conflicted"
	case r.merge.Pending:
		return "not decided yet -- the host is still working it out"
	}
	return "cannot merge"
}

// renderPR is the overview: the pull request's facts, its reviewers and its
// description, in the Overview's shape (detailstyle.go) -- labels in one
// column, titled sections -- where it used to read `author=Pat Sample
// state=open` under `--- reviewers ---` (G-P6). now is the cache's clock,
// which says when it was last updated.
//
// Every field it reads is one pkg/forge normalises, so it renders a
// GitLab merge request without knowing that is what it is doing.
func renderPR(pr *forge.PullRequest, now time.Time) detail { return renderPRWith(pr, now, nil) }

// renderPRWith is renderPR with the pull request's own screen's two extra
// reads (prOverview), nil for none: the Checks and Merge lines among its
// facts, then what blocks a merge and each check, in sections of their own.
func renderPRWith(pr *forge.PullRequest, now time.Time, reads *prReads) detail {
	if pr == nil {
		return detail{}
	}
	if reads == nil {
		reads = &prReads{}
	}
	state := pr.State
	if pr.Draft {
		state += ", draft"
	}
	rows := []markup.Row{{Text: fmt.Sprintf("#%d  %s", pr.ID, render.Line(pr.Title)), Style: "heading"}, {}}
	rows = append(rows, fieldRows([]field{
		{"Branch", pr.Source.Display + " → " + pr.Target.Display},
		{"Author", pr.Author.DisplayName},
		{"State", state},
		{"Reviews", forge.ApprovalText(pr.Reviewers)},
		{"Checks", reads.checksText()},
		{"Merge", reads.mergeText()},
		{"Updated", when(pr.Updated, now)},
	})...)
	rows = append(rows, markup.Row{}, sectionHead("Reviewers", len(pr.Reviewers)))
	statusWidth := 0
	for _, r := range pr.Reviewers {
		statusWidth = max(statusWidth, render.Width(r.Status))
	}
	for _, r := range pr.Reviewers {
		pad := strings.Repeat(" ", statusWidth-render.Width(r.Status)+2)
		rows = append(rows, markup.Row{Text: "  " + r.Status + pad + render.Line(r.User.DisplayName), Hang: statusWidth + 4})
	}
	if mc := reads.merge; mc != nil && len(mc.Vetoes) > 0 {
		rows = append(rows, markup.Row{}, sectionHead("Blocked by", len(mc.Vetoes)))
		for _, v := range mc.Vetoes {
			text := "  " + render.Line(v.Summary)
			if v.Detail != "" {
				text += " -- " + render.Line(v.Detail)
			}
			rows = append(rows, markup.Row{Text: text})
		}
	}
	// A read that failed says why in a section of its own, wrapped as prose,
	// rather than as a value too long for its row.
	for _, failed := range []struct {
		name string
		err  error
	}{{"Checks", reads.checksErr}, {"Merge", reads.mergeErr}} {
		if failed.err == nil {
			continue
		}
		rows = append(rows, markup.Row{}, sectionHead(failed.name+" could not be read", -1))
		for _, line := range strings.Split(failed.err.Error(), "\n") {
			rows = append(rows, markup.Row{Text: render.Line(line), Style: "error"})
		}
	}
	if len(reads.checks) > 0 {
		rows = append(rows, markup.Row{}, sectionHead("Checks", len(reads.checks)))
		stateWidth := 0
		for _, ch := range reads.checks {
			stateWidth = max(stateWidth, render.Width(ch.State))
		}
		for _, ch := range reads.checks {
			text := "  " + ch.State + strings.Repeat(" ", stateWidth-render.Width(ch.State)+2) + render.Line(ch.Name)
			if ch.Description != "" {
				text += "  " + render.Line(ch.Description)
			}
			// A long name or description continues under the name, so the
			// states stay a column of their own (P4-D's F).
			rows = append(rows, markup.Row{Text: text, Style: checkStyle(ch.State), Hang: stateWidth + 4})
		}
	}
	rows = append(rows, markup.Row{}, sectionHead("Description", -1))
	// Markdown, through the converter an issue description from a Markdown
	// tracker goes through (G-P4): it was drawn as typed, "## Why" and all.
	// Every code host an adapter here serves stores a pull request's
	// description as Markdown, and a dialect no adapter names is not one
	// to guess at.
	if body := markup.MarkdownToLines(pr.Description); len(body) > 0 {
		rows = append(rows, body...)
	} else {
		rows = append(rows, markup.Row{Text: "(none)", Style: "dim"})
	}
	return detail{Title: fmt.Sprintf("#%d", pr.ID), Rows: rows}
}

// checkStyle is how a check's row is drawn: a failure stands out, a check
// still going is a warning, anything else plain.
func checkStyle(state string) string {
	switch state {
	case forge.CheckFailure:
		return "error"
	case forge.CheckRunning, forge.CheckPending:
		return "warn"
	}
	return ""
}

// ---------- one pull request ----------

// prScreen is the ways into one pull request: its overview, diff and
// comments, and its activity where the host keeps a feed.
//
// Its rows are static: nothing a landed fetch could add or remove lives here,
// and the cache reads that matter happen in onSelect. The lazy-rows rule is
// about rows a fetch repopulates, and nothing ever repopulates these.
func prScreen(c *cache, opts Options, repo forge.RepoRef, id string) Screen {
	rows := []listRow{
		{Cells: []string{"  Overview"}, Payload: menuRow{go_: "overview", repo: repo}},
		{Cells: []string{"  Diff"}, Payload: menuRow{go_: "diff", repo: repo}},
		{Cells: []string{"  Comments"}, Payload: menuRow{go_: "comments", repo: repo}},
	}
	if feedOf(opts) != nil {
		rows = append(rows, listRow{Cells: []string{"  Activity"}, Payload: menuRow{go_: "activity", repo: repo}})
	}
	// The pull request with its checks and merge state, read now that it is
	// opened (G-P4).
	full := prOverview(c, opts, repo, id)
	overview := func(payload any, width int) (detail, detailFetch) {
		if r, ok := payload.(menuRow); ok && r.go_ != "overview" {
			// Only the Overview row shows the pull request. The other rows
			// preview where Enter goes, never the pull request, so the pane
			// always says what Enter opens.
			return detail{}, nil
		}
		return full(payload, width)
	}
	return Screen{
		org:   opts.Org,
		Name:  "pr",
		Title: fmt.Sprintf("%s #%s", repo.String(), id),
		// x is the host's own word: close on GitHub and GitLab, decline on
		// Bitbucket (G-P5).
		writes: []keyHint{{key: "v", does: "approve"}, {key: "c", does: "comment"}, {key: "m", does: "merge"},
			{key: "x", does: hostWords(opts.Code).Decline}},
		rowsFn: func() []listRow { return rows },
		onSelect: func(payload any, width int) (detail, detailFetch) {
			if r, ok := payload.(menuRow); ok {
				switch r.go_ {
				case "activity":
					return prActivityDetail(c, opts, repo, id)
				case "diff":
					return prDiffPreview(c, opts, repo, id)
				case "comments":
					return prCommentsPreview(c, opts, repo, id)
				}
			}
			return overview(payload, width)
		},
		previewOnly: func(payload any) bool {
			r, ok := payload.(menuRow)
			return ok && (r.go_ == "diff" || r.go_ == "comments")
		},
		onEnter: func(payload any) tea.Cmd {
			r, ok := payload.(menuRow)
			if !ok {
				return nil
			}
			switch r.go_ {
			case "diff":
				return push(prDiffScreen(c, opts, repo, id))
			case "comments":
				return push(prCommentsScreen(c, opts, repo, id))
			}
			return nil
		},
		onAction: prActions(c, opts, repo, func(any) string { return id }),
	}
}

// prDiffPreview is the pane beside the pull request's Diff row: each changed
// file with its +/- counts, as the diff screen lists them, and the total.
//
// The read is the diff screen's own (loadPRDiff, under its key), and run on
// context.Background rather than the detail's cancellable context: Enter on
// this row pushes the diff screen while the read may still be out, and that
// screen finds the key in flight and waits for it rather than asking again.
// Cancelled by the push, it would land as nothing and leave the screen on
// "loading..." with no read behind it.
func prDiffPreview(c *cache, opts Options, repo forge.RepoRef, id string) (detail, detailFetch) {
	k := prDiffKey(opts.Org, repo, id)
	title := "Diff #" + id
	v, _, ok := c.get(k)
	if !ok {
		return detail{Title: title, Text: "loading...", keys: []cacheKey{k}},
			loadOne(k, func(context.Context) tea.Msg { return loadPRDiff(opts, repo, id) })
	}
	if err, failed := v.(error); failed {
		return detail{Title: title, Text: "could not be read: " + render.Line(err.Error()), keys: []cacheKey{k}}, nil
	}
	d, _ := v.(*forge.Diff)
	if d == nil || len(d.Files) == 0 {
		return detail{Title: title, Rows: []markup.Row{{Text: "(no changes)", Style: "muted"}}, keys: []cacheKey{k}}, nil
	}
	var adds, dels int
	rows := make([]markup.Row, 0, len(d.Files)+2)
	for _, f := range d.Files {
		a, r := countChanges(f)
		adds, dels = adds+a, dels+r
		rows = append(rows, markup.Row{Text: changeSummary(f) + "  " + render.Line(f.Path), Hang: 2})
	}
	head := markup.Row{Text: fmt.Sprintf("%d %s  +%d -%d", len(d.Files), countNoun(len(d.Files), "file"), adds, dels), Style: "heading"}
	rows = append([]markup.Row{head, {}}, rows...)
	return detail{Title: title, Rows: rows, keys: []cacheKey{k}}, nil
}

// prCommentsPreview is the pane beside the pull request's Comments row: each
// thread as the comments screen lists it. Its read is that screen's own, run
// uncancelled for the reason prDiffPreview's is.
func prCommentsPreview(c *cache, opts Options, repo forge.RepoRef, id string) (detail, detailFetch) {
	k := commentsKey(opts.Org, repo, id)
	title := "Comments #" + id
	v, _, ok := c.get(k)
	if !ok {
		return detail{Title: title, Text: "loading...", keys: []cacheKey{k}},
			loadOne(k, func(context.Context) tea.Msg { return loadPRComments(opts, repo, id) })
	}
	if err, failed := v.(error); failed {
		return detail{Title: title, Text: "could not be read: " + render.Line(err.Error()), keys: []cacheKey{k}}, nil
	}
	cs, _ := v.([]forge.Comment)
	if len(cs) == 0 {
		return detail{Title: title, Rows: []markup.Row{{Text: "(no comments)", Style: "muted"}}, keys: []cacheKey{k}}, nil
	}
	rows := []markup.Row{{Text: fmt.Sprintf("%d %s", len(cs), countNoun(len(cs), "thread")), Style: "heading"}, {}}
	for _, r := range threadRows(cs) {
		rows = append(rows, markup.Row{Text: strings.TrimSpace(r.Cells[0]), Hang: 2})
	}
	if b := c.bound(k); b != nil && b.note != "" {
		rows = append(rows, markup.Row{}, markup.Row{Text: "(" + b.note + ")", Style: "muted"})
	}
	return detail{Title: title, Rows: rows, keys: []cacheKey{k}}, nil
}

// countNoun is noun as a count of n reads it: "file", "files".
func countNoun(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// ---------- the diff ----------

// signs turns a normalised line type into the column a diff reader expects.
var signs = map[string]string{"added": "+", "removed": "-", "context": " "}

// lineTypes is the vocabulary forge.AnchorRequest takes, which is the CLI's
// own --line-type: ADDED, REMOVED or CONTEXT. It is the user's word for the
// line, not a server's payload, which is why deriving it here is not a second
// implementation of anything.
var lineTypes = map[string]string{"added": "ADDED", "removed": "REMOVED", "context": "CONTEXT"}

// signStyles is which palette style each kind of line draws in. A context line
// gets none: it is the bulk of a diff, and colouring it would leave the
// changed lines nothing to stand out against.
var signStyles = map[string]string{"added": "add", "removed": "del"}

// diffAnchor is what `c` needs to anchor a comment to one line, in the user's
// own terms. It is turned into a forge.AnchorRequest and handed to the
// adapter, which is the only thing that knows which lines its server will
// accept -- a wrong anchor is not refused, it is accepted and the comment
// silently orphaned.
type diffAnchor struct {
	Path     string
	Line     int
	LineType string
	// Text is the line's own source, untruncated unlike the drawn row: a
	// copied snippet should be the code, not what happened to fit the pane.
	Text string
}

// diffPathWidth is the path column. It is 28 rather than the 40 the hand-rolled
// row used, because the row was 40 wide before its +/- counts even started and
// the list pane is 38: the counts have never been visible at 80 columns.
const diffPathWidth = 28

// diffColumns is the changed-file list: the path, then how much it changed.
var diffColumns = []column{
	{Name: "path", Width: diffPathWidth},
	{Name: "changes"},
}

func prDiffScreen(c *cache, opts Options, repo forge.RepoRef, id string) Screen {
	k := prDiffKey(opts.Org, repo, id)
	files := func() []forge.FileDiff {
		v, _, ok := c.get(k)
		if !ok {
			return nil
		}
		d, _ := v.(*forge.Diff)
		if d == nil {
			return nil
		}
		return d.Files
	}
	return Screen{
		org:     opts.Org,
		Name:    "diff",
		Title:   "Diff #" + id,
		Key:     k,
		Columns: diffColumns,
		writes:  []keyHint{{key: "c", does: "comment"}},
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(any) []listRow {
				fs := files()
				if len(fs) == 0 {
					return []listRow{{Cells: []string{"  (no changes)"}, Style: "dim"}}
				}
				out := make([]listRow, 0, len(fs))
				for i, f := range fs {
					out = append(out, listRow{
						// tailOf, not the column's own render.Fit: Fit keeps
						// the HEAD of a path and the basename is the part
						// worth reading.
						Cells:   []string{tailOf(f.Path, diffPathWidth), changeSummary(f)},
						Payload: fileRow{index: i},
					})
				}
				return out
			})
		},
		onSelect: func(payload any, width int) (detail, detailFetch) {
			r, ok := payload.(fileRow)
			if !ok {
				return detail{}, nil
			}
			fs := files()
			if r.index >= len(fs) {
				return detail{}, nil
			}
			return renderDiffFile(fs[r.index], id, width), nil
		},
		onAction: diffActions(c, opts, repo, id),
		load: func() tea.Cmd {
			return func() tea.Msg { return loadPRDiff(opts, repo, id) }
		},
	}
}

func prDiffKey(org string, repo forge.RepoRef, id string) cacheKey {
	return scopedKey(org, "bb", "diff", repo.String(), id)
}

// loadPRDiff is the diff screen's read, shared with the preview beside the
// pull request's Diff row so the two fill one entry: the preview's answer is
// what Enter then opens on, with nothing asked twice.
func loadPRDiff(opts Options, repo forge.RepoRef, id string) tea.Msg {
	k := prDiffKey(opts.Org, repo, id)
	if opts.Code == nil {
		return loadedMsg{key: k, err: errNoCodeHost}
	}
	d, err := opts.Code.Diff(context.Background(), repo, id, "", diffContextLines, 0)
	return loadedMsg{key: k, value: d, err: err}
}

// diffContextLines is what the Python TUI asked for, and what `antler pr-diff`
// defaults to. Fewer lines makes a hunk unreadable; more makes the pane a file
// viewer.
const diffContextLines = 3

// fileRow is a diff list row: which file in the fetched diff it is.
type fileRow struct{ index int }

// noHunksLabel stands where a file's counts would, for a file the host listed
// as changed but whose hunks a capped diff never sent (forge.FileDiff's
// HunksMissing). "+0 -0" there would read as a file that changed nothing.
const noHunksLabel = "(no hunks: past the diff cap)"

// noHunksCell is noHunksLabel cut to what the list's changes column shows at
// 80 columns, where the long form ends in an ellipsis after three letters.
const noHunksCell = "capped"

// changeSummary is a file's +/- counts, or noHunksCell when there are none
// to count.
func changeSummary(f forge.FileDiff) string {
	if f.HunksMissing {
		return noHunksCell
	}
	adds, dels := countChanges(f)
	return fmt.Sprintf("+%d -%d", adds, dels)
}

func countChanges(f forge.FileDiff) (adds, dels int) {
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			switch l.Type {
			case "added":
				adds++
			case "removed":
				dels++
			}
		}
	}
	return adds, dels
}

// tailOf keeps the END of a path: the last components are what identify a
// file, and the first are what every file in a repository has in common.
func tailOf(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// renderDiffFile is one file's hunks, plus one selectable node per anchorable
// line.
//
// A hunk header, and any line the server gave no number, gets no node -- they
// are not anchorable, and offering them would let `c` post a comment that
// lands nowhere.
//
// The styles come out of this same walk rather than a later pass over the
// finished lines: the line's type is known here and unrecoverable afterwards
// without re-parsing text this function formatted.
func renderDiffFile(f forge.FileDiff, id string, width int) detail {
	if f.HunksMissing {
		// Nothing to anchor on, so no nodes, and prose the pane wraps rather
		// than lines cut at its edge: say why the body is empty and where
		// the hunks can be read instead.
		return detail{Title: f.Path, Rows: []markup.Row{
			{Text: f.Path},
			{Text: noHunksLabel, Style: "meta"},
			{Text: ""},
			{Text: "The diff was capped by the code host's payload budget before this file's hunks. Read it on its own with:", Style: "dim"},
			{Text: ""},
			{Text: "antler pr diff " + id + " --file " + f.Path},
		}}
	}
	lines := []string{f.Path + "   " + changeSummary(f), ""}
	styles := []string{"", ""}
	var nodes []node
	for _, h := range f.Hunks {
		lines = append(lines, h.Header)
		styles = append(styles, "meta")
		for _, l := range h.Lines {
			// A REMOVED line is numbered on the SOURCE side and everything
			// else on the destination side. Getting that pairing wrong is
			// what silently orphans an inline comment, so it is derived from
			// the model's own numbers rather than guessed from the sign.
			number := l.DestLine
			if l.Type == "removed" {
				number = l.SourceLine
			}
			row := len(lines)
			// Tabs expanded before Fit measures, as everywhere else: a
			// terminal width counts a tab as nothing, so an unexpanded one
			// slipped past Fit and padTo cut the line with no ellipsis.
			lines = append(lines, fmt.Sprintf("%s %6d  %s",
				signs[l.Type], number, render.Fit(oneLine(l.Text), maxInt(10, width-12))))
			styles = append(styles, signStyles[l.Type])
			if lt, ok := lineTypes[l.Type]; ok && number > 0 {
				nodes = append(nodes, node{
					First: row, End: row + 1, Text: l.Text,
					Ref: diffAnchor{Path: f.Path, Line: number, LineType: lt, Text: l.Text},
				})
			}
		}
	}
	return detail{
		Title: f.Path, Lines: lines, Nodes: nodes, Styles: styles, Prewrapped: true,
	}
}

// ---------- the comment threads ----------

// commentRef is what an action on a thread node needs: which comment it is.
type commentRef struct{ ID int64 }

func prCommentsScreen(c *cache, opts Options, repo forge.RepoRef, id string) Screen {
	k := commentsKey(opts.Org, repo, id)
	threads := func() []forge.Comment {
		v, _, ok := c.get(k)
		if !ok {
			return nil
		}
		cs, _ := v.([]forge.Comment)
		return cs
	}
	return Screen{
		org:    opts.Org,
		Name:   "pr-comments",
		Title:  "Comments #" + id,
		writes: []keyHint{{key: "c", does: "reply"}},
		Key:    k,
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(any) []listRow {
				cs := threads()
				var rows []listRow
				if len(cs) == 0 {
					rows = []listRow{{Cells: []string{"  (no comments)"}, Style: "dim"}}
				} else {
					rows = threadRows(cs)
				}
				// Last, because the threads a cut walk left unread are
				// past the last one listed whichever way the host lists:
				// the oldest on one listed newest first, the newest on one
				// listed oldest first. Said even under "(no comments)",
				// which a cut walk does not make true.
				if b := c.bound(k); b != nil && b.note != "" {
					rows = append(rows, listRow{Cells: []string{"  (" + b.note + ")"}, Style: "dim",
						Payload: capNote{text: "(" + b.note + ")\n\nantler tui reads up to " + fmt.Sprint(commentFetchLimit) +
							" of the host's entries for a pull request's threads; `antler pr comments " + id + " -n <more>` reads further."}})
				}
				return rows
			})
		},
		onSelect: func(payload any, width int) (detail, detailFetch) {
			if n, ok := payload.(capNote); ok {
				return n.detail(), nil
			}
			r, ok := payload.(threadRow)
			if !ok {
				return detail{}, nil
			}
			cs := threads()
			if r.index >= len(cs) {
				return detail{}, nil
			}
			return renderThread(cs[r.index], width, c.clock()), nil
		},
		onAction: threadActions(c, opts, repo, id, threads),
		load: func() tea.Cmd {
			return func() tea.Msg { return loadPRComments(opts, repo, id) }
		},
	}
}

// loadPRComments is the comments screen's read, shared with the preview
// beside the pull request's Comments row for the reason loadPRDiff is.
func loadPRComments(opts Options, repo forge.RepoRef, id string) tea.Msg {
	k := commentsKey(opts.Org, repo, id)
	if opts.Code == nil {
		return loadedMsg{key: k, err: errNoCodeHost}
	}
	if p, ok := opts.Code.(forge.CommentPager); ok {
		cs, b, err := p.PagedComments(context.Background(), repo, id, commentFetchLimit)
		return loadedMsg{key: k, value: cs, err: err, bound: pagerBound(b, commentFetchLimit)}
	}
	cs, err := opts.Code.Comments(context.Background(), repo, id, commentFetchLimit)
	return loadedMsg{key: k, value: cs, err: err}
}

func commentsKey(org string, repo forge.RepoRef, id string) cacheKey {
	return scopedKey(org, "bb", "comments", repo.String(), id)
}

// commentFetchLimit is the Python TUI's own --limit: how many activities to
// scan, which the adapter sends as the request's own page size.
const commentFetchLimit = 100

// threadRow is a comments list row: which thread it is.
type threadRow struct{ index int }

// threadRows is one row per root comment. A root plus its replies is one
// thread.
//
// Unpadded and most-identifying-first: the pane is about a third of the
// screen, so a fixed-column layout would spend the whole row on whitespace and
// the author and snippet would never be visible at all. This degrades instead
// -- narrow shows the anchor and the reply count, wide shows everything.
func threadRows(threads []forge.Comment) []listRow {
	out := make([]listRow, 0, len(threads))
	for i, t := range threads {
		replies := len(flattenComments(t)) - 1
		parts := []string{"  " + truncMid(threadAnchor(t, true), 24)}
		if replies > 0 {
			parts = append(parts, fmt.Sprintf("(%d)", replies))
		}
		if a := t.Author.DisplayName; a != "" {
			parts = append(parts, render.Fit(a, 14))
		}
		// The first line only: a comment body is free text, and a newline in
		// a row label would corrupt the list pane's one-row-per-entry layout.
		if snippet := firstLine(t.Text); snippet != "" {
			parts = append(parts, " "+render.Fit(snippet, 70))
		}
		out = append(out, listRow{Cells: []string{strings.Join(parts, " ")}, Payload: threadRow{index: i}})
	}
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// threadAnchor is where a thread hangs: "path:line" for an inline comment,
// else "PR". short gives the basename only, because a full path eats the whole
// row -- and the thread's own header carries it, one keypress away.
func threadAnchor(c forge.Comment, short bool) string {
	if c.Anchor == nil || c.Anchor.File == "" {
		return "PR"
	}
	p := c.Anchor.File
	if short {
		p = path.Base(p)
	}
	// A comment on the FILE has no line, and the row must not invent one:
	// `path:0` is the CLI's own #87 in a pane one keypress from a reply.
	if c.Anchor.Line == nil {
		return p
	}
	return fmt.Sprintf("%s:%d", p, *c.Anchor.Line)
}

// truncMid trims from the LEFT -- the end of a path or filename is what
// identifies it.
func truncMid(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "..." + string(r[len(r)-(n-3):])
}

// depthComment is one node of a thread, flattened with the depth it was found
// at.
type depthComment struct {
	depth int
	c     forge.Comment
}

// flattenComments walks a thread depth-first, which is the order it reads in.
func flattenComments(c forge.Comment) []depthComment {
	out := []depthComment{{0, c}}
	var walk func(forge.Comment, int)
	walk = func(parent forge.Comment, depth int) {
		for _, r := range parent.Replies {
			out = append(out, depthComment{depth, r})
			walk(r, depth+1)
		}
	}
	walk(c, 1)
	return out
}

// renderThread is one thread, indented by reply depth, plus one selectable
// node per comment.
//
// Each node is wrapped at the width left over AFTER its indent, then padded.
// Wrapping the padded text instead would send a long reply back to column zero
// the moment the pane re-wrapped it, collapsing the nesting -- which is why
// this returns already-wrapped lines and the pane is told not to re-wrap them.
//
// now is the cache's clock: each comment's time is said as every pane says a
// moment (when).
func renderThread(c forge.Comment, width int, now time.Time) detail {
	where := threadAnchor(c, false)
	// Two cells short of the pane, as setText wraps: View draws the detail
	// pane behind a one-cell gutter (#236), so a line as wide as the pane
	// would lose its last cell there with no ellipsis to say so.
	width -= 2
	var lines []string
	var styles []string
	var nodes []node
	for _, dc := range flattenComments(c) {
		start := len(lines)
		pad := strings.Repeat("  ", dc.depth)
		bodyPad := pad
		if dc.depth > 0 {
			bodyPad = pad + "   "
		}
		head := strings.TrimSpace(dc.c.Author.DisplayName + " " + when(dc.c.Created, now))
		if dc.depth > 0 {
			head = "└─ " + head
		} else if where != "PR" {
			head = fmt.Sprintf("%s  [%s]", head, where)
		}
		if dc.c.Resolved {
			head += "  [RESOLVED]"
		}
		for _, line := range wrapText(head, maxInt(8, width-len([]rune(pad)))) {
			lines = append(lines, pad+line)
			styles = append(styles, "heading")
		}
		for _, line := range wrapText(dc.c.Text, maxInt(8, width-len([]rune(bodyPad)))) {
			if line == "" {
				lines = append(lines, "")
			} else {
				lines = append(lines, bodyPad+line)
			}
			styles = append(styles, "")
		}
		// The span stops before the blank separator, so the highlight reads
		// as one comment rather than one comment plus a gap.
		nodes = append(nodes, node{First: start, End: len(lines), Text: dc.c.Text, Ref: commentRef{ID: dc.c.ID}})
		lines = append(lines, "")
		styles = append(styles, "")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines, styles = lines[:len(lines)-1], styles[:len(styles)-1]
	}
	if len(lines) == 0 {
		lines, styles = []string{"(no comments)"}, []string{"dim"}
	}
	return detail{Title: where, Lines: lines, Nodes: nodes, Styles: styles, Prewrapped: true}
}

// ---------- branches ----------

func branchesScreen(c *cache, opts Options, repo forge.RepoRef) Screen {
	k := scopedKey(opts.Org, "bb", "branches", repo.String())
	// The pull-request list's OWN key, not one of this screen's: visiting
	// Branches warms the PR list and vice versa, and two keys over the same
	// payload would fetch it twice and let the two views disagree about it.
	prsK := prsKey(opts.Org, repo, "all-open")
	return Screen{
		org:     opts.Org,
		Name:    "branches",
		Title:   "Branches  " + repo.String(),
		Key:     k,
		Columns: branchColumns,
		writes:  []keyHint{{key: "C", does: "new PR"}},
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				branches, _ := v.([]forge.Branch)
				if len(branches) == 0 {
					return []listRow{{Cells: []string{"  no branches"}, Style: "dim"}}
				}
				// Whatever pull requests are known right now -- never a reason to
				// wait or to fail. The branch list renders on the branch fetch
				// alone; the annotation fills in when the PR fetch lands, and a
				// failed one costs the badges and nothing else.
				var prs []forge.PullRequest
				if pv, _, pok := c.get(prsK); pok {
					prs, _ = pv.([]forge.PullRequest)
				}
				me, _ := meFromCache(c, opts.Org)
				return branchRows(branches, prs, me)
			})
		},
		onAction: func(name string, ctx actionContext) tea.Cmd {
			if name != "create" {
				return nil
			}
			b, ok := ctx.Row.(forge.Branch)
			if !ok || b.Display == "" {
				return nil
			}
			return startPRCreate(opts, repo, b.Display)
		},
		load: func() tea.Cmd {
			branches := func() tea.Msg {
				if opts.Code == nil {
					return loadedMsg{key: k, err: errNoCodeHost}
				}
				bs, err := opts.Code.Branches(context.Background(), repo,
					forge.BranchQuery{Limit: branchFetchLimit, OrderBy: "MODIFICATION"})
				return loadedMsg{key: k, value: bs, err: err, bound: capBound(len(bs), branchFetchLimit)}
			}
			// The annotation is the pull-request list under that list's own
			// key, so a list already cached -- the usual case, since Branches
			// is reached from beside it -- is not asked for again.
			var annotate tea.Cmd
			if _, _, ok := c.get(prsK); !ok {
				annotate = func() tea.Msg {
					// A separate message so a failed PR read costs the badges
					// and leaves the branch list standing.
					if opts.Code == nil {
						return nil
					}
					prs, cut, err := listPRs(context.Background(), opts.Code, repo,
						forge.PRFilter{State: "all-open", Limit: prFetchLimit})
					if err != nil {
						return nil
					}
					return loadedMsg{key: prsK, value: prs, seed: prSeeds(opts.Org, repo, prs), org: opts.Org, repo: repo,
						bound: &listBound{total: -1, more: cut}}
				}
			}
			return tea.Batch(loadMeOnce(c, opts), branches, annotate)
		},
	}
}

const branchFetchLimit = 50

// branchColumns is the branch list: the branch, then whatever pull request is
// open from it.
//
// The branch column is automatic -- sized to the longest name in THIS list
// rather than to a fixed number -- because the list pane is a third of the
// screen and padding past it put the annotation off the right edge, where the
// colour survived and the words did not.
var branchColumns = []column{
	{Name: "branch"},
	{Name: "pr"},
}

// branchRows annotates each branch with the pull request opened from it.
//
// Joined on the pull request's own source ref, which the model already
// carries, so this needs no extra endpoint -- and the PR fetch is the one the
// pull-request list makes anyway.
//
// prs is allowed to be empty: the branch list must render before that fetch
// lands and must survive it failing, so an absent join simply leaves the
// annotation off.
func branchRows(branches []forge.Branch, prs []forge.PullRequest, me string) []listRow {
	byBranch := map[string]forge.PullRequest{}
	for _, p := range prs {
		if head := p.Source.Display; head != "" {
			if _, seen := byBranch[head]; !seen {
				byBranch[head] = p
			}
		}
	}
	out := make([]listRow, 0, len(branches))
	for _, b := range branches {
		p, ok := byBranch[b.Display]
		if !ok {
			// An EMPTY second cell, not a single cell: a one-cell row is
			// rendered verbatim, so a branch with no pull request would stop
			// lining up with the ones that have.
			out = append(out, listRow{Cells: []string{b.Display, ""}, Payload: b})
			continue
		}
		text, styleN := badge(p, me)
		note := fmt.Sprintf("#%d", p.ID)
		if text != "" {
			note += " " + text
		}
		out = append(out, listRow{
			Cells:   []string{b.Display, note},
			Payload: b, Style: styleN,
		})
	}
	return out
}

// ---------- the writes a pull request offers ----------

// prActions is the write actions available wherever a pull request is the
// subject.
//
// Shared by the list (idOf reads the row) and by the screens that already name
// one (idOf ignores it), so the four cannot drift on what a pull-request write
// looks like.
func prActions(c *cache, opts Options, repo forge.RepoRef, idOf func(any) string) func(string, actionContext) tea.Cmd {
	return func(name string, ctx actionContext) tea.Cmd {
		// A create starts from a branch, not from a pull request, so on any
		// pull-request screen C opens the repository's branches to pick one.
		// It comes before the id check: an empty list still has a repository.
		if name == "create" {
			return pickBranchToCreate(c, opts, repo)
		}
		id := idOf(ctx.Row)
		if id == "" {
			return nil
		}
		switch name {
		case "approve", "needs-work", "unapprove", "merge", "decline", "publish":
			// A decline is titled in the host's own verb -- a close where
			// pull requests close -- as its key is labelled (G-P5).
			verb := ""
			if name == "decline" {
				verb = hostWords(opts.Code).Decline
			}
			return func() tea.Msg {
				return beginWriteMsg{spec: writeSpec{
					Action: name,
					Verb:   verb,
					Title:  fmt.Sprintf("%s #%s", orWord(verb, name), id),
					Repo:   repo,
					ID:     id,
					Org:    opts.Org,
				}}
			}
		case "comment":
			return needsText(draftRef{org: opts.Org, action: "comment", target: repo.String() + "#" + id},
				commentTemplate(fmt.Sprintf("Comment on PR #%s", id), ""),
				func(text string) writeSpec {
					return writeSpec{
						Action: "comment", Title: "comment on #" + id,
						Repo: repo, ID: id, Body: text, Org: opts.Org,
					}
				})
		case "edit":
			v, _, ok := c.get(prKey(opts.Org, repo, id))
			pr, _ := v.(*forge.PullRequest)
			if !ok || pr == nil {
				// Building the template from an empty pull request is not a
				// safe fallback: splitTitleBody reads a one-line buffer as a
				// title with no body, and an empty description means "clear
				// it" rather than "leave it alone". So an edit fired before
				// the detail lands would blank a real description instead of
				// refusing -- and it is reachable in ordinary use, by
				// pressing `e` on a list before the debounced detail load
				// has come back.
				return say("open the PR first -- its current title and " +
					"description have to be loaded before they can be edited")
			}
			req, refusal := editRequest(opts, repo, id, pr)
			if refusal != "" {
				return say(refusal)
			}
			return func() tea.Msg { return req }
		}
		return nil
	}
}

// editRequest is the $EDITOR request for an edit of pr as it stands, or why
// there can be none. A fresh `e` builds it from the pull request on screen,
// and `e` on a failed edit from the pull request read again (reedit).
func editRequest(opts Options, repo forge.RepoRef, id string, pr *forge.PullRequest) (needsTextMsg, string) {
	if holdsScissors(pr.Description) {
		return needsTextMsg{}, "this description holds git's scissors line, which the editor cuts at, " +
			"so everything after it would be lost -- edit it with antler pr edit -d - instead"
	}
	// Pre-filled with the current title and description so an edit is an
	// edit, not a retype.
	desc := pr.Description
	// The base is the text this template is built on: a draft of the edit is
	// offered only while the server's text is still it (C1).
	draft := draftRef{org: opts.Org, action: "edit", target: repo.String() + "#" + id,
		base: editBase(pr.Title, desc)}
	return needsTextMsg{template: editTemplate(pr.Title, desc), draft: draft, build: func(text string) writeSpec {
		title, body := splitTitleBody(text)
		// A description nobody touched goes back as the server has it, byte
		// for byte: the round trip trims it and the editor may have turned its
		// CRLFs into LFs, and neither is an edit.
		if sameText(body, desc) {
			body = desc
		}
		return writeSpec{
			Action: "edit", Title: "edit #" + id,
			Repo: repo, ID: id, Subject: title, Body: body, Org: opts.Org,
		}
	}}, ""
}

// quoted is the text an $EDITOR template quotes back, or "" when the caller
// turned quoting off. One helper rather than a conditional at each call site,
// so --no-quote-context cannot be honoured in three places and forgotten in a
// fourth.
func quoted(opts Options, text string) string {
	if !opts.QuoteContext {
		return ""
	}
	return text
}

// diffActions is the diff screen's own `c`: an inline comment, anchored to the
// line the cursor is on or to the range marked over it.
//
// Every other write falls through to the pull-request ones, so a diff is not a
// place where approve stops working.
func diffActions(c *cache, opts Options, repo forge.RepoRef, id string) func(string, actionContext) tea.Cmd {
	base := prActions(c, opts, repo, func(any) string { return id })
	return func(name string, ctx actionContext) tea.Cmd {
		if name != "comment" {
			return base(name, ctx)
		}
		node, ok := ctx.Node.(diffAnchor)
		if !ok {
			// A range cannot exist without the cursor being in the pane, so
			// refusing on the cursor keeps one rule instead of two.
			return say("no line selected -- move into the diff with Tab, then pick a line")
		}
		start, end, count := node, node, 1
		if marked := diffAnchorsIn(ctx.Range); len(marked) > 0 {
			start, end, count = marked[0], marked[len(marked)-1], len(marked)
		}
		anchor := forge.AnchorRequest{
			File: start.Path, Line: start.Line, LineType: start.LineType,
		}
		if count > 1 {
			anchor.LineTo, anchor.LineToType, anchor.Given = end.Line, end.LineType, true
		}
		var context string
		if count > 1 {
			var lines []string
			for _, a := range diffAnchorsIn(ctx.Range) {
				lines = append(lines, a.Text)
			}
			context = strings.Join(lines, "\n")
		} else {
			context = node.Text
		}
		// The line, or the range, is part of the target: a remark on one
		// line is not a draft of a remark on another.
		at := fmt.Sprintf("%s#%s %s:%d", repo, id, start.Path, start.Line)
		if count > 1 {
			at += fmt.Sprintf("-%d", end.Line)
		}
		return needsText(draftRef{org: opts.Org, action: "comment", target: at},
			commentTemplate(diffCommentHeader(id, start, end, count), quoted(opts, context)),
			func(text string) writeSpec {
				return writeSpec{
					Action: "comment", Title: "comment on " + start.Path,
					Repo: repo, ID: id, Body: text, Anchor: &anchor, Org: opts.Org,
				}
			})
	}
}

// diffAnchorsIn is the diff anchors a marked range covers, in order. A range
// over something that is not a diff line yields none, which degrades to the
// single-line comment rather than to a refusal.
func diffAnchorsIn(refs []any) []diffAnchor {
	var out []diffAnchor
	for _, r := range refs {
		if a, ok := r.(diffAnchor); ok {
			out = append(out, a)
		}
	}
	return out
}

// threadActions is the comments screen's own `c`: a reply to the comment the
// cursor is on, or to the thread's root when the cursor is still in the list.
func threadActions(c *cache, opts Options, repo forge.RepoRef, id string, threads func() []forge.Comment) func(string, actionContext) tea.Cmd {
	base := prActions(c, opts, repo, func(any) string { return id })
	return func(name string, ctx actionContext) tea.Cmd {
		if name != "comment" {
			return base(name, ctx)
		}
		var target int64
		var body string
		if ref, ok := ctx.Node.(commentRef); ok {
			target = ref.ID
			body = commentTextByID(threads(), ref.ID)
		} else if row, ok := ctx.Row.(threadRow); ok {
			cs := threads()
			if row.index < len(cs) {
				target, body = cs[row.index].ID, cs[row.index].Text
			}
		}
		if target == 0 {
			return say("no comment selected -- move into the thread with Tab")
		}
		return needsText(draftRef{org: opts.Org, action: "reply", target: fmt.Sprintf("%s#%s/%d", repo, id, target)},
			commentTemplate(fmt.Sprintf("Reply to comment #%d on PR #%s", target, id),
				quoted(opts, body)),
			func(text string) writeSpec {
				return writeSpec{
					Action: "comment", Title: fmt.Sprintf("reply to #%d", target),
					Repo: repo, ID: id, Body: text, ReplyTo: target, Org: opts.Org,
				}
			})
	}
}

// commentTextByID is one comment's body, for quoting into the template.
func commentTextByID(threads []forge.Comment, id int64) string {
	for _, t := range threads {
		for _, dc := range flattenComments(t) {
			if dc.c.ID == id {
				return dc.c.Text
			}
		}
	}
	return ""
}
