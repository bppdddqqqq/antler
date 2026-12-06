package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Kind is what a flag consumes.
type Kind int

const (
	Bool Kind = iota
	String
	Int
	Float
	StringSlice // repeatable; each occurrence appends
)

// Flag is one option. It defines the cobra flag, the MCP parameter and the
// help row at once: declaring them separately is how a help text drifts from
// the flag it documents.
type Flag struct {
	Long     string
	Short    string
	Kind     Kind
	Choices  []string
	Help     string
	Required bool
	DefBool  bool
	DefStr   string
	DefInt   int
	// Mutates is true when this flag turns a read into a write; the MCP
	// schema drops it and __write-commands cannot see it.
	Mutates bool
	// MutatesScope is how far that mutation reaches, `scopeLocal` or
	// `scopeConfig`, and is required whenever Mutates is set
	// (TestEveryMutatingFlagDeclaresItsScope). A command that is absent from
	// __write-commands because only a flag makes it write -- `log --seen`,
	// `context --init` -- has no registry scope to say so, and a queue that
	// holds writes by how far they reach cannot rank one it has no scope for
	// (C1 rule 3). Declared beside the flag so the two cannot disagree.
	MutatesScope writeScope
	// Endless is true when this flag makes the command run until it is
	// stopped -- `pr activity --follow`. The MCP schema drops it and
	// mcpArgv refuses it, for `antler tui`'s reason: a tool call that never
	// returns wedges the server behind it.
	Endless bool
	// Scopes is true when this flag names something that exists on one
	// source -- a repository, a project, an account's login. --all-orgs
	// refuses it: the same value sent to every bound organisation's server
	// hands one organisation's private names to another's host, and is
	// wrong on all but one of them. --for <org> is how such a run is scoped.
	Scopes bool
	// Body is true when the value may be "-", which readMessage reads whole
	// from stdin. The queue serving antler's write tools keeps such a text out
	// of the argv (it can be long, and an argv is visible to every process and
	// log line), so it must know which parameter that is; a flag that reads
	// stdin without this mark would have its text land in the argv.
	// TestExactlyTheseFlagsReadABodyFromStdin pins the set.
	Body bool
}

// Arg is one positional.
type Arg struct {
	Name    string
	Nargs   string // "", "?", "+", "*"
	Metavar string // "" names it after Name in the usage line
	Help    string
	// InputFile is true when the positional names a local file the command
	// reads when it runs. A queue that holds the write until a person presses
	// approve must copy that file first, or swapping it in the meantime would
	// install what nobody saw (C1 rule 4). It is data on the declaration,
	// not a guess from the argument's name, so __classify can report it.
	InputFile bool
	// IsFile narrows InputFile to the values that are files, when the same
	// positional also takes something else: `pack add`'s source is a git URL
	// or an archive. nil means every value is one.
	IsFile func(value string) bool
}

// Spec is a whole subcommand.
type Spec struct {
	Name  string
	Short string
	Args  []Arg
	Flags []Flag
	// Mutex names the flags that may not be given together, by their long
	// option, of any Kind. pflag has no notion of one, so checkMutex is the
	// whole mechanism -- pr edit's --ready/--draft is the only group in the
	// tool. Every member must be one of Flags;
	// TestEveryMutexGroupNamesDeclaredFlags walks the registry for it.
	Mutex [][]string
	// Keys declares every positional that names an entity, and the role it
	// names one on (ruling 6). Env.route reads it before the command runs, so
	// a key no declaration covers never meets the ambiguity step -- which is
	// why TestEveryCommandTakingAKeyDeclaresItsRole walks the registry for
	// positionals named like one.
	Keys []KeyArg
	// FansOut offers --all-orgs: the listing runs once per organisation the
	// project binds, primary first (ruling 11). Only issues, mine, pr list
	// and log set it -- a query in one tracker's language, or a source's own
	// configuration, has nothing to fan out to.
	FansOut bool
	// Reads is the roles a fanning listing needs filled. Under --all-orgs an
	// organisation missing one is skipped rather than failed, and so is one
	// whose sources for them an earlier block already read: both are
	// permanent facts of the configuration, and a failure for either would
	// leave the exit code non-zero on every run. Every FansOut spec declares
	// it (TestEveryFanningListingDeclaresTheRolesItReads).
	Reads []config.Role
	// OwnIssues is a fanning listing whose issues half asks for the
	// caller's own work and names no project (mine, log's worklist): one
	// tracker answers it with the same rows whichever organisation asks, so
	// a second organisation on that tracker is skipped as already read.
	// Every other listing is skipped only when its scope matches too.
	OwnIssues bool
	// Local is a command that reads no server's document and prints no
	// body, so --json-raw and --max-chars mean nothing to it: its help
	// leaves them out, it refuses them by name, and its MCP tool offers
	// neither. registry() sets it from localNouns; no registration sets it
	// itself, so a whole noun is one entry there.
	Local bool
	// RawHelp is what --json-raw carries on this command, where the root
	// flag's one line would let a reader assume more: one sentence or two,
	// added after that line in this command's help (rawHelpAnnotation) and to
	// its MCP tool's json_raw. `issue` sets it, because its raw read is the
	// fields it asks for plus each --field, and an unnamed custom field's
	// absence there was read as "not set".
	RawHelp string
}

// allOrgsFlag is the flag FansOut adds. It is declared once, here, and
// appended LAST by allFlags, so every existing flag keeps its place in the
// help goldens -- and the MCP schema, which reads allFlags too, offers it as
// the read it is.
var allOrgsFlag = Flag{Long: "--all-orgs", Kind: Bool,
	Help: "read every organisation this project binds, primary first; rows carry their refs"}

// allFlags is every flag the command takes: its own, then --all-orgs when it
// fans out.
func (s Spec) allFlags() []Flag {
	if !s.FansOut {
		return s.Flags
	}
	return append(append([]Flag(nil), s.Flags...), allOrgsFlag)
}

// KeyArg is one positional that names an entity: a ticket key, a pull
// request id, a page id, or a ref to any of them.
type KeyArg struct {
	Index int         // which positional; -1 with Each
	Role  config.Role // "" with Infer
	Hint  string      // long flag narrowing a claim: "repo", "space"; "" for none
	Each  bool        // log watch & co.: rewrite every positional to a full ref, keep the Env
	// Forget is Each for a verb that only REMOVES local state (log unwatch,
	// log unping): a ref is taken as written, bound or not, because removing
	// a mark reaches no server -- and a watch stored under a source that is
	// no longer bound could otherwise only be removed by editing the file.
	Forget bool
	Infer  bool // show: the role follows the ref's kind
	// Flag is a key carried by this long flag (no dashes) rather than by a
	// positional; Index is -1 beside it. route checks every value against
	// the organisation the command then acts as and never lets one move it
	// (follow-up ruling 3): a write follows a positional ref or --for, and a
	// parent, a link or a TUI start key is not either.
	Flag string
}

// keyArg is the declaration covering positional i, if there is one.
func (s Spec) keyArg(i int) (KeyArg, bool) {
	for _, k := range s.Keys {
		if k.Index == i || k.Each {
			return k, true
		}
	}
	return KeyArg{}, false
}

// keyArgHelp is positional i's help as rendered, in --help and in an MCP
// parameter alike. A declared key says it also takes a ref naming its source
// -- here, once, so no command can forget to say so.
func (s Spec) keyArgHelp(i int) string {
	help := s.Args[i].Help
	k, ok := s.keyArg(i)
	if !ok {
		return help
	}
	if k.Each {
		// log watch & co. store whatever they are given; a ref is the one
		// spelling that names its server whatever the run binds.
		return help + "; or a <source>:<local> ref"
	}
	var noun, suffix string
	switch k.Role {
	case config.RoleIssues:
		noun, suffix = "an issue key", "; or a <source>:<key> ref"
	case config.RoleCode:
		noun, suffix = "a pull request id", "; or a <source>:<repo>#<id> ref"
	case config.RoleWiki:
		noun, suffix = "a page id", "; or a <source>:<space>/<id> ref"
	default:
		return help
	}
	if help == "" {
		help = noun
	}
	return help + suffix
}

// optionStrings is every spelling of a flag, short first, which is how an
// error names it.
func (f Flag) optionStrings() []string {
	if f.Short == "" {
		return []string{f.Long}
	}
	return []string{f.Short, f.Long}
}

// usage is the text pflag prints for this flag. Two things the declaration
// knows and pflag does not are appended here rather than written into each
// Help string, so a new flag cannot forget either one:
//
//   - the CHOICES. argparse rendered them as the value placeholder --
//     `--order-by {MODIFICATION,ALPHABETICAL}` -- and pflag prints the Go type
//     instead, so without this `--order-by string` tells a reader nothing
//     about what it accepts while validateFlags still refuses anything else.
//   - REQUIRED. cobra.MarkFlagRequired is deliberately not used (see bind), so
//     nothing else in the help distinguishes a flag the command cannot run
//     without.
func (f Flag) usage() string {
	out := f.Help
	if len(f.Choices) > 0 {
		if out != "" {
			out += " "
		}
		out += "(one of: " + strings.Join(f.Choices, ", ") + ")"
	}
	if f.Required {
		if out != "" {
			out += " "
		}
		out += "(required)"
	}
	return out
}

// usageArgs is the positional half of a cobra Use line: `<key> [to]`. Cobra
// builds the rest -- the command path and the `[flags]` suffix -- so this is
// the only part the spec has to say anything about.
func (s Spec) usageArgs() string {
	var b strings.Builder
	for _, a := range s.Args {
		name := a.Metavar
		if name == "" {
			name = a.Name
		}
		switch a.Nargs {
		case "?":
			fmt.Fprintf(&b, " [%s]", name)
		case "+":
			fmt.Fprintf(&b, " <%s>...", name)
		case "*":
			fmt.Fprintf(&b, " [%s...]", name)
		default:
			fmt.Fprintf(&b, " <%s>", name)
		}
	}
	return b.String()
}

// argumentsBlock is the documentation for the positionals that carry any, in
// the "name\thelp" form usage.go's antlerArguments renders. Empty when no
// positional says anything the usage line has not already said.
func (s Spec) argumentsBlock() string {
	var rows []string
	for i, a := range s.Args {
		help := s.keyArgHelp(i)
		if help == "" {
			continue
		}
		name := a.Metavar
		if name == "" {
			name = a.Name
		}
		rows = append(rows, name+"\t"+help)
	}
	return strings.Join(rows, "\n")
}

// mutexOrder records the order the members of a mutually exclusive group were
// given in.
//
// pflag has no notion of it -- FlagSet.Visit walks in lexical order -- and the
// refusal names the flag that was being parsed when the clash was found, so
// "--ready --draft" and "--draft --ready" produce different messages. Naming
// whichever pflag happened to visit first would make the message depend on
// spelling rather than on what was typed.
type mutexOrder struct{ seen []string }

// orderedValue wraps a group member's own pflag.Value so a mutexOrder learns
// when it is set.
//
// It wraps whatever pflag declared rather than re-declaring each kind, which
// is what the bool-only orderedBool before it did -- and why every other kind
// was bound with a plain pflag call that never recorded itself, so a group
// holding a string flag accepted both members silently (#132). String and
// Type are the declared kind's own, so FlagSet.GetString, GetInt and the rest
// still read it through flagLookup, and a bool keeps the NoOptDefVal that lets
// it stand bare, because that lives on the Flag rather than on its Value.
//
// One limit, not reached by the one group in the tree: pflag decides whether
// to print a default by type-switching on the concrete Value, which the
// wrapper hides. Bool, int, float and string defaults still read as empty,
// but a StringSlice member would gain "(default [])" in --help -- which the
// help goldens would show, so check them before adding one to a group.
type orderedValue struct {
	pflag.Value
	label string
	order *mutexOrder
}

func (v *orderedValue) Set(s string) error {
	if err := v.Value.Set(s); err != nil {
		return err
	}
	v.order.seen = append(v.order.seen, v.label)
	return nil
}

// inMutex reports whether a flag belongs to any of the spec's groups.
func (s Spec) inMutex(long string) bool {
	for _, group := range s.Mutex {
		if containsStr(group, long) {
			return true
		}
	}
	return false
}

// checkMutex is the refusal for two members of one group. It reports the later
// flag as the subject and the earlier as the conflict, which is the order they
// were given in.
func (s Spec) checkMutex(order *mutexOrder) error {
	label := map[string]string{}
	for _, f := range s.Flags {
		label[f.Long] = f.optionLabel()
	}
	for _, group := range s.Mutex {
		var given []string
		for _, long := range order.seen {
			if containsStr(group, long) && !containsStr(given, long) {
				given = append(given, long)
			}
		}
		if len(given) > 1 {
			return &argsError{msg: fmt.Sprintf("argument %s: not allowed with argument %s",
				label[given[1]], label[given[0]])}
		}
	}
	return nil
}

// bind declares the spec's flags on a cobra command, in declaration order.
// pflag sorts flags for help by default; SortFlags is off so the help lists
// them in the order they were declared, which groups the shared rails (--yes,
// --dry-run) with the command's own.
func (s Spec) bind(cmd *cobra.Command) *mutexOrder {
	order := &mutexOrder{}
	fs := cmd.Flags()
	fs.SortFlags = false
	for _, f := range s.allFlags() {
		name := strings.TrimPrefix(f.Long, "--")
		short := strings.TrimPrefix(f.Short, "-")
		help := f.usage()
		switch f.Kind {
		case Bool:
			fs.BoolP(name, short, f.DefBool, help)
		case Int:
			fs.IntP(name, short, f.DefInt, help)
		case Float:
			fs.Float64P(name, short, 0, help)
		case StringSlice:
			fs.StringArrayP(name, short, nil, help)
		default:
			fs.StringP(name, short, f.DefStr, help)
		}
		// Whatever the kind, a group member records when it is given, so the
		// parse order checkMutex reads is observable.
		if s.inMutex(f.Long) {
			fl := fs.Lookup(name)
			fl.Value = &orderedValue{fl.Value, f.Long, order}
		}
		// Deliberately not cobra.MarkFlagRequired: cobra reports its own
		// wording and exits 1, where a missing option belongs on the same
		// "the following arguments are required" line as a missing positional,
		// at exit 2. See missingRequired.
	}
	return order
}

// argsError says whose usage the failure is printed with. A missing required
// positional is the subcommand's and prints its usage; a leftover argument is
// the root's, because there is no subcommand the extra word belongs to and the
// root's listing is what tells the reader what would have been valid.
type argsError struct {
	msg  string
	root bool
}

func (e *argsError) Error() string { return e.msg }

// missingRequired is the one line for everything the command needed and did not
// get, positionals first and then required options, each in declaration order.
func (s Spec) missingRequired(fs *pflag.FlagSet, args []string) []string {
	var missing []string
	given := 0
	for _, a := range s.Args {
		switch a.Nargs {
		case "?", "*":
			continue
		}
		if given < len(args) {
			given++
			continue
		}
		missing = append(missing, a.Name)
	}
	for _, f := range s.Flags {
		if !f.Required {
			continue
		}
		if !fs.Changed(strings.TrimPrefix(f.Long, "--")) {
			missing = append(missing, f.optionLabel())
		}
	}
	return missing
}

// validateArgs is the arity check and, more importantly, its message: agents
// are told to read "the following arguments are required: key", so it is part
// of the contract and not a paraphrase of it.
func (s Spec) validateArgs(args []string) error {
	var required []string
	minWanted, maxWanted := 0, 0
	unbounded := false
	for _, a := range s.Args {
		switch a.Nargs {
		case "?":
			maxWanted++
		case "+":
			required = append(required, a.Name)
			minWanted++
			unbounded = true
		case "*":
			unbounded = true
		default:
			required = append(required, a.Name)
			minWanted++
			maxWanted++
		}
	}
	_ = required
	if len(args) < minWanted {
		// The caller folds this in through missingRequired, so that a missing
		// positional and a missing required option land on one line.
		return &argsError{msg: "the following arguments are required: " + strings.Join(required[len(args):], ", ")}
	}
	if !unbounded && len(args) > maxWanted {
		return &argsError{msg: "unrecognized arguments: " + strings.Join(args[maxWanted:], " "), root: true}
	}
	return nil
}

// optionLabel is how an error names a flag: every spelling joined with "/", so
// "-n/--limit". Kept rather than shortened to the long form because it is what
// checkMutex and missingRequired have always printed.
func (f Flag) optionLabel() string { return strings.Join(f.optionStrings(), "/") }

// validateFlags is the choices check, and its wording. It is the one
// per-value check pflag does not do: a flag declared with Choices is an
// ordinary string to pflag, which accepts anything. A bad int or float is
// pflag's own parse error now, wrapped as a usage error by SetFlagErrorFunc.
func (s Spec) validateFlags(fs *pflag.FlagSet) error {
	for _, f := range s.Flags {
		if f.Kind != String || len(f.Choices) == 0 {
			continue
		}
		name := strings.TrimPrefix(f.Long, "--")
		// A default is checked too, but never an empty one: a flag with
		// choices and no default is unchecked until it is given -- pr
		// comment's --line-to-type is one, and refusing its empty default
		// would refuse every run.
		if !fs.Changed(name) && f.DefStr == "" {
			continue
		}
		v, err := fs.GetString(name)
		if err != nil {
			continue
		}
		if contains(f.Choices, v) {
			continue
		}
		quoted := make([]string, len(f.Choices))
		for i, c := range f.Choices {
			quoted[i] = pyQuote(c)
		}
		return &argsError{msg: fmt.Sprintf("argument %s: invalid choice: %s (choose from %s)",
			f.optionLabel(), pyQuote(v), strings.Join(quoted, ", "))}
	}
	return nil
}

func contains(ss []string, v string) bool {
	for _, s := range ss {
		if s == v {
			return true
		}
	}
	return false
}

// pyQuote renders a value the way the refusal has always spelled it: single
// quotes, falling back to Go's own quoting when the value contains one.
func pyQuote(s string) string {
	if !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	return strconv.Quote(s)
}

// flagLookup is a small helper so command bodies read values without repeating
// error handling pflag cannot actually produce for a flag it just defined.
//
// The zero value is usable and answers every question with the zero value. A
// test that exercises a code path rather than a command has no flag set to give
// it, and a helper that panics on the zero value would make "call this without
// parsing flags" impossible rather than merely empty.
type flagLookup struct{ fs *pflag.FlagSet }

func (l flagLookup) String(name string) string {
	if l.fs == nil {
		return ""
	}
	v, _ := l.fs.GetString(name)
	return v
}

func (l flagLookup) Bool(name string) bool {
	if l.fs == nil {
		return false
	}
	v, _ := l.fs.GetBool(name)
	return v
}

func (l flagLookup) Int(name string) int {
	if l.fs == nil {
		return 0
	}
	v, _ := l.fs.GetInt(name)
	return v
}

// Changed reports whether the user actually gave the flag, which argparse
// expresses as a None default -- pr-diff'"'"'s --context means "3 with code, else
// 0" only when it was not given.
func (l flagLookup) Changed(name string) bool {
	if l.fs == nil {
		return false
	}
	return l.fs.Changed(name)
}

func (l flagLookup) Float(name string) float64 {
	if l.fs == nil {
		return 0
	}
	v, _ := l.fs.GetFloat64(name)
	return v
}

func (l flagLookup) Strings(name string) []string {
	if l.fs == nil {
		return nil
	}
	v, _ := l.fs.GetStringArray(name)
	return v
}
