// Package shell reads a command line the way antler's write guard needs it
// read: split into words and into the invocations a separator joins, with the
// prose of a quoted heredoc taken out, the substitutions a double-quoted string
// still runs found, and the two stderr redirections agents append to
// everything set aside.
//
// It is a port, not a shell. The guard was Python until it moved into the
// binary, and its decisions were proved equal to the Python guard's on every
// case that guard's tests held (internal/guard's corpus) -- so each function
// here reproduces what the Python read, quirks included, rather than what
// bash would do. Split is CPython's shlex.split with posix=True: it treats
// only ' and " as quoting, keeps `$(` glued to the next word, and leaves a
// backslash-newline as a literal newline. A reading nearer bash's would change
// which words the guard sees, and every such change is a decision the parity
// proof no longer covers. Where the two disagree, the guard is written to ask
// (see internal/guard's package comment for what it leaves out on purpose).
// One quirk is not kept: Segments joins a line continuation before it splits
// (JoinContinuations), because the Python's reading of one hid a `--yes`
// from it.
//
// Everything works on bytes except where Python's own classes are Unicode
// (\s, \w): every character the readers react to is ASCII, and a UTF-8
// continuation byte is never one, so stepping a byte at a time sees what
// Python's code-point steps saw.
package shell

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Segment is one invocation of a command line and the separator that joined
// it to the one before ("" for the first). A filter is harmless only on the
// reading end of a pipe, so the approval needs the separator, not only the
// words.
type Segment struct {
	Joint string
	Words []string
}

// separators are the tokens that end an invocation. A newline is among them
// but never reaches Split as one: Segments turns it into `;` first.
var separators = map[string]bool{"&&": true, "||": true, "|": true, ";": true, "&": true, "\n": true}

// ErrNoClosingQuotation and ErrNoEscapedCharacter are shlex's two refusals: a
// quote left open, and a backslash with nothing after it. The guard asks
// about a line it cannot split.
var (
	ErrNoClosingQuotation = errors.New("no closing quotation")
	ErrNoEscapedCharacter = errors.New("no escaped character")
)

// IsSpace is Python's \s: Go's unicode.IsSpace and the four information
// separators U+001C..U+001F, which Python counts as whitespace and Go does
// not (TestIsSpaceIsPythonsWhitespace).
func IsSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// IsWord is Python's \w: a letter, a number or the underscore.
func IsWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

// Split is shlex.split(s, posix=True): whitespace_split on, no comment
// characters, ' and " the only quotes, and a backslash an escape outside
// single quotes -- inside double quotes only before `"` or another backslash.
// A pair of quotes with nothing between them is a word, the empty one.
func Split(s string) ([]string, error) {
	const (
		space   = ' '
		word    = 'a'
		escaped = '\\'
	)
	var (
		out          []string
		token        strings.Builder
		state        byte = space
		escapedState byte = space
		quoted       bool
	)
	emit := func() {
		out = append(out, token.String())
		token.Reset()
		quoted = false
	}
	for i := 0; i <= len(s); i++ {
		eof := i == len(s)
		var c byte
		if !eof {
			c = s[i]
		}
		switch state {
		case space:
			switch {
			case eof:
				return out, nil
			case isShlexSpace(c):
				// nothing: whitespace between words
			case c == '\\':
				escapedState, state = word, escaped
			case c == '\'' || c == '"':
				state = c
			default:
				token.WriteByte(c)
				state = word
			}
		case '\'', '"':
			quoted = true
			switch {
			case eof:
				return nil, ErrNoClosingQuotation
			case c == state:
				state = word
			case c == '\\' && state == '"':
				escapedState, state = state, escaped
			default:
				token.WriteByte(c)
			}
		case escaped:
			if eof {
				return nil, ErrNoEscapedCharacter
			}
			// Inside double quotes only the quote and the backslash itself
			// are escaped; before anything else the backslash stays.
			if (escapedState == '"' || escapedState == '\'') && c != '\\' && c != escapedState {
				token.WriteByte('\\')
			}
			token.WriteByte(c)
			state = escapedState
		case word:
			switch {
			case eof:
				if token.Len() > 0 || quoted {
					emit()
				}
				return out, nil
			case isShlexSpace(c):
				state = space
				if token.Len() > 0 || quoted {
					emit()
				}
			case c == '\'' || c == '"':
				state = c
			case c == '\\':
				escapedState, state = word, escaped
			default:
				token.WriteByte(c)
			}
		}
	}
	return out, nil
}

func isShlexSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// Segments is the command line as separate invocations, each with the
// separator in front of it, or false when it cannot be split.
//
// shlex keeps `merge;` as a single word, so every operator is padded with
// spaces first; padding inside a quoted string can only split a word further,
// never join two, so it cannot hide a verb. A newline is in shlex's own
// whitespace, so it would be swallowed as a space and two lines merged into
// one invocation; it becomes `;` -- but only once every line continuation is
// joined, as bash joins it (JoinContinuations), since that newline separates
// nothing.
func Segments(command string) ([]Segment, bool) {
	normalized := strings.ReplaceAll(JoinContinuations(command), "\n", " ; ")
	words, err := Split(padOperators(normalized))
	if err != nil {
		return nil, false
	}
	var segments []Segment
	current, joint := []string{}, ""
	for _, w := range words {
		if separators[w] {
			segments = append(segments, Segment{Joint: joint, Words: current})
			current, joint = []string{}, w
			continue
		}
		current = append(current, w)
	}
	return append(segments, Segment{Joint: joint, Words: current}), true
}

// JoinContinuations is the command with every line continuation taken out: a
// backslash right before a newline, outside single quotes and comments, which
// bash removes before it reads a single word (C2). Left in, Segments turns
// the newline into a separator and `antler pr merge 1 \<newline>--yes` reads
// as a write without `--yes` followed by a command named `--yes` -- the write
// bash runs, unasked about. The Python guard read it that way too; this is a
// deliberate break from it, and the only effect is that a write the shell
// joins is read joined.
//
// The quote tracking is StripQuotedHeredocBodies': a doubled backslash is one
// escaped backslash, so the newline after it is a real one; inside double
// quotes a continuation is removed as it is outside them; inside single
// quotes nothing is special; and a comment runs to its newline, so a
// backslash ending it does not join the next line to it.
func JoinContinuations(command string) string {
	if !strings.Contains(command, "\\\n") {
		return command
	}
	var out strings.Builder
	var quote byte
	atWordStart := true
	n := len(command)
	for i := 0; i < n; {
		c := command[i]
		if quote == '\'' {
			out.WriteByte(c)
			if c == '\'' {
				quote = 0
			}
			i++
			continue
		}
		if c == '\\' && i+1 < n {
			if command[i+1] != '\n' {
				out.WriteString(command[i : i+2])
				atWordStart = false
			}
			i += 2
			continue
		}
		if quote == '"' {
			out.WriteByte(c)
			if c == '"' {
				quote = 0
			}
			i++
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			out.WriteByte(c)
			atWordStart = false
			i++
			continue
		}
		if c == '#' && atWordStart {
			end := strings.IndexByte(command[i:], '\n')
			if end < 0 {
				end = n
			} else {
				end += i
			}
			out.WriteString(command[i:end])
			i = end
			continue
		}
		out.WriteByte(c)
		atWordStart = strings.IndexByte(" \t\n;&|()", c) >= 0
		i++
	}
	return out.String()
}

// padOperators puts a space either side of `&&`, `||`, `;`, `|` and `&`,
// longest first at each position, as re.sub(r"(&&|\|\||[;|&])", r" \1 ")
// does.
func padOperators(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i+1 < len(s) && (s[i:i+2] == "&&" || s[i:i+2] == "||") {
			b.WriteString(" " + s[i:i+2] + " ")
			i++
			continue
		}
		if s[i] == ';' || s[i] == '|' || s[i] == '&' {
			b.WriteString(" " + s[i:i+1] + " ")
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// DropHarmlessRedirections replaces every `2>&1` and `2>/dev/null` that stands
// as a word of its own -- start or whitespace, `;`, `&` or `|` either side --
// with a space. They move stderr and take no word from antler, and agents
// append one to nearly every command; left in, the segmenter splits `2>&1` at
// its `&` and the stray `2>` reads as a redirection that may hide a switch.
func DropHarmlessRedirections(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if n := harmlessAt(s, i); n > 0 {
			b.WriteByte(' ')
			i += n
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// harmlessAt is the length of the harmless redirection standing at i, or 0.
func harmlessAt(s string, i int) int {
	if !boundaryBefore(s, i) {
		return 0
	}
	for _, form := range []string{"2>&1", "2>/dev/null"} {
		if strings.HasPrefix(s[i:], form) && boundaryAt(s, i+len(form)) {
			return len(form)
		}
	}
	return 0
}

// boundaryBefore is the lookbehind (?<![^\s;&|]): the start, or a separator
// or whitespace just before i.
func boundaryBefore(s string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return isRedirectionNeighbour(r)
}

// boundaryAt is the lookahead (?![^\s;&|]): the end, or a separator or
// whitespace at i.
func boundaryAt(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return isRedirectionNeighbour(r)
}

func isRedirectionNeighbour(r rune) bool {
	return IsSpace(r) || r == ';' || r == '&' || r == '|'
}

// Plain is the command with its harmless redirections dropped, or false when
// the shell would do anything to it beyond splitting words and running them:
// an expansion, a substitution, a glob, a redirection, a group, a comment, an
// escape or `~` outside quotes; `$`, a backtick or a backslash inside double
// quotes; a quote left open. Only a plain line can be approved, because only
// there are the words the guard read the words antler gets.
func Plain(command string) (string, bool) {
	stripped := DropHarmlessRedirections(command)
	var quote byte
	for i := 0; i < len(stripped); i++ {
		c := stripped[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if c == '$' || c == '`' || c == '\\' {
				return "", false
			}
		case c == '\'' || c == '"':
			quote = c
		case strings.IndexByte("$`\\<>*?[]{}()#~!", c) >= 0:
			return "", false
		}
	}
	if quote != 0 {
		return "", false
	}
	return stripped, true
}

// DoubleQuotedSubstitutions is the body of every `$(...)` and backtick
// substitution inside double quotes, which the shell runs. Split hands a
// double-quoted string back as one word with its spaces, so `echo "$(antler pr
// merge 1 --yes)"` never shows `antler` as a word of its own; each body is
// read again as a line of its own instead. One in single quotes is text the
// shell never runs, and an unquoted one Split already breaks into words.
func DoubleQuotedSubstitutions(command string) []string {
	out := []string{}
	var quote byte
	for i, n := 0, len(command); i < n; {
		c := command[i]
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			}
			i++
			continue
		}
		if c == '\\' {
			i += 2
			continue
		}
		if quote == 0 {
			if c == '\'' || c == '"' {
				quote = c
			}
			i++
			continue
		}
		if c == '"' {
			quote = 0
			i++
			continue
		}
		if strings.HasPrefix(command[i:], "$(") {
			var body string
			body, i = untilClose(command, i+2)
			out = append(out, body)
			continue
		}
		if c == '`' {
			j := strings.IndexByte(command[i+1:], '`')
			if j < 0 {
				j = n
			} else {
				j += i + 1
			}
			out = append(out, command[i+1:j])
			i = j + 1
			continue
		}
		i++
	}
	return out
}

// untilClose is the text from i to the `)` closing a `$(` opened just before
// it, and the index after that `)`. Parentheses are counted and quotes are
// not: a miscount can only make the body longer, which reads more, never less.
func untilClose(command string, i int) (string, int) {
	depth := 1
	for j := i; j < len(command); j++ {
		switch command[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return command[i:j], j + 1
			}
		}
	}
	return command[i:], len(command)
}

// MidWordSubstitutions is the body of every unquoted `$(...)`, `<(...)`,
// `>(...)` and backtick substitution that opens inside a word, after other
// characters of it (`x$(...)`, `--msg=$(...)`, `${x:-$(...)}`), which the shell
// runs as it runs any other (I3). Split leaves such a word glued to the first
// word of the body, so the guard's word scan never sees the program in it;
// each body is read again as a line of its own instead.
//
// One that opens a word -- after nothing but `(`, `{`, other openers, or an
// assignment's `NAME=` before a `$(` or backtick -- is the word scan's
// already, and is left out so a write is never listed twice; only the
// substitutions inside its body are looked for. Quoted text is skipped (a
// double-quoted substitution is DoubleQuotedSubstitutions'), as are an escaped
// character and a comment. Parentheses are counted as untilClose counts them:
// a miscount reads more, never less.
func MidWordSubstitutions(command string) []string {
	var out []string
	var quote byte
	atWordStart := true
	n := len(command)
	for i := 0; i < n; {
		c := command[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
			i++
			continue
		case c == '\\':
			i += 2
			if quote == 0 {
				atWordStart = false
			}
			continue
		case quote == '"':
			if c == '"' {
				quote = 0
			}
			i++
			continue
		case c == '\'' || c == '"':
			quote = c
			atWordStart = false
			i++
			continue
		case c == '#' && atWordStart:
			end := strings.IndexByte(command[i:], '\n')
			if end < 0 {
				return out
			}
			i += end
			continue
		}
		if atWordStart {
			if loc := assignment.FindStringIndex(command[i:]); loc != nil {
				rest := command[i+loc[1]:]
				if strings.HasPrefix(rest, "$(") || strings.HasPrefix(rest, "`") {
					i += loc[1]
					continue
				}
			}
		}
		if strings.HasPrefix(command[i:], "$(") || strings.HasPrefix(command[i:], "<(") || strings.HasPrefix(command[i:], ">(") {
			if atWordStart {
				// Read through, as cleanToken takes the opener off: what follows
				// starts the word, and a substitution inside it is found as the
				// scan goes on. Inline rather than by recursion, so nesting
				// costs one pass, never one per level.
				i += 2
				continue
			}
			var body string
			body, i = untilClose(command, i+2)
			out = append(out, body)
			atWordStart = false
			continue
		}
		if c == '`' {
			// A backtick's body runs to the next one, so it cannot nest: read
			// once, here or by the caller.
			var body string
			j := strings.IndexByte(command[i+1:], '`')
			if j < 0 {
				body, i = command[i+1:], n
			} else {
				body, i = command[i+1:i+1+j], i+2+j
			}
			if atWordStart {
				out = append(out, MidWordSubstitutions(body)...)
			} else {
				out = append(out, body)
			}
			atWordStart = false
			continue
		}
		switch {
		case strings.IndexByte(" \t\r\n;&|", c) >= 0:
			atWordStart = true
		case c == '(' || c == '{':
			// Taken off a word's start, as cleanToken takes them.
		default:
			atWordStart = false
		}
		i++
	}
	return out
}

// assignment is a word's leading `NAME=`, as the guard's cleanToken reads one.
var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// pendingHeredoc is an opener seen on the current line, waiting for the
// newline its body starts after.
type pendingHeredoc struct {
	delim   string
	literal bool
	dash    bool
}

// StripQuotedHeredocBodies is the command line with the body of every QUOTED
// heredoc removed (#199).
//
// `<<'EOF'`, `<<"EOF"` and `<<\EOF` make the body literal text, so a write
// named in it -- a commit message, a doc written through `cat` -- is prose to
// the command it feeds, and asking about it is the noise that gets a guard
// switched off. An unquoted delimiter still expands `$(...)` and backticks in
// its body, so that body is kept and read. A quoted body fed to a shell is a
// script the shell runs; QuotedHeredocs hands each body back with the line
// that opened it, so the guard can read that one (I3).
//
// The danger is one-directional: reading a real command as body would let it
// through unseen. So an opener counts only where the shell would see one --
// outside quotes (tracked across lines), comments and escapes, never a
// here-string (`<<<`) -- and bodies are consumed in the order their openers
// appeared, unquoted ones included, so a quoted body is never matched to the
// wrong lines. What cannot be paired is left in place, which can only make the
// guard ask more. A body with no terminator runs to the end, as bash reads it.
func StripQuotedHeredocBodies(command string) string {
	stripped, _ := scanHeredocs(command)
	return stripped
}

// Heredoc is one quoted heredoc: the line its opener stands on, up to the
// newline its body starts after (a line continuation joined into it), and its
// body, each line ending in a newline, the terminator left out.
type Heredoc struct {
	Line string
	Body string
}

// QuotedHeredocs is every quoted heredoc's body, with the line that opened it,
// in the order StripQuotedHeredocBodies takes them out.
func QuotedHeredocs(command string) []Heredoc {
	_, bodies := scanHeredocs(command)
	return bodies
}

func scanHeredocs(command string) (string, []Heredoc) {
	var out strings.Builder
	var pending []pendingHeredoc
	var bodies []Heredoc
	var quote byte
	atWordStart := true
	// Where the line the next opener would stand on starts: after the last
	// newline the shell reads as one, never a continuation's.
	lineStart := 0
	n := len(command)
	for i := 0; i < n; {
		c := command[i]
		if quote == '\'' {
			out.WriteByte(c)
			if c == '\'' {
				quote = 0
			}
			i++
			continue
		}
		if quote == '"' {
			out.WriteByte(c)
			if c == '\\' && i+1 < n {
				out.WriteByte(command[i+1])
				i += 2
				continue
			}
			if c == '"' {
				quote = 0
			}
			i++
			continue
		}
		if c == '\\' && i+1 < n {
			out.WriteString(command[i : i+2])
			i += 2
			atWordStart = false
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			out.WriteByte(c)
			i++
			atWordStart = false
			continue
		}
		if c == '#' && atWordStart {
			end := strings.IndexByte(command[i:], '\n')
			if end < 0 {
				end = n
			} else {
				end += i
			}
			out.WriteString(command[i:end])
			i = end
			continue
		}
		if strings.HasPrefix(command[i:], "<<<") {
			// A here-string, consumed whole, or its tail reads as `<<'X'`.
			out.WriteString("<<<")
			i += 3
			atWordStart = false
			continue
		}
		if strings.HasPrefix(command[i:], "<<") {
			if opener, h, ok := heredocOpener(command, i); ok {
				pending = append(pending, h)
				out.WriteString(opener)
				i += len(opener)
				atWordStart = false
				continue
			}
		}
		if c == '\n' && len(pending) > 0 {
			line := JoinContinuations(command[lineStart:i])
			out.WriteByte(c)
			i++
			for _, h := range pending {
				var body strings.Builder
				for i < n {
					end := strings.IndexByte(command[i:], '\n')
					if end < 0 {
						end = n
					} else {
						end += i
					}
					bodyLine := command[i:end]
					i = min(end+1, n)
					compared := bodyLine
					if h.dash {
						compared = strings.TrimLeft(bodyLine, "\t")
					}
					if compared == h.delim {
						if !h.literal {
							out.WriteString(bodyLine + "\n")
						}
						break
					}
					if h.literal {
						body.WriteString(bodyLine + "\n")
					} else {
						out.WriteString(bodyLine + "\n")
					}
				}
				if h.literal {
					bodies = append(bodies, Heredoc{Line: line, Body: body.String()})
				}
			}
			pending = nil
			atWordStart = true
			lineStart = i
			continue
		}
		out.WriteByte(c)
		atWordStart = strings.IndexByte(" \t\n;&|()", c) >= 0
		i++
		if c == '\n' {
			lineStart = i
		}
	}
	return out.String(), bodies
}

// heredocOpener matches <<(-?)[ \t]*(?:'([^'\n]*)'|"([^"\n]*)"|\\(\w+)|(\w+))
// at i: the opener's text, and what it pends. A quoted, double-quoted or
// backslashed delimiter makes the body literal; a bare one does not.
func heredocOpener(command string, i int) (string, pendingHeredoc, bool) {
	j := i + 2
	dash := false
	if j < len(command) && command[j] == '-' {
		dash = true
		j++
	}
	for j < len(command) && (command[j] == ' ' || command[j] == '\t') {
		j++
	}
	if j >= len(command) {
		return "", pendingHeredoc{}, false
	}
	switch c := command[j]; c {
	case '\'', '"':
		for k := j + 1; k < len(command); k++ {
			if command[k] == '\n' {
				return "", pendingHeredoc{}, false
			}
			if command[k] == c {
				return command[i : k+1], pendingHeredoc{delim: command[j+1 : k], literal: true, dash: dash}, true
			}
		}
		return "", pendingHeredoc{}, false
	case '\\':
		if end := wordEnd(command, j+1); end > j+1 {
			return command[i:end], pendingHeredoc{delim: command[j+1 : end], literal: true, dash: dash}, true
		}
		return "", pendingHeredoc{}, false
	default:
		if end := wordEnd(command, j); end > j {
			return command[i:end], pendingHeredoc{delim: command[j:end], dash: dash}, true
		}
		return "", pendingHeredoc{}, false
	}
}

// wordEnd is where the run of \w characters starting at i ends.
func wordEnd(s string, i int) int {
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !IsWord(r) {
			break
		}
		i += size
	}
	return i
}
