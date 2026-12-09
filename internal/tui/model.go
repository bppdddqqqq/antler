package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// Options is what the TUI needs from its caller. It is deliberately not
// *cli.Env: internal/cli imports internal/tui, so the reverse would be an
// import cycle. Everything here is a value or an interface the caller builds.
// IssueReader is the part of tracker.Issues these screens actually use.
//
// Declared here rather than taking tracker.Issues whole, for the same reason
// tui.IssueWriter is declared here: the consumer names what it needs. A fake in
// a test then implements three methods rather than nine, and an adapter gaining
// a tenth does not ripple into this package. jirav2 satisfies it without
// knowing this type exists.
type IssueReader interface {
	Issue(ctx context.Context, key string, fields []string) (*tracker.Issue, error)
	Search(ctx context.Context, q tracker.Query, limit int) ([]tracker.Issue, int, error)
	Comments(ctx context.Context, key string, limit int) ([]tracker.Comment, int, error)
}

type Options struct {
	Stdout io.Writer
	Stdin  io.Reader
	// Code is every code-host read, normalised. It is amendment A1: the
	// screens render forge.PullRequest and its siblings rather than decoding
	// a server's payload, so this package holds no second answer to a
	// question pkg/forge already answers -- and so a screen cannot tell
	// a Bitbucket source from a GitLab one.
	Code forge.Code
	// Issues is every issue read, normalised, for the same reason Code and
	// Wiki are. It is what closed the grand design's "fourth surface"
	// finding: this package used to issue its own /rest/api/2 calls, so a
	// Cloud or GitLab organisation lost Jira inside the TUI while the CLI
	// read it fine.
	Issues IssueReader
	// HistoryLines and ActivityLine are `antler issue history`'s and `antler
	// pr activity`'s own rendering of one entry, handed in because the CLI
	// owns it: historySides' shared-prefix cut is what stops a sprint list
	// that gained one sprint reading as no change, and a second copy here is
	// how the pane and the command come to disagree about what changed.
	// HistoryLines' first line is the entry's header. Nil leaves the History
	// or Activity row unoffered rather than drawn in a format nobody wrote.
	HistoryLines func(tracker.Change) []string
	ActivityLine func(forge.Activity) string
	// NewWriter builds a writer for one write.
	//
	// dryRun true points the gate's Stdout at the returned buffer and sends
	// nothing, which is how the modal shows antler's OWN dry-run text rather
	// than a paraphrase -- the design calls a paraphrase a second
	// implementation of the most safety-critical text in the tool. dryRun
	// false is the execute half, and rail 5 says it is reachable from
	// exactly one place.
	//
	// It is a func rather than a value because the gate carries the answers
	// to --dry-run and --yes, so a writer cached across both would be a
	// writer that had stopped asking. It is supplied by the caller for the
	// same reason Src and Code are: gateSender is unexported in internal/cli,
	// which imports this package.
	NewWriter func(dryRun bool) (forge.CodeWriter, *bytes.Buffer, error)
	// NewIssueWriter is NewWriter's counterpart for the issue writes, and
	// carries every one of its rules. A tracker has no forge adapter --
	// pkg/forge models code hosts and nothing else -- so the interface
	// is declared in this package and satisfied by the caller.
	NewIssueWriter func(dryRun bool) (IssueWriter, *bytes.Buffer, error)
	// PlanPRCreate is what `antler pr create` decides before it asks -- the
	// default target, the refs, the default reviewers, the refusals -- and
	// it is answered in internal/cli for the reason NewWriter is: a create
	// planned here would be a second implementation of it, which is how the
	// TUI came to send an empty target. Nil refuses every create by name.
	PlanPRCreate func(ctx context.Context, r create.PRRequest) (create.PRPlan, error)
	// PRCreateDefaults is what a pull-request template is pre-filled with,
	// read in internal/cli before the editor opens, for the reason
	// PlanPRCreate is answered there. Nil opens the template with no
	// defaults and a line saying so.
	PRCreateDefaults func(ctx context.Context, repo forge.RepoRef, source string) create.PRDefaults
	// PlanIssueCreate and IssueCreateDefaults are PlanPRCreate and
	// PRCreateDefaults for an issue: antler issue create's own planning, and
	// the template's pre-fill, both answered in internal/cli. Nil refuses
	// the create by name, and opens the template with no defaults.
	PlanIssueCreate     func(ctx context.Context, r create.IssueRequest) (create.IssuePlan, error)
	IssueCreateDefaults func(ctx context.Context, project string) create.IssueDefaults
	// ReadOnly restores the read-only TUI exactly. It is checked before an
	// action dispatches at all, so under it nothing about a write runs -- not
	// even the part that would only open $EDITOR to gather text. A write
	// needing prose that opened the editor and then refused would have taken
	// over the terminal for a write it was never going to make.
	ReadOnly bool
	// QuoteContext quotes the parent comment, or the marked diff lines, into
	// the $EDITOR template. It is on by default and --no-quote-context turns
	// it off: quoting is the one place this tool puts server content on disk,
	// so the switch that closes it has to be real rather than cosmetic.
	QuoteContext bool
	// Drafts is where text typed for a write that did not go out is kept,
	// and offered from the next time that write is opened (G-S1). A session
	// field: it is where this person's scratch lives, whichever
	// organisation's row the text was for. The zero value keeps nothing.
	Drafts DraftStore
	// editorFn, copyFn and openFn are the three things this program hands to
	// the outside world: a terminal for $EDITOR, the clipboard, and a
	// browser. Each is nil in the real program and supplied by a test, which
	// is what makes the whole write path exercisable without any of the
	// three. copyFn says what carried the copy, as clipboardEnv.copy does:
	// a program's name, or viaTerminal for the model to write as OSC 52.
	editorFn func(template string) (string, error)
	copyFn   func(text string) (via string, err error)
	openFn   func(url string) error
	// selectDebounce is how long the cursor must rest before its row's
	// detail is fetched. Zero means the real one; the screen harness cuts it
	// to nothing, because it is a property of the fetch schedule rather than
	// of the frame and leaving it would make every screen test sleep.
	selectDebounce time.Duration
	// ciRedrawEvery is how often a CI tab's running rows are redrawn with the
	// timer off. Zero means the real one (ciRedrawDefault); the harness cuts
	// it to nothing and holds the tick, for the reason it cuts selectDebounce.
	ciRedrawEvery time.Duration
	// Repo names the repository the code-host screens read. Resolved by the
	// caller, because "which project, which repo" is a config question with a
	// flag > user config > built-in precedence that internal/cli already
	// answers -- the TUI must not answer it a second way and disagree with
	// the CLI.
	Repo forge.RepoRef
	// Repos is every repository the configuration names, in its own order,
	// and Project is the namespace the repository listing reads. Both are
	// resolved by the caller for the same reason Repo is.
	Repos   []forge.RepoRef
	Project string
	// NoRepos is the command that configures a repository -- `antler config
	// set github.repos '["owner/repo"]'` -- when this organisation fills the
	// code role and its configuration names none; "" otherwise. Which key
	// reaches the organisation is a config question, so internal/cli answers
	// it. Without a repository there is no pull-request list to offer, so
	// the code menu and the Overview's My PRs say so and show this, rather
	// than the program refusing to start (E4).
	NoRepos string
	// NoProject is the command that names the code host's project -- `antler
	// config set github.project owner` -- when this organisation fills the
	// code role and its configuration names none; "" otherwise. "Repos in
	// the project" lists that project's repositories, and with none it says
	// this rather than asking an adapter that would refuse with a flag the
	// TUI cannot take.
	NoProject string
	// Unopened is, for each role this organisation fills whose source could
	// not be opened -- no adapter for its contract, a missing credential --
	// why, in the command line's own words for that source; its adapter is
	// nil. It used to stop the program at start; now the rest opens and that
	// role's menu says this, in one line (unopenedScreen). nil when every
	// filled role opened.
	Unopened map[config.Role]string
	// JiraProject is the project the issue lists default to -- "" when the
	// configuration names none, which the lists then read as every project
	// it registers -- and IssuesQuery and MineQuery build the two searches
	// they run. The queries are handed in rather than written here because
	// internal/cli owns them AND the form each tracker is sent: JQL to Jira,
	// the structured fields to GitLab and GitHub (#162). Two copies drift,
	// and the failure mode is a list quietly showing the wrong issues -- or,
	// as the JQL-only builders these replaced did, a list that fails on every
	// tracker but one.
	JiraProject string
	IssuesQuery func(project string, sprint bool, assignee string, unassigned bool, sort string) (tracker.Query, error)
	MineQuery   func() (tracker.Query, error)
	// IssueCaps is the tracker's own declaration, which decides the menu's
	// rows: a sprint list only where there are sprints, a query prompt only
	// where there is a language, named after it.
	IssueCaps tracker.Capabilities
	// JiraSorts is the orderings `s` cycles an issue list through, in that
	// order. Handed in from the same table that turns a name into an ORDER BY
	// clause, so a sort added there becomes reachable here rather than
	// silently unavailable.
	JiraSorts []string
	// Wiki is every wiki read, normalised, for the same reason Code is: the
	// screens render wiki.Page and wiki.Space rather than decoding a payload,
	// so they cannot tell one wiki from another, and a GitLab wiki draws these
	// views in phase 6 without a line changing in them.
	//
	// nil means this organisation fills no wiki role. The menu asks, and does
	// not offer a row that would fail on Enter.
	Wiki wiki.Wiki
	// CQL turns what a person typed into a Confluence query: bare words
	// become a text search, and something already CQL is left alone. Handed
	// in because `antler cql` owns that rule, and a second copy would let the
	// TUI and the command disagree about what a typed word means.
	CQL func(string) string
	// Sections is the dashboard: the Overview, the tabs antler derives, then what
	// the user's config declares. Resolved by the caller like every other
	// configuration question here -- internal/cli reads the file, refuses a
	// section the user declared that its own adapters cannot express and
	// DROPS a derived one, so this package is handed a list it can simply
	// draw.
	//
	// The type comes from pkg/config because that is where the document's
	// shape is decoded. A copy of the schema in this package would be a second
	// spelling of it, and the two would drift silently -- the failure mode
	// IssuesQuery's own comment gives for keeping two copies of a query language.
	// It is DATA: a title, a role and some filter fields, carrying no host, no
	// credential and no source. Nothing here has become able to ask config a
	// QUESTION, and TestTheTUIUsesConfigForSectionDataOnly keeps it that way.
	Sections []config.Section
	// SectionIssues is the query an issues section sends. Handed in for the
	// reason IssuesQuery is: internal/cli owns the query language, and it also
	// owns which FORM a tracker is sent -- JQL for one that speaks it, the
	// structured fields for one that does not. It builds the query
	// the antler command a section mirrors would send, through that command's own
	// builders, so the two cannot answer differently.
	SectionIssues func(config.Section) (tracker.Query, error)
	// RepoFor resolves a repository a code section names, the way `--repo`
	// resolves one. A section naming none covers Repos.
	RepoFor func(name string) (forge.RepoRef, error)
	// Notifications is `antler log`'s report, which a notifications section
	// draws (#127): the entities in scope, which changed since the last look
	// and which are waiting, each already decided. Handed in because that
	// logic is internal/cli's and a second copy here would be a second
	// implementation of a report whose whole value is agreeing with the
	// command. It must write nothing -- no mark, no pruned ping -- because
	// the marks are the report's content. limit is `antler log -n`; 0 means that
	// command's own default. nil means a notifications section says so.
	Notifications func(ctx context.Context, limit int) (NotificationReport, error)
	// CIBuilds is the recent builds a CI tab lists, newest first, each with
	// the cells `antler ci builds` prints for it; CIBuild is one build's
	// `antler ci build` text. Both are handed in because what a build's
	// status, time and text say is internal/cli's, and a second copy here
	// would be a second `antler ci`. limit 0 means that command's own default.
	// They are an organisation's, like Code: a CI tab reads the CI of the
	// organisation it is bound to. nil CIBuilds means this organisation has
	// no CI tab, and a CI section on it says so.
	CIBuilds func(ctx context.Context, limit int) ([]CIBuild, error)
	CIBuild  func(ctx context.Context, job ci.JobPath, number int) (CIBuildView, error)
	// JiraBoard, JiraBoards and JiraQuickFilters are a Jira board as `antler
	// board show` reads it, the organisation's boards, and one board's quick
	// filters; PRCI is a pull request's CI word, as the Overview words it.
	// All four are internal/cli's -- which boards exist, the JQL a board is
	// read with, story points by name and which pull request a card links to
	// are its policy, and a second copy here would be a second `antler
	// board`. They are an organisation's, like Code: a board tab reads the
	// Jira of the organisation it is bound to. nil means this organisation
	// has none of that, which a board tab or a picker on it says. quickFilter
	// 0 is none; a server with no quick filters answers JiraQuickFilters
	// with tracker.ErrNoQuickFilters, which means "no picker", not a failure.
	JiraBoard        func(ctx context.Context, board, quickFilter int64) (JiraBoardView, error)
	JiraBoards       func(ctx context.Context) ([]JiraBoardRef, error)
	JiraQuickFilters func(ctx context.Context, board int64) ([]JiraQuickFilter, error)
	PRCI             func(ctx context.Context, repo forge.RepoRef, pr forge.PullRequest) (string, error)
	// PRChecks is the CI checks a pull request's head is judged by, read the
	// one way `antler pr checks` reads them -- the host's own pull-request
	// reading where it has one, the head commit's otherwise, refused by name
	// where it has neither -- which is internal/cli's (readPRChecks), handed
	// over so the overview cannot become a second answer to it (G-P4). nil
	// for an organisation with no code host.
	PRChecks func(ctx context.Context, repo forge.RepoRef, pr *forge.PullRequest) ([]forge.Check, error)
	// OverviewNeeds and OverviewWork are what the Overview tab reads for this
	// organisation: `antler log`'s scan with each row's Needs decided, and
	// `antler status`'s two reads plus the CI role's builds, judged. Both are
	// internal/cli's, for the reason Notifications is. They are an
	// organisation's, like Code, so each bound organisation adds its own
	// rows; nil means this organisation adds nothing to that widget.
	OverviewNeeds func(ctx context.Context) (NotificationReport, error)
	OverviewWork  func(ctx context.Context) (OverviewWork, error)
	// ProjectName is the name the header shows: the project this run is
	// about, which is one fact for the whole board, not an organisation's.
	ProjectName string
	// Dropped is the derived tabs planSectionsAs left out, each with
	// the sentence saying why. The tab bar names them and `?` says why; they
	// used to be printed to stderr, which landed on the primary screen before
	// the alt screen took over (#139, held until #122).
	Dropped []DroppedSection
	// BoardNotes are sentences about the board as a whole -- a tui.hide
	// naming no tab, say -- that `?` shows under "Board notes:" after the
	// dropped sections. They are not on the tab row, which has no room for a
	// sentence; with no tabs the landing menu's status line counts them.
	BoardNotes []string
	// RefetchEvery is how often the dashboard's sections are fetched again,
	// or zero for never -- the default (#124). internal/cli reads it from
	// tui.refetchMinutes and refuses a value outside its bounds before the
	// program starts, so a negative or overflowed interval never reaches the
	// tick; refetchTick still treats anything not positive as off.
	RefetchEvery time.Duration
	// Mouse turns mouse reporting on (tui.mouse: true, or --mouse), so the
	// wheel scrolls the pane under the pointer. Off by default (G-P1): the
	// wheel was all reporting bought, and it cost every plain drag its text
	// selection -- the one way to lift an error or a key off the screen.
	Mouse bool
	// Replaying and Recording are $ANTLER_HTTP_REPLAY and $ANTLER_HTTP_RECORD
	// as the program starts ("" when unset; --fixtures sets the first). Every
	// other command says so on stderr; this program's stderr is the screen,
	// so the status row says it instead -- see seamMarker.
	Replaying string
	Recording string
	// URLForIssue and URLForPage are what `o` opens for a Jira issue and a
	// Confluence page. Handed in because which host answers is
	// pkg/config's question and this package must not hold a second
	// answer to it. A pull request needs no equivalent: the model already
	// carries the URL its own adapter built.
	//
	// A page's link takes its space as well as its id, because a GitLab page
	// is a slug inside a project and the link names the project.
	URLForIssue func(key string) string
	URLForPage  func(space, id string) string
	// Theme is the palette to draw with: the user's tui.theme laid over the
	// built-in styles, resolved and refused by internal/cli through
	// ResolveTheme before the program starts, like Sections. The zero value
	// is the built-in palette.
	Theme Theme
	// Open is a screen to start on: `antler tui --issue` and `--pr`. The zero
	// value opens nothing.
	Open Open
	// Org is whose adapters and settings these are: "" for the organisation
	// acting this run, which is the root, and an organisation's name on an
	// entry of Orgs. Every key a screen built from these Options mints, and
	// every write it starts, names this organisation -- see forOrg.
	Org string
	// Orgs holds the Options of every other organisation this board reads
	// from, keyed by name. It is built once in internal/cli, before the
	// program starts, and never contains the acting organisation: that is
	// the root. forOrg is the only way an entry is read.
	Orgs map[string]Options
	// Narrowed is the organisation --for narrowed this run to, when that is
	// not the project's primary, and "" otherwise. The root's rows are that
	// organisation's, so a command handed over for one carries --for
	// Narrowed: pasted into a shell where nothing narrows it, it would
	// otherwise reach the primary's entity of the same number (ruling 18,
	// reached by narrowing rather than by from). A session field: it is a
	// fact about this run, not about whichever organisation's row is shown.
	Narrowed string
}

// Open names the one issue or pull request the program starts on.
//
// It is pushed over the landing screen as though it had been walked to, and
// is the very screen that walk reaches -- so Esc goes back to the dashboard
// (or the menu) and every key behaves as it would there. A strict full view
// with no way back was offered and declined in favour of this: a second kind
// of screen would be a second thing to keep in step with the first.
type Open struct {
	// Issue is an issue key, as `antler issue` takes one.
	Issue string
	// PR is a pull request's id in Repo, which internal/cli resolves the way
	// `antler pr --repo` does.
	PR   string
	Repo forge.RepoRef
}

// openAtStart pushes the screen Options.Open names, or does nothing.
func (m *model) openAtStart() tea.Cmd {
	switch o := m.opts.Open; {
	case o.Issue != "":
		return m.push(issueScreen(m.cache, m.opts, o.Issue))
	case o.PR != "":
		return m.push(prScreen(m.cache, m.opts, o.Repo, o.PR))
	}
	return nil
}

// focus is which pane the keys act on. Tab swaps it.
type focus int

const (
	focusList focus = iota
	focusText
)

type model struct {
	opts          Options
	width, height int
	cache         *cache
	// pal is what every frame draws through. It is on the model rather than a
	// package variable so a theme reaches the frame the way every other
	// Options field does, and Run can swap in the real terminal's renderer
	// without a test ever touching global state.
	pal palette

	// stack is the view tree as walked, deepest last. marks is where each
	// parent's cursor was when it was left. With tabs, both are the ACTIVE
	// tab's; the others wait in tabs.
	stack []Screen
	marks []mark
	// tabs is every section's own history, and activeTab the one on show.
	// See tabs.go.
	tabs      []tabState
	activeTab int
	list      listPane
	text      textPane
	// listKey is the top screen's cache key, kept so the status bar can show
	// how stale what you are looking at is.
	listKey cacheKey
	// pending is the key the UI is waiting on, or nil. It is what Esc stops
	// waiting for; the request itself carries on, because a bubbletea Cmd
	// cannot be recalled.
	pending *cacheKey

	// modal is the open write confirmation, or nil. gen numbers them so an
	// abandoned write's result cannot land in the next one.
	modal *modal
	gen   int
	// detached is every write whose modal was closed while it was sending,
	// by gen (G-S2). Its outcome still lands, and with no modal to claim it,
	// this is what says how it went -- on the status line -- and what still
	// invalidates what a success made stale.
	detached map[int]writeSpec
	// outcome is what a detached write's outcome said, held on the status
	// line until the person's next key: describe() answers it, because every
	// read that lands re-describes the screen -- the refetch a late success
	// asks for among them -- and a failure said once would be gone before
	// anyone read it.
	outcome string
	// outcomeErr is the error a failed detached write's outcome reports,
	// beside outcome and cleared with it: what `y` copies and `!` names
	// while the status line says it.
	outcomeErr error
	// prompt is the open one-line question, or nil. While one is open every
	// keystroke belongs to it.
	prompt *promptState

	// osc52 is a copy on its way to the terminal's clipboard as an OSC 52
	// sequence, which View writes ahead of the frame's first row until
	// osc52DoneMsg for osc52Gen lets it go (see sendOSC52); "" for none.
	osc52    string
	osc52Gen int

	// pendingSelect is the detail fetch the cursor's current row owes, held
	// back until the cursor settles. selectGen numbers the waits so a tick
	// for a row the user has already moved off lands nowhere.
	//
	// Without this, scrolling a fifty-row list issues fifty requests -- one
	// per row passed over -- for forty-nine details nobody looked at. The
	// Python TUI debounced the same way and for the same reason.
	pendingSelect detailFetch
	selectGen     int
	// selectCancel stops the detail fetch now in flight. It is minted at the
	// SETTLE rather than at the select, because a fetch the debounce swallowed
	// never needed a context at all.
	selectCancel context.CancelFunc
	// selectCtx is the context selectCancel stops, kept so a second settle on
	// the same row can send its remaining reads under it rather than minting
	// a context that would orphan the first.
	selectCtx context.Context
	// selectFor is the row selectCancel belongs to. The cancel is for the
	// cursor LEAVING a row, and selectCurrent also runs from reload() on every
	// loadedMsg -- so without this an unrelated result landing would cancel a
	// fetch the cursor never left, which on an issue row costs a third request
	// rather than saving one. The two are written together and only together,
	// so they cannot describe different rows. A settle on a different row
	// cancels what it replaces and a settle on the same row reuses it -- see
	// the selectSettledMsg arm -- so selectCancel never holds more than the one
	// context this pair currently names.
	selectFor struct {
		list string
		row  int
	}
	// selectKeys is every key sent for the row selectFor names: the reads
	// whose failure is about that row, and so may raise the banner (#235).
	// Reset with selectFor, never apart from it.
	selectKeys map[string]bool
	// textFor is the row the detail pane was last filled for. It is not
	// selectFor, which moves only when a fetch is sent, and a row whose
	// detail is cached never sends one. See showDetail for what it decides.
	textFor struct {
		list string
		row  int
	}

	// throttleTries is how many times each key has already self-healed after
	// a 429. It lives here rather than in the cache entry because the
	// self-heal DELETES that entry -- a count stored in it would reset itself
	// and the self-heal would be unbounded, which is the spin with extra
	// steps.
	throttleTries map[cacheKey]int
	// textKeys are the cache entries the detail pane on show was drawn from
	// (detail.keys). The frame reads it for the pane's age and `r` for what
	// to drop; keeping it here means neither re-renders the row to find out.
	textKeys []cacheKey
	// inflight is every key whose load has gone out and not landed, so reload
	// does not ask for one twice. See reload.
	inflight map[cacheKey]bool
	// refetchKey and refetchMark are where the cursor was on the section on
	// show when a timed refetch dropped it, so the answer puts it back. See
	// refetchSections. refetchKey's zero value is "none": no section key is
	// empty. refetchTab is whose dashboard the mark was taken on, so it is put
	// back on that tab or not at all.
	refetchKey  cacheKey
	refetchMark mark
	// ciRedrawArmed says a CI redraw tick is out, so at most one chain of
	// them runs, as refetchTick's does. See armCIRedraw.
	ciRedrawArmed bool
	refetchTab    int

	focus focus
	// previewHidden is `p` (#126): the detail pane is off and the list has the
	// whole width. The zero value is the pane shown, which is how every model
	// starts.
	previewHidden bool
	// searchQuery is the active `/` query. Empty means no search yet, which
	// is what n and N refuse on.
	searchQuery string
	status      string
	err         error
	// lastErr is the last error shown anywhere -- the banner, a failed
	// modal, a write's late failure, the editor -- which `!` opens in full
	// (G-S3). Never cleared: the banner going is not the error going.
	lastErr error
	// errOn is what the banner in err is about (#235). A failure used to
	// stay up until some later read succeeded, so it named a row the cursor
	// had left and followed the person to unrelated screens. Now it is shown
	// only while what it is about is on show, and cleared by clearStaleErr
	// as soon as it is not. A host-wide failure -- no answer, a portal, a
	// refused credential -- is about everything, and stays.
	errOn    errScope
	quitting bool

	// initCmd is the fetch the first screen owes, captured at construction.
	//
	// It lives here because bubbletea's Init has a VALUE receiver: a stack
	// pushed inside Init would be built on a copy and thrown away, leaving
	// the TUI with no screens and no explanation. newModel is the last place
	// that can mutate the model and have it survive, so the first push
	// happens there and Init only hands back what it produced.
	initCmd tea.Cmd

	// shown is, per opts.Sections index, whether that tab has ever been on
	// show. Tabs past the first are fetched when first shown, and only shown
	// tabs are refetched by the timer or R. Never cleared: a tab keeps being
	// refreshed once it has been looked at, as its count is then on the bar.
	shown []bool

	// ov is where the person is on the Overview. See overviewState for why
	// it is here and not in tabState.
	ov overviewState

	// ovFrame is the Overview's widgets as the frame being drawn built them,
	// set by overviewView on View's own copy of the model and cleared before
	// it returns, so the status row's error lookup reads those rather than
	// building every widget a second time (M9). nil everywhere else, where
	// the lookup builds them itself.
	ovFrame []widget

	// widgetBuilt is told each time an Overview widget is built: nil outside
	// the test that holds a frame to one build of each (M9).
	widgetBuilt func(widgetKind)

	// jb is what the person did to each Jira board this session -- its
	// chosen view and its folded headings -- keyed by jiraBoardUIKey. It is
	// never in tabState and never touched by push, pop or a tab switch: a
	// fold outlives every screen that showed the board. See jiraBoardUI.
	jb map[string]*jiraBoardUI

	// noQF is the organisations whose Jira has said it serves no quick
	// filters (tracker.ErrNoQuickFilters): a fact about the server, learned
	// from the first F there, after which F says so without asking and the
	// status row stops offering it. Not in the cache, which R clears: the
	// server does not grow an endpoint because a person refreshed.
	noQF map[string]bool
}

func newModel(opts Options) model {
	m := model{opts: opts, cache: newCache(nil), status: "loading",
		throttleTries: map[cacheKey]int{}, inflight: map[cacheKey]bool{},
		pal: defaultPalette(opts.Theme), ov: newOverviewState(opts), jb: map[string]*jiraBoardUI{},
		noQF: map[string]bool{}}
	// The dashboard, when there is one (#122): a person's own work is the
	// landing screen, and only tab 0 is fetched at start and the others when
	// first shown (a tab never shown reads "…"). The menus are layered on
	// top of it rather than replaced, so 0/1/2/3 open them and Esc comes back.
	//
	// With no sections -- a deliberate "sections": [], or every shipped one
	// dropped on this organisation -- the landing screen is the root menu, as
	// it was before the dashboard existed. That is the one screen that is
	// useful with nothing written down, and an empty tab bar over an empty
	// list would say nothing at all.
	if len(opts.Sections) > 0 {
		// Tab 0 is on show, so its history is m.stack itself; the other
		// slots stay empty until their tab is first shown. See tabs.go.
		m.tabs, m.activeTab = make([]tabState, len(opts.Sections)), 0
		m.markShown(0)
		first := m.push(dashboardScreen(m.cache, opts, 0))
		// The refetch timer's first tick is started here and nowhere else, and
		// each tick arms exactly one successor -- so there is only ever one
		// chain, which is why the tick needs no generation to tell a stale one
		// from a live one.
		// No sweep: tab 0's own load is `first`, and every other tab is
		// fetched when it is first shown (switchSection), so the startup cost
		// is one tab's reads.
		m.initCmd = tea.Batch(first, refetchTick(opts.RefetchEvery), m.openAtStart())
		return m
	}
	m.initCmd = m.push(rootScreen(m.cache, opts))
	m.initCmd = tea.Batch(m.initCmd, m.openAtStart())
	// Every shipped section dropped -- a GitLab organisation with several
	// repositories drops all three -- leaves no tab row to name them on, and
	// the notes must not vanish for want of one. The status line says so
	// until something replaces it, and `?` on the landing menu carries the
	// sentences, as it does on the dashboard.
	if len(opts.Dropped) > 0 {
		m.status = fmt.Sprintf("%s not shown -- ? says why", strings.Join(droppedTitles(opts.Dropped), ", "))
		if n := len(opts.BoardNotes); n > 0 {
			m.status = fmt.Sprintf("%s not shown +%d notes -- ? says why", strings.Join(droppedTitles(opts.Dropped), ", "), n)
		}
	} else if n := len(opts.BoardNotes); n > 0 {
		m.status = fmt.Sprintf("+%d notes -- ? says why", n)
	}
	return m
}

// systems is the menu, in key order: 1, 2, 3 are issues, code, wiki.
//
// The ORDER is the keymap, so it is a table rather than a loop over
// config.AllRoles -- and `filled` is what the organisation actually has, asked
// of the adapters rather than assumed. A row for a role nothing fills would
// fail on Enter, and an organisation with no wiki is now an ordinary case
// rather than a broken one.
//
// The numbers do not shift when a role is missing. A keymap that renumbers
// itself per organisation is one nobody can build a habit on, so 3 is the wiki
// whether or not this organisation has a wiki, and openSystem says so when it
// does not.
//
// A role filled by a source that could not be opened (Options.Unopened) is
// filled: its row stays, and its menu says why it cannot open.
func systems(opts Options) []struct {
	name   string
	label  string
	filled bool
	role   config.Role
} {
	unopened := func(r config.Role) bool { return opts.Unopened[r] != "" }
	return []struct {
		name   string
		label  string
		filled bool
		role   config.Role
	}{
		{"jira", "Issues", opts.Issues != nil || unopened(config.RoleIssues), config.RoleIssues},
		// Named by the host itself (forge.Vocabulary): this row read
		// "Bitbucket" on a GitHub or GitLab workspace.
		{"bitbucket", hostWords(opts.Code).Product + " - pull requests", opts.Code != nil || unopened(config.RoleCode), config.RoleCode},
		// And the wiki by its source (wiki.Vocabulary): this read
		// "Confluence" where the wiki is a GitLab project's.
		{"confluence", wikiRowLabel(opts.Wiki), opts.Wiki != nil || unopened(config.RoleWiki), config.RoleWiki},
	}
}

// systemWord is a system's key as the help names it with nothing filling its
// role -- navEntries' own words, "the code host" and "the wiki", which
// hostWords and wikiWord fall back to as well.
func systemWord(name string) string {
	for _, e := range navEntries {
		if e.Name == name {
			return e.Help
		}
	}
	return name
}

// unopenedScreen is a role's menu when its source could not be opened: one
// row saying why, in the command line's words for that source (why), with
// the whole of it in the detail and where to look next. The row is an error
// row, so it wraps into the pane, and `!` and `y` have all of it.
func unopenedScreen(org, title, why string) Screen {
	err := errors.New(why)
	return Screen{
		org:   org,
		Name:  "unopened",
		Title: title,
		rowsFn: func() []listRow {
			return []listRow{{Cells: []string{"  cannot open: " + oneLine(why)}, Style: "error", Payload: errorView{err}}}
		},
		onSelect: func(any, int) (detail, detailFetch) {
			return detail{Title: "Cannot open", Text: why + "\n\nThe rest of antler tui works without it. " +
				"antler context shows which source fills each role; fix that source, then start antler tui again."}, nil
		},
	}
}

// rootScreen is the menu every session starts on, carrying one row per role
// this organisation fills.
func rootScreen(c *cache, opts Options) Screen {
	var rows []listRow
	for _, sys := range systems(opts) {
		if !sys.filled {
			continue
		}
		rows = append(rows, listRow{Cells: []string{sys.label}, Payload: systemRow{sys.name}})
	}
	return Screen{
		org:    opts.Org,
		Name:   "root",
		Title:  "antler",
		rowsFn: func() []listRow { return rows },
		onEnter: func(payload any) tea.Cmd {
			r, ok := payload.(systemRow)
			if !ok {
				return nil
			}
			return func() tea.Msg { return openSystemMsg{name: r.name} }
		},
	}
}

// isMenu reports whether a screen is one the menu keys 0 and 1-3 open.
func isMenu(s *Screen) bool {
	if s == nil {
		return false
	}
	switch s.Name {
	case "root", "jira-menu", "bb-menu", "cf-menu":
		return true
	}
	return false
}

// openOnTab opens a menu over the screen on show: pushed from any other
// screen, but REPLACING a menu already on top. A person pressing 1, then 0,
// then 2 is looking for the right menu, not building a history of them --
// stacking each meant one Esc per menu tried before getting back to where the
// first was opened. replace keeps the marks below, so one Esc still lands on
// that screen with its row and focus.
//
// On the landing menu, with no tabs, the stack was already reset to the root,
// so the root on top is the bottom screen and must be pushed on, not replaced.
func (m *model) openOnTab(s Screen) tea.Cmd {
	if m.hasTabs() && len(m.stack) > 1 && isMenu(m.current()) {
		return m.replace(s)
	}
	return m.push(s)
}

// systemRow is a root-menu row: which system it opens.
type systemRow struct{ name string }

// openMenu is 0: the three-row system menu.
//
// With tabs it is opened on top of the active tab, wherever that tab was
// drilled to, so Esc out of it returns to the screen it was opened from, with
// its row and focus. Resetting to the dashboard instead threw away the very
// history a tab exists to keep. See openOnTab for a menu key on a menu.
//
// On the landing menu, with no tabs, the root menu IS the bottom screen: 0
// resets the stack to it exactly as 1/2/3 do, so the menu never lands under
// whatever was drilled into.
func (m *model) openMenu() tea.Cmd {
	if len(m.stack) == 0 {
		return nil
	}
	if m.hasTabs() {
		return m.openOnTab(rootScreen(m.cache, m.opts))
	}
	m.pending = nil
	m.stack = m.stack[:1]
	m.marks = nil
	m.focus = focusList
	m.list.Selected, m.list.Top = 0, 0
	// With no tabs newModel's first push is the root menu, so the bottom
	// screen is always the root and resetting to it is the whole of 0.
	cmd := m.reload()
	m.status = m.describe()
	return cmd
}

// openSystem opens one system's menu: on top of the active tab when there are
// tabs, as openMenu does (see openOnTab), and on the landing menu after
// resetting to it.
func (m *model) openSystem(name string) tea.Cmd {
	if len(m.stack) == 0 {
		return nil
	}
	if !m.hasTabs() {
		m.pending = nil
		m.stack = m.stack[:1]
		// marks holds one entry per parent screen, so truncating the stack
		// has to truncate it too -- otherwise pop() would restore a cursor
		// position belonging to a screen that is no longer underneath this one.
		m.marks = nil
		m.focus = focusList
		m.list.Selected, m.list.Top = 0, 0
	}

	// Unfilled is a different sentence from unknown, and the difference is the
	// one a person acts on: "this organisation has no wiki" sends them to `antler
	// context`, where "not in this build" sends them to the changelog. The old
	// message said the second for both.
	for _, sys := range systems(m.opts) {
		if sys.name != name {
			continue
		}
		if !sys.filled {
			// In the words the help gives the key, which name the role and
			// not a product: "bitbucket:" on a Jira Cloud site with no code
			// host, or "confluence:" on GitHub, named something nobody had
			// configured.
			m.status = systemWord(name) + ": this organisation fills no such role (see: antler context)"
			return nil
		}
		if why := m.opts.Unopened[sys.role]; why != "" {
			title := strings.TrimSuffix(strings.TrimSuffix(sys.label, " - pull requests"), " - search")
			return m.openOnTab(unopenedScreen(m.opts.Org, title, why))
		}
		switch name {
		case "jira":
			return m.openOnTab(jiraMenuScreen(m.cache, m.opts))
		case "bitbucket":
			return m.openOnTab(bitbucketMenuScreen(m.cache, m.opts))
		case "confluence":
			return m.openOnTab(confluenceMenuScreen(m.cache, m.opts))
		}
	}
	// Said rather than swallowed. A key that goes silent is worse than one
	// that explains itself.
	m.status = name + ": not in this build"
	return nil
}

// loadedMsg is one finished fetch. It carries its key so a result that arrives
// after the user has moved on lands in the cache rather than on the screen --
// which is what stops an abandoned read overwriting the view you walked to
// while it was in flight.
type loadedMsg struct {
	key   cacheKey
	value any
	err   error
	// seed is what else this answer already said, filed under the keys that
	// would otherwise be fetched for it -- a pull-request list's items are
	// the overviews its rows would each have asked for. Filed only when the
	// read succeeded, on the main loop, beside value.
	seed []seeded
	// org and repo say where a list came from, for dropStaleDetails: a list's
	// value names its rows but not their organisation, and a plain
	// pull-request list not its repository. org is "" for the acting one.
	// Neither is read for a load that is not a list.
	org  string
	repo forge.RepoRef
	// quiet is a read whose failure costs only its own key: no banner, no
	// status line. See landQuiet.
	quiet bool
	// bound is what a capped read knew about the rows it did not fetch,
	// filed beside value; nil for a read that was not capped.
	bound *listBound
	// with is the keys read off this answer, which go stale with it: a pull
	// request's checks and merge check (prReadOff). Dropped when it lands.
	with []cacheKey
}

// seeded is one entry a load's answer fills beyond its own key, and the keys
// read off that entry, which a fresh one drops (see loadedMsg.with).
type seeded struct {
	key   cacheKey
	value any
	bound *listBound
	with  []cacheKey
}

// putLoaded files a successful load and everything it seeds.
//
// A list that lands first drops the cached details of the rows it says have
// changed since those details were stored (see dropStaleDetails), then files
// itself and its seeds -- before, so the seeds are never the thing dropped.
//
// What was read off an entry that lands again -- a pull request's checks and
// merge check -- is dropped with it (dropReadOff), so the next selection asks
// for them anew.
func (m *model) putLoaded(msg loadedMsg) {
	m.dropStaleDetails(msg.org, msg.value)
	if prs, ok := msg.value.([]forge.PullRequest); ok {
		m.dropStalePRComments(msg.org, msg.repo, prs)
	}
	m.cache.putBounded(msg.key, msg.value, msg.bound)
	m.dropReadOff(msg.with)
	for _, sd := range msg.seed {
		m.cache.putBounded(sd.key, sd.value, sd.bound)
		m.dropReadOff(sd.with)
	}
}

// dropReadOff drops keys read off an entry that has just been read again.
//
// A pull request's checks and merge check were read once, when its screen
// was opened, and then only expired by age on selection: the refetch timer
// re-read the list and with it every pull request it seeds, and left them, so
// "running" stayed running beside a pull request the tick had just refreshed
// (P4-C's follow-up). They describe the pull request's head, so they are
// asked again whenever it is. A key in flight is left alone, its answer being
// newer than what dropped it; so is a screen's own list (isScreenKey). This
// cannot spin: a checks or merge read lands under its own key and re-reads no
// pull request, so only a list landing, the pull request's own read -- a
// person's r, an expiry, the timer -- drops them, once each.
func (m *model) dropReadOff(keys []cacheKey) {
	for _, k := range keys {
		if m.inflight[k] || m.isScreenKey(k) {
			continue
		}
		m.cache.drop(k)
	}
}

// beginWriteMsg asks the model to open the write modal.
//
// A screen's onAction returns this rather than opening the modal itself,
// because onAction runs while the model is a value being updated and cannot
// mutate it. Routing through a message is also what keeps beginWrite -- and
// therefore the ReadOnly check inside it -- on the main loop.
type beginWriteMsg struct{ spec writeSpec }

// errMsg is a failure with no key behind it. It exists so the failure reaches
// the screen: a TUI that leaves "loading" up with nothing said is
// indistinguishable from one that is still working.
type errMsg struct{ err error }

// pushMsg drills into a screen, replaceMsg swaps the top one for another view
// of the same subject, and statusMsg says something on the bottom row.
//
// A screen's onEnter, onCycle and onAction return one of these rather than
// doing it: they run while the model is a value being updated and cannot
// mutate it, and a closure that captured *model would hold the address of
// whichever copy happened to build it -- live for one message and stale
// forever after.
type pushMsg struct{ screen Screen }
type replaceMsg struct{ screen Screen }
type statusMsg struct{ text string }

// selectSettledMsg fires when the cursor has stayed on one row long enough to
// be worth fetching its detail. It carries the generation it was started for,
// so a tick for a row already moved off does nothing.
type selectSettledMsg struct{ gen int }

// throttleRetryMsg is one self-heal: the delay a 429 asked for has passed, so
// the key it poisoned is dropped and asked for again.
//
// It carries the KEY rather than a generation. A generation answers "is this
// still current", which is the wrong question here: the action is per key, not
// per screen, and a tick for a key whose screen has been left can poison
// nothing -- it drops that key, which costs a refetch when the user returns. A
// generation would have discarded the tick and left the throttled entry in
// place instead, which is worse.
type throttleRetryMsg struct{ key cacheKey }

// refetchTickMsg is one tick of the dashboard's refetch timer (#124). It is
// throttleRetryMsg with a different clock: it drops keys and lets the load
// paths that already exist ask for them again. It carries nothing, because
// its keys are every section's and there is only ever one timer -- see
// newModel.
type refetchTickMsg struct{}

// refetchTick arms the next tick, or nothing when the timer is off.
//
// The next tick is armed when this one is HANDLED, not when its reads land.
// Waiting for the answers would need a count of what is still out, and a count
// is state that a swallowed or cancelled answer leaves wrong for good -- a
// timer stopped with nothing on screen to say so. It buys nothing either: a
// key still in flight when the next tick comes is skipped, so a slow host
// costs a skipped round, never a second request for the same key.
func refetchTick(every time.Duration) tea.Cmd {
	if every <= 0 {
		return nil
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return refetchTickMsg{} })
}

const (
	// maxSelfHeals is how many times one key re-asks after a 429 before it
	// waits for a person. Two, because a host still throttling after two
	// honoured delays will not be talked round by a third, and an unbounded
	// self-heal is the spin the caching exists to prevent.
	maxSelfHeals = 2
	// defaultThrottleWait is the self-heal delay when the host sent no
	// Retry-After at all -- which is the case this design has to assume,
	// because nothing here has ever measured one.
	defaultThrottleWait = 5 * time.Second
)

// selectDebounce is how long the cursor must rest before its row's detail is
// fetched. The Python TUI used the same 150ms.
const selectDebounce = 150 * time.Millisecond

// openSystemMsg is 1 / 2 / 3: go to one system's menu.
//
// The stack is RESET to the root rather than pushed onto, so switching
// systems always lands on that system's menu and never buries it under
// whatever the previous system had drilled into.
type openSystemMsg struct{ name string }

func (m model) Init() tea.Cmd { return m.initCmd }

// meFromCache is the viewer's login on organisation org, or "" when the
// lookup has not landed or failed. A failed lookup reads as no identity rather
// than as an error: the badges that do not need it must still render. The
// key is per organisation and not per screen: it is a fact about the session
// on that organisation's host rather than about a view (meKeyFor).
func meFromCache(c *cache, org string) (string, bool) {
	v, _, ok := c.get(meKeyFor(org))
	if !ok {
		return "", false
	}
	s, _ := v.(string)
	return s, true
}

// loadMeOnce is loadMe unless a login is already cached: a list that re-asks
// who the viewer is on every visit spends a request of the host's budget on
// an answer that cannot have changed.
//
// A cached FAILURE is asked again. loadMe caches one as "" so the badges
// render without it, and treating that as answered would lose every badge
// for the session over one refused lookup at launch -- a 429 or a VPN blip --
// with nothing on screen to say so.
func loadMeOnce(c *cache, opts Options) tea.Cmd {
	if me, _ := meFromCache(c, opts.Org); me != "" {
		return nil
	}
	return loadMe(opts)
}

// loadMe fetches the viewer's login once per session.
//
// A failure is cached as "" rather than reported. That is deliberate: this is
// a lookup the badges want, not one the user asked for, and putting "could not
// determine the Bitbucket user for this PAT" on the banner over a pull-request
// list nobody had trouble reading would be noise.
func loadMe(opts Options) tea.Cmd {
	k := meKeyFor(opts.Org)
	return func() tea.Msg {
		if opts.Code == nil {
			return loadedMsg{key: k, value: ""}
		}
		u, err := opts.Code.Me(context.Background())
		if err != nil {
			return loadedMsg{key: k, value: ""}
		}
		return loadedMsg{key: k, value: u.Name}
	}
}

// scheduleSelfHeal is the 429 carve-out: the one status that means "ask again
// shortly" must not be recorded as terminal. It returns the tick that re-asks,
// and the status line that says so.
//
// The entry is still CACHED by the caller -- reload refetches on a miss and a
// reload happens every time anything else lands, so leaving it out spins
// against a server already saying no, which is what the comment above that
// cache.put has always said. What changes is that a tick drops it again after
// the delay the host itself asked for.
//
// That delay has no ceiling here, unlike the retry in pkg/transport. The
// ceiling there exists because a BLOCKING wait inside a client whose own
// JSON calls are bounded at 30s looks like a hang; a tea.Tick blocks nothing and the browser
// stays usable while it runs.
func (m *model) scheduleSelfHeal(k cacheKey, err error) (tea.Cmd, string) {
	if m.throttleTries == nil {
		// A model built by hand rather than by newModel.
		m.throttleTries = map[cacheKey]int{}
	}
	wait, _ := transport.Throttled(err)
	if wait <= 0 {
		wait = defaultThrottleWait
	}
	if m.throttleTries[k] >= maxSelfHeals {
		return nil, "throttled -- r to retry"
	}
	m.throttleTries[k]++
	return tea.Tick(wait, func(time.Time) tea.Msg { return throttleRetryMsg{key: k} }),
		fmt.Sprintf("throttled; retrying in %s", wait.Round(time.Second))
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// The end of a copy's hold on the frame, before anything can swallow it:
	// a failed modal's y copies too, and a hold the modal ate would ask the
	// terminal again every time the first row changed, for the session.
	if done, ok := msg.(osc52DoneMsg); ok {
		if done.gen == m.osc52Gen {
			m.osc52 = ""
		}
		return m, nil
	}
	// The modal takes every message while it is open, including keys. That
	// is what makes its ordering -- preview, confirm, run -- something the
	// rest of the UI cannot step around: no screen's key handler runs while
	// a write is being confirmed.
	if m.modal != nil {
		// A load that lands while the modal is open is swallowed with
		// everything else, as it always was, and the next reload asks for it
		// again on the miss -- but only if it is no longer marked in flight.
		// Left marked, its key would never be asked for again, not even by r:
		// every tab whose first fetch landed behind a modal opened quickly would
		// read "…" for the rest of the session.
		if l, isLoad := msg.(loadedMsg); isLoad {
			delete(m.inflight, l.key)
			// A swallowed answer spends the refetch's cursor mark as a
			// landed one would, or the next answer for that key -- a
			// person's own r -- would restore it.
			if l.key.joined == m.refetchKey.joined {
				m.refetchKey = cacheKey{}
			}
		}
		// A refetch tick is not swallowed with the rest: each tick arms the
		// next, so swallowing one would end the timer for the session. It
		// re-arms and skips this round rather than refetching behind the
		// modal, whose answers would be swallowed too -- every dropped tab
		// left at "…" until something happened to reload it.
		if _, tick := msg.(refetchTickMsg); tick {
			return m, refetchTick(m.opts.RefetchEvery)
		}
		// A CI redraw tick is the same kind of chain, but it is not re-armed
		// here: nothing behind the modal is on show to redraw. It only clears
		// the mark, which armCIRedraw reads as "a tick is out" -- left set, no
		// reload would ever arm another and a running row's age would stop
		// moving for the session. The next reload re-arms it.
		if _, redraw := msg.(ciRedrawMsg); redraw {
			m.ciRedrawArmed = false
			return m, nil
		}
		if _, isSize := msg.(tea.WindowSizeMsg); !isSize {
			cmd, handled := m.updateModal(msg)
			if handled {
				// Whatever closed it, a list on show that is a miss is asked for
				// again: a late success landing behind this modal invalidated
				// it and reloaded, and that answer was swallowed above with
				// everything else. Only the done modal's close asked again, so
				// Esc on another confirmation left the list on "loading..."
				// (M8). Only a miss: a reload re-selects the row, and a detail
				// landing then re-describes the screen over the status line
				// this close just set -- where its draft went, say.
				if _, _, cached := m.cache.get(m.listKey); m.modal == nil && !cached {
					cmd = tea.Batch(cmd, m.reload())
				}
				return m, cmd
			}
		}
	}
	// A prompt takes every keystroke while it is open, for the same reason
	// the modal does: half a typed query must not be read as navigation.
	if m.prompt != nil {
		if k, isKey := msg.(tea.KeyMsg); isKey {
			return m, m.promptKey(k)
		}
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		widthChanged := msg.Width != m.width
		// A board's view is re-derived at every size (decision 13), so the
		// one drawn at the old size is taken before the size changes: a
		// resize across the fit rebuilds its rows and keeps the card.
		before, _ := m.boardViewOf(m.current())
		wasBoard := m.current() != nil && m.current().jiraBoard != nil
		m.width, m.height = msg.Width, msg.Height
		m.clampOverview()
		if cmd, switched := m.boardResized(before, wasBoard); switched {
			return m, cmd
		}
		// The detail pane is wrapped when it is filled, at the width of that
		// moment, so a new width re-renders it. Without this a detail filled
		// before the first size arrived stayed wrapped at one column, and a
		// resized terminal kept the old wrapping until the cursor moved --
		// which fixture replay, answering before any size is known, reaches
		// at launch.
		if widthChanged {
			return m, m.selectCurrent()
		}
		return m, nil

	case loadedMsg:
		delete(m.inflight, msg.key)
		// A server with no quick filters is an answer, not a failure: it
		// takes the picker away and says so, and never reaches the banner.
		if _, none := msg.value.(noQuickFilters); none && msg.err == nil {
			return m, m.landNoQuickFilters(msg)
		}
		// The answer to a timed refetch of the section on show puts the
		// cursor back where the tick found it -- only on the tab the mark was
		// taken on, with its dashboard still on top. The mark is spent by any
		// answer for its key -- a failure, or one landing after the tab was
		// left -- so a later `r` on that tab cannot restore a stale one.
		// A failure that puts the last good rows back (G-S9) puts the cursor
		// back with them, as a landed answer does.
		restoreCursor := false
		if m.refetchKey.joined != "" && msg.key.joined == m.refetchKey.joined {
			restoreCursor = m.activeTab == m.refetchTab && m.onTabBottom() &&
				msg.key.joined == m.listKey.joined
			m.refetchKey = cacheKey{}
		}
		// A section behind another tab: its answer lands in the cache, which
		// is what its count reads, and touches nothing about the screen on
		// show -- no banner, no status line. A failing section costs its own
		// tab and nothing else (D3). A cancellation is still dropped whole,
		// and a 429 still schedules its self-heal, which re-asks through
		// sectionLoadFor.
		if msg.quiet {
			return m, m.landQuiet(msg)
		}
		if m.isBackgroundSection(msg.key) {
			if errors.Is(msg.err, context.Canceled) {
				return m, nil
			}
			if m.pending != nil && m.pending.joined == msg.key.joined {
				m.pending = nil
			}
			if msg.err != nil {
				// The last good answer stays, marked, where there is one
				// (G-S9): a tab's count and the Overview's widgets keep
				// what they had and say the refresh failed.
				m.cache.fail(msg.key, msg.err)
				var heal tea.Cmd
				if _, throttledNow := transport.Throttled(msg.err); throttledNow {
					saved := m.status
					heal, _ = m.scheduleSelfHeal(msg.key, msg.err)
					m.status = saved
				}
				cmd := m.reload()
				m.describeOverview(msg.key)
				return m, tea.Batch(cmd, heal)
			}
			delete(m.throttleTries, msg.key)
			m.putLoaded(msg)
			cmd := m.reload()
			m.describeOverview(msg.key)
			return m, cmd
		}
		if msg.err != nil {
			// A cancellation is not a server failure, and is dropped WHOLE:
			// not cached, not on m.err, and no reload. Caching it poisons the
			// key the user is walking back to, because reload refetches on a
			// MISS and a cached error is a hit. Nothing about the list
			// changed, so there is nothing to reload.
			//
			// It does re-select, and must. A read still queued when the cursor
			// left is cancelled, and the cursor can be back on that row before
			// the cancellation lands -- finding the key in flight, and so
			// asking for nothing. Once it has landed the key is free again,
			// and this is the only moment anything could notice. It is not
			// the loop it once was: selectCurrent cancels only when the
			// cursor has moved, and never re-sends a key already out.
			if errors.Is(msg.err, context.Canceled) {
				if m.pending != nil && m.pending.joined == msg.key.joined {
					m.pending = nil
				}
				return m, m.selectCurrent()
			}
			// The FAILURE is cached, under the key the read was for. Leaving
			// the entry empty means the next reload finds a miss and issues
			// the fetch again -- and a reload happens every time anything
			// else lands, so one failed read plus one successful identity
			// lookup is an endless retry against a server that is already
			// saying no. The Python TUI cached the error for the same
			// reason. `r` drops the entry, which is how a retry is asked
			// for rather than inflicted.
			//
			// Unless the read was a refresh of something that had landed:
			// then the last good answer goes back on show, marked, and the
			// failure is said beside it -- "refresh failed 2m ago — ! for
			// why" -- rather than put where the rows were (G-S9). No banner
			// over rows still worth reading; `!` has the whole error.
			if m.cache.fail(msg.key, msg.err) {
				m.noteErr(msg.err)
				if m.pending != nil && m.pending.joined == msg.key.joined {
					m.pending = nil
				}
				if restoreCursor {
					m.list.Selected, m.list.Top = m.refetchMark.selected, m.refetchMark.top
				}
				var heal tea.Cmd
				if _, throttledNow := transport.Throttled(msg.err); throttledNow {
					heal, _ = m.scheduleSelfHeal(msg.key, msg.err)
				}
				cmd := m.reload()
				m.status = m.describe()
				return m, tea.Batch(cmd, heal)
			}
			if m.raiseErr(msg.key, msg.err) {
				m.status = "read failed"
			}
			if m.pending != nil && m.pending.joined == msg.key.joined {
				m.pending = nil
			}
			// A 429 is the exception the caching rule needs: it is the one
			// status that means "ask again shortly", so it is cached like
			// everything else -- nothing else stops the spin -- but it is not
			// left terminal.
			var heal tea.Cmd
			if _, throttledNow := transport.Throttled(msg.err); throttledNow {
				heal, m.status = m.scheduleSelfHeal(msg.key, msg.err)
				if heal != nil {
					// The red banner is cleared while a self-heal is pending:
					// it would be reporting a failure the browser is already
					// handling, under a status line that says so. Once the
					// budget is spent the read really has failed and the
					// banner stays up, which is the difference a person acts
					// on.
					m.err = nil
				}
			}
			return m, tea.Batch(m.reload(), heal)
		}
		// A read that landed clears that key's self-heal budget, or a key
		// throttled once an hour would spend its two over a session and never
		// get them back.
		delete(m.throttleTries, msg.key)
		m.putLoaded(msg)
		m.clearErrFor(msg.key)
		if m.pending != nil && m.pending.joined == msg.key.joined {
			m.pending = nil
		}
		if restoreCursor {
			// reload clamps it, so a list that shrank meanwhile ends on its
			// last row rather than off the end.
			m.list.Selected, m.list.Top = m.refetchMark.selected, m.refetchMark.top
		}
		// Reloaded rather than assigned: the screen that asked for this key
		// may no longer be on top, and rowsFn is what knows whether this
		// result is the one the current screen wanted. That is rail 3 doing
		// its job rather than being merely honoured.
		cmd := m.reload()
		m.status = m.describe()
		return m, cmd

	case throttleRetryMsg:
		// Dropping the entry is what makes reload's own cache check re-issue
		// the read -- the same mechanism `r` uses, and the reason there is no
		// second place that knows how to ask for a key again.
		m.cache.drop(msg.key)
		// The two VISIBLE fields are only touched when this tick is about the
		// screen on show. Carrying a key rather than a generation is what lets
		// the tick fire while another screen is on top, and it can poison that
		// screen's cache no more than it can its own -- but it would happily
		// wipe its error banner and overwrite its status line with "retrying"
		// for something it is not showing. A tick for a DETAIL key leaves both
		// alone; the fetch it causes sets the status when it lands.
		if msg.key.joined == m.listKey.joined {
			m.err, m.status = nil, "retrying"
			return m, m.reload()
		}
		// A section behind another tab is re-asked for here, since reload
		// only refetches the screen on show.
		return m, tea.Batch(m.reload(), m.sectionLoadFor(msg.key))

	case ciRedrawMsg:
		return m, m.redrawCI()

	case refetchTickMsg:
		return m, tea.Batch(m.refetchSections(), refetchTick(m.opts.RefetchEvery))

	case beginWriteMsg:
		return m, m.beginWrite(msg.spec)

	case writeDoneMsg:
		// No modal is open, so this is a write whose modal was closed while
		// it was sending.
		return m, m.lateOutcome(msg)

	case pushMsg:
		return m, m.push(msg.screen)

	case replaceMsg:
		return m, m.replace(msg.screen)

	case statusMsg:
		m.status = msg.text
		return m, nil

	case boardFoldMsg:
		return m, m.applyBoardFold(msg)

	case openSystemMsg:
		return m, m.openSystem(msg.name)

	case searchMsg:
		m.applySearch(msg.query)
		return m, m.selectCurrent()

	case needsTextMsg:
		// A draft kept for this action on this target is offered: the editor
		// opens on it rather than on an empty template (G-S1). Only here, on
		// a fresh request -- a reopen after a refusal is already the text.
		//
		// Except a draft of an edit whose base is not the server's text now:
		// that draft is a revert of whatever changed meanwhile, so the editor
		// opens on the server's text, and where the draft is gets said (C1).
		if d, ok := loadDraft(m.opts.Drafts, msg.draft); ok && d.offers(msg.draft) {
			msg.template = withDraft(msg.template, d)
			msg.fromDraft, msg.maySent = true, d.maySent
		}
		// An edit keeps a draft per base, so one kept against the server's
		// text now can be offered while older ones are named beside it.
		if older := olderDrafts(m.opts.Drafts, msg.draft); len(older) > 0 {
			msg.template = withOlderDraft(msg.template, older)
			msg.olderDraft = older[0].path
		}
		return m, m.openEditor(msg)

	case reeditMsg:
		return m, m.reedit(msg)

	case editedMsg:
		if msg.err != nil {
			m.noteErr(msg.err)
			m.status = "editor failed: " + msg.err.Error()
			// An editor that never started says so in its own words, which
			// already name what was tried.
			var notStarted *editorStartError
			if errors.As(msg.err, &notStarted) {
				m.status = msg.err.Error()
			}
			return m, nil
		}
		if msg.refused != nil {
			req := m.reopenText(msg.refused.req, msg.refused.raw, msg.refused.err)
			m.status = refusedStatus
			return m, m.openEditor(req)
		}
		if msg.reopen != nil {
			m.status = refusedStatus
			if msg.status != "" {
				m.status = msg.status
			}
			return m, m.openEditor(*msg.reopen)
		}
		if !msg.discard.zero() {
			dropDraft(m.opts.Drafts, msg.discard)
			m.status = "nothing written -- the draft is discarded"
			return m, nil
		}
		if msg.spec == nil {
			m.status = "nothing written -- cancelled"
			if msg.status != "" {
				m.status = msg.status
			}
			return m, nil
		}
		// The refusal is over once a round parses. Left on screen, its "fix it
		// in the editor" would outlive it and misdescribe a later failure of
		// the write itself, which no editor can fix.
		m.status = m.describe()
		if msg.status != "" {
			m.status = msg.status
		}
		return m, m.beginWrite(*msg.spec)

	case promptMsg:
		m.prompt = &promptState{label: msg.label, then: msg.then}
		return m, nil

	case selectSettledMsg:
		if msg.gen != m.selectGen || m.pendingSelect == nil {
			return m, nil
		}
		// Asked again at the settle, not only at the select: something may
		// have gone out for one of these keys during the wait.
		fetch := m.notInFlight(m.pendingSelect)
		m.pendingSelect = nil
		if len(fetch) == 0 {
			return m, nil
		}
		// The SAME row keeps its context. What is still out under it belongs
		// to the row the cursor is on, and cancelling it would throw away a
		// request the server has already answered or is answering -- which
		// is exactly how one row came to cost three. A NEW row gets a new
		// context, and the old one is cancelled, since only what is still
		// queued under it can be saved.
		sameRow := m.selectCancel != nil &&
			m.selectFor.list == m.listKey.joined && m.selectFor.row == m.list.Selected
		if !sameRow {
			m.cancelSelect()
			m.selectCtx, m.selectCancel = context.WithCancel(context.Background())
			// Recorded with the cancel and never apart from it: this is the
			// row the context belongs to, and selectCurrent cancels only when
			// the selection has moved off it.
			m.selectFor.list, m.selectFor.row = m.listKey.joined, m.list.Selected
			m.selectKeys = map[string]bool{}
		}
		ctx := m.selectCtx
		cmds := make([]tea.Cmd, 0, len(fetch))
		for _, l := range fetch {
			m.selectKeys[l.key.joined] = true
			m.markInflight(l.key)
			run := l.run
			cmds = append(cmds, func() tea.Msg { return run(ctx) })
		}
		return m, tea.Batch(cmds...)

	case tea.MouseMsg:
		return m, m.wheel(tea.MouseEvent(msg))

	case errMsg:
		// Not a keyed read, so it is about the screen on show.
		m.err, m.status = msg.err, "read failed"
		m.noteErr(msg.err)
		m.errOn = errScope{list: m.listKey.joined, listWide: true, hostWide: transport.HostWide(msg.err)}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// handleKey dispatches one keystroke.
//
// It asks keymap.go rather than matching strings here, so "which key does
// what" has one answer and the help text, the hints and this switch cannot
// disagree about it.
func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	name := navFor(msg)
	// A key is the person moving on: a detached write's outcome has been on
	// show since it landed, and the next description is the screen's again.
	// Not y and !, which are about the outcome itself: "press ! to see it"
	// means that failure, and y copies it -- not an older banner's error.
	if name != "yank" && name != "error" {
		m.outcome, m.outcomeErr = "", nil
	}
	// The Overview has keys of its own -- Tab between widgets, j/k within
	// one, and every acting key refused -- and passes on the rest.
	if m.onOverview() {
		if cmd, mine := m.overviewKey(name, msg); mine {
			return m, cmd
		}
	}
	// A board has keys of its own too: `b` in both views, and in Columns
	// the arrows and Tab across columns. It passes on the rest.
	if cmd, mine := m.jiraBoardKeyFor(name, msg); mine {
		return m, cmd
	}
	switch name {
	case "quit":
		m.keepDetachedDrafts()
		m.quitting = true
		return m, tea.Quit
	case "down":
		m.moveDown()
		return m, m.selectCurrent()
	case "up":
		m.moveUp()
		return m, m.selectCurrent()
	case "top":
		m.jump(-1 << 30)
		return m, m.selectCurrent()
	case "bottom":
		m.jump(1 << 30)
		return m, m.selectCurrent()
	case "halfdown":
		m.jump(m.listHeight() / 2)
		return m, m.selectCurrent()
	case "halfup":
		m.jump(-m.listHeight() / 2)
		return m, m.selectCurrent()
	case "enter":
		s := m.current()
		if s != nil && s.onEnter != nil {
			return m, s.onEnter(m.list.current())
		}
		return m, nil
	case "diff":
		return m, m.openDiff()
	case "back":
		// A marked range the user can see is cleared first, and the screen
		// stays: that is what the V status line and docs/antler-tui.md promise
		// (#153). Popping instead would throw away the Diff along with the
		// range. A range left behind by a Tab is invisible, so it does not
		// hold back an Esc from the list.
		if _, _, ok := m.visibleRange(); ok {
			m.text.clearRange()
			m.status = "range cleared"
			return m, nil
		}
		return m, m.pop()
	case "tab", "backtab":
		// Two panes, so shift+tab and tab both mean the other one. A hidden
		// pane is not a place focus can go: every key that acts on the pane
		// would then act on text nobody can see.
		if m.previewHidden {
			m.status = previewHiddenHint
			return m, nil
		}
		// Into the pane only: out of it is always allowed, so focus can never
		// be stranded in a pane it may not be in.
		if s := m.current(); m.focus == focusList && s != nil && s.previewOnly != nil && s.previewOnly(m.list.current()) {
			m.status = previewOnlyHint
			return m, nil
		}
		if m.focus == focusList {
			m.focus = focusText
		} else {
			m.focus = focusList
		}
		return m, nil
	case "state":
		s := m.current()
		if s != nil && s.onCycle != nil {
			return m, s.onCycle()
		}
		return m, nil
	case "refresh":
		// Drop what this screen is showing and fetch it again. Dropping the
		// entry rather than setting a flag is what makes reload's own cache
		// check re-issue the load, so there is no second place to read.
		m.cache.drop(m.listKey)
		// An explicit retry is a person answering the status line's own
		// offer, so that key's self-heal budget starts again. Without this,
		// "r to retry" offers a retry that then self-heals no further.
		delete(m.throttleTries, m.listKey)
		// The detail beside the list goes too: a refreshed list over a stale
		// description is the half-refresh `r` is for ending. Each key's
		// budget starts again for the same reason the list's does.
		for _, k := range m.detailKeys() {
			m.cache.drop(k)
			delete(m.throttleTries, k)
		}
		// And the screen's other keys -- every organisation's on the
		// Overview -- by the same rule. One still in flight is not cached,
		// so dropping it is a no-op and reload does not ask for it twice.
		if s := m.current(); s != nil {
			for _, l := range s.loads {
				m.cache.drop(l.key)
				delete(m.throttleTries, l.key)
			}
		}
		return m, m.reload()
	case "refresh-all":
		m.cache.clear()
		m.throttleTries = map[cacheKey]int{}
		// Every tab already shown, not only the one on show: a count the
		// refresh left stale would be the one thing it did not refresh. A tab
		// never shown has nothing to refresh and keeps its "…" until it is.
		return m, tea.Batch(m.reload(), m.shownSectionLoads())
	case "jira", "bitbucket", "confluence":
		return m, m.openSystem(navFor(msg))
	case "menu":
		return m, m.openMenu()
	case "prev-section":
		return m, m.switchSection(-1)
	case "next-section":
		return m, m.switchSection(1)
	case "search":
		return m, ask("/", func(query string) tea.Cmd {
			return func() tea.Msg { return searchMsg{query: query} }
		})
	case "next":
		m.searchStep(1)
		return m, m.selectCurrent()
	case "prev":
		m.searchStep(-1)
		return m, m.selectCurrent()
	case "yank":
		return m, m.yank()
	case "yank-url":
		return m, m.yankURL()
	case "yank-id":
		return m, m.yankID()
	case "open":
		m.openInBrowser()
		return m, nil
	case "range":
		m.toggleRange()
		return m, nil
	case "assignee":
		return m, m.pickAssignee()
	case "board-view", "quick-filter":
		// A board answers both in jiraBoardKeyFor; anywhere else they would
		// otherwise go silent, which reads as a key that is broken.
		m.status = msg.String() + ": on a board tab"
		return m, nil
	case "preview":
		return m, m.togglePreview()
	case "error":
		// The error on show -- a panel's, the row's -- else the failed
		// refresh behind the rows on show, which the status line names
		// `!` for (G-S9), else the last one raised anywhere.
		err := m.errorOnShow()
		if err == nil {
			err = m.staleOnShow()
		}
		if err == nil {
			err = m.lastErr
		}
		// Seen now: the error view describes itself from here on.
		m.outcome, m.outcomeErr = "", nil
		return m, m.showError(err)
	case "help":
		return m, m.toggleHelp()
	}
	// ctrl+c is not in the keymap: it is the terminal's own interrupt rather
	// than a key this program assigns meaning to, and it must quit even if
	// the keymap is ever rearranged.
	if msg.Type == tea.KeyCtrlC {
		m.keepDetachedDrafts()
		m.quitting = true
		return m, tea.Quit
	}
	if a := actionFor(msg); a != nil {
		return m, m.handleAction(a)
	}
	return m, nil
}

// toggleHelp is `?`: the help, as a screen of its own pushed over the one on
// show, or -- on the help -- closed again, as Esc closes it (G-S6).
//
// It used to be two things. On most screens `?` filled the detail pane in
// place, and Esc then went back a SCREEN, taking the list the help was read
// beside with it; on the Overview, which has no detail pane, it was this
// screen. The screen is the one that keeps docs/architecture/tui.md's rules:
// the pane says what its screen's onSelect says (here, the help), so nothing
// overwrites a row's detail behind the model's back; it works the same on the
// Overview and a board's Columns, neither of which has a pane to fill; and
// push and pop already put the cursor and the focus back where they were, so
// Esc and `?` both land on the row the help was opened from.
func (m *model) toggleHelp() tea.Cmd {
	s := m.current()
	if s != nil && s.Name == "help" {
		return m.pop()
	}
	// The help is drawn in a detail pane, so a hidden one comes back rather
	// than the help filling a pane nobody can see.
	if m.previewHidden {
		m.previewHidden = false
	}
	org := ""
	if s != nil {
		org = s.org
	}
	// In the words of the code host the screen reads: its name for 2, its
	// verb for x, the keys it cannot honour said to be so (G-P5) -- and the
	// wiki's name for 3.
	var code forge.Code
	var w wiki.Wiki
	if ro, ok := m.opts.forOrg(org); ok {
		code, w = ro.Code, ro.Wiki
	}
	help := helpTextFor(code, w)
	if m.onDashboard() || m.onLandingMenu() || m.onBoardTabBottom() || m.onOverview() {
		help = m.droppedHelp() + help
	}
	cmd := m.push(helpTextScreen(org, help))
	// The pane is what is read here, so j/k scroll it from the first key.
	m.focus = focusText
	return cmd
}

// The status lines the preview toggle leaves. Like every other key's hint they
// are simply replaced by whatever is said next; the one for hiding names the
// way back, because a pane that vanished is the thing a reader asks about.
const (
	previewHiddenHint = "detail pane hidden -- p shows it"
	previewOnlyHint   = "a preview -- Enter opens it"
	previewShown      = "detail pane shown"
)

// togglePreview is `p` (#126): hide the detail pane and give the list the
// whole width, or bring the pane back.
func (m *model) togglePreview() tea.Cmd {
	m.previewHidden = !m.previewHidden
	if !m.previewHidden {
		// Not describe(): the list may still be loading, and "0 rows" would
		// say it had landed empty.
		m.status = previewShown
		// Re-selected rather than redrawn from what the pane last held: the
		// row may have changed while it was hidden, and anything that did
		// fill it then was wrapped at no width at all. This is also where the
		// fetch the hidden pane skipped is finally asked for.
		return m.selectCurrent()
	}
	// Focus comes back to the list. A key acting on a pane nobody can see --
	// j/k scrolling it, / searching it, V marking it, c replying to its
	// comment -- is the defect actionContext already refuses for a range
	// left behind by a Tab.
	m.focus = focusList
	// A detail fetch still waiting out the debounce is for this pane, so it
	// is not sent. One already sent is left to land: cancelling it saves
	// nothing (see detailFetch), and would cost it again on the way back.
	m.pendingSelect = nil
	m.status = previewHiddenHint
	return nil
}

// handleAction dispatches a write key.
//
// --read-only is checked HERE, before a screen's onAction is called at all.
// That is the one lever back to the read-only TUI in full rather than a
// softened version of it: under the flag nothing about a write runs, not even
// the part that would only open $EDITOR to gather text. A build that opened
// the editor and then refused would have taken over the terminal for a write
// it was never going to make.
//
// The command handed over is the row's OWN organisation's: its repository,
// and --for when the row is another organisation's, so pasting it reaches the
// entity the row shows rather than the acting organisation's of the same
// number (ruling 18). Under a narrowing --for the root's rows are the
// narrowed organisation's, so theirs carries --for that organisation
// (handOverFor). A row whose organisation this TUI holds nothing for is
// refused before anything else, never answered for the root (ruling 19).
//
// A Rowless write (I) is not about the row, so the row's organisation plays
// no part in it: its Options are the SCREEN's, its hint names the screen's
// organisation (the narrowed one on a root screen of a narrowed run), and a
// row with no options does not refuse it.
func (m *model) handleAction(a *action) tea.Cmd {
	org, payload := m.rowOrg(), m.list.current()
	if a.Rowless {
		org, payload = "", nil
		if s := m.current(); s != nil {
			org = s.org
		}
	}
	ro, ok := m.opts.forOrg(org)
	if !ok {
		m.status = fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org))
		return nil
	}
	// A write the row's code host cannot carry out is refused here, by the
	// host's own declaration and in one line naming it, before anything --
	// a modal, a preview, the command a read-only hint would hand over,
	// which that host would refuse in turn (G-P5).
	if why := hostCannot(ro.Code, a.Name); why != "" {
		m.status = why
		return nil
	}
	fields := rowFields(payload, ro.Repo)
	cmd := withFor(commandFor(a, fields), handOverFor(ro))
	// A key whose command reads (`t`) hands it over as a read, --read-only
	// or not: nothing about it writes, so there is nothing to refuse.
	if a.Read {
		if cmd == "" {
			m.status = "not available here"
			return nil
		}
		m.status = fmt.Sprintf(readHint, cmd)
		return nil
	}
	if m.opts.ReadOnly {
		if cmd == "" {
			cmd = a.Name
		}
		m.status = fmt.Sprintf(readOnlyHint, cmd)
		return nil
	}
	if s := m.current(); s != nil && s.onAction != nil {
		if out := s.onAction(a.Name, m.actionContext()); out != nil {
			return out
		}
	}
	// The screen offered nothing for this key. That is not an error: it is
	// `t` anywhere, and any key a screen has no case for. Handing the user
	// the equivalent antler command is the honest answer, and it is why an
	// unwired key is still worth having in the table.
	if cmd == "" {
		// The row cannot even fill the template -- `t` on a pull request has
		// no {key} -- so there is no command to hand over.
		m.status = "not available here"
		return nil
	}
	m.status = fmt.Sprintf(writeHint, cmd)
	return nil
}

// actionContext is where a write key was pressed: the row, the node the detail
// pane is on, and the nodes a marked range covers.
//
// The node and the range are only reported while the PANE is focused. The pane
// highlights a range for the focused pane only, so one left behind by a Tab is
// invisible -- and a key acting on something the user cannot see would be
// worse than the key doing its usual thing.
func (m *model) actionContext() actionContext {
	ctx := actionContext{Row: m.list.current()}
	if m.focus != focusText {
		return ctx
	}
	ctx.Node = m.text.currentNode()
	for _, i := range m.text.rangeNodeIndices() {
		ctx.Range = append(ctx.Range, m.text.Nodes[i].Ref)
	}
	return ctx
}

// rowFields is what a row can fill a hint template with. A row that cannot
// fill one yields no command, which the caller turns into "not available
// here" -- the honest answer for `t` on a pull request or `m` on an issue.
func rowFields(payload any, repo forge.RepoRef) map[string]string {
	fields := map[string]string{"repo": repo.String()}
	switch v := payload.(type) {
	case forge.PullRequest:
		fields["id"] = fmt.Sprintf("%d", v.ID)
	case forge.Branch:
		fields["branch"] = v.Display
	case issuePick:
		fields["key"] = v.Key
	case sectionPR:
		// A dashboard row names its own repository, which is not necessarily
		// the configured one -- a hint naming Options.Repo would hand over a
		// command for the wrong pull request.
		fields["id"] = fmt.Sprintf("%d", v.PR.ID)
		fields["repo"] = v.Repo.String()
	}
	return fields
}

// jump moves the cursor by delta, clamped -- g, G and the half-page keys.
func (m *model) jump(delta int) {
	if m.focus == focusText && m.text.hasNodes() {
		m.text.moveNode(delta, m.listHeight())
		return
	}
	if m.focus == focusText {
		m.text.scroll(delta, m.listHeight())
		return
	}
	m.list.move(delta, m.listHeight())
}

func (m *model) moveDown() {
	if m.focus == focusText && m.text.hasNodes() {
		m.text.stepNode(1, m.listHeight())
		return
	}
	if m.focus == focusText {
		m.text.scroll(1, m.listHeight())
		return
	}
	m.list.move(1, m.listHeight())
}

func (m *model) moveUp() {
	if m.focus == focusText && m.text.hasNodes() {
		m.text.stepNode(-1, m.listHeight())
		return
	}
	if m.focus == focusText {
		m.text.scroll(-1, m.listHeight())
		return
	}
	m.list.move(-1, m.listHeight())
}

// frameWidth is the terminal's width, or a sensible one before the first
// WindowSizeMsg arrives. bubbletea calls View once before any size does.
func (m *model) frameWidth() int {
	if m.width <= 0 {
		return 80
	}
	return m.width
}

func (m *model) frameHeight() int {
	if m.height <= 0 {
		return 24
	}
	return m.height
}

// listHeight is the rows a pane's BODY has: the terminal, less the tab row,
// the frame's edges (top and bottom, or the top alone below framedMinWidth),
// the status bar, and whatever the error line, the modal and the prompt are
// using.
//
// It is computed from the same overlay rows View draws, rather than from a
// constant that happens to match most of the time. A pane that thinks it is
// taller than it is scrolls to a row that is not on screen, and the cursor
// then disappears off the bottom whenever a modal is open.
func (m *model) listHeight() int {
	return maxInt(1, m.frameHeight()-1-m.frameRows()-m.tabRows()-m.headerRows()-len(m.overlayRows(m.frameWidth())))
}

// headerRows is how many rows the screen's header takes: one when the screen
// on top has one (a board's name and sprint), else none, so every other
// screen's frame is what it was.
func (m *model) headerRows() int {
	// Not on the Overview, which draws its own frame (overviewView) and no
	// header row, so a header there would cost its widgets a row for nothing.
	if s := m.current(); s != nil && s.header != nil && !m.onOverview() {
		return 1
	}
	return 0
}

// overlayRows is everything drawn between the panes and the status bar: the
// error line, the open modal, the open prompt. Each is already exactly the
// terminal's width.
func (m *model) overlayRows(width int) []string {
	var out []string
	if m.err != nil {
		// Capped to the terminal, like every other row. This is the line
		// carrying "Is the VPN up?", and a reader who has to unwrap it to
		// read it has been told twice that something is broken. A cut says
		// so with "…" (G-S3): the whole of it is `!` away, and the status
		// line says that.
		out = append(out, m.style("error").Render(padTo(render.Fit(oneLine("  "+m.err.Error()), width), width)))
	}
	if m.modal != nil {
		out = append(out, m.modalRows(width)...)
	}
	if m.prompt != nil {
		out = append(out, m.promptRow(width))
	}
	return out
}

// listCount is what the list pane's top edge says after its title: how many
// things the landed list holds, by entityCount, so it agrees with the tab
// bar's count for the same list. A menu has no key and so no count, a list
// still waiting on its answer has nothing to count yet, and a failed read
// has nothing to count at all -- its one row is the error, and "1" beside a
// tab's "(!)" would contradict it. Only a value entityCount has no rule for
// falls back to the rows, which for those screens are the things themselves.
func (m *model) listCount() string {
	if s := m.current(); s != nil && s.countFn != nil {
		return s.countFn()
	}
	if m.listKey.joined == "" {
		return ""
	}
	v, _, ok := m.cache.get(m.listKey)
	if !ok {
		return ""
	}
	if _, failed := v.(error); failed {
		return ""
	}
	if n, known := entityCount(v); known {
		return countText(n, m.cache.bound(m.listKey))
	}
	return fmt.Sprintf("%d", len(m.list.Rows))
}

// describe is the status line: how many rows, and how stale they are -- or
// a detached write's outcome, until the next key (see model.outcome).
func (m *model) describe() string {
	if m.outcome != "" {
		return m.outcome
	}
	out := m.describeRows()
	if s := m.current(); s != nil && s.hint != "" {
		out += " -- " + s.hint
	}
	return out
}

// describeRows is the count half of describe. A list still waiting on its
// answer is loading, not "1 row": the one row it has is the placeholder
// saying so. A menu has no key, and so is never this.
func (m *model) describeRows() string {
	// The Overview even with no loads: it has no rows of its own, and
	// "0 rows" would describe a list it does not have.
	if s := m.current(); s != nil && (len(s.loads) > 0 || s.Name == "overview") {
		return m.describeLoads(s)
	}
	if m.listKey.joined != "" {
		if _, _, ok := m.cache.get(m.listKey); !ok {
			return "loading"
		}
	}
	if out, ok := m.describeBoard(m.current()); ok {
		return out
	}
	n := len(m.list.Rows)
	count := fmt.Sprintf("%d", n)
	// A capped read counts what it holds against what the server has, as the
	// tab and the pane's title do -- its rows may include one saying what
	// was not loaded, which is not a thing the list holds.
	if b := m.cache.bound(m.listKey); b != nil {
		if v, _, ok := m.cache.get(m.listKey); ok {
			if held, known := entityCount(v); known {
				n, count = held, countText(held, b)
			}
		}
	}
	rows := "rows"
	if n == 1 && count == "1" {
		rows = "row"
	}
	if _, age, ok := m.cache.get(m.listKey); ok {
		return fmt.Sprintf("%s %s, %s", count, rows, formatAge(age)) + m.staleNote(m.listKey)
	}
	return fmt.Sprintf("%s %s", count, rows)
}

// staleNote is what the status line adds when the rows on show are kept from
// before a refresh that failed (G-S9): "; refresh failed 2m ago — ! for why",
// the most recent such failure among keys. The age before it is the last
// success's, which is what the entry's stamp still says. "" when every key's
// last read landed.
func (m *model) staleNote(keys ...cacheKey) string {
	_, recent, found := m.recentFailure(keys)
	if !found {
		return ""
	}
	return "; refresh failed " + formatAge(recent) + bangForWhy
}

// recentFailure is the most recent failed refresh among keys' kept answers,
// and how long ago it was; ok is false when none has one.
func (m *model) recentFailure(keys []cacheKey) (err error, age time.Duration, ok bool) {
	for _, k := range keys {
		if e, a, failed := m.cache.failure(k); failed && (!ok || a < age) {
			err, age, ok = e, a, true
		}
	}
	return err, age, ok
}

// staleOnShow is the failed refresh behind the rows on show -- the list's,
// the screen's other keys', the detail's, or on the Overview a widget's --
// for `!`, which the status line names for it. nil when nothing on show is
// kept from before a failure.
func (m *model) staleOnShow() error {
	var keys []cacheKey
	switch {
	case m.onOverview():
		for _, l := range overviewLoads(m.opts) {
			keys = append(keys, l.key)
		}
	default:
		keys = append(keys, m.listKey)
		if s := m.current(); s != nil {
			for _, l := range s.loads {
				keys = append(keys, l.key)
			}
		}
		keys = append(keys, m.textKeys...)
	}
	for _, k := range keys {
		if err, _, ok := m.cache.failure(k); ok {
			return err
		}
	}
	return nil
}

// describeLoads is describeRows for a screen that reads loads. With no rows of
// its own (the Overview, which draws its widgets itself) it says only whether
// anything is still on its way; with rows it counts them and says how old the
// oldest key behind them is, since the rows are as stale as that one.
func (m *model) describeLoads(s *Screen) string {
	var oldest time.Duration
	missing, landed := false, false
	keys := make([]cacheKey, 0, len(s.loads))
	for _, l := range s.loads {
		keys = append(keys, l.key)
		_, age, ok := m.cache.get(l.key)
		if !ok {
			missing = true
			continue
		}
		if !landed || age > oldest {
			oldest = age
		}
		landed = true
	}
	if s.rowsFn == nil {
		if missing {
			return "loading"
		}
		return ""
	}
	if !landed {
		return "loading"
	}
	n := len(m.list.Rows)
	rows := "rows"
	if n == 1 {
		rows = "row"
	}
	return fmt.Sprintf("%d %s, %s", n, rows, formatAge(oldest)) + m.staleNote(keys...)
}

func (m model) View() string {
	if m.quitting {
		return ""
	}
	// A copy for the terminal's clipboard rides ahead of the first row: the
	// program's own output is the one way to the terminal that cannot tear
	// a frame, and an OSC sequence takes no cell, so the row keeps its width
	// (ansi.StringWidth, which the renderer measures with, skips it).
	return m.osc52 + m.frame()
}

// frame is View without the copy riding ahead of it.
func (m model) frame() string {
	// The Overview draws its own grid of widgets rather than a list and a
	// detail; everything around the panes -- tabs, overlay, status row, the
	// frame's exact shape -- it draws the same way.
	if m.onOverview() {
		return m.overviewView()
	}
	// So does a board drawn as Columns: a framed pane per column, no detail.
	if m.onBoardColumns() {
		return m.jiraBoardColumnsView()
	}
	// Rendered before the first WindowSizeMsg too. bubbletea calls View once
	// before any size arrives, and returning "" there blanks the screen for a
	// frame.
	width, total := m.frameWidth(), m.frameHeight()
	overlay := m.overlayRows(width)
	height := m.listHeight()
	listW := width / 2
	textW := width - listW
	if m.previewHidden {
		// The one layout decision the toggle makes: the list takes the whole
		// row, and no right pane is drawn at all rather than one of width 0.
		listW, textW = width, 0
	}

	// Both panes are drawn to the FULL height, blank rows included, and the
	// frame is then exactly as tall as the terminal. Drawing only the rows
	// that have content leaves the status bar wherever the content ended --
	// floating in the middle of the screen on a short list, and moving every
	// time the list grows, which is a bar a reader has to hunt for rather
	// than read.
	m.list.Top = clampScroll(m.list.Selected, m.list.Top, height, len(m.list.Rows))
	// The detail can only hold focus while it is drawn: p clamps focus back
	// to the list, and this says the same thing so a frame never accents a
	// pane that is not there.
	textFocused := m.focus == focusText && textW > 0
	listFocused := !textFocused
	// The pane without focus recedes; see fade.
	fade := m.fade

	// Resolved once per frame rather than per row: an automatic column is as
	// wide as the widest cell in the LIST, so a row cannot answer for it.
	cols := resolveColumns(m.list.Columns, cellsOf(m.list.Rows))
	listInner := m.frameInner(listW)
	leftBody := make([]string, 0, height)
	// The rows the list does not fill: an error row wraps into them rather
	// than being cut at the edge (G-S3). Only those -- a row the cursor or
	// the scroll arithmetic counts is never pushed off by one -- and an error
	// row is the one row a failed read leaves, so in practice the whole pane.
	spare := height - (len(m.list.Rows) - m.list.Top)
	for at := m.list.Top; len(leftBody) < height; at++ {
		if at >= len(m.list.Rows) {
			leftBody = append(leftBody, padTo("", listInner))
			continue
		}
		style := fade(m.style(m.list.styleAt(at)), listFocused)
		body := renderCells(m.list.Rows[at].Cells, cols, listInner-rowMarkerWidth)
		if spare > 0 && isErrorRow(m.list.Rows[at]) {
			lines := panelLines(body, listInner-rowMarkerWidth, 1+spare)
			spare -= len(lines) - 1
			body = lines[0]
			if at != m.list.Selected || listInner < rowMarkerWidth {
				leftBody = append(leftBody, style.Render(padTo("  "+body, listInner)))
			} else {
				leftBody = append(leftBody, m.selectedRow(body, style, listInner, listFocused))
			}
			for _, more := range lines[1:] {
				leftBody = append(leftBody, style.Render(padTo("  "+more, listInner)))
			}
			continue
		}
		if at != m.list.Selected || listInner < rowMarkerWidth {
			leftBody = append(leftBody, style.Render(padTo("  "+body, listInner)))
			continue
		}
		leftBody = append(leftBody, m.selectedRow(body, style, listInner, listFocused))
	}

	// Below framedMinWidth the detail pane is drawn one cell narrower and
	// the cell is a gutter in front of every one of its rows, its title edge
	// included (#236): setText wraps two cells short of the pane, but a line
	// drawn from the pane's first cell put that slack on the far edge, and a
	// list row whose last column fills its pane ran straight into the detail
	// text -- and the list's title rule ran into the detail's. The gutter is
	// unstyled, so a highlighted node does not bleed into it. At
	// framedMinWidth and over the borders are the gutter.
	gutter := ""
	if !m.sideBorders() && textW > 0 {
		gutter = " "
	}
	textInner := m.frameInner(textW - len(gutter))
	rightBody := make([]string, 0, height)
	for i := 0; textW > 0 && i < height; i++ {
		at := m.text.Top + i
		if at >= len(m.text.Lines) {
			rightBody = append(rightBody, padTo("", textInner))
			continue
		}
		style := fade(m.style(m.text.styleAt(at)), textFocused)
		if textFocused && m.text.hasNodes() && m.text.inCurrentNode(at) {
			style = style.Reverse(true)
		}
		// setText wraps two cells short of the pane, and those two cells are
		// the side borders (or the gutter and a spare cell below
		// framedMinWidth), so a wrapped line fills the body exactly and every
		// renderer's width -- the help pane's key column among them -- is
		// what it was before frames.
		rightBody = append(rightBody, style.Render(padTo(m.text.Lines[at], textInner)))
	}

	paneRows := height + m.frameRows()
	left := m.framedPaneWith(m.list.Title, m.listCount(), leftBody, listW, paneRows, listFocused)
	var right []string
	if textW > 0 {
		_, _, stale := m.recentFailure(m.textKeys)
		right = m.framedPaneMarked(m.text.Title, m.detailAgeSuffix(), stale, rightBody, textW-len(gutter), paneRows, textFocused)
		for i := range right {
			right[i] = gutter + right[i]
		}
	}

	rows := make([]string, 0, total)
	if m.tabRows() > 0 {
		rows = append(rows, m.tabBarRow(width))
	}
	if m.headerRows() > 0 {
		// Cut with an ellipsis, so a board name too long for the row says
		// it goes on; padTo then makes it exactly the row's width, and one
		// line whatever the server put in it.
		rows = append(rows, m.style("heading").Render(padTo(render.Fit(m.current().header(width), width), width)))
	}
	for i := range left {
		// Concatenated rather than lipgloss.JoinHorizontal: both halves are
		// already exactly their width, and the frame measures cells one way.
		if i < len(right) {
			rows = append(rows, left[i]+right[i])
			continue
		}
		rows = append(rows, left[i])
	}
	rows = append(rows, overlay...)
	rows = append(rows, m.statusRow(width))

	// The frame is the terminal's shape, never more and never less: a row
	// too many scrolls the alt screen, and a row too few leaves whatever was
	// under it on display.
	for len(rows) < total {
		rows = append(rows, padTo("", width))
	}
	if len(rows) > total {
		rows = rows[:total]
	}
	// And the shape is counted the way the RENDERER counts it, which is a
	// split on "\n" rather than a row count -- so a TRAILING newline is a row
	// too many, not punctuation. bubbletea's standard renderer splits this
	// string and, when the result is longer than the terminal, keeps the LAST
	// `height` lines ("we drop lines from the top of the render buffer", since
	// it cannot reach the scrollback). A `+ "\n"` here therefore cost the
	// FIRST row of every frame: the pane headings vanished, every row moved up
	// one, and the status bar sat one row above the bottom with a blank row
	// under it -- the exact defect this promise exists to prevent, arrived at
	// from a byte nobody counted as a row. TestTheFrameIsExactlyAsManyLinesAs
	// TheTerminalHasRows pins it, because the frame harness reads this string
	// and cannot.
	return strings.Join(rows, "\n")
}

// selectedRow is the list's selected row: marked by a bar at its left edge,
// in accent when the list has focus and in the frame's faint style when it
// does not, so the row a person will land on is still findable. The row keeps
// its own style rather than going reverse: the bar is the highlight, and a
// High-priority row stays the colour it is. Two glyphs rather than one in two
// styles because mono has no styles to tell them apart.
func (m *model) selectedRow(body string, style lipgloss.Style, inner int, focused bool) string {
	bar, barStyle := "▌", m.style("accent")
	if !focused {
		bar, barStyle = "▏", m.style("frame")
	}
	return barStyle.Render(bar) + style.Render(padTo(" "+body, inner-1))
}

// isErrorRow is a row that is a failed read's error and nothing else: one
// cell, the error style, and the error itself behind it. It is the one row a
// panel wraps.
func isErrorRow(r listRow) bool {
	_, isErr := r.Payload.(errorView)
	return r.Style == "error" && len(r.Cells) == 1 && isErr
}

// panelLines is an error row's text wrapped to width over at most max lines,
// its own line breaks kept and its indent carried onto each continuation;
// cut short, the last line shown says so with "…".
func panelLines(text string, width, max int) []string {
	lines := wrapText(text, maxInt(1, width))
	if len(lines) == 0 {
		return []string{text}
	}
	if len(lines) > max {
		lines = lines[:max]
		lines[max-1] = ellipsize(lines[max-1], width)
	}
	return lines
}

// statusRow is the bottom row: the status line, then the keys worth knowing
// on this screen. It is a method of its own so the frame harness can say which
// row it expects LAST -- a listHeight that miscounts pushes this row off the
// bottom, and a check that looks for it by guessing its text would pass a
// frame where some other row happened to match.
//
// [<marker>]   <breadcrumb>   <status>   <keys>, laid out by fitStatusRow,
// which says what gives way first when the row is short. The marker is never
// cut by that arithmetic: it says whether anything else on the screen is
// true.
func (m *model) statusRow(width int) string {
	status := oneLine(m.status)
	hints, sep := m.statusKeys(status)
	marker := m.seamMarker()
	lead := "  "
	if marker != "" {
		lead += marker + "   "
	}
	segs := m.crumbSegments()
	floor := crumbFloor(segs)
	if m.modal != nil || m.prompt != nil {
		floor = 0
	}
	fitted := fitStatusRow(width, lead, segs, floor, status, hints, sep)
	// The status names `!` in words -- a late failure's "press ! to see it",
	// a kept list's "! for why" -- and the key stood down for them; where the
	// row cut those words, as it did at 80 columns for a late failure's long
	// reason, the key is offered after all (P6-E).
	if said := bangWordsIn(status); said != "" && !strings.Contains(fitted, said) && m.bangWanted() {
		hints = append([]keyHint{{"!", "error", keepError}}, hints...)
		fitted = fitStatusRow(width, lead, segs, floor, status, hints, sep)
	}
	row := padTo(fitted, width)
	// The marker in warn, the rest dim, when the row is wide enough to hold
	// the marker whole; it is ASCII, so its bytes are its cells.
	if head := "  " + marker; marker != "" && strings.HasPrefix(row, head) {
		return m.style("dim").Render("  ") + m.style("warn").Render(marker) + m.style("dim").Render(row[len(head):])
	}
	return m.style("dim").Render(row)
}

// The status row's lead when the answers on screen are not a server's, or are
// all being written to disk.
const (
	replayMarker = "REPLAY: not live"
	recordMarker = "RECORDING"
)

// seamMarker is what the status row leads with under $ANTLER_HTTP_REPLAY (or
// --fixtures, which sets it) or $ANTLER_HTTP_RECORD: the notice every other
// command prints on stderr, which this program cannot, its stderr being the
// screen. Either variable can come from a cloned repository's
// .claude/settings.json rather than from the person (B6 in
// docs/architecture/rails.md), so the row on every frame says it rather than
// a line the first frame would draw over.
func (m *model) seamMarker() string {
	switch {
	case m.opts.Replaying != "":
		return replayMarker
	case m.opts.Recording != "":
		return recordMarker
	}
	return ""
}
