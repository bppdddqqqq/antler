// Package markup turns the markup a tracker stores text in (Jira wiki, Markdown,
// Confluence storage HTML) into rows and plain text.
//
// It is standard library only, so a non-terminal client can import it; the
// terminal measuring and escaping helpers stay in internal/render. Row lives
// here because tracker.Doc exports it and a caller outside the module has to
// be able to name it.
package markup

import (
	"regexp"
	"strings"
)

// Row is one source line and how a pane should draw it. A pipe takes the text
// half and cannot tell the difference, which is why deciding what a heading *is*
// lives here rather than in the TUI.
type Row struct {
	Text  string
	Style string
	// Hang is the cell a wrapped continuation of this row starts at: the
	// column its last column's text starts in, for a row laid out in
	// columns -- a label and its value, a check's state and its name -- so
	// a value too long for the pane continues under itself rather than under
	// the label. 0, every row a converter makes, keeps the row's own indent.
	Hang int
}

var (
	wikiHeading  = regexp.MustCompile(`^h[1-6]\.\s+(.*)$`)
	wikiBullet   = regexp.MustCompile(`^[ \t]*(\*+)[ \t]+(.*)$`)
	wikiCode     = regexp.MustCompile(`\{code(:[^}]*)?\}`)
	wikiNoFormat = regexp.MustCompile(`\{noformat\}`)
	wikiColor    = regexp.MustCompile(`\{color:[^}]*\}|\{color\}`)
	// The filename may hold neither whitespace nor a line break. Without that
	// bound the pattern reaches across ordinary prose -- "It crashed! Then it
	// burned!" became "It crashed[image:  Then it burned]" -- because any two
	// exclamation marks look like a macro.
	wikiImage = regexp.MustCompile(`!([^!|\s]+)(\|[^!\n]*)?!`)
)

// wikiMaxDepth clamps nesting: two levels is what real tickets use, so deeper
// markup stops indenting rather than walking off a narrow pane.
const wikiMaxDepth = 2

func wikiInline(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = wikiCode.ReplaceAllString(s, "```")
	s = wikiNoFormat.ReplaceAllString(s, "```")
	s = wikiColor.ReplaceAllString(s, "")
	return wikiImage.ReplaceAllString(s, "[image: $1]")
}

// WikiToLines converts Jira wiki markup to (text, style) rows, one per source
// line. Only headings and bullets are recognised, which is measured rather than
// guessed, and nothing is recognised inside a fence -- a {code} block routinely
// holds lines starting with an asterisk, and indenting one as a bullet corrupts
// the sample the reporter pasted in.
func WikiToLines(s string) []Row {
	if s == "" {
		return nil
	}
	var rows []Row
	fenced := false
	for _, line := range strings.Split(strings.TrimSpace(wikiInline(s)), "\n") {
		if strings.TrimSpace(line) == "```" {
			fenced = !fenced
			rows = append(rows, Row{Text: line})
			continue
		}
		if fenced {
			rows = append(rows, Row{Text: line})
			continue
		}
		if m := wikiHeading.FindStringSubmatch(line); m != nil {
			rows = append(rows, Row{Text: strings.TrimRight(m[1], " \t\n\v\f\r"), Style: "heading"})
			continue
		}
		if m := wikiBullet.FindStringSubmatch(line); m != nil {
			depth := len(m[1])
			if depth > wikiMaxDepth {
				depth = wikiMaxDepth
			}
			rows = append(rows, Row{
				Text: strings.Repeat("  ", depth) + "- " + strings.TrimRight(m[2], " \t\n\v\f\r"),
			})
			continue
		}
		rows = append(rows, Row{Text: line})
	}
	return rows
}

// WikiToText is the text half of WikiToLines joined. There is deliberately no
// second parser: styling a heading is meaningful in a pane and meaningless in a
// pipe, but what counts as a heading must not differ between them.
func WikiToText(s string) string {
	rows := WikiToLines(s)
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.Text
	}
	return strings.Join(parts, "\n")
}

var (
	mdHeading = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	mdBullet  = regexp.MustCompile(`^([ \t]*)([-*+])[ \t]+(.*)$`)
	mdFence   = regexp.MustCompile("^[ \t]*(```|~~~)")
)

// MarkdownToLines is WikiToLines' sibling for the other markup a tracker
// stores a description in.
//
// It exists because applying WikiToLines to Markdown is not merely unhelpful,
// it is destructive: "h1." is not a Markdown heading, "*emphasis*" on its own
// line IS matched by wikiBullet and would be re-emitted as a list item, and
// wikiImage turns any two exclamation marks on one line into "[image: ...]".
// A shared parser would have to decide which markup it was reading, which is
// the adapter's fact, not the renderer's -- so the decision is made by which
// function an adapter calls.
//
// It recognises exactly what its sibling does and for the same measured
// reason: headings and bullets, nothing inside a fence, because a fenced block
// routinely holds lines starting with a dash and indenting one as a bullet
// corrupts the sample the reporter pasted in. Emphasis, links and tables are
// left as their source text -- a pane cannot style a span (see the note on
// bold in the TUI's own docs), so converting them would only lose characters.
func MarkdownToLines(s string) []Row {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	var rows []Row
	fenced := false
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if mdFence.MatchString(line) {
			fenced = !fenced
			rows = append(rows, Row{Text: line})
			continue
		}
		if fenced {
			rows = append(rows, Row{Text: line})
			continue
		}
		if m := mdHeading.FindStringSubmatch(line); m != nil {
			rows = append(rows, Row{Text: strings.TrimRight(m[2], " \t\v\f"), Style: "heading"})
			continue
		}
		if m := mdBullet.FindStringSubmatch(line); m != nil {
			// The indent is counted in twos, the depth Markdown's own nesting
			// convention uses, and clamped by the same wikiMaxDepth: a pane is
			// narrow whichever markup filled it.
			depth := len(strings.ReplaceAll(m[1], "\t", "  ")) / 2
			if depth > wikiMaxDepth {
				depth = wikiMaxDepth
			}
			rows = append(rows, Row{Text: strings.Repeat("  ", depth) + "- " + strings.TrimRight(m[3], " \t\v\f")})
			continue
		}
		rows = append(rows, Row{Text: line})
	}
	return rows
}

// MarkdownToText is MarkdownToLines' text half joined, the same pairing
// WikiToText has with WikiToLines and for the same reason: what counts as a
// heading must not differ between a pane and a pipe.
func MarkdownToText(s string) string {
	rows := MarkdownToLines(s)
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.Text
	}
	return strings.Join(parts, "\n")
}
