package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// A pull request's diff that the server cut short without its flag, or on
// one entry only, read as the whole: an anchor on a file in it was refused,
// and `pr diff` listed some files with nothing to say there were more. These
// grade what the command says about it, against a fake Bitbucket.

const cutPR = "/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854"

// bbDiff is a Bitbucket diff payload of one file with ADDED lines 1..lines.
// top is the payload's own `truncated`; entry is the file's.
func bbDiff(t *testing.T, path string, lines int, top, entry bool) []byte {
	t.Helper()
	ls := make([]map[string]any, lines)
	for i := range ls {
		ls[i] = map[string]any{"source": i + 1, "destination": i + 1, "line": fmt.Sprintf("synthetic line %d", i+1)}
	}
	b, err := json.Marshal(map[string]any{
		"diffs": []any{map[string]any{
			"source":      map[string]any{"toString": path},
			"destination": map[string]any{"toString": path},
			"hunks": []any{map[string]any{
				"sourceLine": 1, "sourceSpan": lines, "destinationLine": 1, "destinationSpan": lines,
				"segments": []any{map[string]any{"type": "ADDED", "lines": ls}},
			}},
			"truncated": entry,
		}},
		"truncated": top,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var noFileDiffs = []byte(`{"diffs":[],"truncated":false}`)

// The brief's own two cases, end to end: the whole-PR diff lacks the file
// and carries no flag while the one-file diff has it, so the comment is
// posted on the line asked for.
func TestAnAnchorOnAFileAnUnflaggedDiffLeftOutIsPosted(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET " + cutPR:                         serve(prBody(t, eightReviewers, nil)),
		"GET " + cutPR + "/diff":               serve(bbDiff(t, "generated/big.ts", 3, false, false)),
		"GET " + cutPR + "/diff/src/wanted.ts": serve(bbDiff(t, "src/wanted.ts", 2, false, false)),
		"POST " + cutPR + "/comments": serve(
			[]byte(`{"id":9001,"text":"x","version":0,"createdDate":1757000000000,"author":{"name":"a.dev"},"comments":[]}`)),
	})
	if err := h.run(t, prCommentRegistration(), "comment", "854", "-m", "x",
		"--file", "src/wanted.ts", "--line", "2", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, h.stdout.String())
	}
	var body struct {
		Anchor struct {
			Path string `json:"path"`
			Line int    `json:"line"`
		} `json:"anchor"`
	}
	if err := json.Unmarshal(h.one(t, "POST").Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Anchor.Path != "src/wanted.ts" || body.Anchor.Line != 2 {
		t.Errorf("anchor = %+v", body.Anchor)
	}
}

// Neither diff has it: refused before anything is posted, and when the
// whole-PR diff was cut the files listed are called a partial list -- what
// the server sent -- not the diff.
func TestAnAnchorRefusalCallsACutListPartial(t *testing.T) {
	for _, c := range []struct {
		name     string
		whole    []byte
		partial  bool
		wantText []string
	}{
		{"cut by the payload", bbDiff(t, "generated/big.ts", 3, true, false), true,
			[]string{"'src/wanted.ts' is not in the part of PR #854's diff the server sent.",
				"The server TRUNCATED the diff; a partial list of the files it did send:",
				"  generated/big.ts", "may well be in the pull request", "general comment"}},
		{"cut on one entry", bbDiff(t, "generated/big.ts", 3, false, true), true,
			[]string{"is not in the part of PR #854's diff the server sent.", "a partial list"}},
		{"whole", bbDiff(t, "generated/big.ts", 3, false, false), false,
			[]string{"'src/wanted.ts' is not in the diff of PR #854. Files that are:", "  generated/big.ts"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newWriteHarness(t, map[string]http.HandlerFunc{
				"GET " + cutPR:                         serve(prBody(t, eightReviewers, nil)),
				"GET " + cutPR + "/diff":               serve(c.whole),
				"GET " + cutPR + "/diff/src/wanted.ts": serve(noFileDiffs),
			})
			err := h.run(t, prCommentRegistration(), "comment", "854", "-m", "x",
				"--file", "src/wanted.ts", "--line", "2", "--yes")
			if err == nil {
				t.Fatal("an anchor on a file neither diff carries was accepted")
			}
			out := h.stdout.String()
			for _, want := range c.wantText {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in:\n%s", want, out)
				}
			}
			if got := strings.Contains(out, "partial"); got != c.partial {
				t.Errorf("says partial = %v, want %v:\n%s", got, c.partial, out)
			}
			if n := h.count("POST"); n != 0 {
				t.Errorf("%d POSTs for a refused anchor", n)
			}
		})
	}
}

// `pr diff --file` refuses with the same words for the list, and its own
// ending.
func TestPRDiffFileRefusalCallsACutListPartial(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET " + cutPR + "/diff":               serve(bbDiff(t, "generated/big.ts", 3, false, true)),
		"GET " + cutPR + "/diff/src/wanted.ts": serve(noFileDiffs),
	})
	if err := h.run(t, prDiffRegistration(), "diff", "854", "--file", "src/wanted.ts"); err == nil {
		t.Fatal("want a refusal")
	}
	out := h.stdout.String()
	for _, want := range []string{"is not in the part of PR #854's diff the server sent.",
		"a partial list", "  generated/big.ts", "No flag lifts the cut."} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Bitbucket") {
		t.Errorf("the refusal names a host; every host's cut is said in the same words:\n%s", out)
	}
}

// When the server cut the diff, `pr diff` says so on stderr in every output
// mode -- a --json document on stdout cannot carry the sentence, and a
// program counting files is the reader it misleads -- with how to read one
// file. A whole diff says nothing there.
func TestPRDiffSaysOnStderrWhenTheServerCutIt(t *testing.T) {
	const note = "antler: PR #854's diff came back cut short"
	for _, c := range []struct {
		name string
		diff []byte
		args []string
		want bool
	}{
		{"cut on one entry", bbDiff(t, "generated/big.ts", 3, false, true), nil, true},
		{"cut on one entry, --json", bbDiff(t, "generated/big.ts", 3, false, true), []string{"--json"}, true},
		{"cut on one entry, --json-raw", bbDiff(t, "generated/big.ts", 3, false, true), []string{"--json-raw"}, true},
		{"cut on one entry, --full", bbDiff(t, "generated/big.ts", 3, false, true), []string{"--full"}, true},
		{"whole", bbDiff(t, "generated/big.ts", 3, false, false), nil, false},
		{"whole, --json-raw", bbDiff(t, "generated/big.ts", 3, false, false), []string{"--json-raw"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newWriteHarness(t, map[string]http.HandlerFunc{
				"GET " + cutPR + "/diff": serve(c.diff),
			})
			if err := h.run(t, prDiffRegistration(), "diff", append([]string{"854"}, c.args...)...); err != nil {
				t.Fatalf("%v\n%s", err, h.stderr.String())
			}
			errOut := h.stderr.String()
			if got := strings.Contains(errOut, note); got != c.want {
				t.Fatalf("stderr says the cut = %v, want %v:\n%s", got, c.want, errOut)
			}
			if c.want && !strings.Contains(errOut, "antler pr diff 854 --file <path>") {
				t.Errorf("the note does not say how to read one file:\n%s", errOut)
			}
			if strings.Contains(h.stdout.String(), note) {
				t.Errorf("the note reached stdout:\n%s", h.stdout.String())
			}
		})
	}
	// The summary's own TRUNCATED block names no host: GitHub and GitLab reach
	// it too, at a page, where "Bitbucket capped this payload" is untrue.
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET " + cutPR + "/diff": serve(bbDiff(t, "generated/big.ts", 3, false, true)),
	})
	if err := h.run(t, prDiffRegistration(), "diff", "854"); err != nil {
		t.Fatal(err)
	}
	if out := h.stdout.String(); !strings.Contains(out, "TRUNCATED: the server cut this diff short") ||
		strings.Contains(out, "Bitbucket") {
		t.Errorf("summary:\n%s", out)
	}

	// --json carries it as the document's own truncated, too.
	h = newWriteHarness(t, map[string]http.HandlerFunc{
		"GET " + cutPR + "/diff": serve(bbDiff(t, "generated/big.ts", 3, false, true)),
	})
	if err := h.run(t, prDiffRegistration(), "diff", "854", "--json"); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &d); err != nil || !d.Truncated {
		t.Errorf("--json truncated = %v (%v):\n%s", d.Truncated, err, h.stdout.String())
	}
}

// --json-raw's own --file fallback follows the model path's: a file the
// entry-cut diff lacks is read from the per-file endpoint and emitted.
func TestPRDiffRawFileReadsPastACutOnOneEntry(t *testing.T) {
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET " + cutPR + "/diff":               serve(bbDiff(t, "generated/big.ts", 3, false, true)),
		"GET " + cutPR + "/diff/src/wanted.ts": serve(bbDiff(t, "src/wanted.ts", 2, false, false)),
	})
	if err := h.run(t, prDiffRegistration(), "diff", "854", "--file", "src/wanted.ts", "--json-raw"); err != nil {
		t.Fatalf("%v\n%s", err, h.stdout.String())
	}
	if !strings.Contains(h.stdout.String(), `"src/wanted.ts"`) {
		t.Errorf("stdout:\n%s", h.stdout.String())
	}
}
