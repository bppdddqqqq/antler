package cli

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// classifyName is hidden for the reason __write-commands is: it answers a
// program, so it has no place in the listing the root help goldens grade.
const classifyName = "__classify"

const classifyVersion = 1

// classifyDoc is what an argv would do, as antler itself would read it.
//
// A consumer that queues writes trusts scope, dryRun, help and for to decide
// whether to queue. Reading those from the raw argv in another language is a
// second flag parser disagreeing with pflag -- `-m --dry-run` is a message,
// not a dry run, and `-- --for x` is two operands -- so the answer comes from
// the same cobra tree and flag sets the real command parses with.
type classifyDoc struct {
	Version int `json:"version"`
	// Path is the resolved command, noun-then-verb, canonical for a write
	// (every spelling resolves to the write set's own path). null when nothing
	// resolved.
	Path   []string `json:"path"`
	Scope  string   `json:"scope"`
	DryRun bool     `json:"dryRun"`
	Help   bool     `json:"help"`
	For    bool     `json:"for"`
	// ParseError is pflag's refusal of the argv, "" when it parsed cleanly. A
	// consumer that previews by appending `--dry-run` must check the preview
	// argv with this too: `-m --dry-run` parses, as a message, while a trailing
	// `-m` alone does not.
	ParseError string `json:"parseError"`

	// The fields below are additive under version 1: a consumer that predates
	// them ignores them, and one that needs them reads their absence as "cannot
	// tell", as it does for write-commands' mutatingFlags.

	// EffectiveScope is how far THIS argv writes, which Scope alone cannot say:
	// it ignores flags. It is the strongest of Scope and the scope of any
	// mutating flag in effect (shared beats config beats local beats ""), and ""
	// when the command writes only with a flag (`fields export` needs
	// --output) and that flag is not in effect, because then it only prints.
	EffectiveScope string `json:"effectiveScope"`
	// MutatingFlag is true when a Flag.Mutates flag is in effect, `=false`
	// excluded, as pflag reads it.
	MutatingFlag bool `json:"mutatingFlag"`
	// HasDryRun and HasYes say whether the resolved command defines the flag.
	// A queue previews with --dry-run and sends with --yes, and a command with
	// neither (`log watch`, `config`) refuses the unknown flag instead of
	// obeying it.
	HasDryRun bool `json:"hasDryRun"`
	HasYes    bool `json:"hasYes"`
	// UnknownFlag is true when the argv names a flag the command does not
	// define. ParseError cannot say it: the parse below tolerates unknown flags
	// so that what came before them is still read, and a strict re-parse is the
	// only way to learn the real command would refuse.
	UnknownFlag bool `json:"unknownFlag"`
	// InputFiles are the values of the command's InputFile positionals, as
	// typed -- relative paths are the caller's to resolve against its own cwd.
	// Never null.
	InputFiles []string `json:"inputFiles"`
	// Short is the command's one-line description, for a queue row's label.
	Short string `json:"short"`
}

func classifyArgv(c *config.Config, root *cobra.Command, args []string) classifyDoc {
	doc := classifyDoc{Version: classifyVersion, InputFiles: []string{}}
	cmd, rest, err := root.Find(args)
	if err != nil || cmd == nil || cmd == root {
		return doc
	}
	// The command's own name chain; cobra reports Name(), never the alias that
	// was typed, so a retired flat name arrives as its twin's name.
	var names []string
	for p := cmd; p != nil && p.HasParent(); p = p.Parent() {
		names = append([]string{p.Name()}, names...)
	}
	doc.Path = names
	doc.Short = cmd.Short
	// One walk of the registry serves the write set and the lookup below.
	regs := registry(c)
	groupAliases := groupAliasesOf(regs)
	for _, e := range writeCommandsOf(regs, groupAliases).Commands {
		if matchesWrite(e, names) {
			doc.Path = e.Path
			doc.Scope = e.Scope
			break
		}
	}
	reg, haveReg := registrationFor(regs, groupAliases, doc.Path, names)

	// Parse what is left with the found command's flags, so pflag decides which
	// token is a value, where `--` ends the flags, and what `=false` means.
	cmd.InitDefaultHelpFlag()
	fs := pflag.NewFlagSet("classify", pflag.ContinueOnError)
	fs.ParseErrorsWhitelist.UnknownFlags = true
	fs.SetOutput(io.Discard)
	fs.AddFlagSet(cmd.LocalFlags())
	fs.AddFlagSet(cmd.InheritedFlags())
	// A parse error means the real command refuses too; what was read before it
	// still stands, and nothing is sent either way. It is reported, because
	// "refuses now" does not survive another flag being appended.
	if err := fs.Parse(rest); err != nil {
		doc.ParseError = err.Error()
	}
	doc.UnknownFlag = refusesAsUnknown(fs, rest)
	doc.HasDryRun = fs.Lookup("dry-run") != nil
	doc.HasYes = fs.Lookup("yes") != nil
	set := func(name string) bool {
		f := fs.Lookup(name)
		return f != nil && f.Changed
	}
	doc.For = set("for")
	doc.Help = set("help") && fs.Lookup("help").Value.String() == "true"
	if f := fs.Lookup("dry-run"); f != nil && f.Changed {
		doc.DryRun = f.Value.String() == "true"
	}
	if cmd.Name() == "help" {
		doc.Help = true
	}
	if haveReg {
		doc.EffectiveScope, doc.MutatingFlag = effectiveScope(reg, fs, doc.Scope)
		doc.InputFiles = inputFiles(reg.spec, fs.Args())
	} else {
		// A write with no registration (__snapshot) has no flags that change
		// its scope: it writes as far as the write set says, whatever it is given.
		doc.EffectiveScope = doc.Scope
	}
	return doc
}

// registrationFor finds the registration an argv resolved to. A write is found
// by the canonical path the write set gave it, so the two cannot name different
// commands; a read by the spellings it answers to, as matchesWrite reads them.
func registrationFor(regs []registration, groupAliases map[string][]string, path, names []string) (registration, bool) {
	for _, r := range regs {
		if e := entryFor(r, groupAliases); strings.Join(e.Path, " ") == strings.Join(path, " ") && matchesWrite(e, names) {
			return r, true
		}
	}
	for _, r := range regs {
		if matchesWrite(entryFor(r, groupAliases), names) {
			return r, true
		}
	}
	return registration{}, false
}

var scopeRank = map[writeScope]int{scopeRead: 0, scopeLocal: 1, scopeConfig: 2, scopeShared: 3}

// effectiveScope is how far this argv writes: see classifyDoc.EffectiveScope.
func effectiveScope(r registration, fs *pflag.FlagSet, scope string) (string, bool) {
	inEffect := func(long string) bool {
		f := fs.Lookup(strings.TrimPrefix(long, "--"))
		// A bool counts unless it was set false (`--seen=false`); a value flag
		// (`--output x`) counts whenever it was given.
		return f != nil && f.Changed && (f.Value.Type() != "bool" || f.Value.String() == "true")
	}
	if r.writesOnlyWith != "" && !inEffect(r.writesOnlyWith) {
		// Without its flag the command only prints.
		scope = ""
	}
	// The read forms of a write command (see registration.readsWith): its
	// listing flag, or fewer positionals than the write needs, as pflag split
	// them -- so `-c why` is a value, not a target, and `-- Done` is one.
	if r.readsWith != "" && inEffect(r.readsWith) {
		scope = ""
	}
	if r.writesFromArgs > 0 && len(fs.Args()) < r.writesFromArgs {
		scope = ""
	}
	strongest := writeScope(scope)
	mutating := false
	for _, f := range r.spec.allFlags() {
		if !f.Mutates || !inEffect(f.Long) {
			continue
		}
		mutating = true
		if scopeRank[f.MutatesScope] > scopeRank[strongest] {
			strongest = f.MutatesScope
		}
	}
	return string(strongest), mutating
}

// inputFiles is the values of the spec's InputFile positionals, split from the
// positionals the way cobra hands them to the command: in declaration order,
// with a "+" or "*" argument taking the rest.
func inputFiles(spec Spec, args []string) []string {
	files := []string{}
	for _, a := range spec.Args {
		if len(args) == 0 {
			break
		}
		n := 1
		if a.Nargs == "+" || a.Nargs == "*" {
			n = len(args)
		}
		if a.InputFile {
			for _, v := range args[:n] {
				if a.IsFile != nil && !a.IsFile(v) {
					continue
				}
				files = append(files, v)
			}
		}
		args = args[n:]
	}
	return files
}

// refusesAsUnknown re-parses rest with the same flags and NO whitelist, which
// is how the real command parses. The flags are copies with inert values: the
// first parse already set the real ones, and a StringArray would append twice.
func refusesAsUnknown(known *pflag.FlagSet, rest []string) bool {
	strict := pflag.NewFlagSet("classify-strict", pflag.ContinueOnError)
	strict.SetOutput(io.Discard)
	known.VisitAll(func(f *pflag.Flag) {
		cp := *f
		cp.Changed = false
		cp.Value = inertValue{typ: f.Value.Type()}
		strict.AddFlag(&cp)
	})
	err := strict.Parse(rest)
	return err != nil && (strings.HasPrefix(err.Error(), "unknown flag") || strings.HasPrefix(err.Error(), "unknown shorthand flag"))
}

// inertValue accepts any value and keeps none. Only the grammar matters here --
// which tokens are flags and which are a flag's value -- and a typed value
// would add refusals (`--limit x`) that are not the unknown-flag answer.
type inertValue struct{ typ string }

func (inertValue) Set(string) error { return nil }
func (inertValue) String() string   { return "" }
func (v inertValue) Type() string   { return v.typ }

func matchesWrite(e writeCommandEntry, names []string) bool {
	if strings.Join(e.Path, " ") == strings.Join(names, " ") {
		return true
	}
	for _, ap := range e.AliasPaths {
		if strings.Join(ap, " ") == strings.Join(names, " ") {
			return true
		}
	}
	if len(names) == 1 {
		for _, a := range e.Aliases {
			if a == names[0] {
				return true
			}
		}
	}
	return false
}

func classifyCommand(c *config.Config, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:                classifyName,
		Hidden:             true,
		DisableFlagParsing: true,
		SilenceUsage:       true,
		SilenceErrors:      true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The caller writes `__classify -- <argv>`; the separator is its
			// own, not part of the argv being classified.
			if len(args) > 0 && args[0] == "--" {
				args = args[1:]
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(classifyArgv(c, cmd.Root(), args))
		},
	}
}
