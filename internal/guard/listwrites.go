package guard

import (
	"regexp"
	"strings"

	"github.com/bppdddqqqq/antler/internal/guard/shell"
)

// Writes is every antler write a command line holds, as `--list-writes`
// prints it. Unreadable is true wherever the guard could not read the line,
// which its consumer treats as "holds a write".
type Writes struct {
	Unreadable bool
	Writes     []Write
}

// Write is one antler invocation that writes: its argv as the guard read it,
// the command's path, and how far it writes.
type Write struct {
	Argv  []string
	Path  []string
	Scope string
}

// commandWrappers put the next word in command position: programs that run
// it, and the shell keywords that start a command. Matched as isWrapper reads
// a word: by its last path element, without case.
var commandWrappers = map[string]bool{
	"sudo": true, "env": true, "xargs": true, "nohup": true, "time": true, "command": true, "exec": true, "busybox": true,
	"builtin": true, "nice": true, "timeout": true, "stdbuf": true, "watch": true, "setsid": true,
	"then": true, "do": true, "else": true, "if": true, "while": true, "until": true, "elif": true,
	"!": true, "{": true, "(": true,
}

var duration = regexp.MustCompile(`^\p{Nd}+(\.\p{Nd}+)?[smhd]?$`)

// opensCommand: a raw word that opens a substitution or a group, so what
// follows is a command.
func opensCommand(raw string) bool {
	for _, p := range []string{"$(", "<(", ">(", "(", "`", "{"} {
		if strings.HasPrefix(raw, p) {
			return true
		}
	}
	return false
}

// programInCommandPosition is whether the antler word at i is the command its
// segment runs: first, or behind assignments, flags, a known wrapper, a
// duration or a shell keyword.
func programInCommandPosition(raws, tokens []string, i int) bool {
	if opensCommand(raws[i]) {
		return true
	}
	for _, t := range tokens[:i] {
		if assignment.MatchString(t) || strings.HasPrefix(t, "-") || isWrapper(t) || pyFullMatch(duration, t) {
			continue
		}
		return false
	}
	return true
}

// ListWrites is every antler write a command line holds, for a caller that
// needs to know WHICH writes rather than one reason to ask (the write-queue
// mod refuses a compound line holding a write, and must not grow a second
// shell parser to find out). It reads the line with Inspect's segmenting,
// heredoc stripping and `-c`/`eval` recursion, and asks classify what scope
// each antler invocation writes at.
//
// One deliberate difference from Inspect: Inspect scans EVERY word for
// antler, so `echo antler pr merge 1` asks -- safe-direction noise for a
// question, but here a false "write" refuses a harmless line, so an antler word
// counts only in command position. A wrapper not listed (`sudo -u bob antler
// ...`) is therefore missed here, and still asked about by Inspect: when the
// walk lists nothing, Inspect has the last word, and a line it would ask about
// is unreadable. That swaps the hook's question for the mod's refusal one for
// one, and covers every wrapper rather than a listed set.
//
// classify nil, or answering nil or with a parse error for an antler
// invocation, makes the line unreadable; a nil write set makes any line that
// names antler unreadable, as Inspect does.
func ListWrites(command string, classify Classify, ws *WriteSet) Writes {
	return listWrites(command, classify, ws, 0)
}

func listWrites(command string, classify Classify, ws *WriteSet, depth int) Writes {
	result := Writes{Writes: []Write{}}
	if !MentionsAProgram(command) {
		return result
	}
	original := command
	fedToAShell := shellScripts(command)
	command = shell.StripQuotedHeredocBodies(command)
	segments, ok := shell.Segments(command)
	if !ok {
		result.Unreadable = true
		return result
	}
	absorb := func(sub Writes) {
		result.Unreadable = result.Unreadable || sub.Unreadable
		result.Writes = append(result.Writes, sub.Writes...)
	}
	for _, s := range segments {
		var tokens, raws []string
		for _, raw := range s.Words {
			if cleaned := cleanToken(raw); cleaned != "" {
				tokens = append(tokens, cleaned)
				raws = append(raws, raw)
			}
		}
		for i, token := range tokens {
			base := basename(token)
			var nested []string
			if isShell(token) {
				for j := i + 1; j < len(tokens)-1; j++ {
					if isShellDashC(tokens[j]) {
						nested = append(nested, shellCommandString(tokens, j))
						break
					}
				}
			} else if base == evalBuiltin {
				for j := i + 1; j < len(tokens); j++ {
					if hasSpace(tokens[j]) {
						nested = append(nested, tokens[j])
						break
					}
				}
			}
			for _, text := range nested {
				if depth >= maxInterpreterDepth {
					// Inspect stops recursing here too; a program named in what
					// it cannot reach is unread, not clean.
					if MentionsAProgram(text) {
						result.Unreadable = true
					}
				} else {
					absorb(listWrites(text, classify, ws, depth+1))
				}
			}
			if !isProgramWord(token) || !programInCommandPosition(raws, tokens, i) {
				continue
			}
			if fedByInput(tokens[:i]) {
				// Its arguments come partly from xargs's input: no answer about
				// the visible ones says what it writes.
				result.Unreadable = true
				continue
			}
			args := tokens[i+1:]
			var answer *Classification
			if classify != nil {
				answer = classify(args)
			}
			if answer == nil || (answer.ParseError != nil && *answer.ParseError != "") {
				result.Unreadable = true
				continue
			}
			if answer.EffectiveScope == nil || *answer.EffectiveScope == "" {
				// What the parser read as no write may be one once the shell
				// splits the expansion standing in its command's place (M9).
				if ws != nil && commandFromExpansion(raws[i+1:], ws) {
					result.Unreadable = true
				}
				continue
			}
			path := answer.Path
			if path == nil {
				path = []string{}
			}
			result.Writes = append(result.Writes, Write{
				Argv:  append([]string{token}, args...),
				Path:  path,
				Scope: *answer.EffectiveScope,
			})
		}
	}
	// Text fed to a shell as its script (P6-C), as Inspect reads it: a line of
	// its own when literal, unreadable when not and the line names antler; a
	// substitution run as a command line, naming antler, unreadable (I-3).
	for _, f := range fedTexts(segments) {
		switch {
		case f.ran:
			result.Unreadable = true
		case !f.literal:
			result.Unreadable = result.Unreadable || MentionsAProgram(f.from)
		case depth >= maxInterpreterDepth:
			result.Unreadable = result.Unreadable || MentionsAProgram(f.text)
		default:
			absorb(listWrites(f.text, classify, ws, depth+1))
		}
	}
	// A double-quoted substitution (`echo "$(antler ...)"`) runs; its body is
	// read as a line of its own. A single-quoted one is text, and skipped. So
	// is one opening inside a word, and a quoted heredoc a shell runs (I3), as
	// Inspect reads them.
	bodies := append(shell.DoubleQuotedSubstitutions(command), shell.MidWordSubstitutions(command)...)
	for _, body := range append(bodies, fedToAShell...) {
		if depth >= maxInterpreterDepth {
			if MentionsAProgram(body) {
				result.Unreadable = true
			}
		} else {
			absorb(listWrites(body, classify, ws, depth+1))
		}
	}
	// The original line, not the heredoc-stripped one: Inspect strips the
	// bodies itself, and given the stripped text it reads what follows a
	// body's terminator as more body.
	if depth == 0 && len(result.Writes) == 0 && !result.Unreadable &&
		Inspect(original, ws, true, classify) != "" {
		result.Unreadable = true
	}
	return result
}
