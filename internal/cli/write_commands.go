package cli

import (
	"encoding/json"
	"io"
	"sort"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// writeScope is how far a command's write reaches.
//
// It exists because write-ness had three representations and none of them was
// data: a `"WRITE: "` prefix on a help string, a file-naming convention
// (write_*.go), and a prose list in AGENTS.md. A harness that wants to gate
// writes could only scrape --help, which degrades silently and in the unsafe
// direction the moment a help string is reworded.
//
// The three values are not a nicety. `log watch` writes and `pr merge`
// writes, and a guard that prompts for both gets switched off within a day;
// `fields import` writes locally too, but installing a field mapping changes
// how every later --field resolves on this machine, which is consequential in a
// way `log watch` is not.
type writeScope string

const (
	// scopeRead is the zero value, so a registration that says nothing reads.
	scopeRead writeScope = ""
	// scopeShared mutates Jira, Bitbucket, GitLab, GitHub or Jenkins -- state
	// other people see.
	scopeShared writeScope = "shared"
	// scopeLocal writes only to this machine's disk, and everything it writes
	// is either re-fetchable or bookkeeping.
	scopeLocal writeScope = "local"
	// scopeConfig writes locally and changes how later calls behave.
	scopeConfig writeScope = "config"
)

// writeCommandsName is hidden for the same reason __complete is: it is an
// answer to a program, not a command anyone types, so it has no place in the
// listing tests/fixtures/help/_root.txt grades.
const writeCommandsName = "__write-commands"

// writeCommandsVersion is the contract number a consumer checks before trusting
// the shape. A consumer that does not recognise it should fail closed.
const writeCommandsVersion = 1

// writeCommandEntry is one writing command.
//
// Path is noun-then-verb ("pr", "merge") because that is how the command is
// spelled now; Aliases carries every other spelling that still RESOLVES -- the
// retired flat name each grouped command kept, plus `move`, the one genuine
// cobra alias in the tree. A consumer that only knew the grouped form would be
// blind to `antler issue-transition EXAMPLE-415 Done`, which is precisely the gap
// this data exists to close.
//
// AliasPaths is the grouped half of that: the same verb under every other name
// its GROUP resolves by -- `lg watch` for `log watch`, were `lg` a cobra alias
// on `log`. No group carries an alias today (`log`'s old name, `notif`, was
// dropped), so the list is empty, but a consumer reads it: Aliases cannot
// carry it, because a consumer reads an alias as a word that names this
// command wherever it appears, and `lg` alone would be the read `antler log`.
// Without it a guard sees `antler lg watch` as a group it has never heard of,
// which is to say a read, and an alias on a group of shared writes would make
// every write in it pass as one. A separate field rather
// than a second entry per spelling, because the entry count is the number of
// writing commands and other readers count it.
type writeCommandEntry struct {
	Path       []string   `json:"path"`
	Aliases    []string   `json:"aliases"`
	AliasPaths [][]string `json:"aliasPaths"`
	Scope      string     `json:"scope"`
}

type writeCommandsDoc struct {
	Version  int                 `json:"version"`
	Commands []writeCommandEntry `json:"commands"`
	// MutatingFlags is every Flag.Mutates spelling in the tree -- `--seen`,
	// `--init`, `--force` -- the flags that turn a command absent from
	// Commands into a write. A guard that auto-approves reads needs them,
	// because `antler config --init --force` is absent from the write set and
	// overwrites the user's config. It is one list rather than one per
	// command on purpose: a consumer that withholds approval wherever any of
	// them appears errs towards asking, and needs no second copy of which
	// command owns which flag. Added without a version bump because it is
	// additive -- a consumer that predates it ignores it, and one that needs
	// it reads its absence as "cannot tell a read from a write".
	MutatingFlags []string `json:"mutatingFlags"`
}

// collectWriteCommands walks the same registry the tree is built from, so the
// emitted set cannot describe a command that does not exist, or miss one that
// does.
//
// Reads are left out entirely: this is the write set, and a consumer reads
// absence as "does not write". Emitting every command would make the answer
// four times the size for a distinction the scope field already carries.
func collectWriteCommands(c *config.Config) writeCommandsDoc {
	regs := registry(c)
	return writeCommandsOf(regs, groupAliasesOf(regs))
}

// writeCommandsOf is collectWriteCommands over a registry already walked, so
// classify builds the registry once for the write set and its own lookup.
func writeCommandsOf(regs []registration, groupAliases map[string][]string) writeCommandsDoc {
	doc := writeCommandsDoc{Version: writeCommandsVersion, MutatingFlags: []string{}}
	mutating := map[string]bool{}
	for _, r := range regs {
		for _, f := range r.spec.Flags {
			if !f.Mutates {
				continue
			}
			for _, name := range []string{f.Long, f.Short} {
				if name != "" && !mutating[name] {
					mutating[name] = true
					doc.MutatingFlags = append(doc.MutatingFlags, name)
				}
			}
		}
		if r.writes == scopeRead {
			continue
		}
		doc.Commands = append(doc.Commands, entryFor(r, groupAliases))
	}
	// __snapshot is no registration (it answers a program, like this command),
	// but it writes the copies a queued write is sent with: an agent that runs
	// it can replace one, so a guard reading this set must ask for it. Config,
	// not local: it changes what a later call does, and a guard prompts for
	// config but lets a local write through.
	doc.Commands = append(doc.Commands, writeCommandEntry{
		Path: []string{snapshotName}, Aliases: []string{}, AliasPaths: [][]string{}, Scope: string(scopeConfig),
	})
	sort.Strings(doc.MutatingFlags)
	return doc
}

// entryFor is one registration as the write set spells it. classify reads it
// for every registration, reads included, so the spellings a path resolves by
// are defined in one place.
func entryFor(r registration, groupAliases map[string][]string) writeCommandEntry {
	path := []string{r.spec.Name}
	if r.group != "" {
		path = []string{r.group, r.spec.Name}
	}
	// Never nil: a consumer iterating aliases should not have to
	// distinguish "no aliases" from "field absent".
	aliases := []string{}
	aliases = append(aliases, r.retired...)
	aliases = append(aliases, r.aliases...)
	aliasPaths := [][]string{}
	if r.group != "" {
		for _, g := range groupAliases[r.group] {
			aliasPaths = append(aliasPaths, []string{g, r.spec.Name})
		}
	}
	return writeCommandEntry{
		Path:       path,
		Aliases:    aliases,
		AliasPaths: aliasPaths,
		Scope:      string(r.writes),
	}
}

// groupAliasesOf is each group's other names: a group is a top-level
// registration, so they are that registration's aliases.
func groupAliasesOf(regs []registration) map[string][]string {
	out := map[string][]string{}
	for _, r := range regs {
		if r.group == "" {
			out[r.spec.Name] = r.aliases
		}
	}
	return out
}

func writeCommandsCommand(c *config.Config, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:           writeCommandsName,
		Hidden:        true,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(*cobra.Command, []string) error {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(collectWriteCommands(c))
		},
	}
}
