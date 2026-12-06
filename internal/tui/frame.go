package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/bppdddqqqq/antler/internal/render"
)

// framedMinWidth is the terminal width below which a pane drops its side and
// bottom borders and keeps only the edge its title is set into. It is the
// TERMINAL's width, not the pane's: two panes split the screen, so a pane-width
// rule would strip the borders from both halves of a 100-column terminal.
// Below 80 columns the four cells two framed panes spend on side borders are
// a tenth of what is left for content, and the content is what a person came
// for.
const framedMinWidth = 80

// sideBorders reports whether this frame draws panes with side and bottom
// borders, or with their title edge only.
func (m *model) sideBorders() bool { return m.frameWidth() >= framedMinWidth }

// frameRows is the rows a pane spends on its frame rather than its body:
// listHeight subtracts it, and a listHeight that forgot it would push the
// status row off the bottom exactly as an uncounted tab row once did.
func (m *model) frameRows() int {
	if m.sideBorders() {
		return 2
	}
	return 1
}

// frameInner is the body width of a pane `width` cells wide.
func (m *model) frameInner(width int) int {
	if m.sideBorders() {
		return maxInt(0, width-2)
	}
	return width
}

// frameBorder picks the glyphs. In colour every frame is rounded and the
// accent is what says which pane has focus; without colour that hue is gone,
// so the focused pane is drawn in heavy lines instead -- which is also the only
// way a golden, rendered with its styling stripped, can pin where focus is.
func (m *model) frameBorder(focused bool) lipgloss.Border {
	if focused && !m.pal.colour {
		return lipgloss.ThickBorder()
	}
	return lipgloss.RoundedBorder()
}

// framedPane draws one pane: its title set into the top edge, its body, and --
// at framedMinWidth and over -- its side and bottom borders. It returns exactly
// `height` rows of exactly `width` cells, edges included.
//
// body is already styled, one row per line, each meant to be frameInner(width)
// wide; a row that is not is padded or cut here, measured by render.Width so a
// wide rune counts the two cells a terminal gives it, and never by lipgloss's
// own width handling, which View does not use anywhere else. A body shorter
// than the pane is padded with blank rows, so the frame reaches the bottom
// whatever the content.
func (m *model) framedPane(title string, body []string, width, height int, focused bool) []string {
	return m.framedPaneWith(title, "", body, width, height, focused)
}

// framedPaneWith is framedPane with a suffix set after the title -- a list's
// count -- which is the first thing cut when the edge is too narrow for both.
func (m *model) framedPaneWith(title, suffix string, body []string, width, height int, focused bool) []string {
	return m.framedPaneCount(title, suffix, "", body, width, height, focused)
}

// framedPaneCount is framedPaneWith with the suffix drawn in its own slot --
// an Overview widget's count, red when something failed and muted at zero --
// rather than in the edge's. In colour only: a mono frame has no hue to give
// the count, and the cells are the same either way, so a golden cannot tell
// the two apart and does not need to.
func (m *model) framedPaneCount(title, suffix, countStyle string, body []string, width, height int, focused bool) []string {
	return m.framedPaneTop(title, suffix, countStyle, false, body, width, height, focused)
}

// framedPaneMarked is framedPaneWith whose suffix, when mark is set, is a
// failure mark -- "· refresh failed 2m ago" -- which outranks the end of the
// title (frameTopParts).
func (m *model) framedPaneMarked(title, suffix string, mark bool, body []string, width, height int, focused bool) []string {
	return m.framedPaneTop(title, suffix, "", mark, body, width, height, focused)
}

// framedPaneTop is every framed pane: framedPaneCount, with the suffix a
// mark or not.
func (m *model) framedPaneTop(title, suffix, countStyle string, mark bool, body []string, width, height int, focused bool) []string {
	if height <= 0 {
		return nil
	}
	out := make([]string, 0, height)
	if width <= 0 {
		for len(out) < height {
			out = append(out, "")
		}
		return out
	}
	b := m.frameBorder(focused)
	edge := m.style("frame")
	if focused {
		edge = m.style("accent")
	}
	sides := m.sideBorders() && width >= 2
	inner := width
	if sides {
		inner = width - 2
	}

	if m.pal.colour && countStyle != "" {
		head, shown, tail := frameTopParts(b, title, suffix, mark, width, sides)
		top := edge.Render(head)
		if shown != "" {
			top += m.style(countStyle).Render(shown)
		}
		if tail != "" {
			top += edge.Render(tail)
		}
		out = append(out, top)
	} else {
		head, shown, tail := frameTopParts(b, title, suffix, mark, width, sides)
		out = append(out, edge.Render(head+shown+tail))
	}
	rows := height - 1
	if sides {
		rows--
	}
	for i := 0; i < rows; i++ {
		row := ""
		if i < len(body) {
			row = body[i]
		}
		row = fitStyled(row, inner)
		if sides {
			row = edge.Render(b.Left) + row + edge.Render(b.Right)
		}
		out = append(out, row)
	}
	if sides && height >= 2 {
		out = append(out, edge.Render(b.BottomLeft+strings.Repeat(b.Bottom, width-2)+b.BottomRight))
	}
	return out
}

// frameTop is the top edge with the title set into it: `╭─ Title ───╮`, or
// `─ Title ─────` with no corners when the pane has no side borders. The title
// is fitted with render.Fit, so a cut one ends in an ellipsis, and it always
// leaves at least one rule after it so the edge still reads as an edge. A pane
// too narrow for any title draws the bare rule. suffix follows the title after
// a space when both fit whole, and is dropped otherwise: the title says which
// pane this is, the suffix only says something about it.
func frameTop(b lipgloss.Border, title, suffix string, width int, sides bool) string {
	head, shown, tail := frameTopParts(b, title, suffix, false, width, sides)
	return head + shown + tail
}

// markTitleFloor is how far a title is cut to make room for a failure mark:
// "PROJ-10…", enough to say which pane it is. Past it the mark goes, as any
// suffix does, and the status row's `! error` is what says it.
const markTitleFloor = 8

// frameTopParts is frameTop in three pieces -- everything up to the suffix,
// the suffix as shown ("" when it was dropped), and the rest -- so a caller
// can draw the suffix in a style of its own without measuring the edge a
// second way.
//
// A suffix that is a failure mark (mark) is kept by cutting the title, down
// to markTitleFloor: whether the pane is current outranks the end of its
// name. An issue's Comments row titled "PROJ-100  2 comments" left
// "· refresh failed 2m ago" no room at 80 columns, so kept comments read as
// current (P6-E).
func frameTopParts(b lipgloss.Border, title, suffix string, mark bool, width int, sides bool) (head, shownSuffix, tail string) {
	left, right := "", ""
	if sides {
		left, right = b.TopLeft, b.TopRight
	}
	run := width - render.Width(left) - render.Width(right)
	if run <= 0 {
		return render.Cut(left+right, width), "", ""
	}
	// A rule, a space, the title, a space, then at least one more rule.
	room := run - 4
	title = oneLine(title)
	if suffix = oneLine(suffix); suffix != "" && title != "" {
		switch spare := room - 1 - render.Width(suffix); {
		case render.Width(title) <= spare:
			shownSuffix = suffix
		case mark && spare >= min(render.Width(title), markTitleFloor):
			title, shownSuffix = render.Fit(title, spare), suffix
		}
	}
	if title == "" || room < 1 {
		return left + strings.Repeat(b.Top, run) + right, "", ""
	}
	if shownSuffix != "" {
		head = left + b.Top + " " + title + " "
	} else {
		head = left + b.Top + " " + render.Fit(title, room)
	}
	used := render.Width(head) - render.Width(left) + render.Width(shownSuffix) + 1
	return head, shownSuffix, " " + strings.Repeat(b.Top, run-used) + right
}

// fitStyled makes an already-styled row exactly width cells: cut by
// render.Cut, which keeps escapes and drops a straddling wide rune whole, and
// padded with spaces. Not padTo: padTo makes its input one line of printable
// text first, which would turn every escape in a styled row into U+FFFD.
func fitStyled(row string, width int) string {
	if width <= 0 {
		return ""
	}
	if render.Width(row) > width {
		row = render.Cut(row, width)
	}
	return row + strings.Repeat(" ", width-render.Width(row))
}

// fade is a row of a pane without focus. The pane without focus recedes:
// each row keeps its OWN style and goes faint on top of it, so a diff's added
// and removed lines and a High-priority row keep their hues and only dim.
// Replacing the style with muted lost those colours and tied the whole pane
// to a badge slot a tui.theme may recolour. Bold is dropped as faint is added
// because they are one SGR attribute at two settings -- the reason
// ResolveTheme refuses a style that asks for both. Colour only: in mono the
// heavy and light glyphs carry focus, and fading a whole pane would cost warn
// and heading the emphasis that is all they have there.
//
// An Overview widget without focus fades by the same rule, since every pane
// but the focused one is drawn faint, contents included.
func (m *model) fade(st lipgloss.Style, focused bool) lipgloss.Style {
	if !focused && m.pal.colour {
		return st.Bold(false).Faint(true)
	}
	return st
}
