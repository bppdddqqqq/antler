package render

import "strings"

// ANSI SGR only, and no non-ASCII glyphs anywhere: the human print has to stay
// readable in a plain terminal, through a pipe, and in a pasted log.
var sgr = map[string]string{
	"bold": "1", "dim": "2", "red": "31", "green": "32",
	"yellow": "33", "blue": "34", "magenta": "35", "cyan": "36",
}

// Painter colours the human print. It is a value rather than a package global
// so a test can have both answers at once; the Python side resolves PRETTY once
// at import, which a single-process run makes equivalent.
type Painter struct{ Pretty bool }

func (p Painter) Paint(text string, names ...string) string {
	if !p.Pretty || len(names) == 0 {
		return text
	}
	codes := make([]string, 0, len(names))
	for _, n := range names {
		if c, ok := sgr[n]; ok {
			codes = append(codes, c)
		}
	}
	if len(codes) == 0 {
		return text
	}
	return "\033[" + strings.Join(codes, ";") + "m" + text + "\033[0m"
}

// PrettyEnabled resolves output.pretty. "auto" colours a terminal only, and
// NO_COLOR turns it off there; "always" keeps colour through a pipe and "never"
// removes it everywhere. --json is never affected by any of this.
func PrettyEnabled(mode string, isTTY, noColor bool) bool {
	switch mode {
	case "always", "true":
		return true
	case "never", "false":
		return false
	}
	return isTTY && !noColor
}
