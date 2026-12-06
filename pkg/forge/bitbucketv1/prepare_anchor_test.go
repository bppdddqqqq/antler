package bitbucketv1

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// entryCut is payload with its first diff entry marked truncated and the
// payload's own top-level flag left as it was: a cut Bitbucket reports on
// one file rather than on the whole answer.
func entryCut(t *testing.T, payload string) string {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal([]byte(payload), &d); err != nil {
		t.Fatal(err)
	}
	d["diffs"].([]any)[0].(map[string]any)["truncated"] = true
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// noDiffs is the per-file endpoint's answer for a path the pull request does
// not change.
const noDiffs = `{"diffs":[],"truncated":false}`

const wanted = "src/wanted.ts"

func prepare(t *testing.T, a *Adapter, req forge.AnchorRequest) (*forge.PreparedAnchor, error) {
	t.Helper()
	return a.PrepareAnchor(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", req)
}

// A Bitbucket Data Center server left files out of a 601-file pull request's
// diff with no `truncated` anywhere to say so, and an anchor on a file that
// was in it was refused. Any miss now asks for the one file first.
func TestAnAnchorOnAFileTheUnflaggedDiffLeftOutIsPrepared(t *testing.T) {
	a, got := capHarness(t, map[string]string{
		"/pull-requests/932/diff":           buildDiffPayload("generated/big.ts", 3, false),
		"/pull-requests/932/diff/" + wanted: buildDiffPayload(wanted, 2, false),
	})
	p, err := prepare(t, a, forge.AnchorRequest{File: wanted, Line: 2, LineType: "ADDED"})
	if err != nil {
		t.Fatalf("err = %v, want the anchor prepared from the per-file diff", err)
	}
	if p.Target != "on src/wanted.ts:2 (ADDED)" {
		t.Errorf("target = %q", p.Target)
	}
	if wire := write.PyJSON(p.Wire()); !strings.Contains(wire, `"path": "src/wanted.ts"`) {
		t.Errorf("anchor = %s", wire)
	}
	if asked(*got, "/diff/src/wanted.ts?contextLines=3") != 1 {
		t.Errorf("asked %v, want one per-file request carrying the anchor's contextLines", *got)
	}
}

// A range on such a file is validated against the per-file payload's hunks:
// the whole-PR payload has none for it, so reading the range there refused
// every range on a file only the per-file diff carried.
func TestARangeOnAFileOnlyThePerFileDiffCarriesIsPrepared(t *testing.T) {
	a, _ := capHarness(t, map[string]string{
		"/pull-requests/932/diff":           buildDiffPayload("generated/big.ts", 3, true),
		"/pull-requests/932/diff/" + wanted: buildDiffPayload(wanted, 4, false),
	})
	p, err := prepare(t, a, forge.AnchorRequest{File: wanted, Line: 1, LineType: "ADDED", LineTo: 3, Given: true})
	if err != nil {
		t.Fatalf("err = %v, want the range prepared", err)
	}
	if wire := write.PyJSON(p.Wire()); !strings.Contains(wire, `"multilineSpan"`) {
		t.Errorf("anchor carries no span: %s", wire)
	}
}

// When the per-file diff does not have the file either, the refusal stands,
// and says whether the whole-PR diff it lists was cut: by the payload's own
// flag, or by one entry's.
func TestAnAnchorNeitherDiffCarriesIsRefusedSayingWhetherTheListWasCut(t *testing.T) {
	for _, c := range []struct {
		name    string
		whole   string
		perFile string
		cut     bool
	}{
		{"a whole diff", buildDiffPayload("generated/big.ts", 3, false), noDiffs, false},
		{"a diff cut at the top", buildDiffPayload("generated/big.ts", 3, true), noDiffs, true},
		{"a diff cut on one entry", entryCut(t, buildDiffPayload("generated/big.ts", 3, false)), noDiffs, true},
		// A failed per-file read is not fatal: the whole-PR answer stands.
		{"a failed per-file read", buildDiffPayload("generated/big.ts", 3, false), "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, got := capHarness(t, map[string]string{
				"/pull-requests/932/diff":           c.whole,
				"/pull-requests/932/diff/" + wanted: c.perFile,
			})
			_, err := prepare(t, a, forge.AnchorRequest{File: wanted, Line: 2, LineType: "ADDED"})
			var notIn *forge.FileNotInDiffError
			if !errors.As(err, &notIn) {
				t.Fatalf("err = %v (%T), want a *forge.FileNotInDiffError", err, err)
			}
			if notIn.Truncated != c.cut {
				t.Errorf("Truncated = %v, want %v", notIn.Truncated, c.cut)
			}
			if len(notIn.Available) != 1 || notIn.Available[0] != "generated/big.ts" {
				t.Errorf("available = %v, want the whole-PR diff's own list", notIn.Available)
			}
			if asked(*got, "/diff/src/wanted.ts") != 1 {
				t.Errorf("asked %v, want the one per-file request before refusing", *got)
			}
		})
	}
}

// A file the whole-PR diff carries costs no second request.
func TestAnAnchorTheWholeDiffCarriesAsksOnce(t *testing.T) {
	a, got := capHarness(t, map[string]string{
		"/pull-requests/932/diff": buildDiffPayload(wanted, 2, false),
	})
	if _, err := prepare(t, a, forge.AnchorRequest{File: wanted, Line: 2, LineType: "ADDED"}); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 {
		t.Errorf("asked %v, want only the whole-PR diff", *got)
	}
}
