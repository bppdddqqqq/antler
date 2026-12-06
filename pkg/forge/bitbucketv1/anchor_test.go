package bitbucketv1

import (
	"bytes"
	"encoding/json"
	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"os"
	"reflect"
	"testing"

	"github.com/bppdddqqqq/antler/internal/write"
)

type anchorTables struct {
	Payloads map[string]map[string]any `json:"payloads"`
	Index    []struct {
		Payload string                      `json:"payload"`
		Index   map[string]map[string][]int `json:"index"`
	} `json:"index"`
	Hunks []struct {
		Payload string               `json:"payload"`
		Hunks   map[string][][][]any `json:"hunks"`
	} `json:"hunks"`
	Spans []struct {
		Payload   string          `json:"payload"`
		Start     int             `json:"start"`
		StartType string          `json:"startType"`
		End       int             `json:"end"`
		EndType   string          `json:"endType"`
		Span      json.RawMessage `json:"span"`
		Why       *string         `json:"why"`
	} `json:"spans"`
	Anchors []struct {
		Path      string          `json:"path"`
		Line      int             `json:"line"`
		LineType  string          `json:"lineType"`
		Start     *int            `json:"start"`
		StartType *string         `json:"startType"`
		Anchor    json.RawMessage `json:"anchor"`
	} `json:"anchors"`
}

func loadAnchorTables(t *testing.T) anchorTables {
	t.Helper()
	raw, err := os.ReadFile("../../../tests/fixtures/anchor/anchor-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var tables anchorTables
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&tables); err != nil {
		t.Fatal(err)
	}
	return tables
}

// Which lines are anchorable, against what the Python implementation's own _index_diff said for
// the same payload. ADDED and CONTEXT are numbered on the destination and
// REMOVED on the source, and that pairing is the whole of what keeps an anchor
// from landing nowhere.
func TestIndexDiffMatchesThePythonTable(t *testing.T) {
	tables := loadAnchorTables(t)
	if len(tables.Index) < 6 {
		t.Fatalf("only %d payloads in the table", len(tables.Index))
	}
	for _, c := range tables.Index {
		got := indexDiff(tables.Payloads[c.Payload])
		if len(got) != len(c.Index) {
			t.Errorf("%s: indexed %d files, want %d", c.Payload, len(got), len(c.Index))
			continue
		}
		for path, want := range c.Index {
			for lineType, wantLines := range want {
				gotLines := got.lines(path, lineType)
				if len(gotLines) == 0 && len(wantLines) == 0 {
					continue
				}
				if !reflect.DeepEqual(gotLines, wantLines) {
					t.Errorf("%s %s %s: got %v, want %v",
						c.Payload, path, lineType, gotLines, wantLines)
				}
			}
		}
	}
}

// The hunk sequence, in the diff's own order and with both sides' numbers -- and
// with the hunks kept apart, which is what makes a gap visible.
func TestDiffHunksMatchesThePythonTable(t *testing.T) {
	tables := loadAnchorTables(t)
	for _, c := range tables.Hunks {
		got := diffHunks(tables.Payloads[c.Payload])
		if len(got) != len(c.Hunks) {
			t.Errorf("%s: %d files, want %d", c.Payload, len(got), len(c.Hunks))
			continue
		}
		for path, wantHunks := range c.Hunks {
			gotHunks := got[path]
			if len(gotHunks) != len(wantHunks) {
				t.Errorf("%s %s: %d hunks, want %d", c.Payload, path, len(gotHunks), len(wantHunks))
				continue
			}
			for hi := range wantHunks {
				if len(gotHunks[hi]) != len(wantHunks[hi]) {
					t.Errorf("%s %s hunk %d: %d lines, want %d",
						c.Payload, path, hi, len(gotHunks[hi]), len(wantHunks[hi]))
					continue
				}
				for i, wantEntry := range wantHunks[hi] {
					gotEntry := gotHunks[hi][i]
					if s := write.PyJSON([]any{gotEntry.Type, gotEntry.Src, gotEntry.Dst}); s != write.PyJSON(wantEntry) {
						t.Errorf("%s %s hunk %d line %d: got %s, want %s",
							c.Payload, path, hi, i, s, write.PyJSON(wantEntry))
					}
				}
			}
		}
	}
}

// A validated range, or the refusal -- and the refusal's wording, which is what
// tells a reviewer why the range they asked for cannot be anchored.
func TestRangeSpanMatchesThePythonTable(t *testing.T) {
	tables := loadAnchorTables(t)
	if len(tables.Spans) < 10 {
		t.Fatalf("only %d ranges in the table", len(tables.Spans))
	}
	refusals := 0
	for _, c := range tables.Spans {
		path := "src/auth/login.ts"
		hunks := diffHunks(tables.Payloads[c.Payload])[path]
		span, why := rangeSpan(hunks, c.Start, c.StartType, c.End, c.EndType)
		label := c.Payload + ": " + write.PyJSON([]any{c.Start, c.StartType, c.End, c.EndType})
		if c.Why != nil {
			refusals++
			if span != nil {
				t.Errorf("%s: accepted, want refused (%s)", label, *c.Why)
				continue
			}
			if why != *c.Why {
				t.Errorf("%s:\n got %q\nwant %q", label, why, *c.Why)
			}
			continue
		}
		if span == nil {
			t.Errorf("%s: refused (%s), want a span", label, why)
			continue
		}
		if s := write.PyJSON(span); s != write.PyJSON(c.Span) {
			t.Errorf("%s: got %s, want %s", label, s, write.PyJSON(c.Span))
		}
	}
	// A table of accepted ranges only would grade nothing about the rules;
	// most of the risk here is in what has to be refused. Pinned exactly, not
	// just a floor: CLAUDE.md's rail-12 count is a fact about this table, and
	// an edit that quietly changed how many spans refuse would leave that
	// prose wrong with nothing to catch it.
	if refusals != 7 {
		t.Fatalf("the anchor table refuses %d ranges; CLAUDE.md and this test say 7", refusals)
	}
}

// The commentAnchor itself, byte for byte -- including the key order, which is
// the order the payload is sent in.
func TestInlineAnchorMatchesThePythonTable(t *testing.T) {
	tables := loadAnchorTables(t)
	if len(tables.Anchors) < 5 {
		t.Fatalf("only %d anchors in the table", len(tables.Anchors))
	}
	ranged := 0
	for _, c := range tables.Anchors {
		var span *jsonorder.Object
		startType := ""
		if c.StartType != nil {
			startType = *c.StartType
		}
		if c.Start != nil {
			// Re-derive the span rather than reading it back out of the
			// expected anchor, so a wrong span cannot agree with itself.
			hunks := diffHunks(tables.Payloads["mixed"])[c.Path]
			var why string
			endType := c.LineType
			span, why = rangeSpan(hunks, *c.Start, startType, c.Line, endType)
			if span == nil {
				t.Fatalf("the table's own range does not validate: %s", why)
			}
			ranged++
		}
		got := write.PyJSON(inlineAnchor(c.Path, c.Line, c.LineType, c.Start, startType, span))
		if got != write.PyJSON(c.Anchor) {
			t.Errorf("line %d %s:\n got %s\nwant %s", c.Line, c.LineType, got, write.PyJSON(c.Anchor))
		}
	}
	if ranged < 2 {
		t.Fatalf("only %d ranged anchors in the table", ranged)
	}
}

// A range of one line is the single-line shape, not a multilineSpan repeating
// what `line` already says. Two ways of saying it is two ways for them to
// disagree.
func TestARangeOfOneLineHasNoSpan(t *testing.T) {
	a := inlineAnchor("f.ts", 43, "ADDED", nil, "", nil)
	if a.Has("multilineMarker") || a.Has("multilineSpan") {
		t.Fatalf("a single-line anchor carries a range: %s", write.PyJSON(a))
	}
}
