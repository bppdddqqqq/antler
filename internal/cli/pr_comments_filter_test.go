package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// prCommentsJSON runs `pr comments --json` against a recorded activity stream
// and decodes what it emitted. It decodes rather than substring-matching
// because the defect this file pins was a document with the wrong CONTENTS and
// a zero exit code: `jq -e .` passed over it, and so would a grep.
func prCommentsJSON(t *testing.T, replay string, argv ...string) []map[string]any {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))
	var out, errOut bytes.Buffer
	base := []string{"pr", "comments", "932", "--project", "OTHER", "--repo", "repo-one", "--json"}
	if code := Execute(append(base, argv...), &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errOut.String())
	}
	var doc struct {
		Threads []map[string]any `json:"threads"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc.Threads == nil {
		t.Fatalf("not the threads document: %v\n%s", err, out.String())
	}
	return doc.Threads
}

// --file and --unresolved used to be read AFTER the --json emit, so --json
// answered with the unfiltered set and exited 0. Nothing said so: a caller
// asking for one file was handed comments on every file. #86.
//
// The fixture has to serve something under no filter, or "the filter worked"
// and "the fixture was empty" are the same observation.
func TestPRCommentsJSONHonoursItsFilters(t *testing.T) {
	t.Run("the fixture serves a thread at all", func(t *testing.T) {
		if got := prCommentsJSON(t, "prcom-real"); len(got) != 1 {
			t.Fatalf("want 1 thread unfiltered, got %d", len(got))
		}
	})

	t.Run("--file keeps a thread on that file", func(t *testing.T) {
		got := prCommentsJSON(t, "prcom-real", "--file", "src/grid.go")
		if len(got) != 1 {
			t.Fatalf("want the thread on src/grid.go, got %d", len(got))
		}
	})

	t.Run("--file drops a thread on another file", func(t *testing.T) {
		if got := prCommentsJSON(t, "prcom-real", "--file", "nosuchfile.go"); len(got) != 0 {
			t.Errorf("--file was ignored: %d thread(s) came back", len(got))
		}
	})

	t.Run("--unresolved drops a resolved thread", func(t *testing.T) {
		// prcom-resolved is prcom-real with the root thread resolved.
		if got := prCommentsJSON(t, "prcom-resolved"); len(got) != 1 || got[0]["resolved"] != true {
			t.Fatalf("the fixture is not a resolved thread: %v", got)
		}
		if got := prCommentsJSON(t, "prcom-resolved", "--unresolved"); len(got) != 0 {
			t.Errorf("--unresolved was ignored: %d thread(s) came back", len(got))
		}
	})
}

// A listing filtered down to nothing marshals as [] and never null. Same
// contract as forge.PullRequest.Reviewers, and for the same reason: an agent's
// `.[]` errors on null but not on an empty array, so a nil slice would turn a
// working filter into a different silent failure.
func TestPRCommentsJSONFilteredToNothingIsAnArrayNotNull(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", "prcom-real"))
	var out, errOut bytes.Buffer
	code := Execute([]string{"pr", "comments", "932", "--project", "OTHER", "--repo", "repo-one",
		"--file", "nosuchfile.go", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errOut.String())
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, out.String())
	}
	if got := string(doc["threads"]); got != "[]" {
		t.Errorf("want threads [], got %q", got)
	}
}

// prCommentsText is prCommentsJSON's other half: the same command without
// --json, because #87 is a defect of the TEXT view first -- `path:0` is what
// a human and an agent both read as a real line number.
func prCommentsText(t *testing.T, replay string, argv ...string) string {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))
	var out, errOut bytes.Buffer
	base := []string{"pr", "comments", "932", "--project", "OTHER", "--repo", "repo-one"}
	if code := Execute(append(base, argv...), &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errOut.String())
	}
	return out.String()
}

// #87. A Bitbucket comment on the FILE carries no line in its commentAnchor
// at all, and the model used to read that absence as zero: the text view
// printed `src/grid.go:0` and --json carried `"line":0`. Both name a line
// that does not exist, and an agent replying to it anchors nowhere -- the
// one class of mistake in this tool that produces no error.
//
// prcom-filelevel is prcom-real with `line` and `lineType` deleted from its
// one commentAnchor, which is what a file-level comment looks like on the
// wire.
func TestAFileLevelCommentNamesNoLine(t *testing.T) {
	t.Run("the text view says so in words", func(t *testing.T) {
		got := prCommentsText(t, "prcom-filelevel")
		if !strings.Contains(got, "src/grid.go  (file comment)") {
			t.Errorf("want a file comment named as one:\n%s", got)
		}
		if strings.Contains(got, "src/grid.go:0") {
			t.Errorf("a line that does not exist was printed:\n%s", got)
		}
	})

	t.Run("--json omits the key rather than emitting zero", func(t *testing.T) {
		got := prCommentsJSON(t, "prcom-filelevel")
		if len(got) != 1 {
			t.Fatalf("want 1 thread, got %d", len(got))
		}
		anchor, ok := got[0]["anchor"].(map[string]any)
		if !ok {
			t.Fatalf("no anchor on the thread: %v", got[0])
		}
		if _, present := anchor["line"]; present {
			t.Errorf("--json carries a line for a file-level anchor: %v", anchor)
		}
		if anchor["file"] != "src/grid.go" {
			t.Errorf("the file was lost: %v", anchor)
		}
	})

	t.Run("a real line is still printed as one", func(t *testing.T) {
		if got := prCommentsText(t, "prcom-real"); !strings.Contains(got, "src/grid.go:42") {
			t.Errorf("a line anchor stopped rendering its line:\n%s", got)
		}
	})
}
