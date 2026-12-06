package guard

import (
	"regexp"
	"strings"

	"github.com/bppdddqqqq/antler/internal/guard/shell"
)

// CurrentProgram is the program the guard reads, and the one name Approve
// will vouch for.
const CurrentProgram = "antler"

// promptScopes are the scopes worth a question. `local` is absent on purpose:
// those commands write antler's own state on this machine -- seen marks,
// watches, pings -- and asking about them is the noise that gets a guard
// switched off. `config` is present because `fields import` changes how every
// later --field resolves, and `auth` what the machine authenticates with.
var promptScopes = map[string]bool{ScopeShared: true, ScopeConfig: true}

// shells are interpreters whose `-c` argument is a second command line:
// `sh -c 'antler pr 940 merge'` writes exactly as much as typing it, and the
// write sits inside one word Split hands back whole. Each also reads a script
// from its stdin. csh and tcsh ship with macOS; ash, mksh and yash are as
// much a shell to a pipe (I-3).
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true,
	"csh": true, "tcsh": true, "ash": true, "mksh": true, "yash": true,
}

// programName is a command word as the system finds the program it runs: its
// last path element, `/` or a Windows `\`, `.exe` dropped, in lower case --
// macOS's and Windows' filesystems are case-insensitive, so `BASH` runs bash,
// and `/usr/bin/env` is env (I-3, as isProgramWord reads antler's own name).
func programName(token string) string {
	return strings.TrimSuffix(asciiLower(token[strings.LastIndexAny(token, `/\`)+1:]), ".exe")
}

// isShell is whether a command word runs one of shells.
func isShell(token string) bool { return shells[programName(token)] }

// isWrapper is whether a command word runs one of commandWrappers.
func isWrapper(token string) bool { return commandWrappers[programName(token)] }

// evalBuiltin is the same idea in one word instead of a flag: its argument is
// whichever later word is itself more than one word, the shape a quoted
// `eval "..."` argument is left in. A bare `eval antler pr 940 merge` has no
// such word and is read by the ordinary scan instead.
const evalBuiltin = "eval"

// maxInterpreterDepth caps `sh -c 'sh -c "..."'`. Nothing legitimate nests
// this deep; it is insurance against a pathological input, not a limit.
const maxInterpreterDepth = 3

// knownSwitches are flags that cannot be swallowing the word after them as a
// value. Anything else spelled `-x` or `--name` with no `=` might be, and a
// `--dry-run` right after it is then read as that value -- a prompt for
// `--draft --dry-run`, rather than a second copy of antler's parser.
var knownSwitches = map[string]bool{"--yes": true, "--dry-run": true, "--help": true, "-h": true, "--json": true, "--json-raw": true}

// trueSpellings are strconv.ParseBool's spellings of true, which pflag
// accepts after `=`.
var trueSpellings = map[string]bool{"1": true, "t": true, "T": true, "true": true, "TRUE": true, "True": true}

var (
	helpFlags   = map[string]bool{"--help": true, "-h": true}
	dryRunFlags = map[string]bool{"--dry-run": true}
)

const yesFlag = "--yes"

var (
	// shellMayRewrite: a word carrying one of these may become words the guard
	// never read -- an expansion, a substitution, a glob or brace list, a
	// redirection.
	shellMayRewrite = regexp.MustCompile("[$`*?\\[{<>]")
	// shellMayHide: a segment carrying one of these may keep a later word from
	// reaching antler at all -- a comment, a substitution's own arguments, a
	// redirection's target.
	shellMayHide = regexp.MustCompile("^#|\\$\\(|`|[<>]")
	// assignment: `NAME=value` before a command changes its environment, not
	// its stdin.
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// Classification is what antler's own parser makes of an argv (`antler
// __classify`), as much of it as the guard reads. A field the answer did not
// carry is nil, which the guard reads as "cannot tell".
type Classification struct {
	Path           []string
	EffectiveScope *string
	ParseError     *string
	UnknownFlag    *bool
}

// Classify answers for one argv, or nil when it cannot.
type Classify func(args []string) *Classification

// MentionsAProgram is the cheap test every line passes before anything else:
// does it name antler at all, once the quoting the shell removes is removed?
// It must not be weaker than the reading behind it -- a fast path weaker than
// what it stands in front of is a hole -- so quotes, backslashes, and a line
// continuation's newline go first: the shell runs an\tler, and antler with an
// empty pair of quotes inside it, as antler.
//
// It is also the guard's whole cost outside antler work (#199): a line it
// rejects never builds a write set or classifies anything.
func MentionsAProgram(command string) bool {
	// Case is folded (H5): macOS's and Windows' filesystems are
	// case-insensitive, so `ANTLER` on PATH runs antler.
	return strings.Contains(asciiLower(unquoteForMention(command)), CurrentProgram)
}

// unquoteForMention is the command with a line continuation, every backslash,
// every quote and every `$` taken out: bash runs an\tler, antler with an
// empty pair of quotes inside it, and an$'tler' (ANSI-C quoting, which keeps
// the `$` in Split's reading) as antler. Taking characters out can only join a name, never break one.
func unquoteForMention(command string) string {
	var b strings.Builder
	for i := 0; i < len(command); i++ {
		c := command[i]
		if c == '\\' && i+1 < len(command) && command[i+1] == '\n' {
			i++
			continue
		}
		if c == '\\' || c == '\'' || c == '"' || c == '$' {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// asciiLower folds A-Z only: no other character folds to a letter of a
// program's name, and a wider folding would match more than a filesystem does.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

const (
	reasonUnreadableCommand  = "The command could not be read; asking to be safe."
	reasonCannotParse        = "Could not parse this command to check it for `antler` writes."
	reasonNestedSubstitution = "Could not read this command's nested substitutions to check them for `antler` writes."
	reasonCannotReadWriteSet = "Could not read `antler`'s write-command list, so this cannot be checked. Approve it only if you meant to run it."
	reasonApproved           = "antler read: writes nothing, so it runs without asking."
	reasonArgumentsFromInput = "`antler` here takes its arguments from xargs's input, which cannot be read to check it. " +
		"Approve it only if you meant to run it."
	reasonCommandFromExpansion = "`antler` here takes its command from an expansion (`$...`, `$(...)` or a backtick), " +
		"which cannot be read to check it. Approve it only if you meant to run it."
)

func writeReason(name, scope string) string {
	if scope == ScopeConfig {
		if strings.Fields(name)[0] == "auth" {
			return "`antler " + name + "` changes the credentials this machine authenticates with " +
				"(auth migrate --prune deletes the OS-store copies). Approve this specific action?"
		}
		if name == "__snapshot" {
			return "`antler __snapshot` makes or replaces the copies a queued antler write will send. " +
				"Only the write queue runs it. Approve this specific action?"
		}
		return "`antler " + name + "` changes how every later field name resolves on this machine. " +
			"Approve this specific action?"
	}
	return "`antler " + name + "` writes to shared state (Jira/Bitbucket/GitLab). Approve this specific action?"
}

// Inspect is the reason to ask before this command line runs, or "" to stay
// silent: it answers "does this line invoke an antler write that a human must
// see".
//
// terminal is a fact about the harness: whether the commands it runs get a
// terminal on stdin. Without one antler refuses a shared write that lacks
// `--yes`, so only the `--yes` spelling needs a human. A harness that does not
// know says true: assume a terminal, ask about every write.
//
// classify, when not nil, is the binary's own parser: a literal segment it
// calls the read form of a write command (`issue transition K` with no
// target) is not asked about.
//
// A nil write set asks about every line that names antler.
func Inspect(command string, ws *WriteSet, terminal bool, classify Classify) string {
	return inspect(command, ws, 0, terminal, classify)
}

func inspect(command string, ws *WriteSet, depth int, terminal bool, classify Classify) string {
	if !MentionsAProgram(command) {
		return ""
	}
	fedToAShell := shellScripts(command)
	command = shell.StripQuotedHeredocBodies(command)
	// As Approve does, and for its reason: these move stderr and take no word
	// from antler, and left in, `2>&1` splits at its `&`.
	command = shell.DropHarmlessRedirections(command)
	segments, ok := shell.Segments(command)
	if !ok {
		return reasonCannotParse
	}
	for _, s := range segments {
		if reason := inspectSegment(s.Words, ws, depth, terminal, classify); reason != "" {
			return reason
		}
	}
	// Text the line feeds a shell to run as its script (P6-C): read as a line
	// of its own when the line spells it out, as if it had a terminal, as a
	// heredoc a shell reads is; asked about when it cannot be read and the
	// line names antler. A substitution whose output the shell runs as a
	// command line, its text naming antler, is asked about (I-3).
	for _, f := range fedTexts(segments) {
		switch {
		case f.ran:
			return reasonSubstitutionRun
		case !f.literal:
			if MentionsAProgram(f.from) {
				return reasonFedUnread
			}
		case depth >= maxInterpreterDepth:
			if MentionsAProgram(f.text) {
				return reasonNestedSubstitution
			}
		default:
			if reason := inspect(f.text, ws, depth+1, true, classify); reason != "" {
				return reason
			}
		}
	}
	// Each body the shell runs that the word scan cannot see whole: a
	// double-quoted substitution, one that opens inside a word, and a quoted
	// heredoc a shell reads as its script. The last is read as if it had a
	// terminal: whatever stands in front of that shell may give it one.
	bodies := append(shell.DoubleQuotedSubstitutions(command), shell.MidWordSubstitutions(command)...)
	for k, body := range append(bodies, fedToAShell...) {
		if depth >= maxInterpreterDepth {
			if MentionsAProgram(body) {
				return reasonNestedSubstitution
			}
			continue
		}
		if reason := inspect(body, ws, depth+1, terminal || k >= len(bodies), classify); reason != "" {
			return reason
		}
	}
	return ""
}

// shellScripts is the body of every quoted heredoc whose line runs a shell
// (I3): `bash <<'EOF'`, `cat <<'EOF' | sh`. Quoting the delimiter makes a body
// text to the command it feeds, so a commit message or a doc written through
// `cat` is prose and is never read; fed to a shell, the same text is a script.
// The whole line counts, a pipe included, so a shell anywhere on it reads the
// body: a shell that does not read it costs a question, never a write. A line
// that cannot be split is read as running one.
func shellScripts(command string) []string {
	var out []string
	for _, h := range shell.QuotedHeredocs(command) {
		if runsAShell(h.Line) {
			out = append(out, h.Body)
		}
	}
	return out
}

func runsAShell(line string) bool {
	segments, ok := shell.Segments(line)
	if !ok {
		return true
	}
	for _, s := range segments {
		for _, w := range s.Words {
			// `bash<<'EOF'` is one word to Split.
			if k := strings.IndexAny(w, "<>"); k >= 0 {
				w = w[:k]
			}
			if isShell(cleanToken(w)) {
				return true
			}
		}
	}
	return false
}

// shellCommandString is the word a shell's `-c` at j runs: the next one, or
// the one after a `--` that ends the shell's options (I3). "" when there is
// none.
func shellCommandString(tokens []string, j int) string {
	k := j + 1
	if k < len(tokens) && tokens[k] == "--" {
		k++
	}
	if k >= len(tokens) {
		return ""
	}
	return tokens[k]
}

// inspectSegment scans every word of one invocation, not only the first: a
// wrapper (`sudo`, `env`, `xargs`, `nohup`) or leading punctuation (`(`, `{`,
// `$(`, a backtick) displaces `antler` from position zero, and scanning the
// whole segment closes all of them at once, known or not.
func inspectSegment(segment []string, ws *WriteSet, depth int, terminal bool, classify Classify) string {
	tokens, raws := cleanWords(segment)
	rewrites, hides := false, false
	for _, t := range segment {
		rewrites = rewrites || shellMayRewrite.MatchString(t)
		hides = hides || shellMayHide.MatchString(t)
	}
	for i, token := range tokens {
		base := basename(token)
		// Only the segment's own command inherits the harness's stdin; anything
		// in front of it may be a program that supplies a terminal.
		ownTerminal := terminal || !allAssignments(tokens[:i])
		if isShell(token) && depth < maxInterpreterDepth {
			// A write handed to another interpreter as a string: read it as a
			// line of its own, one level deeper.
			for j := i + 1; j < len(tokens)-1; j++ {
				if isShellDashC(tokens[j]) {
					if reason := inspect(shellCommandString(tokens, j), ws, depth+1, ownTerminal, classify); reason != "" {
						return reason
					}
					break
				}
			}
		}
		if base == evalBuiltin && depth < maxInterpreterDepth {
			for j := i + 1; j < len(tokens); j++ {
				if hasSpace(tokens[j]) {
					if reason := inspect(tokens[j], ws, depth+1, ownTerminal, classify); reason != "" {
						return reason
					}
					break
				}
			}
		}
		if !isProgramWord(token) {
			continue
		}
		if ws == nil {
			return reasonCannotReadWriteSet
		}
		if reason := programReason(tokens[i+1:], ws, ownTerminal, rewrites, hides, classify); reason != "" {
			return reason
		}
		if fedByInput(tokens[:i]) {
			// What the visible words would leave alone, xargs's input can
			// change: it is appended -- `--yes`, or `--dry-run=false` after a
			// visible `--dry-run` -- so nothing the guard can see settles what
			// runs (H5).
			return reasonArgumentsFromInput
		}
		// The words as split, not cleaned: cleaning takes the `$(` off `$(cat`.
		if commandFromExpansion(raws[i+1:], ws) {
			return reasonCommandFromExpansion
		}
	}
	return ""
}

// commandFromExpansion is whether an expansion -- a word carrying `$` or a
// backtick -- stands where antler reads its command (M9): before any word
// that could name one, or straight after a noun a prompted write is filed
// under (`antler issue $KEY`). The shell splits an unquoted one into whatever
// words it holds, so `antler $ARGS` may be `pr merge 1 --yes`: the hazard
// `xargs antler` is (H5), and asked about for the same reason. Once the words
// before it name a command that files no write under them (`antler pr diff
// $ID`), it is that command's argument, and left alone. A flag's possible
// value does not take the command's place, as ScopeFor reads one; a `--`
// ends the command, as it ends cobra's.
func commandFromExpansion(args []string, ws *WriteSet) bool {
	var command []string
	previous, havePrevious := "", false
	for _, a := range args {
		if a == "--" {
			return false
		}
		if strings.ContainsAny(a, "$`") {
			return len(command) == 0 || ws.promptedNoun(command[len(command)-1])
		}
		if !strings.HasPrefix(a, "-") && !mayTakeAValue(previous, havePrevious) {
			command = append(command, a)
		}
		previous, havePrevious = a, true
	}
	return false
}

// programReason is the reason to ask about one antler invocation with these
// arguments, or "".
func programReason(args []string, ws *WriteSet, terminal, rewrites, hides bool, classify Classify) string {
	scope, name, found := ws.ScopeFor(args)
	if !found || !promptScopes[scope] {
		return ""
	}
	if !hides && sendsNothing(args) {
		return ""
	}
	if scope == ScopeShared && !terminal && !rewrites && !mentionsYes(args) {
		// antler's own gate refuses this before sending anything.
		return ""
	}
	// Last, because it runs the parser: only a line that would ask pays.
	if !rewrites && !hides && readForm(args, classify) {
		return ""
	}
	return writeReason(name, scope)
}

// isProgramWord is whether a word runs antler: its last path element, `/` or
// a Windows `\`, with every `$` taken out -- bash drops the one in front of
// `$'antler'` and `$"antler"`, which Split keeps -- and a trailing `.exe`
// dropped, compared without case (H5). Only Inspect and
// ListWrites read a word this way; Approve vouches for the bare name alone.
func isProgramWord(token string) bool {
	name := token[strings.LastIndexAny(token, `/\`)+1:]
	name = asciiLower(strings.ReplaceAll(name, "$", ""))
	return strings.TrimSuffix(name, ".exe") == CurrentProgram
}

// inputFeeders are the programs that append words read from their input to
// the command they run.
var inputFeeders = map[string]bool{"xargs": true, "parallel": true}

// fedByInput is whether a word before the program, read as isProgramWord
// reads one, is xargs or parallel: then the program's arguments are partly
// whatever their input holds.
func fedByInput(before []string) bool {
	for _, t := range before {
		name := asciiLower(t[strings.LastIndexAny(t, `/\`)+1:])
		if inputFeeders[strings.TrimSuffix(name, ".exe")] {
			return true
		}
	}
	return false
}

func allAssignments(tokens []string) bool {
	for _, t := range tokens {
		if !assignment.MatchString(t) {
			return false
		}
	}
	return true
}

func hasSpace(s string) bool {
	for _, r := range s {
		if shell.IsSpace(r) {
			return true
		}
	}
	return false
}

// basename is posixpath.basename: everything after the last `/`.
func basename(token string) string {
	return token[strings.LastIndexByte(token, '/')+1:]
}

// isShellDashC matches a bare `-c` and any short-flag cluster holding it
// (`bash -lc`, `sh -ec`): one dash, then letters only, one of them `c`. A long
// option is not one; no shell here has `--command`.
func isShellDashC(token string) bool {
	return pyFullMatch(shellDashC, token)
}

var shellDashC = regexp.MustCompile(`^-[a-zA-Z]*c[a-zA-Z]*$`)

// pyFullMatch is re.match(pattern + "$") as Python reads `$` without
// MULTILINE: the end of the string, or just before a newline that ends it.
// pattern is anchored with ^ and $ already.
func pyFullMatch(re *regexp.Regexp, s string) bool {
	return re.MatchString(s) || (strings.HasSuffix(s, "\n") && re.MatchString(s[:len(s)-1]))
}

// cleanWords strips the shell punctuation Split leaves glued to a word: `(`,
// `{`, `$(`, `<(`, `>(` and a backtick leading it, `)`, `}`, a backtick and `;`
// trailing it, and an assignment whose value opens a substitution
// (`x=$(antler`). An assignment of a plain value is a value, not a command:
// `FOO=antler` stays. Words that clean to nothing are dropped. Beside each
// token, the word it was cleaned from.
func cleanWords(segment []string) (tokens, raws []string) {
	tokens, raws = []string{}, []string{}
	for _, raw := range segment {
		if t := cleanToken(raw); t != "" {
			tokens = append(tokens, t)
			raws = append(raws, raw)
		}
	}
	return tokens, raws
}

func cleanToken(token string) string {
	if loc := assignment.FindStringIndex(token); loc != nil {
		rest := token[loc[1]:]
		if strings.HasPrefix(rest, "$(") || strings.HasPrefix(rest, "`") {
			token = rest
		}
	}
	for {
		switch {
		case strings.HasPrefix(token, "$("), strings.HasPrefix(token, "<("), strings.HasPrefix(token, ">("):
			// `<(` and `>(` open a command as `$(` does (I3).
			token = token[2:]
			continue
		case strings.HasPrefix(token, "(") || strings.HasPrefix(token, "{") || strings.HasPrefix(token, "`"):
			token = token[1:]
			continue
		}
		break
	}
	return trimTrailingPunctuation(token)
}

// trimTrailingPunctuation is re.sub(r"(?:[)}`;])+$", "", token), with Python's
// `$`: the run at the very end, or else the run just before a final newline.
func trimTrailingPunctuation(token string) string {
	isPunct := func(c byte) bool { return c == ')' || c == '}' || c == '`' || c == ';' }
	end := len(token)
	for end > 0 && isPunct(token[end-1]) {
		end--
	}
	if end < len(token) {
		return token[:end]
	}
	if strings.HasSuffix(token, "\n") {
		body := token[:len(token)-1]
		e := len(body)
		for e > 0 && isPunct(body[e-1]) {
			e--
		}
		return body[:e] + "\n"
	}
	return token
}

func mayTakeAValue(flag string, present bool) bool {
	return present && strings.HasPrefix(flag, "-") && !strings.Contains(flag, "=") && !knownSwitches[flag]
}

// switchIsOn is whether pflag would leave one of these boolean switches on.
//
// Asymmetric on purpose: a spelling that turns it OFF always counts, even where
// it might be another flag's value, and one that turns it on counts only where
// it cannot be. Both directions of doubt end in a question. The last of a
// repeated flag wins, and a switch after `--` is a positional.
func switchIsOn(args []string, names map[string]bool) bool {
	on := false
	previous, havePrevious := "", false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name, value, eq := strings.Cut(arg, "=")
		if names[name] {
			if eq && !trueSpellings[value] {
				on = false
			} else if !mayTakeAValue(previous, havePrevious) {
				on = true
			}
		}
		previous, havePrevious = arg, true
	}
	return on
}

// sendsNothing is whether these antler arguments print help or a dry run.
// `help` counts only straight after the program: `antler --for help pr merge
// 940` is a root flag's value, and that merge is live.
func sendsNothing(args []string) bool {
	if len(args) > 0 && args[0] == "help" {
		return true
	}
	return switchIsOn(args, helpFlags) || switchIsOn(args, dryRunFlags)
}

func printsHelp(args []string) bool {
	if len(args) > 0 && args[0] == "help" {
		return true
	}
	return switchIsOn(args, helpFlags)
}

// mentionsYes is any spelling of `--yes` at all, off or after `--`: reading one
// that is not there costs a question, missing one that is costs a write.
func mentionsYes(args []string) bool {
	for _, a := range args {
		if a == yesFlag || strings.HasPrefix(a, yesFlag+"=") {
			return true
		}
	}
	return false
}

// readForm is whether the binary's own parser calls these literal arguments
// the read form of a write command (`issue transition K` with no target,
// `issue link --types`): the write set names the command, but only antler can
// count its positionals. Anything short of a clean answer that resolved a
// command is false, and the caller asks.
func readForm(args []string, classify Classify) bool {
	if classify == nil {
		return false
	}
	a := classify(args)
	if a == nil {
		return false
	}
	return a.ParseError != nil && *a.ParseError == "" &&
		a.UnknownFlag != nil && !*a.UnknownFlag &&
		a.EffectiveScope != nil && *a.EffectiveScope == "" &&
		len(a.Path) > 0
}

// neverApproved are not writes, and still never approved: each waits on a
// stdin nothing will answer and hangs the agent that ran it, and `antler tui`
// can write. Their `--help` is still approved.
var neverApproved = map[string]bool{"tui": true, "mcp": true}

// neverApprovedPaths are reads never approved either, by their noun and verb:
// approved outright, each would let an agent do unasked what it was kept off
// the MCP server for. `setup detect` sends anonymous requests to whatever host
// and port it is given and hands the verdict back -- a probe of the person's
// network, steered by text the agent may have read in a ticket (amendment 13
// of the setup design). Matched as ScopeFor matches a write, so a root flag's
// value between the two words does not hide it.
var neverApprovedPaths = [][2]string{{"setup", "detect"}}

func namesPath(words []string, path [2]string) bool {
	for i, w := range words {
		if w != path[0] {
			continue
		}
		for _, v := range words[i+1:] {
			if v == path[1] {
				return true
			}
		}
	}
	return false
}

func mutatingFlagPresent(args []string, mutating map[string]bool) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		name, _, _ := strings.Cut(a, "=")
		if mutating[name] {
			return true
		}
	}
	return false
}

// approvable is whether these antler arguments provably write nothing.
func approvable(args []string, ws *WriteSet, classify Classify) bool {
	if printsHelp(args) {
		return true
	}
	words := nonFlags(args)
	for _, w := range words {
		if neverApproved[w] {
			return false
		}
	}
	for _, p := range neverApprovedPaths {
		if namesPath(words, p) {
			return false
		}
	}
	if mutatingFlagPresent(args, ws.mutating) {
		return false
	}
	if switchIsOn(args, dryRunFlags) {
		return true
	}
	// A write command's read form is proved by the binary's own parser; the
	// line is plain, so no expansion can add a target.
	_, _, found := ws.ScopeFor(args)
	return !found || readForm(args, classify)
}

// pipeFilters are the commands a pipeline may hand antler's output to, each
// with the check its arguments must pass. A filter is approved only on the
// reading end of a `|` whose head is antler, and only with arguments that keep
// it reading that pipe: a filter is a read of ANY file it is pointed at, and an
// approval skips the harness's own question about that file -- so `antler
// whoami; head ~/.ssh/id_ed25519` would launder a read nobody asked about.
// Each check is an allowlist of flags, so a flag that names a file, recurses,
// follows or writes is refused by not being listed, and so is an abbreviated
// long option (`--rec`), which GNU getopt_long would accept.
//
// `cd` is apart from these: it reads nothing, and is allowed only as a command
// of its own, never in a pipe.
var pipeFilters = map[string]func([]string) bool{
	"jq":   jqArgsOK,
	"head": headTailArgsOK,
	"tail": headTailArgsOK,
	"grep": grepArgsOK,
	"wc":   wcArgsOK,
}

const changeDirectory = "cd"

// IsCurrentProgram is the IsProgram that accepts only the bare name, which is
// the name the write set was read from.
func IsCurrentProgram(token string) bool { return token == CurrentProgram }

// Approve is the reason to let this command line run without asking, or "" to
// leave it to the harness.
//
// It approves only when every invocation on the line is antler writing
// nothing -- a read, a query, `--help`, `--dry-run` -- a pipe filter reading
// antler's output, or a bare `cd`, and at least one is antler. The proof is
// stricter than Inspect's, because a wrong "ask" costs a keystroke and a wrong
// "allow" runs the WHOLE line unseen, whatever else is chained onto it.
//
// isProgram says which first word is the antler this write set describes. A
// path to antler is never approved after a `cd` on the same line: the shell
// resolves it against another directory, so the binary that runs is not the
// one that was checked.
//
// "" never means "this writes": Inspect answers that. It means this could not
// prove the opposite, and the harness decides.
func Approve(command string, ws *WriteSet, isProgram func(string) bool, classify Classify) string {
	if ws == nil || !ws.mutatingKnown || !ws.aliasPathsKnown {
		return ""
	}
	plain, ok := shell.Plain(command)
	if !ok {
		return ""
	}
	segments, ok := shell.Segments(plain)
	if !ok {
		return ""
	}
	sawProgram, moved, feeding := false, false, false
	for _, s := range segments {
		segment := s.Words
		if len(segment) == 0 {
			continue
		}
		piped := s.Joint == "|" && feeding
		switch first := segment[0]; {
		case isProgram(first):
			if moved && first != CurrentProgram {
				return ""
			}
			if !approvable(segment[1:], ws, classify) {
				return ""
			}
			sawProgram, feeding = true, true
		case pipeFilters[first] != nil:
			if !piped || !pipeFilters[first](segment[1:]) {
				return ""
			}
			feeding = true
		case first == changeDirectory:
			if s.Joint == "|" || len(segment) > 2 {
				return ""
			}
			moved, feeding = true, false
		default:
			return ""
		}
	}
	if !sawProgram {
		return ""
	}
	return reasonApproved
}
