package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// orgTUI is one organisation's half of what antler tui is handed: the
// tui.Options fields that are that organisation's (internal/tui's
// optionFieldScopes calls them "org"), what its adapters declare for
// planning a section against, and the raw adapters themselves, which tuiOpen
// needs as tracker.Issues rather than the narrower tui.IssueReader.
type orgTUI struct {
	opts   tui.Options
	feat   sectionFeatures
	code   forge.Code
	issues tracker.Issues
	wiki   wiki.Wiki
	// repoNames is each of opts.Repos as the configuration names it, index
	// for index: a derived repo tab reads its repository by that name, the
	// way a code section's repos key does, so it resolves through RepoFor
	// like one a person wrote.
	repoNames []string
	// ciNote is why this organisation has no CI tab though it has a CI to
	// show one for (see tuiCISeams), for `?`; "" when it has the tab or
	// nothing to say. A failing CI source never refuses startup.
	ciNote string
	// jiraBoardSlot reads which boards take this organisation's issue-list
	// slot, bound to its Env; nil when its tracker has no boards or names no
	// project. It sends nothing until tuiDerivedBoard calls it, under the
	// one deadline every bound organisation shares.
	jiraBoardSlot func(context.Context) jiraBoardSlot
}

// tuiOrgOptions builds e's organisation half of tui.Options: everything
// runTUI used to compute inline except the session fields and tuiOpen, for
// the acting organisation and for each other one a board reads alike.
//
// A role the organisation does not fill leaves that adapter nil rather than
// failing (see tuiAdapterSet): a Jira-only organisation is an ordinary one,
// and a `from` issues section on an organisation with no code host is a
// reasonable thing to write. Whether a section's own role is filled is
// planBoard's and planSections' question, asked by the section's title. For
// the same reason an organisation with no code adapter never asks
// codeRepoRef, and one whose repository list cannot pick one keeps a zero
// Repo: that is the code role's question, and the menu and every code section
// ask it again where it matters. One whose code host names no repository at
// all is handed the command that configures one instead (tuiNoReposCommand).
func (e *Env) tuiOrgOptions() (orgTUI, error) {
	// The three adapters, through a seam a test can fill: what the section
	// check turns on is what each one DECLARES, and no shipped adapter
	// declares a reviewer filter yet -- so nothing a configuration can
	// produce tells "the code capabilities reached the check" from "they did
	// not". See Env.tuiAdapters.
	code, issuesAdapter, wikiAdapter, unopened, err := e.tuiAdapterSet()
	if err != nil {
		return orgTUI{}, err
	}
	// Every repository question below is asked of the configuration alone.
	// --repo belongs to --pr: read as `antler pr list` reads it, it would also
	// narrow the dashboard and the menus to the one repository, and the
	// screen a person walks back to from the pull request would not be the
	// one they land on without the flag.
	configOnly := flagLookup{}
	var ref forge.RepoRef
	if code != nil {
		if r, rerr := e.codeRepoRef(configOnly); rerr == nil {
			ref = r
		}
	}
	noRepos := e.tuiNoReposCommand(code)
	// Needs you scans every configured repository and My PRs lists them, so
	// with none both would fail on their first read -- after spending a
	// request on who "me" is -- and say "or pass --repo", which antler tui
	// refuses without --pr. The code host is left out of the Overview's
	// reads instead, and the program says what to configure (NoRepos).
	overviewCode := code
	if noRepos != "" {
		overviewCode = nil
	}
	// The configured repositories, resolved here for the same reason ref is:
	// which repositories are in scope is a config question with a flag > user
	// config > built-in precedence that this package already answers, and
	// the TUI must not answer it a second way and disagree with the CLI. A
	// configuration naming none is not fatal -- the menu then offers only the
	// listing, which is what the Python TUI did.
	var refs []forge.RepoRef
	var repoNames []string
	if names, rerr := e.bbRepos(configOnly); rerr == nil {
		for _, name := range names {
			r, cerr := e.codeRepoRefForRepo(configOnly, name)
			if cerr != nil {
				continue
			}
			refs = append(refs, r)
			repoNames = append(repoNames, name)
		}
	}
	// What the sections are planned against. D5: a section naming a
	// capability the adapter does not declare is refused before the program
	// starts, by its own title, not discovered as an empty tab.
	// Capabilities() is a local declaration on each adapter, so all of this
	// costs no request and works with no network.
	// A role whose source could not be opened has no capabilities to plan
	// against; a section reading it is dropped with the reason (unopened).
	feat := sectionFeatures{unopened: unopened}
	if code != nil {
		caps := code.Capabilities()
		feat.code = &caps
	}
	if issuesAdapter != nil {
		caps := issuesAdapter.Capabilities()
		feat.issues = &caps
		// A tracker that searches one project says whether it can pick one
		// for a section naming none (#151). Also local: DefaultProject reads
		// the adapter's own configuration.
		if d, ok := issuesAdapter.(tracker.ProjectDefaulter); ok {
			if _, err := d.DefaultProject(); err != nil {
				feat.issuesNoProject = err
			}
		}
	}
	if wikiAdapter != nil {
		caps := wikiAdapter.Capabilities()
		feat.wiki = &caps
	}
	feat.notifications = notificationsNeed(code, issuesAdapter)
	if feat.notifications == nil && noRepos != "" {
		// antler log's scan reads every configured repository, so a
		// notifications section here would start and then fail its tab.
		feat.notifications = fmt.Errorf("a repository on the code host, and none is configured -- add one with: %s", noRepos)
	}
	// The CI source, opened once and handed to both the CI tab's two seams
	// and the Overview's Work seam, so the ci credential is read once per
	// organisation. Never an error: a CI source that cannot be read costs its
	// tab, the CI widget's part and a note, not the program.
	ciSrc, ciNote := e.openTUICI()
	var ciBuilds func(context.Context, int) ([]tui.CIBuild, error)
	var ciBuild func(context.Context, ci.JobPath, int) (tui.CIBuildView, error)
	if ciSrc != nil {
		ciBuilds, ciBuild = e.tuiCISeamsFrom(ciSrc)
	}
	jiraProject := e.jiraProject("")
	return orgTUI{
		opts: tui.Options{
			// Both writers are methods rather than closures so a test can
			// drive the mint inside each one: they are the two places the
			// compiler cannot enforce #88's rail, because there is no command
			// to do the confirming. Bound to e, so another organisation's
			// entry writes through that organisation's own sources and names
			// it on its gate's target line.
			NewWriter:           e.newTUICodeWriter,
			NewIssueWriter:      e.newTUIIssueWriter,
			PlanPRCreate:        e.tuiPlanPRCreate,
			PRCreateDefaults:    e.tuiPRCreateDefaults,
			PlanIssueCreate:     e.tuiPlanIssueCreate,
			IssueCreateDefaults: e.issueCreateDefaults,
			URLForIssue:         e.jiraURL,
			// A page row carries the space it came from, which a GitLab link
			// needs -- a slug names nothing without its project. Confluence
			// ignores it.
			URLForPage: e.wikiPageURL,
			Issues:     issuesAdapter,
			Wiki:       wikiAdapter,
			Code:       code,
			Repo:       ref,
			Repos:      refs,
			NoRepos:    noRepos,
			NoProject:  e.tuiNoProjectCommand(code),
			// Each filled role that could not be opened, with the command
			// line's words for why: its menu says them (unopenedScreen).
			Unopened: unopened,
			Project:  e.bbProject(""),
			// The issues half. The queries are handed over rather than
			// rebuilt: antler issues and antler mine already own them and the
			// form each tracker is sent, and two copies drift with a failure
			// mode nobody sees -- a list quietly showing the wrong issues
			// (#162).
			JiraProject: jiraProject,
			IssuesQuery: e.tuiIssuesQuery(issuesAdapter),
			MineQuery:   e.tuiMineQuery(issuesAdapter),
			IssueCaps:   issueCaps(issuesAdapter),
			// See tuiSectionIssues: the query an issues section sends is this
			// package's policy, like IssuesQuery above.
			SectionIssues: e.tuiSectionIssues(issuesAdapter),
			// A code section naming repositories resolves each the way --repo
			// does, so a name means the same thing in a section and on the
			// command line.
			RepoFor: func(name string) (forge.RepoRef, error) {
				return e.codeRepoRefForRepo(configOnly, name)
			},
			CIBuilds: ciBuilds,
			CIBuild:  ciBuild,
			// The Overview's Needs you, read through THIS organisation's Env:
			// a bound organisation's own rows come back with Org "", and the
			// TUI attributes them to the organisation it loaded them under.
			OverviewNeeds: e.tuiOverviewNeeds(overviewCode, issuesAdapter),
			// Its My PRs, My issues and CI, through the same Env and on the
			// same contract: this organisation's own rows keep Org "".
			OverviewWork: e.tuiOverviewWork(overviewCode, issuesAdapter, ciSrc),
			// The Jira boards, read the way `antler board` reads them, and a
			// card's CI word, through the CI source opened above. Each is nil
			// when this organisation cannot answer it, and the TUI then
			// offers no Boards row, no picker, no CI word.
			JiraBoard:        e.tuiJiraBoard(issuesAdapter, code, refs),
			JiraBoards:       e.tuiJiraBoards(issuesAdapter, jiraProject),
			JiraQuickFilters: e.tuiJiraQuickFilters(issuesAdapter),
			PRCI:             e.tuiPRCI(ciSrc),
			// A pull request's checks, read as antler pr checks reads them,
			// for the overview on its own screen (G-P4).
			PRChecks: e.tuiPRChecks(code),
		},
		jiraBoardSlot: e.jiraBoardSlotFor(issuesAdapter, jiraProject),
		feat:          feat,
		code:          code,
		issues:        issuesAdapter,
		wiki:          wikiAdapter,
		repoNames:     repoNames,
		ciNote:        ciNote,
	}, nil
}

// tuiPRChecks is the pull request overview's checks: readPRChecks, the one
// reading antler pr checks makes -- the host's own pull-request reading, the
// head commit's otherwise, the refusal naming the source where it has
// neither -- bound to e's code host and source. Handed over rather than
// rewritten, so the TUI cannot come to read checks a second way (G-P4). nil
// with no code host.
func (e *Env) tuiPRChecks(code forge.Code) func(context.Context, forge.RepoRef, *forge.PullRequest) ([]forge.Check, error) {
	if code == nil {
		return nil
	}
	src, err := e.source(config.RoleCode)
	if err != nil {
		return nil
	}
	return func(ctx context.Context, repo forge.RepoRef, pr *forge.PullRequest) ([]forge.Check, error) {
		return readPRChecks(ctx, code, src, repo, pr)
	}
}

// tuiNoReposCommand is the command that configures a repository for e's code
// host, when it fills the code role and its configuration names none; ""
// otherwise. It is what the pull-request menu offers in place of a list, and
// it replaced a refusal that said "or pass --repo" -- which antler tui
// refuses without --pr, so the one suggestion on screen was a dead end (E4).
//
// The key is the narrowest scope that reaches this organisation
// (docs/configuration.md, "Where a project key belongs"): the resolved
// project's own settings in your config when this organisation is its
// primary, and otherwise your config's section for the host's kind, which
// every organisation of that kind reads unless something narrower says
// otherwise -- the only key `antler config set` can write that reaches an
// organisation outside a project. The placeholder is spelled as the host
// spells a repository; a bare Bitbucket slug needs a project, so with none
// configured the placeholder carries one.
func (e *Env) tuiNoReposCommand(code forge.Code) string {
	if code == nil {
		return ""
	}
	kind := e.settingSection(config.RoleCode)
	if kind == "" || len(e.Cfg.Eff.Strings(kind, "repos")) > 0 {
		return ""
	}
	return e.configSetReposCommand(kind)
}

// configSetReposCommand is tuiNoReposCommand's command for a code host of
// kind, said whether or not one is configured: the command line's
// no-repository errors name it too (addRepoStep), for an organisation setup
// cannot edit.
func (e *Env) configSetReposCommand(kind string) string {
	placeholder := "repo"
	switch kind {
	case "github":
		placeholder = "owner/repo"
	case "gitlab":
		placeholder = "group/project"
	case "bitbucket":
		placeholder = "repo-slug"
		if e.bbProject("") == "" {
			placeholder = "PROJECT/repo-slug"
		}
	}
	return fmt.Sprintf(`antler config set %s '["%s"]'`, e.codeSettingKey(kind, "repos"), placeholder)
}

// tuiNoProjectCommand is the command that names e's code host's project -- a
// GitHub owner, a GitLab group, a Bitbucket project -- when it fills the code
// role and its configuration names none; "" otherwise. The pull-request
// menu's "Repos in the project" lists that project's repositories, and with
// none GitHub's adapter refused by saying "pass --project <owner>", a flag
// antler tui cannot take; the TUI now shows this instead and asks nothing.
// The key is chosen as tuiNoReposCommand chooses one, and the placeholder is
// a plain word, since a <bracketed> one is a redirect to a shell.
func (e *Env) tuiNoProjectCommand(code forge.Code) string {
	if code == nil {
		return ""
	}
	kind := e.settingSection(config.RoleCode)
	if kind == "" || e.bbProject("") != "" {
		return ""
	}
	placeholder := "project"
	switch kind {
	case "github":
		placeholder = "owner"
	case "gitlab":
		placeholder = "group"
	case "bitbucket":
		placeholder = "PROJECT"
	}
	return fmt.Sprintf("antler config set %s %s", e.codeSettingKey(kind, "project"), placeholder)
}

// codeSettingKey is the dotted key `antler config set` writes a code-host
// setting under for this organisation: the resolved project's own settings
// when it is the primary, else the kind's section. See tuiNoReposCommand.
func (e *Env) codeSettingKey(kind, name string) string {
	key := kind + "." + name
	// A project's name goes into a dotted key and a shell line, so one that
	// either would misread -- a dot, a space, a quote -- gets the kind's
	// section, which reaches this organisation too, rather than a command
	// that writes somewhere else or does not run.
	if r := e.Cfg.Resolution; r != nil && r.Project != "" && r.Org == r.Primary && plainKeySegment.MatchString(r.Project) {
		key = "projects." + r.Project + ".settings." + key
	}
	return key
}

// plainKeySegment is a name that reads as one segment of an `antler config
// set` key, and as part of one shell word.
var plainKeySegment = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// boardOrgs is every organisation other than the acting one that antler tui
// opened, or tried to, in one run. Each is opened at most once whatever asks
// for it -- a from section, a notifications section, the derived tabs -- so
// one that fails is asked for its credential once and named once.
type boardOrgs struct {
	e      *Env
	opened map[string]orgTUI
	failed map[string]error
}

func newBoardOrgs(e *Env) *boardOrgs {
	return &boardOrgs{e: e, opened: map[string]orgTUI{}, failed: map[string]error{}}
}

// open is organisation o's half, opened now or the last time it was asked.
func (b *boardOrgs) open(o string) (orgTUI, error) {
	if ot, ok := b.opened[o]; ok {
		return ot, nil
	}
	if err, ok := b.failed[o]; ok {
		return orgTUI{}, err
	}
	ot, err := b.e.orgTUIFor(o)
	if err != nil {
		b.failed[o] = err
		return orgTUI{}, err
	}
	b.opened[o] = ot
	return ot, nil
}

// maps is what the program and planBoard are handed: each opened
// organisation's options and what its adapters declare. Both nil when none
// opened, which is how a board reading the acting organisation alone hands
// over exactly what it did before any other could be read.
func (b *boardOrgs) maps() (map[string]tui.Options, map[string]sectionFeatures) {
	if len(b.opened) == 0 {
		return nil, nil
	}
	orgs, byOrg := map[string]tui.Options{}, map[string]sectionFeatures{}
	for o, ot := range b.opened {
		orgs[o], byOrg[o] = ot.opts, ot.feat
	}
	return orgs, byOrg
}

// tuiOrgs opens every other organisation this board's declared sections read
// (ruling 12): each one a `from` section names, and -- when notifications is
// true -- every other bound organisation, whose watched rows a notifications
// section shows. The acting organisation is never among them: it is the
// root.
//
// An organisation a section names that cannot be opened refuses that
// section by its title. One only a notifications section reads is not fatal:
// its rows cannot be opened, and the note returned for it says so.
//
// Building an organisation's adapters reads its credential, which is why
// runTUI asks fromRefusal of every section first.
func (e *Env) tuiOrgs(sections []config.Section, notifications bool) (*boardOrgs, []string, error) {
	var names []string
	firstTitle := map[string]string{}
	for _, s := range sections {
		if s.From == "" {
			continue
		}
		if _, seen := firstTitle[s.From]; !seen {
			firstTitle[s.From] = s.Title
			names = append(names, s.From)
		}
	}
	// A nil Resolution binds no other organisation, so a notifications
	// section there opens nothing beyond the root: deliberate, not a gap.
	if r := e.Cfg.Resolution; notifications && r != nil {
		for _, o := range r.Bound {
			if o != r.Org && !slices.Contains(names, o) {
				names = append(names, o)
			}
		}
	}
	bo := newBoardOrgs(e)
	var notes []string
	for _, o := range names {
		if _, err := bo.open(o); err != nil {
			if title, ok := firstTitle[o]; ok {
				return nil, nil, fmt.Errorf("tui section %q reads from organisation %s, which antler tui cannot open: %w",
					title, config.ShowValue(o), err)
			}
			notes = append(notes, fmt.Sprintf("antler tui cannot open organisation %s's rows: %v", config.ShowValue(o), err))
		}
	}
	return bo, notes, nil
}

// orgTUIFor is organisation o's half of the options, built on the Env o acts
// under and stamped with its name, which is what internal/tui's forOrg looks
// an entry up by.
//
// Its Env writes nothing to stderr. codeRepoRef still runs, because Repo
// feeds the commands a row hands over, but bbOneRepo says its pick there --
// a line about an organisation the board merely reads, printed onto the
// primary screen before the alt screen opens, and onto the alt screen itself
// from RepoFor once the program runs. The copy is taken even though bound
// copies too, because bound hands back e itself for the acting organisation.
func (e *Env) orgTUIFor(o string) (orgTUI, error) {
	b, err := e.bound(o)
	if err != nil {
		return orgTUI{}, err
	}
	be := *b
	be.Stderr = io.Discard
	ot, err := be.tuiOrgOptions()
	if err != nil {
		return orgTUI{}, err
	}
	ot.opts.Org = o
	return ot, nil
}

// fromRefusal is a section's from judged against the resolution, by the
// section's title (ruling 7). Asked before any other organisation's adapter
// is built, so a cloned board naming an organisation it may not read costs
// no credential of that organisation.
func fromRefusal(c *config.Config, s config.Section) error {
	r := c.Resolution
	switch {
	case r == nil || r.Project == "":
		org := ""
		if r != nil {
			org = r.Org
		}
		return fmt.Errorf("tui section %q reads from organisation %s, but no project is resolved here, so this run binds only %s; "+
			"%q names an organisation the resolved project binds", s.Title, config.ShowValue(s.From), config.ShowValue(org), "from")
	case slices.Contains(r.Bound, s.From):
		return nil
	case slices.Contains(r.Declared, s.From):
		return fmt.Errorf("tui section %q reads from organisation %s, which does not resolve: %s",
			s.Title, config.ShowValue(s.From), resolvableReason(c.Catalog, s.From))
	}
	return fmt.Errorf("tui section %q reads from organisation %s, which project %s does not bind; it binds %s",
		s.Title, config.ShowValue(s.From), config.ShowValue(r.Project), showList(r.Bound))
}

// resolvableReason is why a declared organisation does not resolve, without
// the "organisation <o> does not resolve" the caller has already said.
func resolvableReason(cat *config.Catalog, o string) string {
	if cat == nil {
		return fmt.Sprintf("no organisation named %q", o)
	}
	err := cat.Resolvable(o)
	var ue *config.UnresolvableError
	switch {
	case errors.As(err, &ue):
		return ue.Reason
	case err != nil:
		return err.Error()
	}
	// Declared and resolvable, yet not bound: nothing this run can name.
	return "it is not bound in this run"
}

// showList is a list of names as a message shows them.
func showList(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = config.ShowValue(n)
	}
	return strings.Join(out, ", ")
}

// withOrigin says where the board came from when it was not the person's
// own global block (ruling 17); a layer 3 or 4 refusal is unchanged. The
// sentence is config's, so antler config set's refusal of the same board
// reads the same.
func withOrigin(err error, origin string) error {
	return config.WithBoardOrigin(err, origin)
}

// normaliseFrom is sections with every from naming the acting organisation
// blanked (ruling 7), so such a section is the ordinary unqualified one --
// keys and tab included. It works on a copy: the slice Config.Sections
// returns is the parsed configuration's own, and a write into it would show
// a from the file never lost to the next reader. A struct copy keeps each
// section's unread keys.
func normaliseFrom(sections []config.Section, r *config.Resolution) []config.Section {
	if r == nil {
		return sections
	}
	out := slices.Clone(sections)
	for i := range out {
		if out[i].From == r.Org {
			out[i].From = ""
		}
	}
	return out
}

// hasNotifications reports whether the board holds a notifications section.
func hasNotifications(sections []config.Section) bool {
	return slices.ContainsFunc(sections, func(s config.Section) bool { return s.Role == config.RoleNotifications })
}

// planBoard is planSections per section, each against the organisation it
// reads: the acting one's features for a section with no from, and its own
// organisation's otherwise. The answers are concatenated in board order.
//
// A from section whose organisation does not fill its role is refused here,
// naming that organisation -- planSections' own sentence says "this
// organisation", which for a from section would point at the wrong one. Any
// other refusal of a from section is planSections' sentence with one line
// saying which organisation "this organisation" was.
func planBoard(sections []config.Section, acting sectionFeatures,
	byOrg map[string]sectionFeatures, orgs map[string]tui.Options) ([]config.Section, []tui.DroppedSection, error) {
	return planBoardAs(sections, originDeclared, acting, byOrg, orgs)
}

// planBoardAs is planBoard with the origin stated, for the derived tabs.
func planBoardAs(sections []config.Section, origin sectionOrigin, acting sectionFeatures,
	byOrg map[string]sectionFeatures, orgs map[string]tui.Options) ([]config.Section, []tui.DroppedSection, error) {
	keep := make([]config.Section, 0, len(sections))
	var notes []tui.DroppedSection
	for _, s := range sections {
		f := acting
		if s.From != "" {
			o, ok := orgs[s.From]
			if !ok {
				// tuiOrgs either built every organisation a section names or
				// refused that section, so this is a wiring fault -- refused
				// rather than planned against the acting organisation.
				return nil, nil, fmt.Errorf("tui section %q reads from organisation %s, and antler tui holds no adapters for it",
					s.Title, config.ShowValue(s.From))
			}
			// A role that organisation fills and could not open costs the
			// section, said with why, as on the acting organisation.
			if why := byOrg[s.From].unopened[s.Role]; why != "" {
				notes = append(notes, dropped(s, unopenedNote(s, why)))
				continue
			}
			if !fillsRole(o, s.Role) {
				return nil, nil, fmt.Errorf("tui section %q needs the %s role, which organisation %s does not fill",
					s.Title, s.Role, config.ShowValue(s.From))
			}
			f = byOrg[s.From]
		}
		k, d, err := planSectionsAs([]config.Section{s}, origin, f)
		if err != nil {
			if s.From != "" {
				o := config.ShowValue(s.From)
				err = fmt.Errorf("%w\n  Section %q reads from organisation %s, so \"this organisation\" above is %s.", err, s.Title, o, o)
			}
			return nil, nil, err
		}
		keep = append(keep, k...)
		notes = append(notes, d...)
	}
	return keep, notes, nil
}

// fillsRole reports whether an organisation's options hold the adapter a
// section of role reads.
func fillsRole(o tui.Options, role config.Role) bool {
	switch role {
	case config.RoleCode:
		return o.Code != nil
	case config.RoleIssues:
		return o.Issues != nil
	case config.RoleWiki:
		return o.Wiki != nil
	}
	return true
}
