package bitbucketv1

import (
	"fmt"
	"sort"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
)

// Rail 12: an inline-comment anchor Bitbucket dislikes is not rejected. It is
// accepted, and the comment is silently orphaned -- it exists and hangs
// nowhere. So nothing here trusts a flag: every anchor is validated against the
// pull request's real diff, and the side (`fileType`) is derived rather than
// asked for.
//
// Everything in this file is a pure function over a diff payload, and every one
// of them is graded against a table dumped from the Python implementation's own version
// (dev/dump-anchor.py). Reimplementing a ranged anchor from the API docs is the
// failure this arrangement exists to prevent: multilineMarker, multilineSpan
// and the source/destination arithmetic are three separate things to get wrong,
// and all three fail the same silent way.

// lineTypeSide is the `fileType` each side of the diff is numbered against.
var lineTypeSide = map[string]string{"ADDED": "TO", "CONTEXT": "TO", "REMOVED": "FROM"}

// diffContext is the context the anchor index is fetched with. It is not zero
// deliberately: contextLines=0 returns no CONTEXT segments at all, so the
// CONTEXT bucket came back empty and every `--line-type CONTEXT` was refused.
const diffContext = 3

// anchorLineNumber is a line's anchor number: the destination for ADDED and
// CONTEXT, the source for REMOVED.
//
// Bitbucket pairs the number with a side and does not check them against each
// other, so this pairing is the whole of what keeps an anchor from landing
// nowhere. lineTypeSide encodes the same choice for `fileType`.
func anchorLineNumber(lineType string, ln map[string]any) *int {
	key := "source"
	if lineType == "ADDED" || lineType == "CONTEXT" {
		key = "destination"
	}
	v, ok := ln[key]
	if !ok || v == nil {
		return nil
	}
	n := int(num(v))
	return &n
}

// anchorFilePath is the path a diff entry is indexed under: the destination's,
// falling back to the source's for a deleted file. A file the server describes
// with neither is skipped rather than indexed under "".
//
// Deliberately not diff.go's diffFilePath, which returns "?" in that last case:
// that one is naming a file for a reader, and "?" is a legible label. This one
// is building an index key, and a "?" key would make an unanchorable file look
// anchorable under a name nobody can type.
func anchorFilePath(x map[string]any) string {
	for _, side := range []string{"destination", "source"} {
		if m, ok := x[side].(map[string]any); ok {
			if s := str(m["toString"]); s != "" {
				return s
			}
		}
	}
	return ""
}

// anchorIndex answers "is this line anchorable on this side of this file".
type anchorIndex map[string]map[string]map[int]bool

// indexDiff is the anchorable numbers in a diff payload.
func indexDiff(payload map[string]any) anchorIndex {
	index := anchorIndex{}
	for _, raw := range sliceOf(payload["diffs"]) {
		x, _ := raw.(map[string]any)
		path := anchorFilePath(x)
		if path == "" {
			continue
		}
		buckets, ok := index[path]
		if !ok {
			// All three sides exist for an indexed path even when empty, which
			// is what makes "not anchorable" distinguishable from "not in the
			// diff" at the call site.
			buckets = map[string]map[int]bool{
				"ADDED": {}, "REMOVED": {}, "CONTEXT": {},
			}
			index[path] = buckets
		}
		for _, rawh := range sliceOf(x["hunks"]) {
			h, _ := rawh.(map[string]any)
			for _, rawseg := range sliceOf(h["segments"]) {
				seg, _ := rawseg.(map[string]any)
				t := str(seg["type"])
				bucket, known := buckets[t]
				if !known {
					continue
				}
				for _, rawln := range sliceOf(seg["lines"]) {
					ln, _ := rawln.(map[string]any)
					if n := anchorLineNumber(t, ln); n != nil {
						bucket[*n] = true
					}
				}
			}
		}
	}
	return index
}

// lines are the anchorable numbers for one file and side, sorted, which is the
// order the "anchorable N lines" hint prints them in.
func (ix anchorIndex) lines(path, lineType string) []int {
	out := []int{}
	for n := range ix[path][lineType] {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

func (ix anchorIndex) has(path string) bool { _, ok := ix[path]; return ok }

// paths are the files in the diff, sorted, for the "files that are" listing.
func (ix anchorIndex) paths() []string {
	out := make([]string, 0, len(ix))
	for p := range ix {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// hunkLine is one line of one hunk, with both sides' numbers kept. Either can
// be absent, which a set-based index would have thrown away along with the
// order.
type hunkLine struct {
	Type string
	Src  *int
	Dst  *int
}

// diffHunks is the diff as an ordered sequence per hunk, per file.
//
// indexDiff's sets answer "is this line anchorable" and stop there. A range
// needs order and adjacency, which a set has thrown away -- and it needs the
// hunks kept apart, because "contiguous" has to mean contiguous *in the diff*,
// not merely consecutive numbers with a gap of unchanged file between them.
func diffHunks(payload map[string]any) map[string][][]hunkLine {
	out := map[string][][]hunkLine{}
	for _, raw := range sliceOf(payload["diffs"]) {
		x, _ := raw.(map[string]any)
		path := anchorFilePath(x)
		if path == "" {
			continue
		}
		if _, ok := out[path]; !ok {
			out[path] = [][]hunkLine{}
		}
		for _, rawh := range sliceOf(x["hunks"]) {
			h, _ := rawh.(map[string]any)
			seq := []hunkLine{}
			for _, rawseg := range sliceOf(h["segments"]) {
				seg, _ := rawseg.(map[string]any)
				t := str(seg["type"])
				if lineTypeSide[t] == "" {
					continue
				}
				for _, rawln := range sliceOf(seg["lines"]) {
					ln, _ := rawln.(map[string]any)
					seq = append(seq, hunkLine{t, intOrNil(ln["source"]), intOrNil(ln["destination"])})
				}
			}
			out[path] = append(out[path], seq)
		}
	}
	return out
}

func intOrNil(v any) *int {
	if v == nil {
		return nil
	}
	n := int(num(v))
	return &n
}

// findEndpoint is the (hunk index, position) of a line, or nothing. Numbering
// per anchorLineNumber.
func findEndpoint(hunks [][]hunkLine, number int, lineType string) (int, int, bool) {
	for hi, seq := range hunks {
		for i, l := range seq {
			if l.Type != lineType {
				continue
			}
			n := l.Dst
			if lineType == "REMOVED" {
				n = l.Src
			}
			if n != nil && *n == number {
				return hi, i, true
			}
		}
	}
	return 0, 0, false
}

// rangeSpan is the multilineSpan for a valid range, or nil and the reason it is
// not one.
//
// The rules, in the order a wrong range is most likely to break them:
//
//   - Both endpoints must exist in this file, with the type they were given.
//   - Both must be in the *same hunk*. Line numbers either side of a hunk gap
//     look adjacent and are not: the file between them is not in the diff, and
//     a range across it anchors to something the reviewer never saw.
//   - The start must come first.
//
// The two spans are then read straight off the covered lines. dstSpan comes
// from the lines that exist on the destination side, srcSpan from those that
// exist on the source side -- and srcSpan is left out entirely when there are
// none, which is what the server itself does for a run of pure additions. An
// ADDED line carries a `source` regardless (the position it was inserted at,
// repeated), so folding those in would report a source range the file does not
// have.
func rangeSpan(hunks [][]hunkLine, start int, startType string, end int, endType string) (*jsonorder.Object, string) {
	ah, ai, ok := findEndpoint(hunks, start, startType)
	if !ok {
		return nil, fmt.Sprintf("line %d is not a %s line in this diff", start, startType)
	}
	bh, bi, ok := findEndpoint(hunks, end, endType)
	if !ok {
		return nil, fmt.Sprintf("line %d is not a %s line in this diff", end, endType)
	}
	if ah != bh {
		return nil, fmt.Sprintf("lines %d and %d are not in the same hunk -- a range cannot "+
			"span the unchanged file between them", start, end)
	}
	if ai > bi {
		return nil, fmt.Sprintf("line %d comes before %d in the diff", end, start)
	}

	covered := hunks[ah][ai : bi+1]
	var dst, src []int
	for _, l := range covered {
		if (l.Type == "ADDED" || l.Type == "CONTEXT") && l.Dst != nil {
			dst = append(dst, *l.Dst)
		}
		if (l.Type == "REMOVED" || l.Type == "CONTEXT") && l.Src != nil {
			src = append(src, *l.Src)
		}
	}
	span := jsonorder.New()
	if len(dst) > 0 {
		lo, hi := minMax(dst)
		span.Set("dstSpanStart", lo).Set("dstSpanEnd", hi)
	}
	if len(src) > 0 {
		lo, hi := minMax(src)
		span.Set("srcSpanStart", lo).Set("srcSpanEnd", hi)
	}
	return span, ""
}

func minMax(ns []int) (int, int) {
	lo, hi := ns[0], ns[0]
	for _, n := range ns[1:] {
		if n < lo {
			lo = n
		}
		if n > hi {
			hi = n
		}
	}
	return lo, hi
}

// inlineAnchor is the commentAnchor for a line, or for a range ending on that
// line.
//
// `line`/`lineType` describe the range's END and multilineMarker its start.
// Every anchor observed on the server agrees, and getting it backwards produces
// one the server accepts and then silently orphans.
//
// A range of one line degrades to the single-line shape: one shape per
// situation, never both, or a degenerate multilineSpan becomes a second way of
// saying what `line` already said and a second way for them to disagree.
func inlineAnchor(path string, line int, lineType string, start *int, startType string, span *jsonorder.Object) *jsonorder.Object {
	anchor := jsonorder.New().
		Set("path", path).
		Set("srcPath", path).
		Set("line", line).
		Set("lineType", lineType).
		Set("fileType", lineTypeSide[lineType]).
		Set("diffType", "EFFECTIVE")
	if span != nil {
		anchor.Set("multilineMarker", jsonorder.New().
			Set("startLine", start).
			Set("startLineType", startType))
		anchor.Set("multilineSpan", span)
	}
	return anchor
}
