package githubv3

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// measured is the table produced by posting real review comments to a real
// pull request and reading back where each one ACTUALLY anchored. It is the
// specification, and it is not derived from documentation -- GitHub's document
// describes every field and says nothing about which combinations are wrong.
type measuredTable struct {
	Accepted []struct {
		Case      string `json:"case"`
		Line      int    `json:"line"`
		StartLine int    `json:"start_line"`
		Side      string `json:"side"`
		StartSide string `json:"start_side"`
	} `json:"accepted"`
	// Resolved correctly for the side asked for, which is a DIFFERENT line
	// from the one the probe intended. Both are legitimate anchors.
	OtherSide []struct {
		Case       string `json:"case"`
		Line       int    `json:"line"`
		StartLine  int    `json:"start_line"`
		Side       string `json:"side"`
		StartSide  string `json:"start_side"`
		AnchoredOn string `json:"anchored_on"`
	} `json:"accepted_resolving_to_the_other_side"`
	// The one thing GitHub accepts that is genuinely incoherent.
	Incoherent []struct {
		Case      string `json:"case"`
		Line      int    `json:"line"`
		StartLine int    `json:"start_line"`
		Side      string `json:"side"`
		StartSide string `json:"start_side"`
		Note      string `json:"note"`
	} `json:"accepted_but_incoherent"`
}

func measured(t *testing.T) measuredTable {
	t.Helper()
	raw, err := os.ReadFile("../../../tests/fixtures/anchor/github-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var m measuredTable
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Accepted) == 0 || len(m.OtherSide) == 0 || len(m.Incoherent) == 0 {
		t.Fatal("the measured table is empty; this test would assert nothing")
	}
	return m
}

// probeDiff is the diff the measurement was taken against, as the model.
//
//	old            new
//	1 context      1
//	2 context      2
//	3 REMOVED-A    -
//	4 REMOVED-B    -
//	5 context      3
//	6 context      4
//	7 REMOVED-C    -
//	-              5 ADDED-1
//	-              6 ADDED-2
//	-              7 ADDED-3
//	8..10 context  8..10
func probeDiff() *forge.Diff {
	l := func(t string, src, dst int) forge.Line {
		return forge.Line{Type: t, SourceLine: src, DestLine: dst}
	}
	return &forge.Diff{Files: []forge.FileDiff{{
		Path: "ANCHOR-PROBE.txt",
		Hunks: []forge.Hunk{{
			Header: "@@ -1,10 +1,10 @@",
			Lines: []forge.Line{
				// SourceLine/DestLine follow forge.Line's rule: the line this
				// one consumes on its own side, and on the side it does not
				// consume, the next line still waiting there.
				l("context", 1, 1), l("context", 2, 2),
				l("removed", 3, 3), l("removed", 4, 3),
				l("context", 5, 3), l("context", 6, 4),
				l("removed", 7, 5),
				l("added", 8, 5), l("added", 8, 6), l("added", 8, 7),
				l("context", 8, 8), l("context", 9, 9), l("context", 10, 10),
			},
		}},
	}}}
}

// TestTheAnchorAcceptsWhatTheServerResolvesCorrectly.
func TestTheAnchorAcceptsWhatTheServerResolvesCorrectly(t *testing.T) {
	for _, c := range measured(t).Accepted {
		err := PrepareAnchor(probeDiff(), "ANCHOR-PROBE.txt", c.StartLine, c.Line, c.StartSide, c.Side)
		if err != nil {
			t.Errorf("%s: refused, but the server anchors it correctly: %v", c.Case, err)
		}
	}
}

// TestTheOtherSideIsAValidAnchorNotAnError.
//
// This is the correction. LEFT line 5 and RIGHT line 5 are different lines and
// both are legitimate; the server resolved every one of these exactly as its
// side's numbering says. Refusing them would be refusing a thing that works,
// which is how a validator starts costing more than it saves.
//
// The hazard they represent is one of INTENT -- a user who says "line 5"
// without saying which side gets the other file's line 5 -- and that belongs
// to the CLI's flags, not to an adapter.
func TestTheOtherSideIsAValidAnchorNotAnError(t *testing.T) {
	for _, c := range measured(t).OtherSide {
		if err := PrepareAnchor(probeDiff(), "ANCHOR-PROBE.txt", c.StartLine, c.Line, c.StartSide, c.Side); err != nil {
			t.Errorf("%s: refused, but the server resolves it correctly to %q: %v", c.Case, c.AnchoredOn, err)
		}
	}
}

// TestTheAnchorRefusesTheOneThingTheServerWillNot.
//
// A range whose ends are on different sides is stored verbatim and spans
// nothing well-defined. No server-side check refuses it, so this is the single
// case where a client-side refusal is the only thing there is.
func TestTheAnchorRefusesTheOneThingTheServerWillNot(t *testing.T) {
	for _, c := range measured(t).Incoherent {
		if err := PrepareAnchor(probeDiff(), "ANCHOR-PROBE.txt", c.StartLine, c.Line, c.StartSide, c.Side); err == nil {
			t.Errorf("%s: accepted -- %s", c.Case, c.Note)
		}
	}
}

// A file that is not in the diff refuses by name and says what is there.
func TestAFileNotInTheDiffRefusesAndListsWhatIs(t *testing.T) {
	err := PrepareAnchor(probeDiff(), "NOPE.txt", 0, 5, "", SideRight)
	var fnd *forge.FileNotInDiffError
	if !asFileNotInDiff(err, &fnd) {
		t.Fatalf("want FileNotInDiffError, got %v", err)
	}
	if len(fnd.Available) != 1 || fnd.Available[0] != "ANCHOR-PROBE.txt" {
		t.Errorf("available = %v, should name the file that IS there", fnd.Available)
	}
}

// A refusal names the lines that WOULD work, not only the one that did not.
func TestARefusalNamesTheAnchorableLines(t *testing.T) {
	// Line 99 exists on neither side, which the server also refuses -- but as
	// "could not be resolved", which tells a person nothing.
	err := PrepareAnchor(probeDiff(), "ANCHOR-PROBE.txt", 0, 99, "", SideRight)
	var lna *forge.LineNotAnchorableError
	if !asLineNotAnchorable(err, &lna) {
		t.Fatalf("want LineNotAnchorableError, got %v", err)
	}
	if len(lna.Anchorable) == 0 {
		t.Error("the refusal lists no anchorable line, so it says what failed and not what works")
	}
}

// An inverted range is refused before it reaches the server, which refuses it
// too -- but with "start_position" rather than anything a person can act on.
func TestAnInvertedRangeIsRefused(t *testing.T) {
	if err := PrepareAnchor(probeDiff(), "ANCHOR-PROBE.txt", 7, 5, SideRight, SideRight); err == nil {
		t.Error("an inverted range must be refused")
	}
}

func asFileNotInDiff(err error, out **forge.FileNotInDiffError) bool {
	e, ok := err.(*forge.FileNotInDiffError)
	if ok {
		*out = e
	}
	return ok
}

func asLineNotAnchorable(err error, out **forge.LineNotAnchorableError) bool {
	e, ok := err.(*forge.LineNotAnchorableError)
	if ok {
		*out = e
	}
	return ok
}
