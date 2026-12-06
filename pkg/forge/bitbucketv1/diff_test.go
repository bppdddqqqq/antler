package bitbucketv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// buildDiffPayload is a Bitbucket /pull-requests/{id}/diff response in the
// real shape (internal/cli/bitbucket_diff.go's diffPath/diffCounts/
// printFileDiff, and the recorded tests/fixtures/replay/prdiff*/ fixtures,
// all agree on it), built rather than hand-typed so the line count -- and
// therefore the total byte size -- is an explicit, obvious knob instead of
// something a reader has to add up. serverTruncated is Bitbucket's own
// "truncated", kept independent of the byte cap so a test can tell the two
// truncation sources apart. Panics rather than taking a *testing.T: it only
// ever marshals a map built two lines above, so an error here is a bug in
// this file, not a failing run to report through t.
func buildDiffPayload(path string, lines int, serverTruncated bool) string {
	type rawLine struct {
		Source      int    `json:"source"`
		Destination int    `json:"destination"`
		Line        string `json:"line"`
	}
	ls := make([]rawLine, lines)
	for i := range ls {
		ls[i] = rawLine{Source: i + 1, Destination: i + 1, Line: fmt.Sprintf("synthetic added line number %d", i)}
	}
	doc := map[string]any{
		"fromHash": "synthetic0000", "toHash": "synthetic1111",
		"contextLines": 3, "whitespace": "SHOW",
		"diffs": []any{
			map[string]any{
				"source":      map[string]any{"toString": path},
				"destination": map[string]any{"toString": path},
				"hunks": []any{
					map[string]any{
						"sourceLine": 1, "sourceSpan": lines, "destinationLine": 1, "destinationSpan": lines,
						"segments": []any{
							map[string]any{"type": "ADDED", "lines": ls},
						},
					},
				},
				"truncated":    false,
				"lineComments": []any{},
			},
		},
		"truncated": serverTruncated,
	}
	b, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// bigDiffPayload has 20 lines of ~30 bytes each -- comfortably past a
// 64-byte cap with lines left unread, so the cap's own pre-check (rather
// than merely running out of input) is what stops it. Its OWN truncated is
// false, so TestACappedDiffSetsTruncated is provably exercising the byte
// cap and not the server's flag.
var bigDiffPayload = buildDiffPayload("src/big.ts", 20, false)

// smallDiffPayload is one line, nowhere near even a 64-byte cap let alone
// the 1MiB one TestAnUncappedDiffDoesNotClaimTruncation uses, and its own
// truncated is false too -- so a false Truncated cannot be explained by
// either source accidentally lining up.
var smallDiffPayload = buildDiffPayload("src/small.ts", 1, false)

func TestACappedDiffSetsTruncated(t *testing.T) {
	a, _ := harness(t, bigDiffPayload)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated {
		t.Fatal("a diff cut by the byte cap must set Truncated: both agent documents promise --json carries it")
	}
}

func TestAnUncappedDiffDoesNotClaimTruncation(t *testing.T) {
	a, _ := harness(t, smallDiffPayload)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if d.Truncated {
		t.Fatal("nothing was cut, so Truncated must be false")
	}
}

// sampleDiff is one file with a CONTEXT, a REMOVED and two ADDED lines --
// enough to exercise every branch of the type/line-number mapping in one
// decode, which is all the tests below ask of it: this adapter echoes the
// server's source/destination numbers rather than deriving them, so what
// they check is that each one reaches the right field.
//
// It is hand-built and NOT faithful to how a real server numbers a diff.
// Its ADDED source (11) is the last source line consumed, while its REMOVED
// destination (11) is the next one unconsumed -- two different rules in one
// payload, which no real response mixes -- and its 3/4 spans do not match
// its own 2 source-consuming and 3 destination-consuming lines, which every
// real hunk's do. So do not cite it as evidence of the wire format: the
// recorded traffic under tests/fixtures/replay/prdiff*/ is the authority,
// and forge.Line's doc comment states the rule it agrees on. A previous
// change took these numbers for the server's and put the two adapters into
// visible --json disagreement on the strength of them.
const sampleDiff = `{
  "fromHash": "a", "toHash": "b", "contextLines": 3, "whitespace": "SHOW",
  "diffs": [
    {
      "source": {"toString": "src/domain/preferences/defaults.ts"},
      "destination": {"toString": "src/domain/preferences/defaults.ts"},
      "hunks": [
        {
          "sourceLine": 10, "sourceSpan": 3, "destinationLine": 10, "destinationSpan": 4,
          "segments": [
            {"type": "CONTEXT", "lines": [{"source": 10, "destination": 10, "line": "unchanged"}]},
            {"type": "REMOVED", "lines": [{"source": 11, "destination": 11, "line": "old line"}]},
            {"type": "ADDED",   "lines": [
              {"source": 11, "destination": 11, "line": "new line 1"},
              {"source": 11, "destination": 12, "line": "new line 2"}
            ]}
          ]
        }
      ],
      "truncated": false, "lineComments": []
    }
  ],
  "truncated": false
}`

func TestDiffDecodesHunksAndLinesIntoTheModel(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 3, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 {
		t.Fatalf("Files = %d entries, want 1", len(d.Files))
	}
	fd := d.Files[0]
	if fd.Path != "src/domain/preferences/defaults.ts" || fd.SrcPath != fd.Path {
		t.Errorf("Path = %q, SrcPath = %q", fd.Path, fd.SrcPath)
	}
	if len(fd.Hunks) != 1 {
		t.Fatalf("Hunks = %d entries, want 1", len(fd.Hunks))
	}
	h := fd.Hunks[0]
	if h.Header != "@@ -10,3 +10,4 @@" {
		t.Errorf("Header = %q", h.Header)
	}
	want := []forge.Line{
		{Type: "context", Text: "unchanged", SourceLine: 10, DestLine: 10},
		{Type: "removed", Text: "old line", SourceLine: 11, DestLine: 11},
		{Type: "added", Text: "new line 1", SourceLine: 11, DestLine: 11},
		{Type: "added", Text: "new line 2", SourceLine: 11, DestLine: 12},
	}
	if len(h.Lines) != len(want) {
		t.Fatalf("Lines = %d entries, want %d: %+v", len(h.Lines), len(want), h.Lines)
	}
	for i, wl := range want {
		if h.Lines[i] != wl {
			t.Errorf("Lines[%d] = %+v, want %+v", i, h.Lines[i], wl)
		}
	}
	if d.Truncated {
		t.Error("nothing was truncated")
	}
}

func TestDiffNarrowsToOneFile(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932",
		"src/domain/preferences/defaults.ts", 3, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 {
		t.Fatalf("Files = %d entries, want exactly 1 once narrowed", len(d.Files))
	}
}

// TestDiffFileNotFoundListsWhatIsThere pins FileNotInDiffError: the caller's
// "not in the diff, files that are" message needs the full path list and the
// truncated flag from the SAME fetch, not a second one -- see the error
// type's own doc comment for why a second fetch is not just wasteful but can
// answer a different question than the first.
func TestDiffFileNotFoundListsWhatIsThere(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	_, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "no/such/file.ts", 3, 1<<20)
	if err == nil {
		t.Fatal("want an error for a file not in the diff")
	}
	var notFound *forge.FileNotInDiffError
	if !errors.As(err, &notFound) {
		t.Fatalf("err = %v (%T), want a *forge.FileNotInDiffError", err, err)
	}
	if notFound.File != "no/such/file.ts" {
		t.Errorf("File = %q", notFound.File)
	}
	if len(notFound.Available) != 1 || notFound.Available[0] != "src/domain/preferences/defaults.ts" {
		t.Errorf("Available = %v", notFound.Available)
	}
	if notFound.Truncated {
		t.Error("this payload's own truncated is false")
	}
}

// TestDiffSendsTheGivenContextLines pins the adapter as a pure passthrough
// for contextLines: no 0-or-3 guessing from file inside the adapter any
// more (Ruling 22 of the task 9 fix round moved that decision to
// internal/cli/bitbucket_diff.go's diffContextLines, which is what
// the Python implementation's --context override needs -- the adapter cannot see the flag,
// only the number the caller already resolved it to). Three arbitrary
// values, including one neither 0 nor 3, so this cannot pass by coincidence
// the way asserting only 0-or-3 could.
func TestDiffSendsTheGivenContextLines(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/diff": sampleDiff}, nil)
	for _, cl := range []int{0, 3, 7} {
		if _, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", cl, 1<<20); err != nil {
			t.Fatal(err)
		}
	}
	if len(*asked) != 3 {
		t.Fatalf("asked = %v", *asked)
	}
	for i, cl := range []int{0, 3, 7} {
		want := fmt.Sprintf("contextLines=%d", cl)
		if !strings.Contains((*asked)[i], want) {
			t.Errorf("request %d = %q, want %s", i, (*asked)[i], want)
		}
	}
}

func TestDiffMarshalsWithNoUnexpectedNulls(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 3, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnexpectedNulls(t, *d)
	for _, fd := range d.Files {
		assertNoUnexpectedNulls(t, fd)
		for _, h := range fd.Hunks {
			assertNoUnexpectedNulls(t, h)
		}
	}
}
