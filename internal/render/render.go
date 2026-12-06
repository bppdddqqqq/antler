// Package render holds the formatting helpers shared by every command.
//
// Each one is a port of a function in the Python implementation and is graded against a table
// generated from it. They look trivial and are not: the output they produce is
// diffed byte for byte against the Python implementation, so a rounding rule or
// a trailing space is a behaviour change.
package render

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Trunc caps a string and says how much it cut, rather than trailing off.
//
// An n of 0 or below means NO cap. It used to mean a zero-character body,
// which is never what anyone reaching for --max-chars 0 wants -- the flag
// reads as "no limit" everywhere else, and asking for the whole text returned
// nothing but the marker.
func Trunc(s string, n int) string {
	if n <= 0 || len([]rune(s)) <= n {
		return s
	}
	rs := []rune(s)
	return string(rs[:n]) + fmt.Sprintf("... [+%d chars]", len(rs)-n)
}

// Fit hard-caps a string to n terminal cells, for a fixed-width column.
//
// Cells, not runes (#154). A CJK character or an emoji is one rune and two
// cells, so a rune count let a column of them run past its width, and the row
// then wrapped and pushed the rest of the screen down a line. The measure is
// x/ansi's, which is the one lipgloss lays the frame out with, so the two
// cannot disagree about how wide a cell is. A wide character that does not
// fit is dropped whole, so the result can be one cell short of n; the caller
// pads.
//
// Not Trunc: that one APPENDS a note saying how much it cut, so its result is
// longer than n -- right for CLI output that wants to say "there is more",
// wrong for a column that has n cells and no more. Two callers wanting
// different things is why there are two functions.
func Fit(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return ansi.Truncate(s, n, "…")
}

// Width is how many terminal cells s occupies, measured the way Fit and
// lipgloss measure it.
func Width(s string) int { return ansi.StringWidth(s) }

// Cut caps s to n terminal cells with no ellipsis, for a frame that wants an
// exact width and no punctuation it did not ask for. Like Fit, a wide
// character that straddles the edge is dropped whole.
func Cut(s string, n int) string {
	if n <= 0 {
		return ""
	}
	return ansi.Truncate(s, n, "")
}

// HumanSize renders a byte count in binary units, because that is what a
// filesystem and every other tool on the machine reports for the same file.
// A nil count is unknown, not zero.
func HumanSize(n *int64) string {
	if n == nil {
		return "?"
	}
	v := float64(*n)
	for _, unit := range []string{"B", "KB", "MB", "GB"} {
		if v < 1024 || unit == "GB" {
			if unit == "B" {
				return fmt.Sprintf("%.0f B", v)
			}
			return fmt.Sprintf("%.1f %s", v, unit)
		}
		v /= 1024
	}
	return ""
}

// TS renders Bitbucket's epoch-millis as a local calendar day. Zero is empty,
// not the epoch: a missing timestamp must not print as 1970.
func TS(epochMS int64) string { return tsIn(epochMS, time.Local) }

func tsIn(epochMS int64, loc *time.Location) string {
	if epochMS == 0 {
		return ""
	}
	return time.UnixMilli(epochMS).In(loc).Format("2006-01-02")
}

// Tilde collapses $HOME to ~ for printing. A download path is long and the home
// prefix is the least interesting part of it.
func Tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return tildeWithHome(path, home)
}

func tildeWithHome(path, home string) string {
	if home != "" && strings.HasPrefix(path, home) {
		return "~" + path[len(home):]
	}
	return path
}

// Emit prints raw JSON when asked and reports whether it handled the output, so
// a command can return early instead of formatting text nobody will read.
func Emit(w io.Writer, obj any, asJSON bool) (bool, error) {
	if !asJSON {
		return false, nil
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	// Python's json.dumps(ensure_ascii=False) leaves <, > and & alone; Go
	// escapes them to < and friends unless told not to, which would show
	// up in any ticket body containing a tag.
	enc.SetEscapeHTML(false)
	return true, enc.Encode(obj)
}

// EmitLine prints obj as one line of JSON, for a stream a reader consumes a
// line at a time (`pr activity --follow --json`): an indented document is
// several lines, and a reader splitting on newlines would get none of it.
func EmitLine(w io.Writer, obj any) (bool, error) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return true, enc.Encode(obj)
}

// Ago renders epoch-millis as a coarse "3h ago". Recency is the point, not
// precision.
func Ago(epochMS int64) string { return agoAt(epochMS, time.Now()) }

func agoAt(epochMS int64, now time.Time) string {
	if epochMS == 0 {
		return "unknown"
	}
	secs := now.Unix() - epochMS/1000
	if secs < 0 {
		secs = 0
	}
	for _, u := range []struct {
		name string
		n    int64
	}{{"d", 86400}, {"h", 3600}, {"m", 60}} {
		if secs >= u.n {
			return fmt.Sprintf("%d%s ago", secs/u.n, u.name)
		}
	}
	return "just now"
}

// Dur renders elapsed milliseconds as a coarse "4d" / "3h" / "20m".
func Dur(ms int64) string {
	secs := ms / 1000
	if secs < 0 {
		secs = 0
	}
	for _, u := range []struct {
		name string
		n    int64
	}{{"d", 86400}, {"h", 3600}, {"m", 60}} {
		if secs >= u.n {
			return fmt.Sprintf("%d%s", secs/u.n, u.name)
		}
	}
	return "just now"
}

// PyFloat renders a float the way Python's json.dumps does: an integral value
// keeps its ".0", which Go's encoder drops.
func PyFloat(v float64) string {
	s := strconv.FormatFloat(v, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}
