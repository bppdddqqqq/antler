package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// oneDiffServerPayload is Bitbucket's own /pull-requests/{id}/diff shape,
// one file with one ADDED line -- enough for runPRDiff to succeed for any
// of the modes exercised below (including --file src/foo.ts, since that
// path is what's here).
const oneDiffServerPayload = `{
  "fromHash": "a", "toHash": "b", "contextLines": 3, "whitespace": "SHOW",
  "diffs": [
    {
      "source": {"toString": "src/foo.ts"},
      "destination": {"toString": "src/foo.ts"},
      "hunks": [
        {"sourceLine": 1, "sourceSpan": 1, "destinationLine": 1, "destinationSpan": 1,
         "segments": [{"type": "ADDED", "lines": [{"source": 1, "destination": 1, "line": "hello"}]}]}
      ],
      "truncated": false, "lineComments": []
    }
  ],
  "truncated": false
}`

// TestRunPRDiffSendsTheContextLinesTheCLIFlagsCompute pins Ruling 22 of the
// task 9 fix round at the layer the regression actually lived in: runPRDiff
// itself, not just the adapter it calls. Before that fix, contextLines was
// guessed inside the adapter from `file != ""` alone, so a bare --full sent
// 0 instead of Python's 3, and --context did nothing at every value -- three
// silent divergences dev/parity.py never saw because no case exercised
// bare --full or --context (see the task report's Finding 1/2). Each case
// here asserts the query bitbucket_diff.go's HTTP client actually sent,
// which is the one place a hardcoded guess or an ignored flag cannot hide.
func TestRunPRDiffSendsTheContextLinesTheCLIFlagsCompute(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"the plain summary asks for no context", nil, "contextLines=0"},
		{"a bare --full asks for code context", []string{"--full"}, "contextLines=3"},
		{"--file asks for code context", []string{"--file", "src/foo.ts"}, "contextLines=3"},
		{"an explicit --context overrides the plain summary's default of 0",
			[]string{"--context", "5"}, "contextLines=5"},
		{"an explicit --context overrides --file's default of 3 too",
			[]string{"--file", "src/foo.ts", "--context", "9"}, "contextLines=9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery string
			h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
				gotQuery = r.URL.RawQuery
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(oneDiffServerPayload))
			})
			h.run(t, prDiffRegistration(), "diff", append([]string{"932"}, tc.args...)...)
			if !strings.Contains(gotQuery, tc.want) {
				t.Errorf("request query = %q, want it to contain %q", gotQuery, tc.want)
			}
		})
	}
}

// TestRunPRDiffJSONEmitsTheModel is the end-to-end check the retired
// `pr-diff --file json` parity case used to be: that `antler pr-diff --json`
// actually emits the normalised forge.Diff document, not just that the
// adapter CAN build one (pkg/forge/bitbucket and pkg/forge/gitlab
// already cover that in isolation). Fix round 2 of the task 9 report: the
// retirement's own `retiredWhy` claimed this test existed before it did --
// this is what makes that claim true, and dev/parity-cases.json names this
// test specifically now. Asserts the same shape dev/parity-cases.json's
// retiredWhy promises: files[0].hunks[0].lines[0] and the top-level
// truncated key, which is the field the whole task exists to protect (see
// TestACappedDiffSetsTruncated at the adapter layer).
func TestRunPRDiffJSONEmitsTheModel(t *testing.T) {
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(oneDiffServerPayload))
	})
	out := h.run(t, prDiffRegistration(), "diff", "932", "--json")

	var d struct {
		Files []struct {
			Path    string `json:"path"`
			SrcPath string `json:"srcPath"`
			Hunks   []struct {
				Header string `json:"header"`
				Lines  []struct {
					Type       string `json:"type"`
					Text       string `json:"text"`
					SourceLine int    `json:"sourceLine"`
					DestLine   int    `json:"destLine"`
				} `json:"lines"`
			} `json:"hunks"`
		} `json:"files"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("--json output did not unmarshal as forge.Diff: %v\noutput: %s", err, out)
	}
	if len(d.Files) != 1 {
		t.Fatalf("files = %d entries, want 1: %s", len(d.Files), out)
	}
	if d.Files[0].Path != "src/foo.ts" || d.Files[0].SrcPath != "src/foo.ts" {
		t.Errorf("files[0].path/srcPath = %q/%q, want \"src/foo.ts\"", d.Files[0].Path, d.Files[0].SrcPath)
	}
	if len(d.Files[0].Hunks) != 1 || d.Files[0].Hunks[0].Header != "@@ -1,1 +1,1 @@" {
		t.Fatalf("files[0].hunks = %+v", d.Files[0].Hunks)
	}
	lines := d.Files[0].Hunks[0].Lines
	if len(lines) != 1 {
		t.Fatalf("files[0].hunks[0].lines = %d entries, want 1: %+v", len(lines), lines)
	}
	want := struct {
		Type       string
		Text       string
		SourceLine int
		DestLine   int
	}{"added", "hello", 1, 1}
	got := lines[0]
	if got.Type != want.Type || got.Text != want.Text || got.SourceLine != want.SourceLine || got.DestLine != want.DestLine {
		t.Errorf("files[0].hunks[0].lines[0] = %+v, want %+v", got, want)
	}
	if d.Truncated {
		t.Error("truncated = true, want false: oneDiffServerPayload's own truncated is false")
	}
}

// TestRunPRDiffFullPrintsTheContextItActuallyUsed pins the header line
// alongside the request: the Python implementation prints the real contextLines number in
// `(context %d)`, and the fixed version's hardcoded `0` (see the task
// report) would have passed every existing parity case silently because
// none of them exercise a bare --full. Real code content matters here too:
// with contextLines=3 actually honoured, --full's hunks carry the model's
// context/added/removed lines, not only the changed ones.
func TestRunPRDiffFullPrintsTheContextItActuallyUsed(t *testing.T) {
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(oneDiffServerPayload))
	})
	out := h.run(t, prDiffRegistration(), "diff", "932", "--full")
	if !strings.Contains(out, "(context 3)") {
		t.Errorf("output = %q, want it to report \"(context 3)\"", out)
	}
}
