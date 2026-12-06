// Inline-comment anchoring for GitHub, and the rule is measured rather than
// read.
//
// **GitHub is the best-behaved of the three code hosts here, not the worst.**
// An earlier reading of the same measurement concluded the opposite and it was
// wrong; the error is recorded in tests/fixtures/anchor/github-cases.json
// rather than quietly fixed, because it is the more instructive half.
//
// What the measurement actually shows (2026-09-21, real review comments on a
// real pull request, read back to see where each landed):
//
//   - Every single-line anchor resolved EXACTLY as (line, side) semantics say.
//     LEFT line 5 is the old file's line 5; RIGHT line 5 is the new file's;
//     they are different lines and both answers were right. The probe had
//     labelled its cases by intent -- "an added line, with LEFT" -- and a
//     correct answer to a different question read as a defect.
//   - GitHub REFUSES a line outside the hunk, a line beyond the file, an
//     inverted range and a path not in the diff, all with HTTP 422.
//   - It accepts exactly one incoherent thing: a range whose ends are on
//     DIFFERENT sides. That is stored verbatim, spans nothing well-defined,
//     and no server-side check refuses it.
//
// So this file's job is narrower than rail 12's is for Bitbucket, where a
// wrong pairing orphans the comment entirely. Here it is: refuse the
// mixed-side range the server will not, and turn the server's own refusals
// into messages naming the lines that WOULD work, because "could not be
// resolved" tells a person nothing.
//
// The intent hazard is real and is the caller's to manage: a user who says
// "line 5" without saying which side can get the other file's line 5, and
// both are legitimate anchors. That is a question for the CLI's flags, not
// something an adapter can decide.
package githubv3

import (
	"fmt"
	"sort"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// Sides, as GitHub spells them.
const (
	SideLeft  = "LEFT"
	SideRight = "RIGHT"
)

// anchorable reports which sides a diff line may be commented on, measured.
//
// An ADDED line exists only in the new file, so only RIGHT resolves to it.
// A REMOVED line exists only in the old file, so only LEFT does. An unchanged
// line exists in both and either side lands on it.
func anchorable(lineType string) []string {
	switch lineType {
	case "added":
		return []string{SideRight}
	case "removed":
		return []string{SideLeft}
	case "context":
		return []string{SideLeft, SideRight}
	}
	return nil
}

// numberOn is the line number a given side addresses: the new file's for
// RIGHT, the old file's for LEFT. These are the cursors forge.Line documents,
// and reading the wrong one is how an anchor lands a line or two out.
func numberOn(l forge.Line, side string) int {
	if side == SideLeft {
		return l.SourceLine
	}
	return l.DestLine
}

// find locates the diff line a (line, side) pair addresses, and reports
// whether that pair is one GitHub resolves as the caller intends.
// find locates the diff line a (line, side) pair addresses.
//
// Only lines that CONSUME the requested side are candidates, and that ordering
// matters: forge.Line carries a cursor for the side it does not consume too --
// a removed line at old 7 reports DestLine 5, the next new line still waiting
// -- so matching on the number first would find the removed line when asked
// for RIGHT 5 and answer about the wrong one. Filtering by what the line
// consumes is what makes the two sides independent, which is exactly what the
// measurement showed the server doing.
func find(d *forge.Diff, path string, line int, side string) (forge.Line, bool) {
	for _, f := range d.Files {
		if f.Path != path {
			continue
		}
		for _, h := range f.Hunks {
			for _, l := range h.Lines {
				consumes := false
				for _, s := range anchorable(l.Type) {
					if s == side {
						consumes = true
					}
				}
				if !consumes || numberOn(l, side) != line {
					continue
				}
				return l, true
			}
		}
	}
	return forge.Line{}, false
}

// anchorableLines lists the line numbers on `side` that a comment can be
// anchored to, so a refusal can say what WOULD work rather than only what
// did not.
func anchorableLines(d *forge.Diff, path, side string) []int {
	var out []int
	seen := map[int]bool{}
	for _, f := range d.Files {
		if f.Path != path {
			continue
		}
		for _, h := range f.Hunks {
			for _, l := range h.Lines {
				for _, s := range anchorable(l.Type) {
					if s != side {
						continue
					}
					if n := numberOn(l, side); n > 0 && !seen[n] {
						seen[n] = true
						out = append(out, n)
					}
				}
			}
		}
	}
	sort.Ints(out)
	return out
}

func filePaths(d *forge.Diff) []string {
	out := make([]string, 0, len(d.Files))
	for _, f := range d.Files {
		out = append(out, f.Path)
	}
	return out
}

// PrepareAnchor validates an inline-comment anchor against the real diff,
// BEFORE the user is asked to confirm.
//
// It is a separate call from commenting for the reason bitbucketv1's is: a
// refusal has to come before the question, not after it. The three refusals
// come back as typed errors and the caller renders them, because which lines
// are anchorable is a dialogue with a person and an adapter should know
// nothing about a terminal.
//
// Every rule here is measured. GitHub refuses a line outside a hunk, a line
// beyond the file, an inverted range and a path not in the diff on its own --
// those are checked anyway, because "could not be resolved" is a worse message
// than one naming the anchorable lines. What it does NOT refuse, and what this
// therefore must, is a side that does not match the line's kind, and a range
// whose ends are on different sides.
func PrepareAnchor(d *forge.Diff, path string, startLine, line int, startSide, side string) error {
	if d == nil {
		return fmt.Errorf("no diff to anchor against")
	}
	found := false
	for _, f := range d.Files {
		if f.Path == path {
			found = true
			break
		}
	}
	if !found {
		return &forge.FileNotInDiffError{File: path, Available: filePaths(d), Truncated: d.Truncated}
	}
	if side != SideLeft && side != SideRight {
		return &forge.RangeNotAnchorableError{File: path, Why: fmt.Sprintf("side %q is neither LEFT nor RIGHT", side)}
	}
	// A range. GitHub accepts mismatched sides and spans nothing coherent, so
	// this refusal has no server-side counterpart at all.
	if startLine > 0 {
		if startSide == "" {
			startSide = side
		}
		if startSide != side {
			return &forge.RangeNotAnchorableError{File: path, Why: fmt.Sprintf(
				"a range must start and end on the same side of the diff, and this one starts on %s and ends on %s. "+
					"GitHub accepts that and anchors it to neither", startSide, side)}
		}
		if startLine > line {
			return &forge.RangeNotAnchorableError{File: path, Why: fmt.Sprintf(
				"the range starts at %d and ends at %d", startLine, line)}
		}
		if _, ok := find(d, path, startLine, startSide); !ok {
			return &forge.LineNotAnchorableError{
				File: path, Line: startLine, LineType: lineTypeAt(d, path, startLine, startSide),
				Anchorable: anchorableLines(d, path, startSide),
			}
		}
	}
	if _, ok := find(d, path, line, side); !ok {
		return &forge.LineNotAnchorableError{
			File: path, Line: line, LineType: lineTypeAt(d, path, line, side),
			Anchorable: anchorableLines(d, path, side),
		}
	}
	return nil
}

// lineTypeAt reports what kind of line sits at (line, side), for the refusal
// message. "outside the diff" when nothing does -- which is a different
// problem from a wrong side and reads differently.
func lineTypeAt(d *forge.Diff, path string, line int, side string) string {
	if l, _ := find(d, path, line, side); l.Type != "" {
		return l.Type
	}
	for _, f := range d.Files {
		if f.Path != path {
			continue
		}
		for _, h := range f.Hunks {
			for _, l := range h.Lines {
				if numberOn(l, side) == line {
					return l.Type
				}
			}
		}
	}
	return "outside the diff"
}
