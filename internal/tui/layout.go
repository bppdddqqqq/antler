package tui

import (
	"strings"
	"unicode"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/markup"
)

// wrapText wraps to width, keeping existing newlines, blank lines and
// alignment.
//
// Blank lines matter: Jira wiki markup and Confluence HTML both use them as
// paragraph breaks, and dropping them turns a description into a wall.
//
// Alignment matters just as much, and is easier to lose. A line that already
// fits is emitted verbatim rather than re-flowed, because callers hand this
// text whose whitespace IS the meaning: a diff line's number column
// ("+     40  code") and a comment reply's indent both collapse into single
// spaces the moment you split on whitespace and rejoin. When a line genuinely
// has to wrap, its leading indent carries onto every continuation line, so a
// nested reply stays nested instead of snapping back to column zero.
//
// This is the function CLAUDE.md names as the one that collapsed the diff
// viewer's column alignment while its unit test passed. The cases below came
// across from tests/test_layout.py one for one; the screen check is still a
// separate obligation.
func wrapText(text string, width int) []string {
	if text == "" || width <= 0 {
		return nil
	}
	// A CR is not printable, and it reaches here from more than one source:
	// Jira stores CRLF for every description, and nothing stops a pull-request
	// body or a comment carrying one. It used to survive on any line short
	// enough to skip the re-flow below -- the re-flow drops it, because
	// splitting on whitespace treats it as whitespace -- and padding then
	// happened AFTER it, so a terminal returned the cursor to column 0 and the
	// padding overwrote the row. Short lines drew blank while wrapped ones did
	// not, which is why it read as inconsistent rendering rather than a broken
	// pane. markup.WikiToText normalises at the Jira boundary; this is the
	// guard for every other caller.
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	var out []string
	for _, para := range strings.Split(text, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		// Cells, not runes or bytes, everywhere below (#154): a byte count
		// cuts a multi-byte rune in half, and a rune count gives a CJK
		// character or an emoji one column where the terminal gives it two,
		// so a wrapped line came out twice as wide as the pane and padTo
		// then cut half of it away.
		if wrapWidth(para) <= width {
			out = append(out, para) // already fits: keep its spacing exactly
			continue
		}
		indent := para[:len(para)-len(strings.TrimLeft(para, " \t"))]
		if wrapWidth(indent) >= width { // pathological: indent alone overflows
			indent = ""
		}
		room := width - wrapWidth(indent)
		line := ""
		for _, word := range strings.Fields(para) {
			for wrapWidth(word) > room { // a URL or a stack frame
				if line != "" {
					out = append(out, indent+line)
					line = ""
				}
				head, rest := splitAtCells(word, room)
				out = append(out, indent+head)
				word = rest
			}
			switch {
			case line == "":
				line = word
			case wrapWidth(line)+1+wrapWidth(word) <= room:
				line += " " + word
			default:
				out = append(out, indent+line)
				line = word
			}
		}
		if line != "" {
			out = append(out, indent+line)
		}
	}
	return out
}

// wrapWidth is how many cells wrapText counts s as: its terminal width, with
// a tab counted as one. The tab rule is the one wrapText always had, and
// tests/fixtures/tui/wrap-cases.json grades it -- a tab only ever reaches the
// indent or an unwrapped line, and padTo expands it after wrapping.
func wrapWidth(s string) int { return render.Width(s) + strings.Count(s, "\t") }

// splitAtCells cuts word into a head of at most room cells and the rest. The
// head is never empty, so a wide character in a one-cell room still moves the
// loop along rather than spinning in it; that head is one cell too wide, and
// padTo cuts it.
func splitAtCells(word string, room int) (head, rest string) {
	used := 0
	for i, r := range word {
		w := render.Width(string(r))
		if used+w > room && i > 0 {
			return word[:i], word[i:]
		}
		used += w
	}
	return word, ""
}

// wrapMarkup turns (text, style) source rows into wrapped lines plus a style
// per drawn row.
//
// The style is assigned per SOURCE row and then replicated across every row
// that source wraps to. A continuation row has to inherit its parent's style,
// because working it out afterwards from a wrapped line's own text would look
// at an indent rather than at the heading it belongs to, and mis-style every
// row but the first.
//
// A blank source row deliberately yields one blank output row. wrapText("")
// is no lines at all, which would swallow the paragraph break AND shift every
// style after it up by one.
//
// A row with a Hang continues under that column (wrapHanging).
func wrapMarkup(rows []markup.Row, width int) []markup.Row {
	var out []markup.Row
	for _, r := range rows {
		wrapped := wrapHanging(r.Text, width, r.Hang)
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}
		for _, line := range wrapped {
			out = append(out, markup.Row{Text: line, Style: r.Style})
		}
	}
	return out
}

// minHangRoom is the narrowest a hanging column may be before a row gives up
// its hang and wraps from its own indent: a value column a few cells wide
// would stack one short word per line under a label nobody can then read
// beside it.
const minHangRoom = 10

// wrapHanging is wrapText for a row whose continuation lines start at cell
// hang -- the column its last column's text starts in (markup.Row.Hang) --
// rather than at its own indent. The first line keeps its head, the cells
// before hang, exactly as written, padding included, and the rest is flowed
// in the room right of it, keeping the gaps between words that stay on one
// line.
//
// It was the wrap of the whole row, which re-flowed "Branch   walk/oak-parser
// → main" into "Branch walk/oak-parser →" and "main" at column zero: the
// padding that lines a detail's values up collapsed, and the value's
// continuation read as a label of its own (P4-D's F). A row that fits, has
// no hang, holds a line break, or leaves too little room right of its hang is
// wrapped as ever.
func wrapHanging(text string, width, hang int) []string {
	if hang <= 0 || wrapWidth(text) <= width || strings.ContainsAny(text, "\r\n") || width-hang < minHangRoom {
		return wrapText(text, width)
	}
	head, rest, ok := cutAtCell(text, hang)
	if !ok {
		return wrapText(text, width)
	}
	lines := flowKeepingGaps(rest, width-hang)
	out := make([]string, 0, len(lines))
	pad := strings.Repeat(" ", hang)
	for i, l := range lines {
		if i == 0 {
			out = append(out, head+l)
			continue
		}
		out = append(out, pad+l)
	}
	return out
}

// cutAtCell splits s where its first `at` cells end, and reports whether that
// is a column boundary: the head ends in a space and the rest starts with
// text. Anything else -- a label wider than the column it was given -- is no
// column to hang from.
func cutAtCell(s string, at int) (head, rest string, ok bool) {
	used := 0
	for i, r := range s {
		if used == at {
			head, rest = s[:i], s[i:]
			return head, rest, strings.HasSuffix(head, " ") && !strings.HasPrefix(rest, " ")
		}
		used += wrapWidth(string(r))
		if used > at {
			return "", "", false
		}
	}
	return "", "", false
}

// flowKeepingGaps fills lines of at most width cells with s's words, keeping
// the whitespace between two words that share a line as it was -- a check's
// name and description are two spaces apart, and stay so -- and dropping it
// at a break. A word wider than the line is cut across lines, as wrapText
// cuts one.
func flowKeepingGaps(s string, width int) []string {
	var out []string
	line := ""
	for _, tok := range gapWords(s) {
		gap, word := tok[0], tok[1]
		for wrapWidth(word) > width {
			if line != "" {
				out = append(out, line)
				line = ""
			}
			head, more := splitAtCells(word, width)
			out = append(out, head)
			word = more
		}
		switch {
		case line == "":
			line = word
		case wrapWidth(line)+wrapWidth(gap)+wrapWidth(word) <= width:
			line += gap + word
		default:
			out = append(out, line)
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// gapWords is s as (whitespace before, word) pairs. A gap holding a tab is
// one space: a tab is four cells once drawn and one here, so kept it would
// run a line past the pane.
func gapWords(s string) [][2]string {
	var out [][2]string
	for s != "" {
		word := strings.TrimLeft(s, " \t")
		gap := s[:len(s)-len(word)]
		if strings.Contains(gap, "\t") {
			gap = " "
		}
		end := strings.IndexAny(word, " \t")
		if end < 0 {
			end = len(word)
		}
		if end == 0 {
			break
		}
		out = append(out, [2]string{gap, word[:end]})
		s = word[end:]
	}
	return out
}

// clampScroll is the new top row that keeps selected visible in a height-row
// pane.
func clampScroll(selected, top, height, total int) int {
	if height <= 0 {
		return selected
	}
	if total <= height {
		return 0
	}
	if selected < top {
		top = selected
	} else if selected >= top+height {
		top = selected - height + 1
	}
	if max := total - height; top > max {
		top = max
	}
	if top < 0 {
		top = 0
	}
	return top
}

// visibleSlice is the height rows starting at top, clipped at the end.
func visibleSlice[T any](rows []T, top, height int) []T {
	if top < 0 {
		top = 0
	}
	if top >= len(rows) || height <= 0 {
		return nil
	}
	end := top + height
	if end > len(rows) {
		end = len(rows)
	}
	return rows[top:end]
}

// padTo truncates to width and pads to it, which is what the Python TUI's own
// fit() did.
//
// It is NOT render.Fit, which caps a cell and appends the ellipsis that says
// something was cut. Both are needed and they are not interchangeable: a list
// cell wants the ellipsis so the reader knows the title continues, while a
// framed pane wants an exact cell and no punctuation it did not ask for.
// renderCells uses both, one per cell and one per frame, and getting that
// backwards is how one ends up where the other was meant.
func padTo(s string, width int) string {
	if width <= 0 {
		return ""
	}
	// Made one line HERE, before the count. See oneLine.
	s = oneLine(s)
	// Cells, not runes (#154): a wide character is one rune and two cells.
	// A wide character that straddles the edge is dropped whole, and the
	// cell it leaves is padded like any other.
	if render.Width(s) > width {
		s = render.Cut(s, width)
	}
	return s + strings.Repeat(" ", width-render.Width(s))
}

// expandTabs turns a tab into the four spaces lipgloss would.
//
// A tab is one rune and four cells, and lipgloss expands it when it renders --
// so counting first and letting it expand afterwards leaves the row three
// cells too wide, which wraps and pushes every row below it down a line. Diff
// lines and comment bodies are full of them, and no renderer's own test can
// see it: each one returns exactly the string it meant to. The frame harness
// caught it once; this is the one function that decides where the expansion
// happens, so a second counter cannot reintroduce it.
//
// Four rather than eight because that is what lipgloss would have done, so
// expanding here changes where the decision is made and not what it is.
func expandTabs(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

// oneLine is s as ONE terminal line of printable text, which is what every
// counted cell and every padded line has to be: expandTabs, plus the two other
// ways server text breaks a frame.
//
// A line break ends the row early and starts another the frame never counted.
// The frame is then one line taller than the terminal, and bubbletea drops
// lines from the TOP to fit -- so the tab bar vanished, and the rows below
// moved, whenever a pull-request title held a CRLF (found 2026-09-25 by the
// pty walk, the corpus's titles being multi-line synthetic bodies). A multi-line
// error on the banner row did the same. Each break becomes a space, so the text
// reads on, and render.Fit's ellipsis still says when it was cut.
//
// Any other control character is server content too -- nothing in this
// package writes an escape into a line; lipgloss styles each line after it is
// padded -- and an ESC passed through would let a title restyle or move the
// cursor on the terminal it is shown on. It becomes U+FFFD, which is visible
// and one cell wide, rather than being dropped, so the text does not silently
// differ from what the server holds.
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return r
		case r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), render.Spoofing(r):
			return '\uFFFD'
		}
		return r
	}, s)
	return expandTabs(s)
}
