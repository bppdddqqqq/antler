package guard

import (
	"sort"
	"strings"
)

// Scopes, as the write set names them.
const (
	ScopeShared = "shared"
	ScopeConfig = "config"
	ScopeLocal  = "local"
)

// documentVersion is the write-commands contract this reads (`antler
// __write-commands`' "version").
const documentVersion = 1

// Command is one writing command as the write set describes it: its path, the
// flat names that still resolve to it, the same verb under every other name
// its group answers to, and how far it writes. AliasPaths nil means the
// describer did not say (a build older than the field), which is not the same
// as saying there are none: see WriteSet.AliasPathsKnown.
type Command struct {
	Path       []string
	Aliases    []string
	AliasPaths [][]string
	Scope      string
}

// WriteSet is which invocations write, and how far.
//
// Two lookups, because a command has two spellings that both resolve: the
// grouped path (`antler pr merge 940`) and the retired flat name (`antler
// pr-merge 940`). Missing the second is missing half the surface. The grouped
// lookup also holds every alias of the group (`antler lg watch` for `antler
// log watch`, were `lg` an alias of `log`).
type WriteSet struct {
	// paths is each command's own path, not its aliases: the queue serves one
	// tool per command, not per spelling.
	paths   [][]string
	grouped map[[2]string]string
	flat    map[string]string
	// mutating is the flags that turn a read into a write (`--seen`,
	// `--init`, `--force`); mutatingKnown false when the describer did not
	// say. Not knowing is not "there are none": Approve grants nothing then.
	mutating      map[string]bool
	mutatingKnown bool
	// aliasPathsKnown is false when any command carried no AliasPaths. Inspect
	// still gates what it can see; Approve grants nothing, because a write
	// spelled through an unseen group alias would read to it as a read.
	aliasPathsKnown bool
}

// NewWriteSet is the write set of these commands. mutatingFlags nil means the
// describer did not say which flags mutate.
func NewWriteSet(commands []Command, mutatingFlags []string) *WriteSet {
	w := &WriteSet{
		grouped:         map[[2]string]string{},
		flat:            map[string]string{},
		aliasPathsKnown: true,
	}
	for _, c := range commands {
		w.paths = append(w.paths, append([]string(nil), c.Path...))
		switch len(c.Path) {
		case 2:
			w.grouped[[2]string{c.Path[0], c.Path[1]}] = c.Scope
		case 1:
			w.flat[c.Path[0]] = c.Scope
		}
		for _, a := range c.Aliases {
			w.flat[a] = c.Scope
		}
		if c.AliasPaths == nil {
			w.aliasPathsKnown = false
			continue
		}
		for _, ap := range c.AliasPaths {
			w.grouped[[2]string{ap[0], ap[1]}] = c.Scope
		}
	}
	if mutatingFlags != nil {
		w.mutatingKnown = true
		w.mutating = map[string]bool{}
		for _, f := range mutatingFlags {
			w.mutating[f] = true
		}
	}
	return w
}

// FromDocument is the write set a `__write-commands` document describes, as
// encoding/json decodes it into an interface value, or nil when it is not a
// shape this knows -- which every caller must treat as "gate everything".
//
// The binary's own guard never reads one: its write set is compiled in. This
// is how a write set from another binary, and every document the guard's
// tests describe a write set with, is read. It is stricter than the Python
// reader it replaces where that reader was loose (a two-character string read
// as a path, a string of aliases read one character at a time): those come
// back nil, which asks more, never less.
func FromDocument(doc any) *WriteSet {
	m, ok := doc.(map[string]any)
	if !ok {
		return nil
	}
	if v, ok := m["version"].(float64); !ok || v != documentVersion {
		return nil
	}
	var commands []Command
	if raw, present := m["commands"]; present {
		entries, ok := raw.([]any)
		if !ok {
			return nil
		}
		for _, raw := range entries {
			c, ok := commandFrom(raw)
			if !ok {
				return nil
			}
			commands = append(commands, c)
		}
	}
	var mutating []string
	if list, ok := stringList(m["mutatingFlags"]); ok {
		mutating = list
		if mutating == nil {
			mutating = []string{}
		}
	}
	return NewWriteSet(commands, mutating)
}

func commandFrom(raw any) (Command, bool) {
	entry, ok := raw.(map[string]any)
	if !ok {
		return Command{}, false
	}
	path, ok := stringList(entry["path"])
	if !ok || (len(path) != 1 && len(path) != 2) {
		return Command{}, false
	}
	scope, ok := entry["scope"].(string)
	if !ok {
		return Command{}, false
	}
	var aliases []string
	if a := entry["aliases"]; a != nil {
		if aliases, ok = stringList(a); !ok {
			return Command{}, false
		}
	}
	c := Command{Path: path, Aliases: aliases, Scope: scope}
	if ap := entry["aliasPaths"]; ap != nil {
		list, ok := ap.([]any)
		if !ok {
			return Command{}, false
		}
		c.AliasPaths = [][]string{}
		for _, p := range list {
			pair, ok := stringList(p)
			if !ok || len(pair) != 2 {
				return Command{}, false
			}
			c.AliasPaths = append(c.AliasPaths, pair)
		}
	}
	return c, true
}

// stringList is v as a list of strings, and whether it was one.
func stringList(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, x := range list {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// AliasPathsKnown is whether every command said which group aliases reach it.
func (w *WriteSet) AliasPathsKnown() bool { return w.aliasPathsKnown }

// MutatingFlags is the flags that turn a read into a write, sorted, and whether
// the describer said at all.
func (w *WriteSet) MutatingFlags() ([]string, bool) {
	if !w.mutatingKnown {
		return nil, false
	}
	out := make([]string, 0, len(w.mutating))
	for f := range w.mutating {
		out = append(out, f)
	}
	sort.Strings(out)
	return out, true
}

// ScopeFor is the scope this argument list invokes, with the name that
// decided it, and whether any did.
//
// The noun is a word that is not a flag; the verb is any later word
// registered under it, because the id sits between them, and `antler pr merge
// 940` / `antler issue transition KEY Done` is the shape this guard exists for.
//
// Every non-flag word is tried as a candidate noun, not only the first:
// `--for` and `--max-chars` are root flags valid before the subcommand, and a
// flag's VALUE passes the same "does not start with -" filter its name was
// dropped by, so `antler --for acme pr merge 940` leaves `acme` where the noun
// was expected. The cost is that a flag value equal to a write verb (`antler
// issue EX-1 --field comment`) reads as a candidate pair and asks -- noise in
// the safe direction; the alternative is a second copy of antler's parser.
func (w *WriteSet) ScopeFor(args []string) (scope, name string, found bool) {
	words := nonFlags(args)
	for _, word := range words {
		if s, ok := w.flat[word]; ok {
			return s, word, true
		}
	}
	for i, noun := range words {
		for _, verb := range words[i+1:] {
			if s, ok := w.grouped[[2]string{noun, verb}]; ok {
				return s, noun + " " + verb, true
			}
		}
	}
	return "", "", false
}

// promptedNoun is whether a write worth a question is filed under this word,
// by its own path or a group alias: `pr` (`pr merge`), `issue`, `fields`, `auth`.
func (w *WriteSet) promptedNoun(word string) bool {
	for key, scope := range w.grouped {
		if key[0] == word && promptScopes[scope] {
			return true
		}
	}
	return false
}

// QueueToolPrefix is how Claude Code names a tool the write-queue mod
// registers: `mcp__antler__<name>`.
const QueueToolPrefix = "mcp__antler__"

// queueOwnTools are the queue's tools that are not antler commands:
// request_writes queues a batch the person decides, and queue_remove takes
// back a write the agent queued by mistake -- one still waiting, so it sends
// nothing and withdraws nothing a person approved.
var queueOwnTools = []string{"request_writes", "queue_remove"}

// QueueToolNames is every tool name the queue registers, derived from the
// write set by the rule Go's writeToolName follows: the path joined with `_`,
// `-` as `_`. `auth` commands and hidden `__` ones are left out because the
// queue does not register them; a name for one is not the queue's, so it is
// left to the harness.
func QueueToolNames(w *WriteSet) map[string]bool {
	names := map[string]bool{}
	for _, n := range queueOwnTools {
		names[QueueToolPrefix+n] = true
	}
	for _, p := range w.paths {
		if len(p) == 0 || p[0] == "auth" || strings.HasPrefix(p[0], "__") {
			continue
		}
		names[QueueToolPrefix+strings.ReplaceAll(strings.Join(p, "_"), "-", "_")] = true
	}
	return names
}

func nonFlags(args []string) []string {
	out := []string{}
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}
