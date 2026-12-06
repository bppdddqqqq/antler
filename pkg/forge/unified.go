// Unified-diff parsing, shared by every adapter whose server sends a patch.
//
// It was gitlabv4's. GitHub's per-file `patch` is the same format, so the
// alternative was a second copy -- and two copies of a parser drift. This one
// carries a convention the model depends on, the per-side cursor rule
// Line.SourceLine and Line.DestLine document, so a drifting copy would not
// merely differ: it would produce the line numbers an anchor is computed from.
//
// Lifted with gitlabv4's eight diff tests standing unchanged as the
// characterisation, which is this repo's rail for moving working code.
package forge

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// hunkHeaderRe reads a standard unified-diff hunk header: "@@ -a[,b] +c[,d]
// @@" optionally followed by trailing context text this adapter has no use
// for. b and d default to 1 when omitted, per the format's own rule for a
// one-line hunk.
var hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func parseHunkHeader(line string) (srcStart, srcLen, dstStart, dstLen int, ok bool) {
	m := hunkHeaderRe.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, 0, 0, false
	}
	return atoiOr(m[1], 0), atoiOr(m[2], 1), atoiOr(m[3], 0), atoiOr(m[4], 1), true
}
func atoiOr(s string, fallback int) int {
	if s == "" {
		return fallback
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fallback
	}
	return n
}

// parseUnifiedDiff turns one file's unified-diff text into the same
// Hunk/Line shape the Bitbucket adapter decodes from JSON. spent is the
// caller's running byte total across every file in the one Diff call, so
// the cap is a budget for the whole response, not a per-file allowance.
//
// A line's own source/destination numbers are not in the text the way
// Bitbucket's JSON carries them explicitly; they are derived by walking
// each hunk from its header's start numbers, the same arithmetic `git
// apply` itself does: context and removed lines consume the source cursor,
// context and added lines consume the destination one.
//
// A line records the plain cursor value on BOTH sides, including the side
// it does not consume -- see Line's doc comment for why that rule is
// written down. It is not a choice made here: it is what a Bitbucket Data
// Center server sends, unanimously across every hunk of every payload
// under tests/fixtures/replay/prdiff*/, and the Bitbucket adapter echoes
// those numbers rather than deriving them. Deriving anything else here
// would put the two adapters into visible --json disagreement on the same
// logical diff.
func ParseUnifiedDiff(diff string, maxBytes int64, spent *int64) ([]Hunk, bool) {
	var hunks []Hunk
	var cur *Hunk
	var srcLine, dstLine int
	capped := false

	parts := strings.Split(diff, "\n")
lines:
	for i, raw := range parts {
		switch {
		case strings.HasPrefix(raw, "@@ "):
			if cur != nil {
				hunks = append(hunks, *cur)
			}
			srcStart, srcLen, dstStart, dstLen, ok := parseHunkHeader(raw)
			if !ok {
				cur = nil
				continue
			}
			cur = &Hunk{
				Header: fmt.Sprintf("@@ -%d,%d +%d,%d @@", srcStart, srcLen, dstStart, dstLen),
				Lines:  []Line{},
			}
			srcLine, dstLine = srcStart, dstStart
		case strings.HasPrefix(raw, "\\"):
			// "\ No newline at end of file" -- a marker, not a diff line.
		case cur == nil:
			// Text before the first hunk header. GitLab's diff strings
			// carry none, but nothing here assumes that.
		case raw == "" && i == len(parts)-1:
			// The empty element strings.Split always leaves after a
			// trailing newline -- not a line in the diff. Checked by
			// position, not by content: an interior "" is a real (if
			// unusual) empty context line, and treating every empty
			// element this way silently shifted every line number after
			// the first one an intermediary's whitespace-stripping produced.
		default:
			if maxBytes > 0 && *spent >= maxBytes {
				capped = true
				break lines
			}
			var lineType, text string
			switch {
			case raw == "":
				// An empty context line: git itself always emits " " for
				// one, so this is reachable only via a payload that struck
				// the leading space. raw[0] below would panic on it.
				lineType, text = "context", ""
			case raw[0] == '+':
				lineType, text = "added", raw[1:]
			case raw[0] == '-':
				lineType, text = "removed", raw[1:]
			default:
				lineType, text = "context", strings.TrimPrefix(raw, " ")
			}
			*spent += int64(len(text))
			cur.Lines = append(cur.Lines, Line{
				Type: lineType, Text: text, SourceLine: srcLine, DestLine: dstLine,
			})
			switch lineType {
			case "added":
				dstLine++
			case "removed":
				srcLine++
			default:
				srcLine++
				dstLine++
			}
		}
	}
	if cur != nil {
		hunks = append(hunks, *cur)
	}
	if hunks == nil {
		hunks = []Hunk{}
	}
	return hunks, capped
}
