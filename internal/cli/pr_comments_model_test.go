package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// oneCommentsServerPayload is Bitbucket's own /pull-requests/{id}/activities
// shape: one COMMENTED activity, orphaned inline anchor, one reply nested
// under the top comment, plus a non-COMMENTED activity (APPROVED) that must
// not turn into a comment thread.
const oneCommentsServerPayload = `{
  "size": 2, "limit": 100, "isLastPage": true,
  "values": [
    {
      "id": 1, "action": "APPROVED", "user": {"name": "b.dev", "displayName": "B Dev"}
    },
    {
      "id": 2, "action": "COMMENTED",
      "commentAnchor": {
        "path": "src/grid.go", "line": 42, "lineType": "ADDED", "fileType": "TO",
        "orphaned": true
      },
      "comment": {
        "id": 501, "text": "this line moved", "severity": "NORMAL", "state": "OPEN",
        "threadResolved": false, "createdDate": 1757000000000,
        "author": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
        "comments": [
          {
            "id": 502, "text": "fixed", "severity": "NORMAL", "state": "RESOLVED",
            "threadResolved": true, "createdDate": 1757000100000,
            "author": {"name": "b.dev", "displayName": "B Dev", "emailAddress": "b@example.invalid", "active": true},
            "comments": []
          }
        ]
      }
    }
  ]
}`

// TestRunPRCommentsJSONEmitsTheModel is the end-to-end check the retired
// `pr-comments json` parity case would otherwise leave uncovered: that `antler
// pr-comments --json` actually emits the normalised threads document, not
// just that the adapter CAN build one
// (pkg/forge/bitbucket's and pkg/forge/gitlab's own Comments
// tests already grade that in isolation, but neither exercises runPRComments
// itself). Named by dev/parity-cases.json's retiredWhy for the same case --
// task 9's fix round 2 is the reason this test has to actually exist before
// that name is written down, not after.
func TestRunPRCommentsJSONEmitsTheModel(t *testing.T) {
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(oneCommentsServerPayload))
	})
	out := h.run(t, prCommentsRegistration(), "comments", "932", "--json")

	var doc struct {
		Threads []struct {
			ID     int64  `json:"id"`
			Text   string `json:"text"`
			Anchor *struct {
				File     string `json:"file"`
				Line     int    `json:"line"`
				LineType string `json:"lineType"`
				Side     string `json:"side"`
				Orphaned bool   `json:"orphaned"`
			} `json:"anchor"`
			Replies []struct {
				ID   int64  `json:"id"`
				Text string `json:"text"`
			} `json:"replies"`
		} `json:"threads"`
		Truncated *bool `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("--json output did not unmarshal as {threads: []forge.Comment}: %v\noutput: %s", err, out)
	}
	if doc.Truncated == nil || *doc.Truncated {
		t.Errorf("truncated = %v, want false: the one page was the last", doc.Truncated)
	}
	cs := doc.Threads
	if len(cs) != 1 {
		t.Fatalf("got %d comments, want 1 -- the APPROVED activity is not a comment thread: %s", len(cs), out)
	}
	c := cs[0]
	if c.ID != 501 || c.Text != "this line moved" {
		t.Errorf("top comment = %+v, want id 501 %q", c, "this line moved")
	}
	if c.Anchor == nil {
		t.Fatal("Anchor is nil, want the orphaned commentAnchor decoded")
	}
	if !c.Anchor.Orphaned {
		t.Error("Anchor.Orphaned = false, want true -- the source payload's own orphaned is true")
	}
	if c.Anchor.File != "src/grid.go" || c.Anchor.Line != 42 || c.Anchor.LineType != "added" || c.Anchor.Side != "destination" {
		t.Errorf("Anchor = %+v, want {File: src/grid.go, Line: 42, LineType: added, Side: destination}", c.Anchor)
	}
	if len(c.Replies) != 1 || c.Replies[0].ID != 502 || c.Replies[0].Text != "fixed" {
		t.Fatalf("Replies = %+v, want one reply {ID: 502, Text: fixed}", c.Replies)
	}
}

// TestRunPRCommentsSendsTheConfiguredLimit pins the CLI half of the same
// rail pkg/forge/bitbucket's TestCommentsSendsTheConfiguredLimit pins
// at the adapter layer: --limit has to reach the request runPRComments
// makes, in both the model path and the --json-raw escape hatch, not get
// silently dropped the way Task 9's contextLines was before it was fixed.
func TestRunPRCommentsSendsTheConfiguredLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"the model path", []string{"932", "--limit", "5"}},
		{"the json-raw escape hatch", []string{"932", "--limit", "5", "--json-raw"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery string
			h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
				gotQuery = r.URL.RawQuery
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(oneCommentsServerPayload))
			})
			h.run(t, prCommentsRegistration(), "comments", tc.args...)
			if !strings.Contains(gotQuery, "limit=5") {
				t.Errorf("request query = %q, want it to contain %q", gotQuery, "limit=5")
			}
		})
	}
}

// TestRunPRCommentsJSONRawReproducesTheOldRawShape: --json-raw promises
// the Python implementation's own old output, which treated --json and --json-raw
// identically (`emit(acts, a.json or a.json_raw)`) -- a bare array of the
// server's own activity objects, COMMENTED-filtered, not the model. This is
// the Go-side half of what dev/parity.py's active `pr-comments json-raw`
// case grades against the Python implementation directly.
func TestRunPRCommentsJSONRawReproducesTheOldRawShape(t *testing.T) {
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(oneCommentsServerPayload))
	})
	out := h.run(t, prCommentsRegistration(), "comments", "932", "--json-raw")

	var acts []map[string]any
	if err := json.Unmarshal([]byte(out), &acts); err != nil {
		t.Fatalf("--json-raw output did not unmarshal as a bare activities array: %v\noutput: %s", err, out)
	}
	if len(acts) != 1 {
		t.Fatalf("got %d activities, want 1 -- APPROVED must still be filtered out under --json-raw: %s", len(acts), out)
	}
	if acts[0]["action"] != "COMMENTED" {
		t.Errorf("action = %v, want COMMENTED", acts[0]["action"])
	}
	if _, ok := acts[0]["commentAnchor"]; !ok {
		t.Errorf("--json-raw dropped commentAnchor entirely, want the server's own key preserved: %s", out)
	}
}

// pagedActivities answers the activities endpoint with `total` COMMENTED
// activities, newest first, never more than 25 a page, the way a server whose
// page ceiling is below -n does.
func pagedActivities(total int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		limit = min(max(limit, 1), 25)
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		var values []string
		for i := start; i < start+limit && i < total; i++ {
			id := 500 + total - i
			values = append(values, fmt.Sprintf(`{"id": %d, "action": "COMMENTED", "createdDate": 1757000000000,
				"user": {"name": "a.dev"}, "comment": {"id": %d, "text": "c%d", "state": "OPEN",
				"author": {"name": "a.dev", "displayName": "A Dev"}, "createdDate": 1757000000000, "comments": []}}`, id, id, id))
		}
		end := start + len(values)
		next := ""
		if end < total {
			next = fmt.Sprintf(`, "nextPageStart": %d`, end)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"isLastPage": %t%s, "values": [%s]}`, end >= total, next, strings.Join(values, ","))
	}
}

// D3: `pr comments` read one page and never said so, so `--unresolved` could
// answer 0 threads on a busy pull request. Every page is read up to -n, and
// --json says whether -n stopped it before the end.
func TestPRCommentsSaysWhenTheLimitCutTheWalk(t *testing.T) {
	for _, tc := range []struct {
		name      string
		total     int
		limit     string
		threads   int
		truncated bool
	}{
		{"two pages, both read", 40, "100", 40, false},
		{"the limit mid-list", 40, "30", 30, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newModelHarness(t, pagedActivities(tc.total))
			out := h.run(t, prCommentsRegistration(), "comments", "932", "-n", tc.limit, "--json")
			var doc struct {
				Threads   []map[string]any `json:"threads"`
				Truncated *bool            `json:"truncated"`
			}
			if err := json.Unmarshal([]byte(out), &doc); err != nil {
				t.Fatalf("not the threads document: %v\n%s", err, out)
			}
			if len(doc.Threads) != tc.threads || doc.Truncated == nil || *doc.Truncated != tc.truncated {
				t.Fatalf("threads %d truncated %v, want %d and %v:\n%s", len(doc.Threads), doc.Truncated, tc.threads, tc.truncated, out)
			}

			h = newModelHarness(t, pagedActivities(tc.total))
			text := h.run(t, prCommentsRegistration(), "comments", "932", "-n", tc.limit, "--unresolved")
			said := strings.Contains(text, "first "+tc.limit+" read; more exist") &&
				strings.Contains(text, "the oldest threads are not here")
			if said != tc.truncated {
				t.Fatalf("the text says the walk was cut: %v, want %v:\n%s", said, tc.truncated, text)
			}
		})
	}
}
