package tui

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/render"
)

// The column renderer.
//
// Each of these was watched failing before it was kept: the ellipsis one by
// swapping Fit for padTo, the tab one by moving the expansion after the count,
// the rune one by slicing bytes. A test nobody has watched fail might be
// checking nothing, which is the same reasoning TestTheFrameCheckActuallyBites
// already runs on.

func demoColumns() []column {
	return []column{
		{Name: "key", Width: 8},
		{Name: "sort"},
		{Name: "summary"},
	}
}

// demoRows is a list's cells, which is all resolveColumns takes. Nothing in
// this file builds a listRow: the renderer does not know that type exists, and
// a test that reached for it would be the first thing to couple them again.
func demoRows() [][]string {
	return [][]string{
		{"PROJ-100", "In Progress", "The first ticket"},
		{"PROJ-101", "Open", "The second ticket"},
	}
}

// A cell longer than its column is cut with the ellipsis render.Fit appends,
// and the column is then filled to exactly its width. The two are not
// interchangeable: Fit says something was cut, padTo says nothing at all, and
// a column needs both -- one for the reader and one for the frame.
func TestACellIsFitAndThenPaddedToItsColumn(t *testing.T) {
	cols := resolveColumns([]column{{Name: "a", Width: 6}, {Name: "b"}}, nil)
	got := renderCells([]string{"abcdefghij", "tail"}, cols, 40)
	if !strings.HasPrefix(got, "abcde… ") {
		t.Fatalf("row = %q, want the first cell cut to six with the ellipsis", got)
	}
	if got != "abcde… tail" {
		t.Fatalf("row = %q, want the column filled to exactly six", got)
	}
}

// A tab is one rune and four cells. Counting before expanding is the defect
// the frame harness already caught once, and a second counter is exactly how
// it comes back.
func TestATabIsFourCellsBeforeAnythingCountsIt(t *testing.T) {
	cols := resolveColumns([]column{{Name: "a", Width: 8}, {Name: "b"}}, nil)
	got := renderCells([]string{"a\tb", "tail"}, cols, 40)
	if strings.ContainsAny(got, "\t") {
		t.Fatalf("row = %q, want no tab left in it", got)
	}
	// "a" + four spaces + "b" is six cells, padded to eight.
	if got != "a    b   tail" {
		t.Fatalf("row = %q, want the tab expanded before the column was filled", got)
	}
	// And an automatic column sizes to the EXPANDED cell, not to the rune
	// count of the unexpanded one.
	auto := resolveColumns([]column{{Name: "a"}, {Name: "b"}},
		[][]string{{"a\tb", "x"}})
	if auto[0].Width != 6 {
		t.Fatalf("automatic width = %d, want 6: the tab was counted as one rune", auto[0].Width)
	}
}

// The last column's render.Fit branch never calls padTo, so nothing else in
// this file exercises expandTabs there: the test above puts its tab in a
// MIDDLE column, and padTo happens to expand tabs on its own when it fills
// one -- which is why deleting renderCells' own expandTabs call left every
// existing test green, including the one above, and cost only a missing
// ellipsis nothing was watching for. Expanded first, the tab becomes four
// spaces and the ellipsis lands after them; counted raw, it lands one
// character earlier and a literal tab survives into the cut string.
func TestATabInTheLastColumnIsExpandedBeforeTheEllipsis(t *testing.T) {
	cols := resolveColumns([]column{{Name: "a", Width: 4}, {Name: "b"}}, nil)
	// width 11: "key1" (4) + " " (1) + 6 cells left for the last column.
	got := renderCells([]string{"key1", "a\tbcdefghij"}, cols, 11)
	if strings.Contains(got, "\t") {
		t.Fatalf("row = %q, want no tab left in the cut string", got)
	}
	if got != "key1 a    …" {
		t.Fatalf("row = %q, want the tab expanded to four spaces before the ellipsis was placed", got)
	}
}

// Runes, never bytes: a byte count cuts a multi-byte rune in half and puts a
// replacement character on screen.
func TestAMultiByteCellIsCutOnARuneBoundary(t *testing.T) {
	cols := resolveColumns([]column{{Name: "a", Width: 4}, {Name: "b"}}, nil)
	got := renderCells([]string{"ěščřžý", "tail"}, cols, 40)
	if !strings.HasPrefix(got, "ěšč…") {
		t.Fatalf("row = %q, want three runes and the ellipsis", got)
	}
	if strings.ContainsRune(got, '�') {
		t.Fatalf("row = %q carries a replacement rune: a byte count cut through one", got)
	}
}

// An automatic column is as wide as the widest cell in THIS list, which is
// what every screen that sized a column by hand was doing.
func TestAnAutomaticColumnIsSizedToTheWidestCellInTheList(t *testing.T) {
	cols := resolveColumns(demoColumns(), demoRows())
	if cols[1].Width != len("In Progress") {
		t.Fatalf("the sort column is %d wide, want %d", cols[1].Width, len("In Progress"))
	}
	// And a row a screen formatted itself contributes nothing: a long error
	// row must not push every real row off the edge.
	withErr := append(demoRows(), []string{"  error: " + strings.Repeat("x", 90)})
	if got := resolveColumns(demoColumns(), withErr); got[1].Width != len("In Progress") {
		t.Fatalf("the sort column is %d wide, want a one-cell row to be ignored", got[1].Width)
	}
}

// A one-cell row must be ignored for the FIRST column too, not only for one
// further along. The check above appends its error row after two three-cell
// rows and reads column 1 -- but a one-cell row's only cell sits at index 0,
// so `i >= len(row)` alone already excludes it from every column except
// column 0 (index 0 is never >= a length-1 row's length). Column 0 is the
// one case that actually depends on the one-cell check rather than the
// bounds check, so this is the one that would catch the guard being dropped.
func TestAOneCellRowDoesNotWidenTheFirstColumnEither(t *testing.T) {
	rows := [][]string{
		{"short", "y"},
		{"  error: " + strings.Repeat("x", 90)},
	}
	cols := resolveColumns([]column{{Name: "a"}, {Name: "b"}}, rows)
	if cols[0].Width != len("short") {
		t.Fatalf("column 0 is %d wide, want %d: a one-cell row must not widen it either", cols[0].Width, len("short"))
	}
}

// An automatic column must size by RUNES too, not only a declared one:
// TestAMultiByteCellIsCutOnARuneBoundary above passes a Width, so a byte
// count in resolveColumns' own widest-scanning loop is not exposed by
// anything else. Live rather than hypothetical: issueColumns.sort carries an
// assignee's display name and branchColumns.branch carries a branch name, and
// this organisation has Czech display names -- a byte count would size the
// column too wide for the diacritics it actually holds.
func TestAnAutomaticColumnSizesByRunesNotBytes(t *testing.T) {
	multiByte := "Štěpán" // 6 runes, 9 bytes
	cols := resolveColumns([]column{{Name: "a"}, {Name: "b"}},
		[][]string{{multiByte, "x"}})
	if n := len([]rune(multiByte)); cols[0].Width != n {
		t.Fatalf("automatic width = %d, want %d runes: a multi-byte cell must be counted in runes, not bytes", cols[0].Width, n)
	}
}

// An automatic column no row fills is dropped rather than drawn as a column of
// spaces with a separator on each side.
func TestAnEmptyAutomaticColumnIsDropped(t *testing.T) {
	rows := [][]string{{"a", "", "c"}}
	cols := resolveColumns([]column{{Name: "a"}, {Name: "mid"}, {Name: "c"}}, rows)
	if !cols[1].Hidden {
		t.Fatal("a column nothing filled must be hidden rather than rendered blank")
	}
	if got := renderCells(rows[0], cols, 40); got != "a c" {
		t.Fatalf("row = %q, want the empty column gone", got)
	}
}

// Hiding a column removes it and gives its room to the rest. This is the
// capability the sections dashboard overrides per section; nothing in the tree
// hides one yet, so this is the only place it is exercised.
func TestAHiddenColumnIsNotRendered(t *testing.T) {
	cols := demoColumns()
	cols[1].Hidden = true
	resolved := resolveColumns(cols, demoRows())
	got := renderCells(demoRows()[0], resolved, 40)
	if strings.Contains(got, "In Progress") {
		t.Fatalf("row = %q, want the hidden column absent", got)
	}
	if got != "PROJ-100 The first ticket" {
		t.Fatalf("row = %q", got)
	}
}

// A row with one cell is one a screen formatted itself, and is returned
// exactly as it was handed over. That is what lets a screen land on columns
// one at a time, and what keeps every placeholder row working on a screen that
// already has.
func TestAOneCellRowIsRenderedVerbatim(t *testing.T) {
	for _, cols := range [][]column{nil, resolveColumns(demoColumns(), demoRows())} {
		if got := renderCells([]string{"  loading..."}, cols, 40); got != "  loading..." {
			t.Fatalf("row = %q, want it verbatim", got)
		}
	}
	// And a screen with no spec at all keeps its cells run together.
	if got := renderCells([]string{"a", "b"}, nil, 40); got != "ab" {
		t.Fatalf("row = %q", got)
	}
}

// The last column takes the room that is left, and is fitted rather than
// padded: the ellipsis is what tells the reader the title continues, and the
// frame is filled once by View.
func TestTheLastColumnTakesTheRoomThatIsLeft(t *testing.T) {
	cols := resolveColumns(demoColumns(), demoRows())
	got := renderCells(demoRows()[0], cols, 30)
	if n := len([]rune(got)); n != 30 {
		t.Fatalf("row = %q is %d runes, want exactly 30", got, n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("row = %q, want the ellipsis that says the summary continues", got)
	}
}

// A row never exceeds the width it was given, however narrow, and never comes
// back blank. Narrower than the columns before the last, subtracting them goes
// negative and render.Fit answers "" for a non-positive width -- which would
// leave the earlier columns alone on a row still wider than the pane.
func TestARowNeverExceedsAVeryNarrowPane(t *testing.T) {
	cols := resolveColumns(demoColumns(), demoRows())
	for _, width := range []int{1, 2, 5, 8, 12, 16, 17, 20, 26} {
		got := renderCells(demoRows()[0], cols, width)
		if n := len([]rune(got)); n > width {
			t.Errorf("width %d: row is %d runes: %q", width, n, got)
		}
		if strings.TrimSpace(got) == "" {
			t.Errorf("width %d: row rendered blank", width)
		}
	}
}

// A width of zero means no WindowSizeMsg has arrived. The width is unknown,
// not tiny, so nothing is cut and the next size message re-renders every row.
func TestAnUnknownWidthCutsNothing(t *testing.T) {
	cols := resolveColumns(demoColumns(), demoRows())
	got := renderCells(demoRows()[0], cols, 0)
	if !strings.Contains(got, "The first ticket") {
		t.Fatalf("row = %q, want the whole cell before any size is known", got)
	}
}

// The last column is NOT dropped for being empty, and the column before it
// keeps the width it asked for.
//
// This is the one rule in this file that exists because of another rule.
// Dropping an empty automatic column is right in the middle of a row and wrong
// at the end of it: at the end there is no gap to close, and dropping it makes
// the column BEFORE it the last one -- which then takes the room that is left
// instead of its own width. A list would change shape depending on whether its
// rightmost column happened to be empty in this fetch.
//
// Watched failing: with `out[i].Hidden = widest == 0`, the key column below
// renders unpadded at the full width and three of the tests above silently
// stop checking anything.
func TestTheLastColumnIsNotDroppedForBeingEmpty(t *testing.T) {
	cols := resolveColumns([]column{{Name: "key", Width: 8}, {Name: "note"}},
		[][]string{{"PROJ-1", ""}})
	if cols[1].Hidden {
		t.Fatal("the last column was dropped; the one before it is now the last")
	}
	got := renderCells([]string{"PROJ-1", ""}, cols, 40)
	if got != "PROJ-1   " {
		t.Fatalf("row = %q, want the key padded to the eight it asked for", got)
	}
}

// A MinWidth column grows past its floor rather than cutting a longer cell.
// This is the identifier rail a fixed Width broke: an over-long key, id or
// slug is the one cell a reader retypes into a command or a browser, and the
// %-Ns-shaped row this replaced OVERFLOWED rather than truncated -- an
// over-long value pushed the rest of the row right and stayed readable.
// render.Fit(cell, w) truncating it with an ellipsis made it unusable for
// that, on every fixture too short to show it.
func TestAMinWidthColumnGrowsRatherThanCuts(t *testing.T) {
	long := "A-VERY-LONG-PROJECT-KEY-1234"
	cols := resolveColumns([]column{{Name: "key", MinWidth: 8}, {Name: "rest"}},
		[][]string{{"SHORT-1", "a"}, {long, "b"}})
	if cols[0].Width != len([]rune(long)) {
		t.Fatalf("key column is %d wide, want %d: it must grow to the longest key actually in the list", cols[0].Width, len([]rune(long)))
	}
	got := renderCells([]string{long, "b"}, cols, 60)
	if !strings.HasPrefix(got, long+" ") {
		t.Fatalf("row = %q, want the long key intact and followed by its neighbour", got)
	}
	if strings.Contains(got, "…") {
		t.Fatalf("row = %q, an identifier column must never cut with an ellipsis", got)
	}
}

// The floor still lines a list of short identifiers up at the old fixed
// width, which is the other half of the same rail: MinWidth is a floor, not
// merely a suggestion that stops applying once anything else is declared.
func TestAMinWidthColumnStillFloorsShortCells(t *testing.T) {
	cols := resolveColumns([]column{{Name: "key", MinWidth: 8}, {Name: "rest"}},
		[][]string{{"K-1", "a"}, {"K-22", "b"}})
	if cols[0].Width != 8 {
		t.Fatalf("key column is %d wide, want the floor of 8", cols[0].Width)
	}
}

// A MinWidth column is never hidden even when every cell in it is empty: it
// is an identifier, never optional, so an empty fetch must not make it vanish
// out from under the header it lines up with -- unlike a plain automatic
// column, which the row above this one already drops in that case.
func TestAMinWidthColumnIsNeverHiddenWhenEmpty(t *testing.T) {
	cols := resolveColumns([]column{{Name: "key", MinWidth: 8}, {Name: "rest"}},
		[][]string{{"", "a"}})
	if cols[0].Hidden {
		t.Fatal("a MinWidth column must not be hidden, even when every cell in it is empty")
	}
}

// minLastColumn pins where renderCells stops fitting the last cell on its
// own and folds the WHOLE row into one render.Fit instead. Below that
// threshold the two are mathematically identical for any positive room --
// render.Fit(A+B, len(A)+room) is exactly A+render.Fit(B, room) whenever
// room is at least 1 -- so the one room value that actually distinguishes
// them is room == 0 exactly: fitting the whole row there cuts the PRIOR
// column's own last character to make space for the ellipsis, where fitting
// only the last cell to a room of zero returns "" and leaves the prior
// column untouched but says nothing happened. Setting minLastColumn to 0
// passes every other test in this file, because none of them lands on
// room == 0 -- this one is built to.
func TestALastColumnWithNoRoomFoldsIntoTheWholeRowFit(t *testing.T) {
	cols := []column{{Name: "a", Width: 5}, {Name: "b"}}
	// width 6: "abcde" (5) + " " (1) leaves exactly zero room for "tail".
	got := renderCells([]string{"abcde", "tail"}, cols, 6)
	if got != "abcde…" {
		t.Fatalf("row = %q, want the whole row fitted to an ellipsis rather than a silently blank last column", got)
	}
}

// A row with fewer cells than the column spec declares must not panic on
// cells[i], and the row's own last cell -- not the spec's -- becomes the
// effective last column: an earlier column's declared Width is silently
// promoted to "take the room that is left" rather than being cut and padded,
// the same way a Hidden column promotes the one before it. Nothing else in
// this file builds a row shorter than its spec, which is how the bounds
// check guarding cells[i] went unexercised.
func TestARowShorterThanTheSpecPromotesItsOwnLastCell(t *testing.T) {
	cols := []column{{Name: "a", Width: 4}, {Name: "b", Width: 4}, {Name: "c"}}
	got := renderCells([]string{"k1", "verylongstatusvalue"}, cols, 30)
	if strings.Contains(got, "…") {
		t.Fatalf("row = %q, want the row's own last cell to take the room left, not be cut to its declared width", got)
	}
	if !strings.HasSuffix(got, "verylongstatusvalue") {
		t.Fatalf("row = %q, want the second cell shown in full as the promoted last column", got)
	}
}

// A wide character is one rune and two cells, and a column must be measured in
// cells (#154). Counted in runes, a CJK or emoji title came out wider than the
// column it was cut for, and the row wrapped and pushed the screen down a line.
func TestAWideTitleIsCutToItsColumnInCells(t *testing.T) {
	rows := [][]string{{"#1", "日本語のタイトル🎉と説明がとても長いプルリクエスト"}, {"#22", "ascii"}}
	cols := resolveColumns([]column{{}, {}}, rows)
	if cols[0].Width != 3 {
		t.Fatalf("id column width = %d, want 3", cols[0].Width)
	}
	for _, width := range []int{10, 11, 24, 40} {
		for _, row := range rows {
			got := renderCells(row, cols, width)
			if w := render.Width(got); w > width {
				t.Errorf("width %d: %q is %d cells", width, got, w)
			}
		}
	}
	if got := padTo("日本語", 5); render.Width(got) != 5 {
		t.Errorf("padTo(日本語, 5) = %q, %d cells, want 5", got, render.Width(got))
	}
	if got := padTo("日本語", 4); render.Width(got) != 4 {
		t.Errorf("padTo(日本語, 4) = %q, %d cells, want 4 -- a straddling wide rune is dropped and padded", got, render.Width(got))
	}
}

// wrapText measures cells too (#154). Measured in runes, a CJK line wrapped
// to a 20-cell pane came out 40 cells wide, and padTo then cut half of every
// line away with no ellipsis -- text lost rather than a frame out of shape.
func TestWrapTextWrapsWideTextByCellsAndLosesNothing(t *testing.T) {
	text := "日本語のテキストはとても長い説明なので折り返す必要があります 🎉🎉🎉 and some ascii"
	for _, width := range []int{1, 2, 5, 20, 33} {
		lines := wrapText(text, width)
		for _, l := range lines {
			// A one-cell pane cannot hold a two-cell rune; the line then
			// carries that one rune and padTo cuts it.
			if w := render.Width(l); w > width && !(width == 1 && len([]rune(l)) == 1) {
				t.Errorf("width %d: %q is %d cells", width, l, w)
			}
		}
		if got, want := strings.ReplaceAll(strings.Join(lines, ""), " ", ""), strings.ReplaceAll(text, " ", ""); got != want {
			t.Errorf("width %d: wrapping lost text:\n got %q\nwant %q", width, got, want)
		}
	}
}
