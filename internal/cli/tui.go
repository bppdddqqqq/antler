package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/envvar"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/internal/tui"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

func tuiRegistration() registration {
	return registration{
		spec: Spec{
			Name: "tui",
			Flags: []Flag{
				{Long: "--fixtures", Kind: String,
					Help: "read canned JSON from this directory instead of calling the network"},
				{Long: "--read-only", Kind: Bool,
					Help: "browse only: every write key is refused before it runs"},
				{Long: "--no-quote-context", Kind: Bool,
					Help: "don't quote the parent comment or the marked lines into $EDITOR's template"},
				{Long: "--issue", Kind: String,
					Help: "start on this issue, as though walked to; Esc goes back"},
				{Long: "--pr", Kind: String,
					Help: "start on this pull request, as though walked to; Esc goes back"},
				{Long: "--repo", Kind: String,
					Help: "the repository --pr is in (default: from config)"},
				{Long: "--mouse", Kind: Bool,
					Help: "capture the mouse, so the wheel scrolls the pane under it (a plain drag then selects no text)"},
			},
			Mutex: [][]string{{"--issue", "--pr"}},
			Keys: []KeyArg{
				{Index: -1, Flag: "issue", Role: config.RoleIssues},
				{Index: -1, Flag: "pr", Role: config.RoleCode, Hint: "repo"},
			},
		},
		help: "browse issues, pull requests and wiki pages in a terminal UI",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "browse issues, pull requests and wiki pages in a terminal UI", runTUI)
		},
	}
}

func runTUI(env *Env, spec Spec, flags flagLookup, args []string) error {
	// Refused rather than attempted. A terminal UI with no terminal does not
	// fail on its own -- it waits for a keystroke that never arrives, and the
	// caller waiting is one that can approve, merge or comment on a pull
	// request. `antler` could never hang before this command existed; this is
	// what keeps that true.
	if !env.StdinIsTTY {
		return errors.New("antler tui needs a terminal: stdin is not one. " +
			"Every view it offers is available as text from another antler command")
	}
	run := env.tuiRunner
	if run == nil {
		run = func(e *Env) error {
			// BEFORE any client is built, not merely before any request.
			// transport.New checks the replay seam at CONSTRUCTION so it can skip
			// the credential read, so a client built first would demand a real
			// Keychain entry to browse a directory of canned JSON.
			if err := aimAtFixtures(flags); err != nil {
				return err
			}
			// An organisation with nothing to show is refused before any
			// adapter is built or credential read. One that fills some of
			// the roles starts with what it fills.
			if err := e.tuiShowsSomething(); err != nil {
				return err
			}
			// The acting organisation's half, asked in the order it always
			// was -- its adapters, its repository, then what --issue or --pr
			// opens -- so a role that is filled and cannot be opened fails
			// before any section is looked at, as it always has.
			acting, err := e.tuiOrgOptions()
			if err != nil {
				return err
			}
			open, err := e.tuiOpen(flags, acting.code, acting.issues)
			if err != nil {
				// A role --issue or --pr asks for that is filled and could
				// not be opened is refused with why, not as unfilled.
				if why := acting.opts.Unopened[tuiOpenRole(flags)]; why != "" {
					return fmt.Errorf("--%s: the %s role's source cannot be opened: %s", tuiOpenFlag(flags), tuiOpenRole(flags), why)
				}
				return err
			}
			// A malformed projects.<name>.tui for the project resolved here
			// refuses rather than falling through to a board the person did
			// not write.
			if err := e.Cfg.BoardProblem(); err != nil {
				return err
			}
			// The theme is refused here for the sections' reason: before
			// the alt screen, by the name of the entry that is wrong, rather
			// than as a style that quietly draws as something else (#128).
			// The vocabulary is internal/tui's own palette, so it is that
			// package that knows which names and colours exist.
			//
			// It and the refetch interval below are read from configuration
			// alone, so they are judged before any other organisation is
			// opened -- for a from section or for its derived tabs -- rather
			// than after every bound organisation's credential was read for
			// a program about to refuse.
			theme, terr := tui.ResolveTheme(e.Cfg.TUI.Theme)
			if terr != nil {
				return terr
			}
			// Refused here for the reason a bad section is: before the
			// program takes the terminal, by the key's own name, and only for
			// the program that reads it (#124). Position-aware, like the
			// sections: the first board layer stating one wins.
			refetch, rerr := e.Cfg.RefetchInterval()
			if rerr != nil {
				return rerr
			}
			// The sections, planned before the program starts. D5: a section
			// naming a capability the adapter does not declare is refused
			// HERE, by its own title, not discovered as an empty tab -- and a
			// DERIVED tab that cannot be expressed is dropped rather than
			// refused, because a tab nobody asked for must not stop the
			// program. A board from a project layer says so on every refusal,
			// since the person reading it may not be the one who wrote it.
			origin := e.Cfg.BoardOrigin()
			declared := e.Cfg.Sections()
			// The structural pass first, so a from's shape and a key this
			// antler cannot read are refused before anything else is built
			// -- and on the board as DECLARED, before a from naming the
			// acting organisation is blanked: a notifications section with a
			// from is refused whichever organisation --for made act, as
			// antler config set refuses the same board.
			if err := config.ValidateSections(declared); err != nil {
				return withOrigin(err, origin)
			}
			// Then a from naming the acting organisation becomes the
			// ordinary unqualified section, before any from is checked
			// against the resolution or any organisation is opened.
			declared = normaliseFrom(declared, e.Cfg.Resolution)
			// Then every from against the resolution. No other organisation's
			// adapter or credential has been reached yet, so a cloned board
			// naming one the project does not bind costs nothing of it.
			for _, s := range declared {
				if s.From == "" {
					continue
				}
				if err := fromRefusal(e.Cfg, s); err != nil {
					return withOrigin(err, origin)
				}
			}
			// Only now the other organisations' options. Every other bound
			// organisation is opened for a notifications section only when
			// the acting one can answer it: one planBoard is about to refuse
			// must not read every bound organisation's credential first.
			bo, notes, err := e.tuiOrgs(declared, hasNotifications(declared) && acting.feat.notifications == nil)
			if err != nil {
				return withOrigin(err, origin)
			}
			orgs, byOrg := bo.maps()
			planned, dropped, err := planBoard(declared, acting.feat, byOrg, orgs)
			if err != nil {
				return withOrigin(err, origin)
			}
			sections, dropped, boardNotes, err := e.tuiDerivedBoard(acting, bo, planned, dropped)
			if err != nil {
				return withOrigin(err, origin)
			}
			orgs, _ = bo.maps()
			// The notes go to the program, never to stderr here. tui.Run
			// takes the alt screen, so anything written before it lands on
			// the PRIMARY screen -- the pseudo-terminal walk measured 320
			// characters of scrollback and three failed checks for it (#139).
			// The tab row names each dropped section and `?` carries its
			// sentence (#122).
			runProgram := tui.Run
			if e.tuiRun != nil {
				runProgram = e.tuiRun
			}
			opts := acting.opts
			// The terminal itself, not the text-output guard: the TUI draws
			// with escapes, and bubbletea needs the real file to put it in
			// raw mode. What it draws is its own concern, and internal/tui's
			// oneLine neutralises server text there.
			opts.Stdout = render.Unwrap(e.Stdout)
			opts.ReadOnly = flags.Bool("read-only")
			// Quoting is the one place this tool puts server content on disk
			// -- in $TMPDIR, for the life of an edit -- so the switch that
			// closes it is a real refusal rather than a cosmetic one.
			opts.QuoteContext = !flags.Bool("no-quote-context")
			// Text typed for a write that did not go out is kept beside the
			// seen file (G-S1), under the acting organisation's name so
			// another clone of it offers the same draft. internal/tui may
			// not ask internal/state where that is, so it is told.
			opts.Drafts = tui.DraftStore{Dir: filepath.Join(state.Dir(), "drafts")}
			if r := e.Cfg.Resolution; r != nil {
				opts.Drafts.Org = r.Org
			}
			// os.Stdin, not e.Stdin: bubbletea needs the concrete *os.File to
			// put the terminal in raw mode and read a keystroke, which an
			// io.Reader cannot express. Safe here because the refusal above
			// has already established stdin is a terminal.
			opts.Stdin = os.Stdin
			// The History and Activity rows draw each entry the way antler
			// issue history and antler pr activity print it -- save
			// Activity's stamp, which there is a --since cursor.
			opts.HistoryLines = historyLines
			opts.ActivityLine = func(ev forge.Activity) string { return activityLineAt(ev, displayStamp(ev.When)) }
			opts.CQL = pkgclient.CQLQuery
			opts.JiraSorts = jiraSortNames()
			// Every other organisation this board reads, built once here and
			// never changed: internal/tui reaches an entry only through
			// forOrg, which takes the session fields above from this root.
			// nil when the board reads the acting organisation alone.
			opts.Orgs = orgs
			// The organisation --for narrowed this run to, when it is not
			// the primary: the root's rows are its, and a command handed
			// over for one must say so, or pasted into a shell in this
			// clone it reaches the primary's entity of the same number.
			// "" when nothing narrowed, so one organisation's bytes stay.
			if r := e.Cfg.Resolution; r != nil && r.Org != r.Primary {
				opts.Narrowed = r.Org
			}
			if r := e.Cfg.Resolution; r != nil {
				// The header's name: the project, else the organisation.
				opts.ProjectName = r.Project
				if opts.ProjectName == "" {
					opts.ProjectName = r.Org
				}
			}
			opts.Sections = sections
			opts.Dropped = dropped
			opts.BoardNotes = boardNotes
			opts.Theme = theme
			// Zero unless tui.refetchMinutes turns the timer on.
			opts.RefetchEvery = refetch
			// Off unless asked for (G-P1): capture cost every plain drag its
			// text selection and bought the wheel alone.
			opts.Mouse = flags.Bool("mouse") || (e.Cfg.TUI.Mouse != nil && *e.Cfg.TUI.Mouse)
			// After aimAtFixtures, so --fixtures counts. The root's pre-run
			// skips its stderr notice for this command, and the status row
			// carries it instead (see sayWhereAnswersComeFrom).
			opts.Replaying = envvar.Get("HTTP_REPLAY")
			opts.Recording = envvar.Get("HTTP_RECORD")
			// antler log's own report, read and never written: see
			// tuiNotifications. A row of an organisation in orgs is shown
			// and reached through that entry; any other foreign row is
			// dropped, and notes say which organisations could not open.
			if e.tuiNotify != nil {
				opts.Notifications = e.tuiNotify(notes, orgs)
			} else {
				opts.Notifications = e.tuiNotifications(notes, orgs)
			}
			opts.Open = open
			return runProgram(opts)
		}
	}
	return run(env)
}

// tuiOpen is what --issue and --pr ask the program to start on.
//
// A role nothing fills is refused here, by name, rather than opened as a
// screen that can only say it failed -- the same sentence the menu gives a key
// for that role. --repo is resolved the way `antler pr --repo` resolves it: a
// bare slug joins the configured project, and a path is taken whole.
func (e *Env) tuiOpen(flags flagLookup, code forge.Code, issues tracker.Issues) (tui.Open, error) {
	issue, pr, repo := flags.String("issue"), flags.String("pr"), flags.String("repo")
	switch {
	case repo != "" && pr == "":
		return tui.Open{}, errors.New("--repo names the repository --pr is in, and means nothing without --pr")
	case issue != "":
		if issues == nil {
			return tui.Open{}, errors.New("--issue: this organisation fills no issues role (see: antler context)")
		}
		return tui.Open{Issue: issue}, nil
	case pr != "":
		if code == nil {
			return tui.Open{}, errors.New("--pr: this organisation fills no code role (see: antler context)")
		}
		var ref forge.RepoRef
		var err error
		if repo != "" {
			ref, err = e.codeRepoRefForRepo(flagLookup{}, repo)
		} else {
			ref, err = e.codeRepoRef(flagLookup{})
		}
		if err != nil {
			return tui.Open{}, err
		}
		return tui.Open{PR: pr, Repo: ref}, nil
	}
	return tui.Open{}, nil
}

// tuiOpenRole is the role --issue or --pr asks for, "" for neither.
func tuiOpenRole(flags flagLookup) config.Role {
	switch {
	case flags.String("issue") != "":
		return config.RoleIssues
	case flags.String("pr") != "":
		return config.RoleCode
	}
	return ""
}

// tuiOpenFlag is the flag tuiOpenRole read.
func tuiOpenFlag(flags flagLookup) string {
	if flags.String("issue") != "" {
		return "issue"
	}
	return "pr"
}

// aimAtFixtures points every client this command is about to build at a
// directory of recorded responses.
//
// It sets $ANTLER_HTTP_REPLAY rather than selecting a second implementation,
// which is amendment A2: transport.Do already serves from a recording, makes no
// network call and reads no credential, so the TUI and antler replay through the
// same code against the same bytes. The gain is that the TUI can be driven
// from tests/fixtures/replay -- the corpus the design names as its defence
// against behaviour drift -- rather than a directory only the TUI could
// produce.
//
// It is a separate step from building anything because of the ordering above.
func aimAtFixtures(flags flagLookup) error {
	dir := flags.String("fixtures")
	if dir == "" {
		return nil
	}
	return os.Setenv("ANTLER_HTTP_REPLAY", dir)
}

// tuiAdapterSet is the three adapters the dashboard reads and is planned
// against, resolved from the configuration -- or handed over whole by a test
// through Env.tuiAdapters, whose doc comment carries the reason that seam
// exists.
//
// The issues adapter is here for the same reason as the wiki one: the screens
// render tracker.Issue rather than decoding /rest/api/2, so a Cloud or GitLab
// organisation does not lose Jira inside the TUI while the CLI reads it fine.
// The wiki one is an adapter and not a second Source for the same reason --
// the screens render wiki.Page rather than a payload.
//
// unopened is, for each filled role whose source could not be opened, why --
// the command line's own refusal for that source, word for word.
func (e *Env) tuiAdapterSet() (forge.Code, tracker.Issues, wiki.Wiki, map[config.Role]string, error) {
	if e.tuiAdapters != nil {
		org := ""
		if e.Cfg.Resolution != nil {
			org = e.Cfg.Resolution.Org
		}
		c, i, w, err := e.tuiAdapters(org)
		return c, i, w, nil, err
	}
	// A role the organisation does not fill is a nil adapter, asked of the
	// resolution the way tuiWiki asks, rather than code()'s refusal -- for
	// the acting organisation as for another a board reads (E4). A
	// Jira-only organisation is an ordinary one, and refusing it the whole
	// program over a role it never claimed sent a stranger to the docs with
	// nothing on screen. Whether a section needed that role is planBoard's
	// and planSections' question, and runTUI refuses an organisation
	// filling none.
	//
	// A role that IS filled and cannot be opened -- a contract with no
	// adapter for it, as code on Bitbucket Cloud is; a credential that is
	// missing -- is a real fault, and is not swallowed: its adapter is nil
	// and its reason is handed over, for that role's menu to say. It used to
	// stop the whole program, so one source nothing serves cost every other
	// role the organisation fills (parked from P3-B). Only when nothing at
	// all opened is it still refused, with the first reason: there is then
	// no rest to open.
	unopened := map[config.Role]string{}
	var code forge.Code
	if e.fills(config.RoleCode) {
		c, _, err := e.code(config.RoleCode)
		if err != nil {
			unopened[config.RoleCode] = err.Error()
		}
		code = c
	}
	var issuesAdapter tracker.Issues
	if e.fills(config.RoleIssues) {
		i, _, err := e.issues(config.RoleIssues)
		if err != nil {
			unopened[config.RoleIssues] = err.Error()
		}
		issuesAdapter = i
	}
	wikiAdapter, err := e.tuiWiki()
	if err != nil {
		unopened[config.RoleWiki] = err.Error()
	}
	if len(unopened) == 0 {
		return code, issuesAdapter, wikiAdapter, nil, nil
	}
	if code == nil && issuesAdapter == nil && wikiAdapter == nil && !e.fills(config.RoleCI) {
		for _, role := range tuiRoles {
			if why, ok := unopened[role]; ok {
				return nil, nil, nil, nil, errors.New(why)
			}
		}
	}
	return code, issuesAdapter, wikiAdapter, unopened, nil
}

// tuiRoles are the roles antler tui has a screen for: each issues, code and
// wiki one has its menu, and ci its tab. Listed rather than taken from
// config.AllRoles, so a role added there is not taken for one the program
// can show before it can.
var tuiRoles = []config.Role{config.RoleIssues, config.RoleCode, config.RoleWiki, config.RoleCI}

// tuiShowsSomething refuses an organisation that fills none of tuiRoles, in
// one sentence naming what is missing, the file it goes in and the command
// that shows what the organisation does fill -- which, for a role naming a
// source nothing declares, is also where the reason is. Every other
// organisation starts with the roles it fills (E4). With nothing resolved at
// all, the resolution's own error, as every command gives it.
func (e *Env) tuiShowsSomething() error {
	r := e.Cfg.Resolution
	if r == nil {
		_, err := e.source(config.RoleIssues)
		return err
	}
	for _, role := range tuiRoles {
		if e.fills(role) {
			return nil
		}
	}
	where := "its profile"
	if e.Cfg.Catalog != nil {
		if o := e.Cfg.Catalog.Origin("organisation", r.Org); o != "" {
			where = config.ShowValue(render.Tilde(o))
		}
	}
	return fmt.Errorf("organisation %q fills none of the roles antler tui shows -- issues, code, wiki or ci; "+
		"name a source for one under its \"roles\" in %s, then check it with: antler context", r.Org, where)
}

// fills reports whether a source fills role in e's resolution.
func (e *Env) fills(role config.Role) bool {
	_, ok := e.Cfg.Resolution.Source(role)
	return ok
}

// tuiSectionIssues is what the dashboard's issues sections are built with:
// sectionIssueQuery, against this tracker's own declaration and the project
// antler issues would default to. Built here rather than in internal/tui for the
// reason IssuesQuery is handed over -- which query a section sends, and in which
// form, is this package's policy -- and a method rather than a closure inside
// runTUI so the test that grades it against antler mine and antler issues calls the
// exact thing the program is handed. nil when nothing fills the issues role.
func (e *Env) tuiSectionIssues(issues tracker.Issues) func(config.Section) (tracker.Query, error) {
	if issues == nil {
		return nil
	}
	caps, project := issues.Capabilities(), e.jiraProject("")
	return func(s config.Section) (tracker.Query, error) {
		return sectionIssueQuery(caps, project, s)
	}
}

// tuiIssuesQuery is the menu's Project issues and Current sprint lists: antler
// issues' own builders, in the form this tracker reads. A scope naming no
// project covers every project the organisation registers, as antler issues
// does. nil when nothing fills the issues role.
func (e *Env) tuiIssuesQuery(issues tracker.Issues) func(string, bool, string, bool, string) (tracker.Query, error) {
	if issues == nil {
		return nil
	}
	caps := issues.Capabilities()
	return func(project string, sprint bool, assignee string, unassigned bool, sort string) (tracker.Query, error) {
		iq, err := issuesFilter(e.jiraProjects(project), sprint, assignee, unassigned, sort)
		if err != nil {
			return tracker.Query{}, err
		}
		q, _, err := chooseIssueQuery(caps, iq)
		return q, err
	}
}

func issueCaps(issues tracker.Issues) tracker.Capabilities {
	if issues == nil {
		return tracker.Capabilities{}
	}
	return issues.Capabilities()
}

// tuiMineQuery is the menu's My issues: antler mine's query, in the form this
// tracker reads.
func (e *Env) tuiMineQuery(issues tracker.Issues) func() (tracker.Query, error) {
	if issues == nil {
		return nil
	}
	caps := issues.Capabilities()
	return func() (tracker.Query, error) {
		q, _, err := chooseIssueQuery(caps, pkgclient.MineFilter(false, "", ""))
		return q, err
	}
}

// tuiWiki is the wiki adapter the screens render from.
//
// A nil adapter and a nil error is an organisation with no wiki role: the menu
// asks, and leaves the row out rather than offering one that fails on Enter.
// Any other failure is a real one and is returned.
func (e *Env) tuiWiki() (wiki.Wiki, error) {
	// Asked of the resolution rather than inferred from an error string: an
	// unfilled role is not a failure, and source() reports it with a sentence
	// built for a person reading one command's output. Matching on that text
	// would be a second, fragile spelling of a question config can answer.
	if e.Cfg.Resolution == nil {
		return nil, nil
	}
	if _, ok := e.Cfg.Resolution.Source(config.RoleWiki); !ok {
		return nil, nil
	}
	w, _, err := e.wikiFor(config.RoleWiki)
	if err != nil {
		return nil, err
	}
	return w, nil
}
