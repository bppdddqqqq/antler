package tui

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/markup"
)

// Every case below came across from tests/test_layout.py one for one, with the
// expectation copied rather than reworded -- rewording an expectation is
// changing the specification.
func TestWrapText(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  []string
	}{
		{"short text is one line", "hello", 20, []string{"hello"}},
		{"wraps on a word boundary", "the quick brown fox", 10, []string{"the quick", "brown fox"}},
		{"existing newlines are preserved", "a\nb", 20, []string{"a", "b"}},
		// Jira wiki text uses blank lines as paragraph breaks; losing them
		// turns a description into a wall.
		{"a blank line survives", "a\n\nb", 20, []string{"a", "", "b"}},
		{"a word longer than the width is hard broken", "abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"empty text is no lines", "", 10, nil},
		{"a width of zero does not hang", "abc", 0, nil},
		{"a crlf blank line still breaks the paragraph", "one\r\n\r\ntwo", 40, []string{"one", "", "two"}},
		{"a lone cr splits the line", "a\rb", 40, []string{"a", "b"}},
		// A diff line's number column is whitespace that carries meaning.
		// Re-flowing it on word boundaries collapses "+     40  code" into
		// "+ 40 code" and the whole diff loses its alignment.
		{"a line that fits keeps its internal spacing",
			"+     40  redirect(next)", 60, []string{"+     40  redirect(next)"}},
		{"a line that fits keeps its leading indent", "     done", 60, []string{"     done"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wrapText(tt.in, tt.width)
			if len(got) != len(tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("row %d = %q, want %q (all: %q)", i, got[i], tt.want[i], got)
				}
			}
		})
	}
}

// A CR is not a printable character: padding happens AFTER it and a terminal
// treats it as "cursor to column 0", so the padding overwrites the text and
// the row draws blank. Jira hands us CRLF for every description, and a plain
// split on "\n" keeps the CR on any line short enough not to wrap -- so short
// lines blanked while wrapped ones survived.
func TestACarriageReturnNeverReachesARow(t *testing.T) {
	rows := wrapText("short\r\nalso short\r\n", 40)
	if len(rows) < 2 || rows[0] != "short" || rows[1] != "also short" {
		t.Fatalf("rows = %q", rows)
	}
	for _, r := range rows {
		if strings.Contains(r, "\r") {
			t.Fatalf("a CR reached a row: %q", r)
		}
	}
}

// A nested comment reply must stay nested when it wraps, not snap back to
// column zero.
func TestAWrappedLineCarriesItsIndentOntoContinuations(t *testing.T) {
	out := wrapText("    "+strings.Repeat("word ", 20), 24)
	if len(out) <= 1 {
		t.Fatalf("expected more than one line, got %q", out)
	}
	for _, line := range out {
		if !strings.HasPrefix(line, "    ") {
			t.Errorf("continuation lost its indent: %q", line)
		}
		if len([]rune(line)) > 24 {
			t.Errorf("line is %d runes: %q", len([]rune(line)), line)
		}
	}
}

func TestAnOverlongWordIsBrokenWithinTheIndent(t *testing.T) {
	out := wrapText("  "+strings.Repeat("x", 20), 10)
	var joined string
	for _, line := range out {
		if !strings.HasPrefix(line, "  ") {
			t.Errorf("line lost its indent: %q", line)
		}
		if len([]rune(line)) > 10 {
			t.Errorf("line is %d runes: %q", len([]rune(line)), line)
		}
		joined += strings.TrimSpace(line)
	}
	if joined != strings.Repeat("x", 20) {
		t.Fatalf("the word lost characters: %q", joined)
	}
}

func TestAnIndentWiderThanThePaneDoesNotHang(t *testing.T) {
	out := wrapText(strings.Repeat(" ", 30)+"hello there world", 10)
	for _, line := range out {
		if len([]rune(line)) > 10 {
			t.Errorf("line is %d runes: %q", len([]rune(line)), line)
		}
	}
}

func TestClampScroll(t *testing.T) {
	tests := []struct {
		name                         string
		selected, top, height, total int
		want                         int
	}{
		{"selection already visible leaves top alone", 3, 0, 10, 20, 0},
		{"scrolling down past the bottom pulls top down", 10, 0, 10, 20, 1},
		{"scrolling up above the top pulls top up", 2, 5, 10, 20, 2},
		{"top never goes negative", 0, 0, 10, 3, 0},
		{"a list shorter than the pane pins top to zero", 2, 1, 10, 3, 0},
		{"an empty list is top zero", 0, 0, 10, 0, 0},
		{"a zero height pane does not divide by zero", 5, 0, 0, 20, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampScroll(tt.selected, tt.top, tt.height, tt.total); got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestVisibleSlice(t *testing.T) {
	rows := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}
	if got := visibleSlice(rows, 5, 3); len(got) != 3 || got[0] != 5 || got[2] != 7 {
		t.Fatalf("got %v, want [5 6 7]", got)
	}
	short := []int{0, 1, 2, 3}
	if got := visibleSlice(short, 2, 10); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("got %v, want [2 3]", got)
	}
}

func TestPadTo(t *testing.T) {
	if got := padTo("ab", 5); got != "ab   " {
		t.Fatalf("padTo(\"ab\", 5) = %q", got)
	}
	if got := padTo("abcdefg", 5); got != "abcde" {
		t.Fatalf("padTo(\"abcdefg\", 5) = %q", got)
	}
	if got := padTo("", 3); got != "   " {
		t.Fatalf("padTo(\"\", 3) = %q", got)
	}
}

// wrapMarkup replicates a source row's style across every row it wraps to.
// Deriving a continuation's style from its own text would look at an indent
// rather than at the heading it belongs to, and mis-style every row but the
// first.
func TestWrapMarkupCarriesTheStyleOntoEveryContinuation(t *testing.T) {
	rows := []markup.Row{{Text: strings.Repeat("word ", 20), Style: "heading"}}
	got := wrapMarkup(rows, 24)
	if len(got) <= 1 {
		t.Fatalf("expected the row to wrap, got %d rows", len(got))
	}
	for i, r := range got {
		if r.Style != "heading" {
			t.Fatalf("row %d has style %q, want the source row's", i, r.Style)
		}
	}
}

// A blank source row yields one blank output row. wrapText("") is no lines at
// all, which would swallow the paragraph break AND shift every style after it
// up by one.
func TestABlankSourceRowStillOccupiesARow(t *testing.T) {
	got := wrapMarkup([]markup.Row{
		{Text: "a", Style: "heading"},
		{Text: "", Style: ""},
		{Text: "b", Style: "body"},
	}, 40)
	if len(got) != 3 {
		t.Fatalf("got %d rows, want 3: %+v", len(got), got)
	}
	if got[1].Text != "" || got[2].Style != "body" {
		t.Fatalf("the blank row was swallowed and the styles shifted: %+v", got)
	}
}

// TestWrapTextMatchesTheTableDumpedFromPython grades this port against
// the Python TUI's own output rather than against a hand-written expectation.
//
// That is the rule CLAUDE.md states for a pure function: the risk is a shape
// both implementations agree about while neither matches Python. The cases
// above were written by reading the Python source, which is exactly the
// reading this table checks.
func TestWrapTextMatchesTheTableDumpedFromPython(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/tui/wrap-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text  string   `json:"text"`
		Width int      `json:"width"`
		Want  []string `json:"want"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("only %d cases in the table; it is meant to be the whole dump", len(cases))
	}
	for _, c := range cases {
		got := wrapText(c.Text, c.Width)
		if len(got) != len(c.Want) {
			t.Errorf("wrapText(%q, %d) gave %d rows %q, want %d %q",
				c.Text, c.Width, len(got), got, len(c.Want), c.Want)
			continue
		}
		for i := range got {
			if got[i] != c.Want[i] {
				t.Errorf("wrapText(%q, %d) row %d = %q, want %q",
					c.Text, c.Width, i, got[i], c.Want[i])
			}
		}
	}
}

// oneLine is the one decision about what a server's text may put on a line.
func TestOneLineKeepsTextOnOneLineAndDisarmsControls(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain", "plain"},
		{"a\r\nb", "a b"},
		{"a\nb\rc", "a b c"},
		{"a\tb", "a    b"},
		{"a\x1b[2Jb", "a�[2Jb"},
		{"bell\a", "bell�"},
		{"del\x7f", "del�"},
		{"wide 日本", "wide 日本"},
	} {
		if got := oneLine(tc.in); got != tc.want {
			t.Errorf("oneLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A bidi override in a title would reorder it on screen, and ansi widths count
// it as zero cells, so a padded row would be misaligned in terminals that
// apply bidi. It becomes one visible cell instead; emoji ZWJ sequences stay.
func TestOneLineNeutralisesBidiAndKeepsEmojiSequences(t *testing.T) {
	got := oneLine("Fix‮gnirts")
	if got != "Fix�gnirts" {
		t.Fatalf("oneLine = %q", got)
	}
	if w := render.Width(got); w != 10 {
		t.Errorf("width = %d, want 10 (one cell for the placeholder)", w)
	}
	if got := padTo(oneLine("‮"), 5); render.Width(got) != 5 {
		t.Errorf("padded row width = %d, want 5", render.Width(got))
	}
	emoji := "\U0001F468‍\U0001F469‍\U0001F467 ❤️"
	if got := oneLine(emoji); got != emoji {
		t.Errorf("oneLine changed the emoji sequence: %q", got)
	}
}

// A row whose last column wraps continues under that column, its head kept
// as written (P4-D's F): "Branch   walk/oak-parser →" / "main" at 60
// columns collapsed the padding that lines a detail's values up and sent the
// value's last word to column zero, where it read as a label.
func TestAWrappedRowsContinuationIndentsToItsColumn(t *testing.T) {
	rows := fieldRows([]field{{"Branch", "walk/oak-parser → main"}, {"Updated", "3h ago"}})
	got := wrapMarkup(rows, 26)
	want := []string{
		"Branch   walk/oak-parser →",
		"         main",
		"Updated  3h ago",
	}
	if len(got) != len(want) {
		t.Fatalf("wrapped to %q, want %q", rowsText(got), want)
	}
	for i := range want {
		if got[i].Text != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i].Text, want[i])
		}
	}

	// Gaps inside the column stay as they were on a line that keeps them.
	if got := wrapHanging("  failure  lint  2 problems found in parse.go", 30, 11); !reflect.DeepEqual(got,
		[]string{"  failure  lint  2 problems", "           found in parse.go"}) {
		t.Errorf("a check row wrapped to %q", got)
	}
	// Too little room right of the hang: the row wraps from its own indent
	// as ever, rather than stacking a word a line in a sliver.
	if got := wrapHanging("Branch   walk/oak-parser → main", 16, 9); !reflect.DeepEqual(got, wrapText("Branch   walk/oak-parser → main", 16)) {
		t.Errorf("a hang with no room wrapped to %q", got)
	}
	// A tab between words is a space when they share a line: kept, it is four
	// cells drawn and one counted, and the line runs past the pane.
	if got := wrapHanging("Name     one\ttwo three four five six", 24, 9); !reflect.DeepEqual(got,
		[]string{"Name     one two three", "         four five six"}) {
		t.Errorf("a tab in a hanging row wrapped to %q", got)
	}
	// A head that is not a column -- a label wider than the hang -- is no
	// column to hang from.
	if got := wrapHanging("Longlabel value that wraps here", 20, 4); !reflect.DeepEqual(got, wrapText("Longlabel value that wraps here", 20)) {
		t.Errorf("a hang inside a word wrapped to %q", got)
	}
}
