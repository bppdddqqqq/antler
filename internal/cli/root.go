// Package cli is the command tree.
//
// Help and usage are cobra's -- see usage.go for the three places the template
// departs from the stock one and why. What is NOT cobra's is the parse-error
// shape: a usage error exits 2 with a line naming the command, because that is
// what SKILL.md tells an agent to read.
//
// --json and --max-chars are persistent flags on the root, which is what makes
// them valid both before and after a subcommand.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/term"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/internal/version"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

type Options struct {
	JSON     bool
	JSONRaw  bool
	MaxChars int
}

// jsonMode reports whether JSON was asked for and which flavour.
//
// --json-raw implies JSON output rather than being a modifier on --json, so
// `antler pr 1 --json-raw` works without also passing --json. Passing both is
// accepted and means raw: the alternative is a mutually-exclusive error for a
// combination with an obvious reading, and every error path is one more thing
// to keep identical across two implementations.
func (e *Env) jsonMode() (asJSON bool, raw bool) {
	if e.Opts == nil {
		return false, false
	}
	return e.Opts.JSON || e.Opts.JSONRaw, e.Opts.JSONRaw
}

// registration pairs a spec with the builder that turns it into a runnable
// command, so the root can list every subcommand in its help without each one
// having to register itself twice.
type registration struct {
	spec Spec
	help string

	// aliases are cobra aliases in the ordinary sense: extra names the SAME
	// command answers to. On a top-level registration they are also
	// advertised, as `mine (assigned)` in the root help.
	aliases []string

	// retired is the flat name this command used to have, before the
	// noun-verb regrouping gave it a group -- "prs" for what is now `pr
	// list`. It is not an alias: a name declared here becomes a second,
	// HIDDEN top-level command of its own, because cobra resolves an alias
	// only against the direct children of the command it starts from, so an
	// alias on `pr list` is invisible to a lookup beginning at root. See the
	// twin-building block in newRoot.
	//
	// At most one entry, and only on a grouped registration: newRoot panics
	// otherwise rather than silently dropping a name 65 parity cases and
	// every installed SKILL.md still use. A grouped registration's `aliases`
	// hang off the twin this field names, which is why `move` needs both
	// fields set and why it needs them set the way issueTransitionRegistration
	// sets them.
	retired []string

	// build turns the spec into a runnable command. It is called once per
	// place the command appears -- under its group, and again for a retired
	// flat name's hidden twin -- and is told nothing about which of those it
	// is building, because the command path is read off the tree it is
	// attached to rather than composed from a prefix.
	build func(*Env, Spec) *cobra.Command

	// group names the noun this command hangs under, "" for top level. The
	// registry stays one flat slice rather than a tree because its ORDER is
	// load-bearing: AddCommand is called in it and cobra's sorting is off, so
	// it is the order a group's help lists its verbs in, and the order of the
	// MCP tools and __write-commands. The root help's is rootGroups'.
	group string

	// bareless marks a noun that is nothing but the place its verbs live --
	// `antler comment` is not a command. newRoot reads it to decide who
	// validates the word after the noun; see the Args block there.
	bareless bool

	// writes is how far this command's mutation reaches, as DATA rather than as
	// the `WRITE: ` prefix on `help` that only a --help scrape can see. `antler
	// __write-commands` emits it, and a harness gate reads that to decide what
	// needs a human.
	//
	// The prefix says the same thing to a person, so the two must agree:
	// TestTheWriteSetAndTheWritePrefixAreOneFact fails the build when they do
	// not. That is the point of keeping both -- a new write command added with
	// the prefix and without this field is a mutation no gate knows about, and
	// nothing else in the tree would notice.
	writes writeScope

	// writesOnlyWith is the long flag without which a registered write does
	// nothing but print -- `fields export` and `skill emit` write a file only
	// given --output, and are reads otherwise. "" means the command always
	// writes. It is data rather than prose because a queue that held every
	// registered write would hold a read, and one that skipped them would miss
	// the file being written (C1 rule 3). TestWritesOnlyWithNamesADeclaredFlag
	// pins that it names one of the command's own flags.
	writesOnlyWith string

	// readsWith and writesFromArgs are the other two shapes a write command's
	// read form takes, as data for the same reason: `issue link --types` only
	// lists the link types (readsWith "--types"), and `issue transition K` with
	// no target only lists the moves (writesFromArgs 2: fewer positionals is
	// the listing). Without them __classify called both listings shared writes
	// and the queue held them for a person to approve.
	// TestClassifyAWriteCommandsReadFormIsARead pins both commands' forms.
	readsWith      string
	writesFromArgs int
}

// Env is what a command body needs that is not a flag.
type Env struct {
	Cfg        *config.Config
	Opts       *Options
	Stdout     io.Writer
	Stderr     io.Writer
	IsTTY      bool
	StdinIsTTY bool
	Stdin      io.Reader
	Pretty     bool
	Store      secret.Store

	// aimClientAtTest, when set, is handed every client this package opens so
	// a test can point it at a local httptest server. It exists because the
	// grading harness structurally cannot see a request: fixture replay keys
	// on the request and answers from a file, and --dry-run prints the body
	// the command built rather than the bytes that go out. For a write that
	// echoes server state back -- pr-edit's reviewer list, rail 11 -- the
	// request *is* the contract, so something has to observe one. newRoot
	// leaves this nil; only a test in this package sets it.
	aimClientAtTest func(*transport.Client)

	// checkoutOrigin, when set, replaces asking git for the working
	// directory's `origin` URL -- the seam bbOneRepo's checkout match is
	// tested through, so the suite needs no repository of its own.
	checkoutOrigin func() string

	// tuiRunner, when set, replaces the real bubbletea program. It exists so
	// the terminal refusal can be tested on both branches: a test cannot
	// supply a real terminal, and a test that only ever checks the refusing
	// branch would pass against a check that always refuses. newRoot leaves
	// this nil; only a test in this package sets it.
	tuiRunner func(*Env) error

	// examplesDirForTest, when set, is the one directory the setup menu's
	// "Start from an example" reads, in place of the ones beside the running
	// binary (exampleDirs) -- a test binary has none beside it. newRoot
	// leaves it empty; only a test in this package sets it.
	examplesDirForTest string

	// readSecretForTest and readLineForTest, when set, answer the auth
	// prompts in place of the terminal, for the same reason as tuiRunner: a
	// test cannot hold a terminal, and term.ReadSecret refuses anything else.
	// They are the only way a token reaches this package without one, which
	// is why newRoot leaves both nil and only a test in this package sets them.
	readSecretForTest func(prompt string) (string, error)
	readLineForTest   func(prompt string) (string, error)

	// tuiAdapters, when set, supplies the three adapters the dashboard is
	// planned against instead of resolving them from the configuration.
	//
	// It is narrower than tuiRunner, and it exists for a thing tuiRunner
	// cannot reach: the load-time section check turns on what each adapter
	// DECLARES, and a test has to choose the declaration rather than inherit
	// whichever shipped adapter a configuration resolves to -- otherwise
	// "the code capabilities reached the check" and "they did not" can
	// produce the same dashboard and the wiring is graded by nothing. newRoot
	// leaves this nil; only a test in this package sets it.
	//
	// org is the organisation the Env asking acts for (its
	// Resolution.Org): the acting one for the root, and each bound
	// organisation a `from` section or a notifications section reads for
	// that organisation's own Env, so a test can give two organisations two
	// different declarations and see which one a section was planned
	// against.
	tuiAdapters func(org string) (forge.Code, tracker.Issues, wiki.Wiki, error)

	// tuiCI, when set, is the CI client tuiCISeams reads instead of
	// ciFor's: a test needs a source that cannot open, or one without
	// ci.RepoBuilds, and no configuration produces either on demand. org is
	// the asking Env's Resolution.Org, as for tuiAdapters. newRoot leaves
	// this nil; only a test in this package sets it.
	tuiCI func(org string) (ci.CI, error)

	// tuiRun, when set, replaces tui.Run alone, leaving the rest of the
	// command body running. That is the difference from tuiRunner, which
	// replaces the body: the section planning, the refuse-or-drop split and
	// the note are IN the body, so a stub of the whole thing grades none of
	// them. newRoot leaves this nil; only a test in this package sets it.
	tuiRun func(tui.Options) error

	// tuiNotify, when set, is called in place of tuiNotifications with the
	// same two arguments, and what it returns becomes the program's
	// notifications reader. It exists because the reader is a closure: what
	// runTUI handed it -- the organisations it opened, the ones it could
	// not -- is invisible in the Options it returns, and a reader built with
	// neither still loads, dropping every other organisation's row. newRoot
	// leaves this nil; only a test in this package sets it.
	tuiNotify func(notes []string, orgs map[string]tui.Options) func(context.Context, int) (tui.NotificationReport, error)

	// activityWait, when set, replaces the wait between two `pr activity
	// --follow` polls, so a test can drive the loop without a clock and stop
	// it by returning an error. It also lifts the --interval floor, which
	// exists to protect a shared host a test is not talking to. newRoot
	// leaves this nil; only a test in this package sets it.
	activityWait func(context.Context, time.Duration) error

	// writeRole is the role a write on this run reaches: the role of the key
	// route() routed, or the one issue create and pr create set before their
	// gate, since they take no key. The gate's target line reads the source
	// filling it (ruling 13); empty names no server, and prints none.
	writeRole config.Role

	// refRows is set on each block of an --all-orgs fan-out: every
	// identifier column then prints a ref rather than a bare key (rowKey,
	// prRowKey), and log reads only the watches its own organisation's
	// sources hold. False everywhere else, so no other output changes.
	refRows bool
}

// groupRegistration builds a noun that has no bare form of its own -- `antler
// comment` is not a command, it is a place `resolve` and `unresolve` live.
// Running it prints the group's help, which is the only way to discover the
// verbs.
func groupRegistration(name, help string) registration {
	return registration{
		spec:     Spec{Name: name},
		help:     help,
		bareless: true,
		build: func(env *Env, spec Spec) *cobra.Command {
			return &cobra.Command{
				Use:           name,
				Short:         help,
				SilenceUsage:  true,
				SilenceErrors: true,
				RunE: func(c *cobra.Command, args []string) error {
					return c.Help()
				},
			}
		},
	}
}

// rootGroup is one heading of the root help, and the top-level commands
// under it in the order they are listed.
type rootGroup struct {
	id, title string
	commands  []string
}

// rootGroups is the root help's listing (F3). It was one list of 29 commands
// in registry order, which is the order they were written in, not an order
// anybody reads in: setup, the first command a stranger needs, came last.
// The registry's order still decides everything else built from it -- each
// group's verbs, the MCP tools, __write-commands -- and this table decides
// only where a top-level command is listed and in what place.
//
// newRoot panics on a command a person can run that is in no group, and on a
// name here that no command answers to, so a new top-level command cannot
// land in the help nowhere. TestTheRootHelpListsEveryCommandInOneGroup reads
// the same.
var rootGroups = []rootGroup{
	{"everyday", "Everyday", []string{"status", "log", "mine", "show", "tui"}},
	{"issues", "Issues", []string{"issue", "issues", "board"}},
	{"code", "Pull requests", []string{"pr", "comment", "branches", "repos", "reviewers", "users"}},
	{"wiki", "Wiki", []string{"page", "spaces", "cql"}},
	{"ci", "CI", []string{"ci"}},
	{"setup", "Setup and configuration", []string{"setup", "auth", "profile", "pack", "config", "context", "whoami"}},
	{"agents", "Agents", []string{"mcp", "skill"}},
	{"other", "Other", []string{"completion", "fields"}},
}

// localNouns are the top-level commands, each with every verb under it, that
// read no server's document and print no body: antler's own configuration,
// credentials, profiles and packs, the setup wizard and its anonymous probe,
// and the agent plumbing. --json-raw ("the server's own JSON") and
// --max-chars ("truncate long bodies") are root flags, valid on every
// command, and were offered on these as though they meant something (F4).
// Scoping them to the commands that take them would mean declaring both on
// some sixty commands and losing `antler --json-raw pr 1`, so instead a
// Local spec leaves them out of its help, and refuses --json-raw by name.
var localNouns = map[string]bool{
	"context": true, "config": true, "auth": true, "profile": true, "pack": true,
	"setup": true, "completion": true, "mcp": true, "skill": true,
}

// localFlags are the root flags a Local command leaves out of its help, and
// why. Each is refused by name, except one that is accepted: --max-chars is a
// root flag so that `alias antler='antler --max-chars 0'` works everywhere,
// and refusing it on a Local command broke that alias there (M9). It changes
// nothing on one, so accepting it hides nothing a reader needs.
var localFlags = []struct {
	name, why string
	accepted  bool
}{
	{"json-raw", "it reads no server, so there is no server JSON to hand back; --json is its JSON", false},
	{"max-chars", "it prints no body to truncate", true},
}

// localAnnotation marks a built command whose spec is Local, for the help
// template and the refusal in PersistentPreRunE, neither of which sees a Spec.
const localAnnotation = "antler.local"

func markLocal(cmd *cobra.Command, spec Spec) {
	if !spec.Local {
		return
	}
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[localAnnotation] = "1"
}

// mutexAnnotation carries a spec's Mutex groups to a completion run, which
// sees only the built command: groups split by ";", names by " ".
const mutexAnnotation = "antler.mutex"

func (s Spec) mutexAnnotation() string {
	groups := make([]string, 0, len(s.Mutex))
	for _, group := range s.Mutex {
		names := make([]string, 0, len(group))
		for _, long := range group {
			names = append(names, strings.TrimPrefix(long, "--"))
		}
		groups = append(groups, strings.Join(names, " "))
	}
	return strings.Join(groups, ";")
}

// completeOnlyWhatIsTaken shapes a run of cobra's hidden __complete so a tab
// never offers a flag the command would refuse. A Local command offers none
// of localFlags, which it refuses or leaves out of its help; they are root
// flags every command shares, so they are hidden on the root. And a Mutex
// partner of a flag already on the line is not offered, through cobra's own
// group, which its completion honours. Both happen only in a completion run,
// which completes the one command its arguments name and exits: declared on
// every run, cobra's group would refuse in its own words before checkMutex,
// and the hidden flags would leave every command's completion.
func completeOnlyWhatIsTaken(root *cobra.Command, args []string) {
	if len(args) < 2 || (args[0] != cobra.ShellCompRequestCmd && args[0] != cobra.ShellCompNoDescRequestCmd) {
		return
	}
	// The command being completed, found the way cobra's own completion
	// finds it: every argument but the last, the word being typed.
	target, _, err := root.Find(args[1 : len(args)-1])
	if err != nil {
		return
	}
	if target.Annotations[localAnnotation] != "" {
		for _, lf := range localFlags {
			_ = root.PersistentFlags().MarkHidden(lf.name)
		}
	}
	for _, group := range strings.Split(target.Annotations[mutexAnnotation], ";") {
		if names := strings.Fields(group); len(names) > 1 && declaresAll(target, names) {
			target.MarkFlagsMutuallyExclusive(names...)
		}
	}
}

// declaresAll is whether cmd has every one of names, which cobra's group
// panics without: a tab must never crash the shell's completion.
func declaresAll(cmd *cobra.Command, names []string) bool {
	for _, n := range names {
		if cmd.Flags().Lookup(n) == nil {
			return false
		}
	}
	return true
}

// refuseLocalFlags is the refusal half of Local: a server flag given to a
// command it means nothing to is a usage error naming the flag, not a flag
// silently ignored.
func refuseLocalFlags(cmd *cobra.Command) error {
	if cmd.Annotations[localAnnotation] == "" {
		return nil
	}
	for _, lf := range localFlags {
		if lf.accepted {
			continue
		}
		if f := cmd.Flags().Lookup(lf.name); f != nil && f.Changed {
			return &usageError{cmd: cmd, msg: "argument --" + lf.name + ": not allowed with " +
				cmd.CommandPath() + ": " + lf.why}
		}
	}
	return nil
}

func registry(c *config.Config) []registration {
	regs := registryInOrder(c)
	for i := range regs {
		noun := regs[i].group
		if noun == "" {
			noun = regs[i].spec.Name
		}
		regs[i].spec.Local = localNouns[noun]
	}
	return regs
}

func registryInOrder(c *config.Config) []registration {
	return []registration{
		// The order is the order every listing built from the registry
		// follows -- a group's verbs in its help, the MCP tools,
		// __write-commands -- because cobra.EnableCommandSorting is off in
		// newRoot. The root help's own listing is rootGroups'.
		whoamiRegistration(),
		configRegistration(),
		configSetRegistration(),
		configGetRegistration(),
		configUnsetRegistration(),
		contextRegistration(),
		issueRegistration(c),
		commentsRegistration(),
		issueHistoryRegistration(),
		attachmentsRegistration(),
		attachmentGetRegistration(),
		queryRegistration(),
		issuesRegistration(),
		mineRegistration(),
		prRegistration(),
		prsRegistration(),
		prDiffRegistration(),
		prCommentsRegistration(),
		prActivityRegistration(),
		prCommitsRegistration(),
		prChecksRegistration(),
		branchesRegistration(),
		reposRegistration(),
		reviewersRegistration(),
		usersRegistration(),
		notifRegistration(),
		watchRegistration("watch", "pin an entity in antler log (local state only)", true),
		watchRegistration("unwatch", "unpin an entity in antler log (local state only)", false),
		pingRegistration("ping", "record that you chased an entity out of band (local state only)", true),
		pingRegistration("unping", "forget that you chased an entity out of band (local state only)", false),
		prReviewRegistration("approve", "approve a pull request"),
		prReviewRegistration("needs-work", "mark a pull request as needing work"),
		prReviewRegistration("unapprove", "withdraw your review status"),
		prCommentRegistration(),
		prMergeRegistration(),
		prCreateRegistration(),
		prEditRegistration(),
		prWatchRegistration("watch", "start watching a pull request", true),
		prWatchRegistration("unwatch", "stop watching a pull request", false),
		prStateChangeRegistration("decline", "DECLINE", "decline an open pull request"),
		prStateChangeRegistration("reopen", "REOPEN", "reopen a declined pull request"),
		groupRegistration("comment", "resolve and reopen review comment threads"),
		commentStateRegistration("resolve", "mark a review comment thread as resolved", true),
		commentStateRegistration("unresolve", "mark a review comment thread as open again", false),
		commentEditRegistration(),
		issueFieldsRegistration(),
		issueCreateRegistration(),
		issueEditRegistration(),
		issueLinkRegistration(),
		issueTransitionRegistration(),
		issueTransitionsRegistration(),
		issueCommentRegistration(),
		issueAssignRegistration(),
		issueWatchRegistration("watch", "start watching an issue (not GitHub)", true),
		issueWatchRegistration("unwatch", "stop watching an issue (not GitHub)", false),
		issueVoteRegistration("vote", "vote for an issue (Jira only)", true),
		issueVoteRegistration("unvote", "remove your vote (Jira only)", false),
		issueAttachRegistration(),
		pageRegistration(),
		pageAttachmentsRegistration(),
		pageAttachmentGetRegistration(),
		cqlRegistration(),
		spacesRegistration(),
		// `show` is last: it is the newest command, and the registry's ORDER
		// is what every listing built from it follows.
		showRegistration(c),
		statusRegistration(),
		tuiRegistration(),
		completionRegistration(),
		groupRegistration("fields", "move a deployment's custom-field name-to-id map between machines"),
		fieldsExportRegistration(),
		fieldsImportRegistration(),
		// `auth` is last for the same reason `show` is late: the registry's
		// ORDER is what every listing built from it follows, and a command
		// appended at the end cannot disturb the order every earlier name was
		// graded in. (The root help's is rootGroups'.)
		authRegistration(),
		authListRegistration(),
		authAddRegistration(),
		authRemoveRegistration(),
		authTestRegistration(),
		authMigrateRegistration(),
		authSetupRegistration(),
		authExportRegistration(),
		authImportRegistration(),
		mcpRegistration(),
		// Appended last, like auth and mcp, for the same reason: a command
		// added at the end cannot disturb the order every earlier name in a
		// listing built from the registry was graded in.
		skillRegistration(),
		skillEmitRegistration(),
		// Last again, for the same reason (#258).
		groupRegistration("profile", "install, inspect and remove organisation profiles"),
		profileListRegistration(),
		profileShowRegistration(),
		profileImportRegistration(),
		profileRemoveRegistration(),
		// Last again, for the same reason.
		groupRegistration("pack", "install, update and remove packs of organisation profiles and skills"),
		packAddRegistration(),
		packUpdateRegistration(),
		packListRegistration(),
		packRemoveRegistration(),
		// Last again, for the same reason: the ci commands, five reads and
		// three writes.
		ciGroupRegistration(),
		ciJobsRegistration(),
		ciBuildsRegistration(),
		ciBuildRegistration(),
		ciLogRegistration(),
		ciParamsRegistration(),
		ciRebuildRegistration(),
		ciRunRegistration(),
		ciAbortRegistration(),
		// Last again, for the same reason: the read-only board commands.
		boardGroupRegistration(),
		boardListRegistration(),
		boardShowRegistration(),
		// Last again, for the same reason: antler setup, the wizard and its
		// verbs -- two reads, and the flag commands that write a workspace.
		setupRegistration(),
		setupDetectRegistration(),
		setupAddRegistration(),
		setupEditRegistration(),
		setupRemoveRegistration(),
		setupDefaultRegistration(),
	}
}

// partition splits the flat registry into what the root gets and what each
// group gets. A group's children keep their registry order, which is the order
// their verbs are listed in the group's help.
func partition(regs []registration) ([]registration, map[string][]registration) {
	top := make([]registration, 0, len(regs))
	children := map[string][]registration{}
	for _, r := range regs {
		if r.group == "" {
			top = append(top, r)
			continue
		}
		children[r.group] = append(children[r.group], r)
	}
	return top, children
}

// rootTagline is what the root help opens with (F1). It was the active
// profile's description: blank with no profile, an organisation's blurb
// otherwise, and never what antler is.
const rootTagline = "Your tickets, pull requests and wiki pages, from the terminal."

func newRoot(c *config.Config, opts *Options, stdout, stderr io.Writer, isTTY bool) *cobra.Command {
	return newRootFrom(c, registry(c), opts, stdout, stderr, isTTY)
}

// newRootFrom is newRoot over a registry given rather than read: no group
// carries an alias today, and the tests that hold what an alias on a group
// must do -- reach __write-commands' aliasPaths, so the guard sees each
// spelling of a write -- build the tree from a registry with one planted.
func newRootFrom(c *config.Config, regs []registration, opts *Options, stdout, stderr io.Writer, isTTY bool) *cobra.Command {
	root := &cobra.Command{
		Use:           "antler",
		Short:         rootTagline,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// Who the commands act for, on its own line: the one thing about this
	// machine the help can usefully say, and only when there is an answer.
	if r := c.Resolution; r != nil && r.Org != "" {
		root.Long = rootTagline + "\n\nActing for: " + config.ShowValue(r.Org) + " -- see antler context"
	}
	// Cobra would otherwise add a `completion` command of its own, outside
	// registry() and therefore listed in the root help under a name nothing
	// else knows about. completionRegistration() supplies one that goes
	// through the same path as every other command. The hidden __complete the
	// generated scripts call is added by ExecuteC regardless of this flag.
	root.CompletionOptions.DisableDefaultCmd = true
	// A group's help lists its verbs in the order they were added, which is
	// registry()'s, and the root lists by rootGroups. Cobra sorts
	// alphabetically otherwise, and the order is the one thing about a
	// listing anybody has ever had an opinion about.
	cobra.EnableCommandSorting = false
	root.PersistentFlags().SortFlags = false
	root.PersistentFlags().BoolVar(&opts.JSON, "json", false, "normalised JSON instead of formatted text")
	root.PersistentFlags().BoolVar(&opts.JSONRaw, "json-raw", false, "the server's own JSON, unnormalised")
	// The help says nothing about the default, because pflag appends its own
	// "(default 6000)" and the two together read as a stutter.
	root.PersistentFlags().IntVar(&opts.MaxChars, "max-chars", 6000,
		"truncate long bodies; 0 = no limit. "+
			"--json is always complete and ignores this")
	// Declared so cobra accepts it on either side of the subcommand. Its
	// value is read by peekFor before any of this exists, because the tree
	// cannot be built without the resolution it selects.
	root.PersistentFlags().String("for", "", "act on this project or organisation (see: antler context)")
	// LOCAL rather than persistent: `antler pr 1 --version` has never printed a
	// version, and a persistent declaration would list it in every
	// subcommand's Global Flags as though it did.
	root.Flags().SortFlags = false
	root.Flags().Bool("version", false, "print the version")
	// --json-raw implies JSON output here, at parse time, rather than at each
	// call site. P1 only migrates the code-host commands (pr, prs, branches,
	// repos, reviewers, pr-diff, pr-comments) to the forge model; config,
	// spaces, cql, issue, mine, page and jql are never touched. If honouring
	// --json-raw were left to each command's own call to render.Emit /
	// render.EmitRaw, every one of those unmigrated commands would parse the
	// flag and silently ignore it. Implying opts.JSON here means every
	// existing render.Emit(..., opts.JSON) call site honours it immediately,
	// migrated or not, and jsonMode() is left as a pure accessor for later
	// tasks to ask which flavour was requested.
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if err := refuseLocalFlags(cmd); err != nil {
			return err
		}
		if opts.JSONRaw {
			opts.JSON = true
		}
		// Here, once per run whatever the command fans out to, and on the
		// guarded stderr, since a directory name is the environment's text.
		ownsTheTerminal := cmd.Name() == "tui" && cmd.Parent() == root
		if !ownsTheTerminal && !strings.HasPrefix(cmd.Name(), "__") {
			sayWhereAnswersComeFrom(stderr)
		}
		return nil
	}

	// Cobra adds -h/--help to whichever command it is about to execute, so the
	// root's own is missing from the usage block a SUBCOMMAND's error prints
	// against the root -- an unrecognized argument is the root's error, and it
	// would list one flag fewer than `antler --help` does. Adding it here is
	// idempotent and makes the two agree.
	root.InitDefaultHelpFlag()

	pretty := prettyOutput(c, isTTY)
	installHelp(root, pretty)

	root.RunE = func(cmd *cobra.Command, args []string) error {
		if v, _ := cmd.Flags().GetBool("version"); v {
			if b := version.Build(); b != "" {
				fmt.Fprintf(stdout, "antler %s (%s)\n", version.String(), b)
				return nil
			}
			fmt.Fprintf(stdout, "antler %s\n", version.String())
			return nil
		}
		if len(args) > 0 {
			return &usageError{cmd: cmd, msg: "argument cmd: invalid choice: '" + args[0] + "'"}
		}
		cmd.Help()
		return nil
	}

	env := newEnv(c, opts, stdout, stderr, isTTY, pretty)
	top, children := partition(regs)
	built := map[string]*cobra.Command{}
	// topByName is each top-level registration, keyed the same as `built`,
	// so the group-help pass below can recover the SPEC a group's own bare
	// form was built from -- log's own flags, in particular -- when all it
	// would otherwise have to work with is the built *cobra.Command.
	topByName := map[string]registration{}
	// claim records every name that resolves at the root -- commands and
	// their aliases, real and retired alike -- and refuses a second use of
	// one. Nothing else notices a collision: `built` would simply overwrite
	// its entry and cobra would keep both commands, the first matching one
	// winning, so a retired twin landing on a name a real command already
	// has would shadow it with no error at build time or run time.
	claimed := map[string]string{}
	claim := func(name, by string) {
		if prev, dup := claimed[name]; dup {
			panic("cli: two commands claim the root name " + name + ": " + prev + " and " + by)
		}
		claimed[name] = by
	}
	groupOf := map[string]string{}
	for _, g := range rootGroups {
		root.AddGroup(&cobra.Group{ID: g.id, Title: g.title})
		for _, name := range g.commands {
			groupOf[name] = g.id
		}
	}
	for _, r := range top {
		if len(r.retired) > 0 {
			// A top-level command was never regrouped, so it has nothing to
			// be retired FROM: the name it is registered under is the name
			// it always had. Only the children loop builds twins, so an
			// entry here would simply not resolve.
			panic("cli: top-level " + r.spec.Name + " declares a retired name; only a grouped command has one")
		}
		sub := r.build(env, r.spec)
		sub.Aliases = r.aliases
		markLocal(sub, r.spec)
		if !sub.Hidden {
			sub.GroupID = groupOf[r.spec.Name]
			if sub.GroupID == "" {
				panic("cli: top-level " + r.spec.Name + " is in no rootGroups entry, so the root help would leave it out")
			}
		}
		claim(r.spec.Name, "top-level "+r.spec.Name)
		for _, a := range r.aliases {
			claim(a, "alias of "+r.spec.Name)
		}
		built[r.spec.Name] = sub
		topByName[r.spec.Name] = r
		root.AddCommand(sub)
	}
	for name, kids := range children {
		parent, ok := built[name]
		if !ok {
			// A registration naming a group that does not exist would
			// otherwise vanish silently -- the command would simply not be
			// there, with no error at build time or run time.
			panic("cli: no group " + name + " for its children")
		}
		for _, k := range kids {
			sub := k.build(env, k.spec)
			markLocal(sub, k.spec)
			parent.AddCommand(sub)

			// A retired flat name (e.g. "comment-resolve") cannot resolve as
			// a bare top-level word through cobra's own alias mechanism:
			// cobra.Command.Find matches only against the DIRECT children of
			// the command it is currently at, so an alias on a grandchild of
			// root is invisible to a lookup that starts at root. Building a
			// second, hidden command straight onto root -- sharing the same
			// spec and run function, named after the retired name itself --
			// is what keeps the old flat invocation (and its exact old usage
			// line, which parity compares byte for byte) working.
			//
			// A grouped registration's own `aliases` hang off that twin as
			// genuine cobra aliases rather than getting twins of their own.
			// "move" is the one case and the reason the two fields are not
			// one: it was never a flat subparser in the Python implementation, only an
			// argparse alias of "issue-transition"'s parser, and argparse
			// prints the CANONICAL name's usage when invoked through such an
			// alias. Its own twin would print "usage: antler move" and fail
			// parity's "move help" case, which expects "antler issue-transition"
			// verbatim. One Command, one usage line, two names that resolve
			// to it -- which is argparse's behaviour, not an invention.
			if len(k.retired) > 1 {
				panic("cli: " + name + " " + k.spec.Name + " declares " +
					strconv.Itoa(len(k.retired)) + " retired names; only the first would get a twin")
			}
			if len(k.retired) == 0 {
				if len(k.aliases) > 0 {
					// There is no twin for them to hang off, and an alias on
					// a grandchild of root does not resolve (see above), so
					// the name would exist nowhere.
					panic("cli: " + name + " " + k.spec.Name + " declares aliases but no retired name to attach them to")
				}
				continue
			}
			legacySpec := k.spec
			legacySpec.Name = k.retired[0]
			legacy := k.build(env, legacySpec)
			legacy.Hidden = true
			markLocal(legacy, legacySpec)
			// The twin says it is one, on stderr, every time it runs. A
			// consumer called pr-diff for weeks without learning it was
			// retired, because the twin printed nothing (#223). Stderr only,
			// so stdout and the --json documents are byte for byte what the
			// grouped command prints; --help never reaches RunE, so its
			// usage line stays the one TestEveryRetiredNameStillResolves pins.
			canonical := "antler " + name + " " + k.spec.Name
			run := legacy.RunE
			legacy.RunE = func(c *cobra.Command, args []string) error {
				fmt.Fprintf(stderr, "antler: `%s` is now `%s`\n", c.CalledAs(), canonical)
				return run(c, args)
			}
			legacy.Aliases = append(legacy.Aliases, k.aliases...)
			claim(legacySpec.Name, "retired name of "+name+" "+k.spec.Name)
			for _, a := range k.aliases {
				claim(a, "alias of retired "+legacySpec.Name)
			}
			root.AddCommand(legacy)
		}
		// A group's help lists its verbs by walking the tree, so nothing has
		// to be rebuilt here after the children are attached -- which is the
		// one thing the argparse rendering could not do, and the reason the
		// group's whole help used to be re-derived at this point. The bare
		// form's own flags (log's --seen, --stale, --limit) survive because
		// they were never rebuilt in the first place.
		if topByName[name].bareless {
			// Without this, a mistyped verb under a bareless group exits 0.
			// The group's cobra.Command has subcommands and no Args check of
			// its own, and cobra's default for a non-root command in that
			// shape accepts any argument: the unknown word falls straight
			// through to RunE, which prints the group help and returns nil.
			// A write that never ran then reports success, and SKILL.md
			// tells agents the exit code is what they read -- `comment` is
			// the only group with no bare form AND the only one whose every
			// verb is a write.
			//
			// Deliberately only for a bareless group. `pr`, `issue` and
			// `log` take a real positional (`antler pr 823`), and their own
			// spec already validates it through newSubcommand; adding a
			// second opinion here would refuse the invocation that works.
			parent.Args = func(c *cobra.Command, args []string) error {
				if len(args) > 0 {
					return &usageError{cmd: c, msg: "argument cmd: invalid choice: '" + args[0] + "'"}
				}
				return nil
			}
		}
	}

	for _, g := range rootGroups {
		for _, name := range g.commands {
			if c, ok := built[name]; !ok || c.Hidden {
				panic("cli: rootGroups lists " + name + ", which is no top-level command a person can run")
			}
		}
	}

	// The write-set introspection goes through claim() like everything else:
	// a name collision here would otherwise shadow a real command silently,
	// which is the failure the claim map exists to catch.
	// ExecuteTTY answers this name before a tree exists, so a command that
	// took it would never run.
	claim(guardName, "the agent write guard (answered in ExecuteTTY)")
	claim(writeCommandsName, "write-set introspection")
	root.AddCommand(writeCommandsCommand(c, stdout))
	claim(classifyName, "argv classification")
	root.AddCommand(classifyCommand(c, stdout))
	claim(snapshotName, "queue input-file snapshot")
	root.AddCommand(snapshotCommand(stdout))
	claim(writeToolsName, "queue write-tool definitions")
	root.AddCommand(writeToolsCommand(c, stdout))
	claim(writeArgvName, "write-tool argument mapping")
	root.AddCommand(writeArgvCommand(c, stdout))

	// flagprobe exists so the both-positions rail has something to assert
	// against independently of any real command. It is hidden and stays for the
	// life of the port; the rail outlives every individual command.
	probe := &cobra.Command{
		Use:    "flagprobe",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(stdout, "json=%v maxchars=%d\n", opts.JSON, opts.MaxChars)
			return nil
		},
	}
	root.AddCommand(probe)
	return root
}

// newSubcommand wires one spec: cobra flags from the declaration, the usage
// line's positional half from the args, and the arity and choice refusals that
// pflag does not make on its own.
//
// It takes no prog prefix. It used to, because the argparse renderer composed
// `usage: antler pr approve` from a string threaded down from newRoot, and a
// grouped command built with the bare "antler" printed a usage line naming a
// command that does not exist. Cobra reads the path off the tree the command
// is attached to, so a hidden twin on the root says `antler pr-approve` and the
// same registration attached under `pr` says `antler pr approve`, with nothing
// told to either of them.
func newSubcommand(env *Env, spec Spec, short string, run func(*Env, Spec, flagLookup, []string) error) *cobra.Command {
	// Filled in by bind below, and read by the Args check above it.
	var mutex *mutexOrder
	cmd := &cobra.Command{
		Use:           spec.Name + spec.usageArgs(),
		Short:         short,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(c *cobra.Command, args []string) error {
			// A mutually exclusive clash is refused while parsing, so it is
			// reported before a missing positional is.
			if err := spec.checkMutex(mutex); err != nil {
				return &usageError{cmd: c, msg: err.Error()}
			}
			if missing := spec.missingRequired(c.Flags(), args); len(missing) > 0 {
				return &usageError{cmd: c,
					msg: "the following arguments are required: " + strings.Join(missing, ", ")}
			}
			if err := spec.validateFlags(c.Flags()); err != nil {
				return &usageError{cmd: c, msg: err.Error()}
			}
			err := spec.validateArgs(args)
			if err == nil {
				return nil
			}
			var ae *argsError
			if errors.As(err, &ae) && ae.root {
				return &usageError{cmd: c.Root(), msg: ae.msg}
			}
			return &usageError{cmd: c, msg: err.Error()}
		},
		RunE: func(c *cobra.Command, args []string) error {
			// Routing comes before run, so no command acts on a key the
			// ambiguity step has not seen (ruling 6). A spec declaring no
			// key passes through untouched, and so does a bare key in a run
			// with one bound organisation; a ref is always checked.
			flags := flagLookup{fs: c.Flags()}
			routed, args, err := env.route(spec, flags, args)
			if err != nil {
				return err
			}
			if spec.FansOut && flags.Bool("all-orgs") {
				return fanOut(routed, spec, flags, args, run)
			}
			return run(routed, spec, flags, args)
		},
	}
	if block := spec.argumentsBlock(); block != "" {
		cmd.Annotations = map[string]string{argumentsAnnotation: block}
	}
	if spec.RawHelp != "" {
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
		cmd.Annotations[rawHelpAnnotation] = spec.RawHelp
	}
	mutex = spec.bind(cmd)
	if groups := spec.mutexAnnotation(); groups != "" {
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
		cmd.Annotations[mutexAnnotation] = groups
	}
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return &usageError{cmd: c, msg: err.Error()}
	})
	return cmd
}

// newEnv is the Env every command runs with, as newRoot builds it. Its own
// function so TestTheStoreEveryCommandGetsJudges can ask the store the commands actually
// get whether it judges, not only openStore -- a wrapper put around the
// vault here would otherwise pass that test and lose the judgement.
func newEnv(c *config.Config, opts *Options, stdout, stderr io.Writer, isTTY, pretty bool) *Env {
	return &Env{
		Cfg: c, Opts: opts, Stdout: stdout, Stderr: stderr, IsTTY: isTTY,
		Pretty:     pretty,
		Store:      openStore(),
		Stdin:      os.Stdin,
		StdinIsTTY: term.IsTerminal(os.Stdin),
	}
}

// openStore is the credential store every command reads through. A var so a
// test can run a whole command -- argv to exit code -- without the OS
// credential store, which is the only way to see a command swallow a failure.
var openStore = secret.Open

func Execute(args []string, stdout, stderr io.Writer) int {
	return ExecuteTTY(args, stdout, stderr, false)
}

// ExecuteTTY takes the terminal answer explicitly, because rail 14 turns on it:
// marks advance only for an interactive human, and a test must be able to say
// which it is.
func ExecuteTTY(args []string, stdout, stderr io.Writer, isTTY bool) int {
	// The write guard first, before the configuration is read and before any
	// output guard: it reads none of either, and see guardName for why.
	if len(args) > 0 && args[0] == guardName {
		return runGuard(args[1:], os.Stdin, stdout)
	}
	// The configuration is read once, before the command tree is built: the
	// profile supplies the root description and the fields `antler issue` always
	// shows, so the tree cannot be described without it. The Python side loads
	// its config at import for the same reason, and dies there too.
	// --for has to be read before cobra parses anything, because resolution
	// decides the root description and the fields `antler issue` always shows,
	// and those are needed to build the tree that would parse the flag. The
	// pre-scan is the price of that ordering; cobra still declares --for, so
	// help renders it and a typo is still caught normally.
	c, err := config.Assemble(config.ResolveInput{For: peekFor(args)})
	if err != nil {
		fmt.Fprintf(stderr, "antler: %v\n", err)
		return 1
	}
	// A failed *resolution* is carried on the config rather than returned, so
	// help, config and `antler context --list` still work. Only a command that
	// needs a source to talk to reports it.
	var opts Options
	// Every byte of text output goes through a Guard, so text a server
	// supplied cannot drive the terminal it is printed on -- see
	// render.Guard. stdout steps aside for --json and --json-raw, which are
	// documents; stderr carries no document and is always guarded. The
	// guards are made here rather than in newRoot so they can be flushed
	// after the command, error path included.
	pretty := prettyOutput(c, isTTY)
	gout := render.NewGuard(stdout, pretty, func() bool { return opts.JSON || opts.JSONRaw })
	gerr := render.NewGuard(stderr, pretty, nil)
	defer gout.Flush()
	defer gerr.Flush()
	stdout, stderr = gout, gerr
	root := newRoot(c, &opts, stdout, stderr, isTTY)
	completeOnlyWhatIsTaken(root, args)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return &usageError{cmd: cmd, msg: err.Error()}
	})
	return exitStatus(root.Execute(), stderr)
}

// exitStatus reports a command's error on stderr and is its exit code. A
// usage error is usage plus one line and exit 2; an unreachable host exits
// 3, so a script can tell it from every other runtime failure, which exits 1
// (#220).
func exitStatus(err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	var ze *exitZeroError
	if errors.As(err, &ze) {
		fmt.Fprintf(stderr, "antler: %v\n", ze)
		return 0
	}
	var ue *usageError
	if errors.As(err, &ue) {
		ue.writeTo(stderr)
		return 2
	}
	fmt.Fprintf(stderr, "antler: %v\n", err)
	if errors.Is(err, transport.ErrUnreachable) {
		return 3
	}
	return 1
}

// prettyOutput is whether the Painter colours. ExecuteTTY asks too, because
// it decides whether the output guard lets the Painter's escapes through.
func prettyOutput(c *config.Config, isTTY bool) bool {
	return render.PrettyEnabled(c.Eff.String("output", "pretty"), isTTY,
		os.Getenv("NO_COLOR") != "")
}

// exitZeroError is a refusal that is not a failure: the command found nothing
// to do and says so, which Python spells die(msg, code=0).
type exitZeroError struct{ msg string }

func (e *exitZeroError) Error() string { return e.msg }

// peekFor finds --for in the raw argv, before any parsing has happened.
//
// Deliberately literal: it understands `--for x` and `--for=x` and nothing
// else, and stops at `--`. Anything cleverer would be a second argument
// parser disagreeing with the real one.
func peekFor(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--":
			return ""
		case args[i] == "--for":
			if i+1 < len(args) {
				return args[i+1]
			}
		case strings.HasPrefix(args[i], "--for="):
			return strings.TrimPrefix(args[i], "--for=")
		}
	}
	return ""
}
