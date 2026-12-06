package cli

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// termWidth is the width the help is laid out for. $COLUMNS wins over the
// terminal, which is what lets the goldens be captured at a fixed width no
// matter what terminal the suite runs under.
func termWidth() int {
	if c := os.Getenv("COLUMNS"); c != "" {
		if n, err := strconv.Atoi(c); err == nil && n > 0 {
			return n
		}
	}
	return 80
}

// The help is cobra's, in the sense that matters: the section order, the
// `Usage:` line, the `[flags]` suffix, the `Aliases:` block and the trailing
// hint are the framework's and are deliberately not adjusted. The argparse port
// this replaced existed to match a specification that no longer exists, and the
// replacement for a hand-written layout is the framework's default, not a
// second hand-written layout.
//
// Three things are added back, each because dropping it would lose something
// the tool already said:
//
//   - `Arguments:` -- cobra has no notion of a documented positional, and eight
//     commands document one ("the file written by antler auth export"). The spec
//     carries the text; newSubcommand parks it in an annotation and antlerArguments
//     renders it, so nothing reaches back into the registry from a template.
//   - a subcommand row is `name (alias)`, not `name` -- `mine (assigned)` is
//     how the root help advertises a second name, and a row naming only the
//     canonical form would leave the other discoverable nowhere.
//   - both columns are wrapped to termWidth(). pflag's own FlagUsagesWrapped
//     does the flag block; the command block is wrapped here because half a
//     dozen of the shorts are wider than a terminal on their own, and a block
//     where one column wraps and the next does not looks like a defect.
//     wrapWords is a greedy split on spaces and nothing more -- the 244 lines
//     that went with internal/argparse were reproducing Python's textwrap
//     hyphen rules for a byte-for-byte gate, and there is no gate now.
func init() {
	cobra.AddTemplateFunc("antlerArguments", antlerArguments)
	cobra.AddTemplateFunc("antlerCommands", antlerCommands)
	cobra.AddTemplateFunc("antlerGroup", antlerGroup)
	cobra.AddTemplateFunc("antlerFlags", antlerFlags)
	cobra.AddTemplateFunc("antlerGlobalFlags", antlerGlobalFlags)
	cobra.AddTemplateFunc("antlerWrap", antlerWrap)
}

// argumentsAnnotation carries the positional documentation from the spec to the
// template, one "name\thelp" line per documented positional. An annotation
// rather than a field because a cobra.Command has no room for one and a lookup
// table keyed on the command would have to be kept in step with the tree.
const argumentsAnnotation = "antler.arguments"

// rawHelpAnnotation carries a spec's RawHelp to antlerGlobalFlags, for the
// reason argumentsAnnotation exists: the template sees a command, not a Spec.
const rawHelpAnnotation = "antler.rawhelp"

// installHelp puts the templates on the root; every child inherits them,
// because cobra walks to the parent when a command has none of its own.
//
// pretty is the only reason the templates are built rather than constant: the
// headings are bold on a terminal and plain everywhere else, and baking the
// styling into the template string keeps it out of a package-level variable a
// parallel test could race on.
func installHelp(root *cobra.Command, pretty bool) {
	heading := func(s string) string { return s }
	if pretty {
		bold := lipgloss.NewStyle().Bold(true)
		heading = func(s string) string { return bold.Render(s) }
	}
	root.SetHelpTemplate(helpTemplate)
	root.SetUsageTemplate(usageTemplate(heading))
}

// helpTemplate is cobra's own: the description, then the usage block. The one
// change is antlerWrap -- cobra prints the description raw, which left
// `antler auth list --help` opening on an 84-column line while everything under
// it wrapped at 80.
const helpTemplate = `{{with (or .Long .Short)}}{{antlerWrap . | trimTrailingWhitespaces}}

{{end}}{{if or .Runnable .HasSubCommands}}{{.UsageString}}{{end}}`

// antlerWrap folds a block of prose to the terminal's width, one paragraph at a
// time: wrapWords collapses the whitespace it is given, so wrapping the whole
// string at once would run a blank line's worth of structure together.
func antlerWrap(text string) string {
	var out []string
	for _, para := range strings.Split(text, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrapWords(para, termWidth())...)
	}
	return strings.Join(out, "\n")
}

func usageTemplate(heading func(string) string) string {
	// The root's commands are listed by group (rootGroups), each block
	// printed only when its group is the command's own -- which is the root
	// alone. The titles are known here, so they are styled here like every
	// other heading rather than by a template function a parallel test could
	// race on.
	var groups strings.Builder
	for _, g := range rootGroups {
		groups.WriteString(`{{with antlerGroup . "` + g.id + `"}}

` + heading(g.title+":") + `
{{.}}{{end}}`)
	}
	return heading("Usage:") + `{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

` + heading("Aliases:") + `
  {{.NameAndAliases}}{{end}}{{with antlerArguments .}}

` + heading("Arguments:") + `
{{.}}{{end}}{{with antlerCommands .}}

` + heading("Available Commands:") + `
{{.}}{{end}}` + groups.String() + `{{if .HasAvailableLocalFlags}}

` + heading("Flags:") + `
{{antlerFlags .LocalFlags | trimTrailingWhitespaces}}{{end}}{{with antlerGlobalFlags .}}

` + heading("Global Flags:") + `
{{. | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

Use "{{.CommandPath}} [command] --help" for more information about a command.{{end}}
`
}

// antlerFlags is pflag's own flag block, wrapped, with each line right-trimmed:
// pflag pads a flag whose help is empty out to the usage column and leaves the
// padding there, which would commit trailing whitespace to a golden.
//
// A flag with an empty help and a default also sits one column right of the
// rest, because pflag joins its three pieces with Sprintln and the "(default
// N)" it appends carries its own leading space. That is pflag's arithmetic and
// is left alone: the flags it happens to -- -n/--limit on seven listings,
// --order-by, and three of `issue create`'s -- are the ones carrying no help
// text at all, and documenting them is the fix, not a second layout pass here.
func antlerFlags(fs *pflag.FlagSet) string {
	lines := strings.Split(fs.FlagUsagesWrapped(termWidth()), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n")
}

// antlerGlobalFlags is the Global Flags block: the inherited flags, less the
// two a Local command leaves out (localFlags) -- offering --json-raw on a
// command with no server was F4. Empty when nothing is left, so the heading
// goes too. A command with a RawHelp has it added to --json-raw's line, on a
// copy: the flag itself is the root's, shared by every command.
func antlerGlobalFlags(c *cobra.Command) string {
	local := c.Annotations[localAnnotation] != ""
	rawHelp := c.Annotations[rawHelpAnnotation]
	fs := pflag.NewFlagSet(c.Name(), pflag.ContinueOnError)
	kept := false
	c.InheritedFlags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		for _, lf := range localFlags {
			if local && f.Name == lf.name {
				return
			}
		}
		if rawHelp != "" && f.Name == "json-raw" {
			shown := *f
			shown.Usage += ". " + rawHelp
			f = &shown
		}
		fs.AddFlag(f)
		kept = true
	})
	if !kept {
		return ""
	}
	return antlerFlags(fs)
}

// commandRow is a command's name as the listing prints it: `name (alias)`.
func commandRow(c *cobra.Command) string {
	name := c.Name()
	if len(c.Aliases) > 0 {
		name += " (" + strings.Join(c.Aliases, ", ") + ")"
	}
	return name
}

// antlerCommands is the subcommand listing. A retired flat name never appears in
// it: those are hidden commands of their own rather than aliases, which is what
// keeps one name per command in help while `antler pr-approve` still resolves.
// A command with groups -- the root -- lists by them instead (antlerGroup).
func antlerCommands(parent *cobra.Command) string {
	if len(parent.Groups()) > 0 {
		return ""
	}
	var rows [][2]string
	for _, c := range parent.Commands() {
		if !c.IsAvailableCommand() {
			continue
		}
		rows = append(rows, [2]string{commandRow(c), c.Short})
	}
	// cobra's own minimum, kept so a short listing does not look cramped.
	return twoColumns(rows, 11)
}

// antlerGroup is one rootGroups block of parent's listing, in the table's
// order rather than the registry's. Every block is laid out at the width of
// the widest name in any of them, so the descriptions line up down the whole
// listing rather than jumping at each heading.
func antlerGroup(parent *cobra.Command, id string) string {
	if !parent.ContainsGroup(id) {
		return ""
	}
	width := 11
	byName := map[string]*cobra.Command{}
	for _, c := range parent.Commands() {
		if !c.IsAvailableCommand() {
			continue
		}
		byName[c.Name()] = c
		if n := len(commandRow(c)); n > width {
			width = n
		}
	}
	var rows [][2]string
	for _, g := range rootGroups {
		if g.id != id {
			continue
		}
		for _, name := range g.commands {
			if c, ok := byName[name]; ok && c.GroupID == id {
				rows = append(rows, [2]string{commandRow(c), c.Short})
			}
		}
	}
	return twoColumns(rows, width)
}

// antlerArguments renders the positionals a command documents. A positional with
// no help of its own is left out -- the usage line already names it, and a row
// saying only "id" is noise.
func antlerArguments(c *cobra.Command) string {
	raw := c.Annotations[argumentsAnnotation]
	if raw == "" {
		return ""
	}
	var rows [][2]string
	for _, l := range strings.Split(raw, "\n") {
		parts := strings.SplitN(l, "\t", 2)
		if len(parts) < 2 {
			continue
		}
		rows = append(rows, [2]string{parts[0], parts[1]})
	}
	return twoColumns(rows, 0)
}

// twoColumns lays a block out the way pflag's flag block is laid out: two
// spaces, the name padded to the widest, three spaces, the text wrapped and
// aligned under itself.
func twoColumns(rows [][2]string, minWidth int) string {
	if len(rows) == 0 {
		return ""
	}
	width := minWidth
	for _, r := range rows {
		if n := len(r[0]); n > width {
			width = n
		}
	}
	indent := 2 + width + 3
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			b.WriteString("\n")
		}
		lines := wrapWords(r[1], termWidth()-indent)
		fmt.Fprintf(&b, "  %-*s   %s", width, r[0], lines[0])
		for _, l := range lines[1:] {
			fmt.Fprintf(&b, "\n%s%s", strings.Repeat(" ", indent), l)
		}
	}
	return b.String()
}

// wrapWords is a greedy split on spaces. It always returns at least one line,
// so a caller can print lines[0] without checking, and it never breaks a word:
// a single word wider than the column overflows rather than being cut, because
// a truncated flag name is worse than a long line.
func wrapWords(text string, width int) []string {
	words := strings.Fields(text)
	if len(words) == 0 || width < 1 {
		return []string{strings.TrimSpace(text)}
	}
	lines := []string{words[0]}
	for _, w := range words[1:] {
		last := len(lines) - 1
		if len(lines[last])+1+len(w) <= width {
			lines[last] += " " + w
			continue
		}
		lines = append(lines, w)
	}
	return lines
}

// usageError is a parse failure: usage, one line naming the command and the
// problem, and exit 2. Cobra's own answer is "Error: ..." and exit 1, which
// SKILL.md and every agent reading an exit code would have to be retaught.
type usageError struct {
	cmd *cobra.Command
	msg string
}

func (e *usageError) Error() string { return e.msg }

func (e *usageError) writeTo(w io.Writer) {
	fmt.Fprint(w, e.cmd.UsageString())
	fmt.Fprintf(w, "%s: error: %s\n", e.cmd.CommandPath(), e.msg)
}
