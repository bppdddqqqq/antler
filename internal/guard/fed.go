package guard

import (
	"regexp"
	"strings"

	"github.com/bppdddqqqq/antler/internal/guard/shell"
)

// fed is text a line hands a shell to run as its script (P6-C): a here-string
// (`bash <<<'...'`), what a pipe carries into a shell that reads its script
// from stdin (`echo '...' | sh`, `| bash -s`), or the output of a process
// substitution that `source`, `.` or a shell is given as its script
// (`source <(echo '...')`) or as its stdin (`sh < <(...)`, `> >(sh)`). The
// word scan reads each as one quoted word, never as the command line the
// shell makes of it, so `bash <<<'antler pr merge 1 --yes'` merged unasked --
// under both guards.
type fed struct {
	// text is what the shell is handed, when the line spells it out.
	text string
	// literal is whether it does: an echo or printf of plain words, or a
	// here-string with no expansion in it. Anything else -- an expansion, a
	// command or file whose output it is -- the guard cannot read.
	literal bool
	// from is what the cheap test reads for text that cannot be read: the
	// whole line, since a variable set anywhere on it, or a group, can supply
	// the text (I-3). Unread text is asked about when this names antler.
	from string
	// ran marks the output of a command substitution the shell runs as a
	// command line -- eval's argument, a shell's -c string, the command word
	// itself -- whose text names antler as a program; from is that text.
	ran bool
}

const reasonFedUnread = "`antler` here is named in text a shell runs (a here-string, a pipe into a shell, a sourced substitution) " +
	"that an expansion, a command or a file supplies, which cannot be read to check it. " +
	"Approve it only if you meant to run it."

const reasonSubstitutionRun = "`antler` here is named in a command substitution whose output the shell runs as a command line " +
	"(`eval \"$(...)\"`, `sh -c \"$(...)\"`, `$(...)` as the command), which cannot be read to check it. " +
	"Approve it only if you meant to run it."

// fedTexts is every text the segments of one line hand a shell to run as its
// script. Literal text is read as a command line by the caller, as a quoted
// heredoc fed to a shell is; any other is asked about when the line names
// antler -- never allowed, never silent.
func fedTexts(segments []shell.Segment) []fed {
	segments = pipeAmp(segments)
	var words []string
	for _, s := range segments {
		words = append(words, s.Words...)
	}
	line := strings.Join(words, " ")
	var out []fed
	for k, s := range segments {
		out = append(out, hereStrings(s.Words, line)...)
		if s.Joint == "|" && k > 0 && receiverReadsStdin(s.Words, 0) {
			if f, ok := piped(segments, k, line); ok {
				out = append(out, f)
			}
		}
		if f, ok := substituted(segments, k, line); ok {
			out = append(out, f)
		}
		if outputIntoAShell(s.Words) {
			out = append(out, fed{from: line})
		}
		if text, ok := substitutionRun(s.Words); ok {
			out = append(out, fed{from: text, ran: true})
		}
	}
	return out
}

// pipeAmp is segments with each `|&` read as the pipe it is (bash's `2>&1 |`):
// Segments splits it into a pipe to an empty invocation and an `&` after it.
func pipeAmp(segments []shell.Segment) []shell.Segment {
	var out []shell.Segment
	for k := 0; k < len(segments); k++ {
		s := segments[k]
		if s.Joint == "|" && len(s.Words) == 0 && k+1 < len(segments) && segments[k+1].Joint == "&" {
			out = append(out, shell.Segment{Joint: "|", Words: segments[k+1].Words})
			k++
			continue
		}
		out = append(out, s)
	}
	return out
}

// hereStrings is the text of each here-string in one invocation's words that a
// shell reading its script from stdin is handed. Split leaves `<<<` glued to
// what follows it, or to what precedes it (`bash<<<'...'`), a file descriptor
// included (`bash 0<<<'...'`), which is the here-string's, not a word of the
// command it feeds.
func hereStrings(words []string, line string) []fed {
	var out []fed
	for i, w := range words {
		at := strings.Index(w, "<<<")
		if at < 0 {
			continue
		}
		before := append([]string{}, words[:i]...)
		if at > 0 && strings.Trim(w[:at], "0123456789") != "" {
			before = append(before, w[:at])
		}
		text, after := w[at+3:], words[i+1:]
		if text == "" && len(after) > 0 {
			text, after = after[0], after[1:]
		}
		// A here-string undergoes expansion and quote removal, never word
		// splitting or a glob: only an expansion makes it other than it reads.
		literal := !strings.ContainsAny(text, "$`") && !strings.HasPrefix(text, "~")
		receiver := before
		if literal {
			receiver = append(receiver, after...)
		}
		if !receiverReadsStdin(receiver, 0) {
			continue
		}
		if literal {
			out = append(out, fed{text: text + "\n", literal: true})
			continue
		}
		out = append(out, fed{from: line})
	}
	return out
}

// piped is what the pipe into segments[k] carries: the pipeline before it.
// Literal only when that is one echo or printf of plain words; otherwise it
// cannot be read, and the whole line is what may produce it -- a group (`{
// echo ...; } | sh`) feeds the pipe from segments a separator split off, and a
// variable set earlier on the line reaches it. None when the producer is
// `antler completion <shell>`, antler's own script (M-6).
func piped(segments []shell.Segment, k int, line string) (fed, bool) {
	j := k - 1
	for j > 0 && segments[j].Joint == "|" {
		j--
	}
	if j == k-1 {
		if text, ok := produced(segments[j].Words); ok {
			return fed{text: text, literal: true}, true
		}
		if antlersOwnScript(strings.Join(segments[j].Words, " ")) {
			return fed{}, false
		}
	}
	return fed{from: line}, true
}

// substituted is the output of a process substitution that segments[k] runs
// as a script: the operand of `source` or `.`, a shell's script operand, or a
// shell's stdin redirected from one (`sh < <(...)`). Literal only when it
// closes within its first word's segment, holds no other parenthesis, and is
// one echo or printf of plain words; none when it is `antler completion
// <shell>`, antler's own script, which the documented setup line sources
// (M-6); otherwise it cannot be read, and the whole line is what may produce
// it.
func substituted(segments []shell.Segment, k int, line string) (fed, bool) {
	words, ok := scriptSubstitution(segments[k].Words)
	if !ok {
		return fed{}, false
	}
	var body []string
	for _, w := range words {
		if strings.HasSuffix(w, ")") && !strings.ContainsAny(w[:len(w)-1], "()") {
			body = nonEmpty(append(body, w[:len(w)-1]))
			if text, ok := produced(body); ok {
				return fed{text: text, literal: true}, true
			}
			if antlersOwnScript(strings.Join(body, " ")) {
				return fed{}, false
			}
			return fed{from: line}, true
		}
		if strings.ContainsAny(w, "()") {
			break
		}
		body = append(body, w)
	}
	return fed{from: line}, true
}

// stdinRedirect is a redirection of stdin whose source is the next word.
var stdinRedirect = regexp.MustCompile(`^0?<$`)

// scriptSubstitution is the words from the process substitution an invocation
// runs as its script, its opening `<(` taken off: the operand of `source` or
// `.`, a shell's script operand, or what a shell reading its script from
// stdin has stdin redirected from (`sh < <(...)`, `bash 0< <(...)`).
func scriptSubstitution(raws []string) ([]string, bool) {
	tokens, at := cleanWordsAt(raws)
	c := commandWord(tokens)
	if c < 0 {
		return nil, false
	}
	operand := -1
	switch tokens[c] {
	case "source", ".":
		if c+1 < len(tokens) {
			operand = c + 1
		}
	default:
		_, operand = shellInput(tokens, c)
	}
	if operand >= 0 {
		switch w := at[operand]; {
		case strings.HasPrefix(raws[w], "<("):
			return append([]string{raws[w][2:]}, raws[w+1:]...), true
		case w > at[c]+1 && raws[w-1] == "<(":
			// `<( echo ...)`: the opener is a word of its own, which cleans to
			// nothing and so is no token.
			return raws[w:], true
		}
	}
	for i := at[c] + 1; i+1 < len(raws); i++ {
		if !stdinRedirect.MatchString(raws[i]) {
			continue
		}
		if !receiverReadsStdin(raws[:i], 0) {
			return nil, false
		}
		switch {
		case strings.HasPrefix(raws[i+1], "<("):
			return append([]string{raws[i+1][2:]}, raws[i+2:]...), true
		case raws[i+1] == "<(":
			return raws[i+2:], true
		}
		return nil, false
	}
	return nil, false
}

// outputIntoAShell is whether a word of this invocation opens an output
// process substitution whose command reads its stdin as a script (`>(sh)`):
// what is written there -- by a redirection (`echo ... > >(sh)`), or by a
// program given it as a file (`tee >(bash)`) -- that shell runs.
func outputIntoAShell(raws []string) bool {
	for i, r := range raws {
		if !strings.HasPrefix(r, ">(") {
			continue
		}
		var body []string
		for _, w := range append([]string{r[2:]}, raws[i+1:]...) {
			if strings.HasSuffix(w, ")") {
				body = append(body, strings.TrimRight(w, ")"))
				break
			}
			body = append(body, w)
		}
		if receiverReadsStdin(nonEmpty(body), 0) {
			return true
		}
	}
	return false
}

// substitutionRun is the text of a command substitution whose output the
// shell runs as a command line, when that text names antler as a program
// (I-3): eval's argument (`eval "$(...)"`), a shell's -c string (`sh -c
// "$(...)"`), or the command word itself (`$(...) args`). The substitution is
// read already (`$(antler ...)` is asked about for the antler in it); what it
// prints is not on the line, so it is asked about when its text names antler
// as a program -- a word that runs antler, not a file or a word that only
// contains the name. `antler completion <shell>` is antler's own script, and
// is not asked about (M-6).
func substitutionRun(raws []string) (string, bool) {
	tokens, at := cleanWordsAt(raws)
	c := commandWord(tokens)
	if c < 0 {
		return "", false
	}
	var bodies []string
	switch {
	case strings.HasPrefix(raws[at[c]], "$(") || strings.HasPrefix(raws[at[c]], "`"):
		// Only the substitution the command word opens with: what follows it
		// is that command's arguments, read by the word scan.
		if b := substitutionBodies(strings.Join(raws[at[c]:], " ")); len(b) > 0 {
			bodies = b[:1]
		}
	case tokens[c] == evalBuiltin:
		bodies = substitutionBodies(strings.Join(raws[at[c]+1:], " "))
	case isShell(tokens[c]):
		for j := c + 1; j < len(tokens)-1; j++ {
			if isShellDashC(tokens[j]) {
				k := j + 1
				if tokens[k] == "--" && k+1 < len(tokens) {
					k++
				}
				bodies = substitutionBodies(strings.Join(raws[at[k]:], " "))
				break
			}
		}
	}
	for _, b := range bodies {
		if namesProgramWord(b) && !antlersOwnScript(b) {
			return b, true
		}
	}
	return "", false
}

// substitutionBodies is the body of each outermost `$(...)` and backtick
// substitution in s. Parentheses are counted and quotes are not, as
// shell.DoubleQuotedSubstitutions counts them: a miscount reads more, never
// less.
func substitutionBodies(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "$("):
			depth, j := 1, i+2
			for ; j < len(s) && depth > 0; j++ {
				switch s[j] {
				case '(':
					depth++
				case ')':
					depth--
				}
			}
			if depth == 0 {
				out = append(out, s[i+2:j-1])
			} else {
				out = append(out, s[i+2:])
			}
			i = j - 1
		case s[i] == '`':
			end := strings.IndexByte(s[i+1:], '`')
			if end < 0 {
				out = append(out, s[i+1:])
				return out
			}
			out = append(out, s[i+1:i+1+end])
			i += end + 1
		}
	}
	return out
}

// namesProgramWord is whether text holds a word that runs antler, read as
// isProgramWord reads one once quotes, `$` and the shell's punctuation are
// taken away: `echo 'antler pr merge 1'` does, `cat antler-steps.sh` does
// not.
func namesProgramWord(text string) bool {
	if !MentionsAProgram(text) {
		return false
	}
	for _, w := range strings.FieldsFunc(unquoteForMention(text), func(r rune) bool {
		return shell.IsSpace(r) || strings.ContainsRune(";|&()<>{}`", r)
	}) {
		if isProgramWord(w) {
			return true
		}
	}
	return false
}

// plainWord is a word with nothing in it a shell would expand, glob,
// quote or redirect.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// antlersOwnScript is whether text is `antler completion` with at most its
// shell after it, and nothing else: the documented setup line (`source <(antler
// completion zsh)`, `eval "$(antler completion bash)"`) runs the completion
// script antler writes itself, which no text from a server or a file reaches,
// so feeding it to a shell is asked about no more than running antler
// completion is (M-6). Anything more -- another command, a pipe, a
// redirection, an expansion -- is not this, and is read as before.
//
// The producer is the bare word `antler` and nothing else: not a path
// (`./antler`, `/tmp/x/antler`), another case or `antler.exe`, though
// isProgramWord reads each of those as antler. That reading is right for
// asking about a write -- the wide side is the safe one there -- and wrong
// here, where it lets a script run unasked: a path is whatever binary sits
// there, and nothing says what it prints. The documented line names the
// word, which is the antler PATH finds.
func antlersOwnScript(text string) bool {
	segments, ok := shell.Segments(text)
	if !ok || len(segments) != 1 {
		return false
	}
	words := nonEmpty(segments[0].Words)
	if len(words) < 2 || len(words) > 3 {
		return false
	}
	for _, w := range words {
		if !plainWord.MatchString(w) {
			return false
		}
	}
	return words[0] == CurrentProgram && words[1] == "completion"
}

// cleanWordsAt is cleanWords with, beside each token, the index of the word it
// was cleaned from.
func cleanWordsAt(words []string) (tokens []string, at []int) {
	for i, raw := range words {
		if t := cleanToken(raw); t != "" {
			tokens = append(tokens, t)
			at = append(at, i)
		}
	}
	return tokens, at
}

func nonEmpty(words []string) []string {
	var out []string
	for _, w := range words {
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

// commandWord is the index of the word an invocation runs: the first, or the
// first behind assignments and a wrapper that runs the word after it (`sudo`,
// `env`, `busybox`, `nice`, ...) with its options, their values and a
// duration; -1 for none. xargs and parallel are not wrappers here: what they
// run takes its words from their input, never its script.
func commandWord(tokens []string) int {
	previous, havePrevious := "", false
	for i, t := range tokens {
		switch {
		case assignment.MatchString(t), strings.HasPrefix(t, "-"), pyFullMatch(duration, t):
		case isWrapper(t) && !inputFeeders[programName(t)]:
		case mayTakeAValue(previous, havePrevious) && !isShell(t):
			// A wrapper's option's value (`sudo -u bob`), unless it is the
			// shell itself (`env -i bash`).
		default:
			return i
		}
		previous, havePrevious = t, true
	}
	return -1
}

// receiverReadsStdin is whether the invocation of these raw words runs its
// stdin as a script: readsStdin of its command, or a command word that is an
// expansion (`| $SHELL`, `| "$SHELL"`, `| $(which bash)`), which may name a
// shell that does (I-3).
func receiverReadsStdin(raws []string, depth int) bool {
	tokens, at := cleanWordsAt(raws)
	c := commandWord(tokens)
	if c < 0 {
		return false
	}
	if strings.ContainsAny(raws[at[c]], "$`") {
		return true
	}
	return readsStdin(tokens, c, depth)
}

// readsStdin is whether the invocation running tokens[c] runs its stdin as a
// script: a shell reading its script from there (shellInput), a shell whose -c
// string runs one that inherits that stdin (`sh -c 'cat | sh'`, `bash -c
// 'bash -s'`), or a shell, `source` or `.` given stdin by its device name as
// the script.
func readsStdin(tokens []string, c, depth int) bool {
	if c < 0 {
		return false
	}
	operand := -1
	switch tokens[c] {
	case "source", ".":
		if c+1 < len(tokens) {
			operand = c + 1
		}
	default:
		stdin, op := shellInput(tokens, c)
		if stdin {
			return true
		}
		if inner, ok := dashCString(tokens, c); ok && innerReadsStdin(inner, depth) {
			return true
		}
		operand = op
	}
	return operand >= 0 && stdinNames[tokens[operand]]
}

// dashCString is the -c string of the shell at tokens[c], as the word scan
// finds it.
func dashCString(tokens []string, c int) (string, bool) {
	if !isShell(tokens[c]) {
		return "", false
	}
	for j := c + 1; j < len(tokens)-1; j++ {
		if isShellDashC(tokens[j]) {
			return shellCommandString(tokens, j), true
		}
	}
	return "", false
}

// innerReadsStdin is whether a -c string runs a command that reads its stdin,
// the one the string's shell inherits, as a script. Anything in it may read
// that stdin, so every invocation in it counts; one past the nesting cap, or
// that cannot be split, is read as doing so -- it asks only when the line
// names antler.
func innerReadsStdin(command string, depth int) bool {
	if depth >= maxInterpreterDepth {
		return true
	}
	segments, ok := shell.Segments(command)
	if !ok {
		return true
	}
	for _, s := range segments {
		if receiverReadsStdin(s.Words, depth+1) {
			return true
		}
	}
	return false
}

// stdinNames are stdin's names as a file a script can be read from.
var stdinNames = map[string]bool{"/dev/stdin": true, "/dev/fd/0": true, "/proc/self/fd/0": true}

var (
	// shellDashS is a short-option cluster holding -s: read the script from
	// stdin, whatever follows.
	shellDashS = regexp.MustCompile(`^-[a-zA-Z]*s[a-zA-Z]*$`)
	// shortOptions is a cluster of single-letter options, set or unset.
	shortOptions = regexp.MustCompile(`^[-+][a-zA-Z]+$`)
	// redirection opens a word that redirects rather than names an operand;
	// redirectionAlone is one whose target is the next word.
	redirection      = regexp.MustCompile(`^[0-9]*(<|>|&>)`)
	redirectionAlone = regexp.MustCompile(`^[0-9]*(<|<<|>|>>|&>|&>>|>\||>&|<&)$`)
)

// shellInput is where the shell at tokens[c] reads its script: from stdin
// (`sh`, `bash -s -- args`), or from the operand at the index returned (`bash
// x.sh`, `bash <(...)`). Neither for a word that is no shell, nor for `-c`,
// whose string the word scan reads already. Options are read only up to the
// script, as the shell reads them: after it they are the script's.
func shellInput(tokens []string, c int) (stdin bool, operand int) {
	if c < 0 || !isShell(tokens[c]) {
		return false, -1
	}
	dashC, dashS, value := false, false, false
	operand = -1
scan:
	for j := c + 1; j < len(tokens); j++ {
		a := tokens[j]
		switch {
		case value:
			value = false
		case redirectionAlone.MatchString(a):
			value = true
		case redirection.MatchString(a):
		case a == "--":
			if j+1 < len(tokens) {
				operand = j + 1
			}
			break scan
		case a == "-":
			break scan
		case a == "--command":
			dashC = true
		case a == "--rcfile" || a == "--init-file":
			value = true
		case strings.HasPrefix(a, "--"):
		case shortOptions.MatchString(a):
			dashC = dashC || isShellDashC(a)
			dashS = dashS || shellDashS.MatchString(a)
			// -o and -O name an option in the word after them.
			value = strings.HasSuffix(a, "o") || strings.HasSuffix(a, "O")
		default:
			operand = j
			break scan
		}
	}
	switch {
	case dashC:
		return false, -1
	case dashS:
		return true, -1
	case operand >= 0:
		return false, operand
	}
	return true, -1
}

// produced is the text an echo or printf of these words prints, and whether
// the line spells it out: plain words only, nothing the shell would expand,
// glob, group or redirect first.
func produced(words []string) (string, bool) {
	if len(words) == 0 {
		return "", false
	}
	for _, w := range words {
		if strings.ContainsAny(w, "$`*?[]{}()<>~") || strings.HasPrefix(w, "#") {
			return "", false
		}
	}
	switch basename(words[0]) {
	case "echo":
		return echoText(words[1:])
	case "printf":
		return printfText(words[1:])
	}
	return "", false
}

var echoOptions = regexp.MustCompile(`^-[neE]+$`)

// echoText is what echo prints. Escapes are left unread: which ones echo
// interprets differs between the shells an agent's line runs in (zsh's does,
// bash's does not), so a backslash or -e is text the guard cannot vouch for.
func echoText(args []string) (string, bool) {
	newline := true
	for len(args) > 0 && echoOptions.MatchString(args[0]) {
		if strings.ContainsRune(args[0], 'e') {
			return "", false
		}
		if strings.ContainsRune(args[0], 'n') {
			newline = false
		}
		args = args[1:]
	}
	for _, a := range args {
		if strings.Contains(a, `\`) {
			return "", false
		}
	}
	text := strings.Join(args, " ")
	if newline {
		text += "\n"
	}
	return text, true
}

// printfText is what printf prints for a format of plain text, `%s`, `%%`
// and the escapes `\n`, `\t` and `\\`, reused while arguments remain as
// printf reuses it. Anything else in the format, or an option, is not read.
func printfText(args []string) (string, bool) {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", false
	}
	format, rest := args[0], args[1:]
	var b strings.Builder
	for {
		used := 0
		for i := 0; i < len(format); i++ {
			c := format[i]
			if c != '\\' && c != '%' {
				b.WriteByte(c)
				continue
			}
			if i+1 >= len(format) {
				return "", false
			}
			i++
			switch string([]byte{c, format[i]}) {
			case `\n`:
				b.WriteByte('\n')
			case `\t`:
				b.WriteByte('\t')
			case `\\`:
				b.WriteByte('\\')
			case "%%":
				b.WriteByte('%')
			case "%s":
				if len(rest) > 0 {
					b.WriteString(rest[0])
					rest = rest[1:]
				}
				used++
			default:
				return "", false
			}
		}
		if used == 0 || len(rest) == 0 {
			return b.String(), true
		}
	}
}
