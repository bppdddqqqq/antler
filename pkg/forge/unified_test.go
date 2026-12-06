// These three tests moved here with the parser they exercise. They were
// gitlabv4's, and they are the characterisation that made lifting the parser a
// claim rather than a hope: they pass unchanged across the move.
package forge

import (
	"testing"
)

func TestParseUnifiedDiffTracksSourceAndDestinationCursorsPerLineType(t *testing.T) {
	diff := "@@ -5,2 +5,3 @@\n context\n-removed\n+added 1\n+added 2\n"
	hunks, capped := ParseUnifiedDiff(diff, 0, new(int64))
	if capped {
		t.Fatal("maxBytes 0 means no cap")
	}
	if len(hunks) != 1 {
		t.Fatalf("hunks = %d, want 1", len(hunks))
	}
	want := []Line{
		{Type: "context", Text: "context", SourceLine: 5, DestLine: 5},
		{Type: "removed", Text: "removed", SourceLine: 6, DestLine: 6},
		{Type: "added", Text: "added 1", SourceLine: 7, DestLine: 6},
		{Type: "added", Text: "added 2", SourceLine: 7, DestLine: 7},
	}
	got := hunks[0].Lines
	if len(got) != len(want) {
		t.Fatalf("lines = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, wl := range want {
		if got[i] != wl {
			t.Errorf("line[%d] = %+v, want %+v", i, got[i], wl)
		}
	}
}
func TestParseUnifiedDiffIgnoresTheNoNewlineMarker(t *testing.T) {
	diff := "@@ -1,1 +1,1 @@\n-old\n+new\n\\ No newline at end of file\n"
	hunks, _ := ParseUnifiedDiff(diff, 0, new(int64))
	if len(hunks) != 1 || len(hunks[0].Lines) != 2 {
		t.Fatalf("hunks = %+v", hunks)
	}
}

// TestParseUnifiedDiffTreatsAnInteriorEmptyElementAsAnEmptyContextLine pins
// the fix for a real bug: the old code matched raw == "" everywhere, not
// only at the trailing element strings.Split leaves after diff's final
// newline, so an interior "" (real for git only via an intermediary that
// strips a context line's leading space) skipped both cursor increments and
// silently shifted every subsequent line's number down by one. The fix
// tells the two apart by position (index == len(parts)-1), not content, so
// this diff -- with a blank line in the middle of the hunk, not at the end
// -- must consume a source and a destination line like any other context
// line rather than being dropped.
func TestParseUnifiedDiffTreatsAnInteriorEmptyElementAsAnEmptyContextLine(t *testing.T) {
	diff := "@@ -1,3 +1,4 @@\n line one\n\n line two\n+added\n"
	hunks, capped := ParseUnifiedDiff(diff, 0, new(int64))
	if capped {
		t.Fatal("maxBytes 0 means no cap")
	}
	if len(hunks) != 1 {
		t.Fatalf("hunks = %d, want 1", len(hunks))
	}
	want := []Line{
		{Type: "context", Text: "line one", SourceLine: 1, DestLine: 1},
		{Type: "context", Text: "", SourceLine: 2, DestLine: 2},
		{Type: "context", Text: "line two", SourceLine: 3, DestLine: 3},
		{Type: "added", Text: "added", SourceLine: 4, DestLine: 4},
	}
	got := hunks[0].Lines
	if len(got) != len(want) {
		t.Fatalf("lines = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, wl := range want {
		if got[i] != wl {
			t.Errorf("line[%d] = %+v, want %+v", i, got[i], wl)
		}
	}
}
