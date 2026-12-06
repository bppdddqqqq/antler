package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Rail 12 end to end: the anchor the adapter validated against the real diff
// is the anchor that goes on the wire, and a line the diff does not have is
// refused before any POST is made.
func TestCommentWithALineAnchorPostsTheAnchorRail12Built(t *testing.T) {
	diff, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "pr_diff.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854":      serve(prBody(t, eightReviewers, nil)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/diff": serve(diff),
		"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/comments": serve(
			[]byte(`{"id":9001,"text":"x","version":0,"createdDate":1757000000000,"author":{"name":"a.dev"},"comments":[]}`)),
	})
	// Pick a file and an ADDED line that pr_diff.json really contains; read
	// them off the fixture rather than guessing, so the test is not tied to
	// one payload.
	file, line := firstAddedLine(t, diff)
	if err := h.run(t, prCommentRegistration(), "comment", "854", "-m", "x",
		"--file", file, "--line", strconv.Itoa(line), "--yes"); err != nil {
		t.Fatal(err)
	}
	post := h.one(t, "POST")
	var body struct {
		Anchor struct {
			Path     string `json:"path"`
			Line     int    `json:"line"`
			LineType string `json:"lineType"`
			FileType string `json:"fileType"`
		} `json:"anchor"`
	}
	if err := json.Unmarshal(post.Body, &body); err != nil {
		t.Fatalf("POST body is not JSON: %s", post.Body)
	}
	if body.Anchor.Path != file || body.Anchor.Line != line || body.Anchor.LineType != "ADDED" || body.Anchor.FileType != "TO" {
		t.Fatalf("anchor on the wire is not the one rail 12 built: %+v", body.Anchor)
	}
	if !strings.Contains(h.stdout.String(), "#9001") {
		t.Fatalf("closing line does not name the comment the server created:\n%s", h.stdout.String())
	}

	// The refusal half: a line the diff does not have never reaches the server.
	h2 := newWriteHarness(t, map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854":      serve(prBody(t, eightReviewers, nil)),
		"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/diff": serve(diff),
	})
	err = h2.run(t, prCommentRegistration(), "comment", "854", "-m", "x", "--file", file, "--line", "999999", "--yes")
	if err == nil {
		t.Fatal("a line outside the diff was accepted")
	}
	if n := h2.count("POST"); n != 0 {
		t.Fatalf("%d POSTs were made for a refused anchor; rail 12 refuses BEFORE the prompt", n)
	}
}

// firstAddedLine returns one (path, destination line) pair for an ADDED
// segment in a Bitbucket diff payload.
func firstAddedLine(t *testing.T, raw []byte) (string, int) {
	t.Helper()
	var d struct {
		Diffs []struct {
			Destination struct {
				ToString string `json:"toString"`
			} `json:"destination"`
			Hunks []struct {
				Segments []struct {
					Type  string `json:"type"`
					Lines []struct {
						Destination int `json:"destination"`
					} `json:"lines"`
				} `json:"segments"`
			} `json:"hunks"`
		} `json:"diffs"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	for _, f := range d.Diffs {
		for _, h := range f.Hunks {
			for _, s := range h.Segments {
				if s.Type == "ADDED" && len(s.Lines) > 0 {
					return f.Destination.ToString, s.Lines[0].Destination
				}
			}
		}
	}
	t.Fatal("pr_diff.json has no ADDED line")
	return "", 0
}
