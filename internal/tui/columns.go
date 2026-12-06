package tui

import (
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
)

// The column renderer.
//
// A list row used to be one preformatted string, built per screen with its own
// fmt.Sprintf alignment arithmetic. So no two screens could share a column, a
// column could not be hidden or widened, and the arithmetic was repeated per
// screen with nothing keeping the copies in step. A row is cells now, and the
// screen declares what the columns are.
//
// The two functions this rests on are NOT interchangeable, and layout.go's
// padTo says why: render.Fit appends the ellipsis that tells a reader the text
// continues, padTo fills an exact cell and adds no punctuation it was not
// asked for. So: Fit per cell, padTo per cell to fill it, and padTo once more
// in View for the frame. Giving them the same job is how one gets used where
// the other was meant.
//
// Everything below counts terminal CELLS and expands tabs before it counts.
// A byte count cuts a multi-byte rune in half; a rune count gives a CJK
// character or an emoji one column where the terminal gives it two (#154);
// and counting a tab as one leaves the row three cells too wide. Each of them
// wraps the row and pushes the rest of the screen down.
//
// NOTHING IN THIS FILE NAMES listRow, listPane OR Screen, and that is
// deliberate rather than incidental. A row's cells are [][]string here, and
// cellsOf in pane.go is the three-line adapter. It is the shape the rest of
// this package's layout code already has -- clampScroll takes four ints and
// not a *listPane, visibleSlice is generic so it need not know, wrapText takes
// a string -- which is what lets every one of them be graded with no terminal
// and no model. A renderer that could only be called by building a pane could
// not be graded at all, which is the gap the frame harness exists to narrow.

// column is one column of a list screen's table.
//
// Width is the cells the column occupies, and ZERO means "as wide as the
// widest cell in this list" -- which is what every screen that sized a column
// to its own content was doing by hand (the issue lists' sort column, the pull
// request badge, the branch name). An automatic column that no row fills is
// dropped rather than rendered empty.
//
// Width is IGNORED on the last visible column, which takes whatever room is
// left: the frame's width is the only thing that can decide where the last
// column ends, and a declared cap there would be a number in the source
// pretending to know the terminal.
//
// MinWidth is for a column that must GROW rather than cut -- an identifier a
// reader retypes into `antler issue <KEY>` or a browser, which a `%-Ns`-shaped
// row overflowed rather than truncated before this change: an over-long key
// pushed the rest of the row right and stayed readable, and cutting it with an
// ellipsis makes it unusable for the one thing it exists to be copied for.
// Declared with Width left at zero, it takes the automatic path and behaves
// exactly like a Width:0 column except that the widest cell is never allowed
// to resolve narrower than MinWidth -- so a list of short keys still lines up
// at the old fixed width, and a list with one long key grows the column
// instead of cutting it. A column with both Width and MinWidth set the
// ordinary declared way; MinWidth reads only on the automatic path.
//
// Name has no reader in this package yet. It is what makes a column
// addressable -- the thing a section's configuration will override -- and it
// is also how a test says which column it means without counting.
type column struct {
	Name     string
	Width    int
	MinWidth int
	Hidden   bool
}

// rowMarkerWidth is the cells View spends on the selection marker ("  " or
// "> ") before a row's own content starts. renderCells is handed the width
// that is left, so a column never has to know the marker exists.
const rowMarkerWidth = 2

// minLastColumn is the narrowest last column worth keeping. Below it the
// columns before it have eaten the pane, so the whole assembled row is fitted
// instead -- otherwise the room left goes negative, render.Fit answers "" for
// a non-positive width, and the row still overruns the pane by the width of
// everything before it. This is the Python TUI's minTitleWidth, moved from the
// pull-request list to the one place that can apply it to every screen.
const minLastColumn = 8

// resolveColumns fills in every automatic width from the rows that are
// actually in this list.
//
// rows is the LIST's cells -- one []string per row, which cellsOf in pane.go
// derives from the rows. See the file comment for why this takes cells.
//
// Sized to THIS list rather than to a fixed number because the list pane is
// about a third of the screen: a list of short statuses must not spend the
// pane's width on padding, and one with a long badge still has to line up.
// Every column taken here is taken from the last one.
//
// A row with one cell contributes nothing: that is a row a screen formatted
// itself (a placeholder, an error, a screen not migrated to columns), and
// letting "  error: dial tcp: ..." decide a column's width would push every
// real row off the edge.
//
// The LAST column is never dropped for being empty, and that exemption is
// load-bearing rather than tidy. Dropping an empty automatic column exists to
// close the gap it would otherwise leave BETWEEN two columns that do show
// something. At the end of the row there is no gap to close -- View pads the
// frame to its width either way -- and what dropping it WOULD do is make the
// column before it the last one, which takes the room that is left instead of
// the width it asked for. Whether a column is padded would then depend on
// whether the column after it happened to be empty in this particular fetch:
// a list that changes shape unpredictably, which is what sortColumn's own
// comment refuses. Found by three of the tests below, which the rule silently
// disarmed.
func resolveColumns(cols []column, rows [][]string) []column {
	if len(cols) == 0 {
		return nil
	}
	out := append([]column(nil), cols...)
	last := -1
	for i := range out {
		if !out[i].Hidden {
			last = i
		}
	}
	for i := range out {
		if out[i].Hidden || out[i].Width > 0 {
			continue
		}
		widest := 0
		for _, row := range rows {
			if len(row) <= 1 || i >= len(row) {
				continue
			}
			if n := render.Width(oneLine(row[i])); n > widest {
				widest = n
			}
		}
		// A MinWidth is a floor, never a cut: an identifier column must GROW
		// past it rather than truncate, so the floor only ever raises widest,
		// and a widest cell already past it is left alone.
		if widest < out[i].MinWidth {
			widest = out[i].MinWidth
		}
		out[i].Width = widest
		// An automatic column nothing filled is dropped rather than drawn as
		// a column of spaces with a separator on each side -- unless it is the
		// last one, for the reason above. A MinWidth column is never dropped
		// either, but needs no extra clause to say so: the floor above already
		// left widest at MinWidth rather than zero, so a column declared as an
		// identifier cannot vanish out from under the header it lines up with.
		out[i].Hidden = widest == 0 && i != last
	}
	return out
}

// renderCells lays one row's cells out under a RESOLVED column spec, in width
// cells.
//
// A row with one cell, or a screen with no spec, is returned verbatim. That is
// the whole of the incremental story: a screen not yet migrated keeps a single
// full-width cell and renders exactly as it did before, and so does every
// placeholder row on a screen that HAS been migrated.
//
// A width of zero or less means no WindowSizeMsg has arrived yet. Nothing is
// capped there: the width is unknown rather than tiny, and the next size
// message re-renders every row anyway.
func renderCells(cells []string, cols []column, width int) string {
	if len(cells) == 0 {
		return ""
	}
	if len(cells) == 1 || len(cols) == 0 {
		return strings.Join(cells, "")
	}
	visible := make([]int, 0, len(cols))
	for i, c := range cols {
		if !c.Hidden && i < len(cells) {
			visible = append(visible, i)
		}
	}
	if len(visible) == 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for n, i := range visible {
		if n > 0 {
			b.WriteByte(' ')
			used++
		}
		// Made one line BEFORE anything counts it. See oneLine.
		cell := oneLine(cells[i])
		if n == len(visible)-1 {
			switch room := width - used; {
			case width <= 0:
				b.WriteString(cell)
			case room < minLastColumn:
				return render.Fit(b.String()+cell, width)
			default:
				// Fit, not padTo: the ellipsis is what says the text
				// continues. The frame is filled by View's own padTo.
				b.WriteString(render.Fit(cell, room))
			}
			break
		}
		w := cols[i].Width
		if width > 0 && used+w > width {
			w = width - used
		}
		if w <= 0 {
			return render.Fit(b.String(), width)
		}
		// Fit then padTo, in that order and both of them: Fit caps the cell
		// and says it did, padTo fills the rest of the column with the
		// nothing it was asked for.
		b.WriteString(padTo(render.Fit(cell, w), w))
		used += w
	}
	return b.String()
}
