package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/markup"
)

// The detail panes' shape (G-P6). A pull request and an issue read as a log
// dump -- `author=Pat Sample  state=open`, `--- reviewers ---`, a raw
// `2026-09-14T10:00:00` -- beside the Overview, whose widgets are titled
// sections of aligned rows. These are the Overview's vocabulary in plain
// text: a heading row per section, "Reviewers (2)" as a widget names its
// count, labels padded to one column, and times said the way the Overview
// says its ages. Plain rows, styled by the palette's own names, so NO_COLOR
// and a golden read the same words.

// field is one label and its value in a detail's facts.
type field struct{ label, value string }

// fieldRows is fields as rows, every value starting in one column: the
// widest label and two cells. A field with no value is left off rather than
// drawn as a label with nothing after it.
func fieldRows(fields []field) []markup.Row {
	width := 0
	for _, f := range fields {
		if f.value != "" {
			width = max(width, render.Width(f.label))
		}
	}
	var out []markup.Row
	for _, f := range fields {
		if f.value == "" {
			continue
		}
		pad := strings.Repeat(" ", width-render.Width(f.label)+2)
		out = append(out, markup.Row{Text: f.label + pad + render.Line(f.value), Hang: width + 2})
	}
	return out
}

// sectionHead is a section's heading, as an Overview widget titles itself:
// its name, and how many things it lists where it lists any ("Reviewers
// (2)"); n < 0 for a section that is prose.
func sectionHead(name string, n int) markup.Row {
	if n >= 0 {
		name = fmt.Sprintf("%s (%d)", name, n)
	}
	return markup.Row{Text: name, Style: "heading"}
}

// recentWindow is how far back a time is said as an age: within it "3h
// ago" reads faster than a date, past it a date is what a person needs.
const recentWindow = 7 * 24 * time.Hour

// dateLayout is the one shape a moment past recentWindow takes, in every
// pane: a list column and a detail say it alike, and it fits the ten cells
// a list gives a time.
const dateLayout = "2006-01-02"

// when is a moment as every pane says it -- a detail's Updated, a comment's
// head, a thread's, a Needs-you row, a build's start, an issue list's updated
// column: an age (formatAge) within the last week, and the local date before
// that, or for a moment ahead of now, which a clock skew makes. "" for the
// zero time, which is a server that gave none. now is the cache's clock, and
// its location is the one the date is said in: local in the program.
//
// One rule because there were three: a thread said "2026-11-28", an issue
// comment "5d ago" and Needs you "167h ago", each for the same kind of
// moment, so nothing on screen could be compared with anything beside it.
func when(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	if d := now.Sub(t); d >= 0 && d < recentWindow {
		return formatAge(d)
	}
	return t.In(now.Location()).Format(dateLayout)
}

// stampLayouts are the shapes a tracker's own time stamps come in: Jira's
// "2026-09-14T10:00:00.000+0200", and RFC 3339 from the others.
var stampLayouts = []string{"2006-01-02T15:04:05.000-0700", time.RFC3339Nano, time.RFC3339}

// whenStamp is when for a stamp a tracker sent as text. One that does not
// parse is shown as sent, to the second, rather than dropped: it is still
// the server's answer. "" for none.
func whenStamp(stamp string, now time.Time) string {
	for _, layout := range stampLayouts {
		if t, err := time.Parse(layout, stamp); err == nil {
			return when(t, now)
		}
	}
	return commentStamp(stamp)
}
