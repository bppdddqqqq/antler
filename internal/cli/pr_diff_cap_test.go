package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// prDiffRun runs `pr diff 932` against a recorded corpus and returns stdout
// and the exit code.
//
// prcomment-capped-hit and -miss are the corpora `pr comment --file` past the
// cap was graded with: a whole-PR diff (contextLines=3) Bitbucket truncated
// before src/domain/synthetic-cedar.ts, and that file's per-file diff -- a
// 200 carrying it in -hit, a 404 in -miss. prdiff-changes is prdiff-truncated's
// summary recording plus a changes list written by hand to Bitbucket's
// documented shape (path/srcPath as {toString}, type), not one recorded from a
// server.
func prDiffRun(t *testing.T, replay string, argv ...string) (string, int) {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))
	var out, errOut bytes.Buffer
	base := []string{"pr", "diff", "932", "--project", "OTHER", "--repo", "repo-one"}
	code := Execute(append(base, argv...), &out, &errOut)
	return out.String() + dropSeamNotice(errOut.String()), code
}

const cappedFile = "src/domain/synthetic-cedar.ts"

// #205: --file used to answer "no such file in this diff" for a file the
// capped whole-PR diff merely left out.
func TestPRDiffFileFindsAFilePastTheCap(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		out, code := prDiffRun(t, "prcomment-capped-hit", "--file", cappedFile)
		if code != 0 || strings.Contains(out, "not in the diff") || !strings.Contains(out, "PR #932  "+cappedFile) {
			t.Fatalf("exit %d:\n%s", code, out)
		}
	})
	t.Run("--json", func(t *testing.T) {
		out, code := prDiffRun(t, "prcomment-capped-hit", "--file", cappedFile, "--json")
		if code != 0 {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		var d struct {
			Files []struct {
				Path  string `json:"path"`
				Hunks []any  `json:"hunks"`
			} `json:"files"`
		}
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if len(d.Files) != 1 || d.Files[0].Path != cappedFile || len(d.Files[0].Hunks) == 0 {
			t.Fatalf("files = %+v", d.Files)
		}
	})
	t.Run("--json-raw", func(t *testing.T) {
		out, code := prDiffRun(t, "prcomment-capped-hit", "--file", cappedFile, "--json-raw")
		if code != 0 || !strings.Contains(out, cappedFile) {
			t.Fatalf("exit %d:\n%s", code, out)
		}
	})
	t.Run("a per-file 404 still refuses, saying the list is truncated", func(t *testing.T) {
		out, code := prDiffRun(t, "prcomment-capped-miss", "--file", cappedFile)
		if code == 0 || !strings.Contains(out, "is not in the part of PR #932's diff the server sent") ||
			!strings.Contains(out, "TRUNCATED") || !strings.Contains(out, "a partial list") {
			t.Fatalf("exit %d:\n%s", code, out)
		}
	})
}

// #206: past the cap the summary names every changed file, saying which came
// back without hunks rather than counting them +0 -0 or leaving them out.
func TestPRDiffPastTheCapListsEveryChangedFile(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		out, code := prDiffRun(t, "prdiff-changes")
		if code != 0 {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		for _, want := range []string{
			"PR #932: 4 changed files  (TRUNCATED)",
			"(no hunks)    " + cappedFile,
			"(no hunks)    src/domain/synthetic-spruce.ts",
			"Every changed file is listed",
			"2 of them came back with no hunks",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in:\n%s", want, out)
			}
		}
		if strings.Contains(out, "files are MISSING") {
			t.Errorf("the list is whole, so it must not say files are missing:\n%s", out)
		}
	})
	t.Run("--json", func(t *testing.T) {
		out, code := prDiffRun(t, "prdiff-changes", "--json")
		if code != 0 {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		var d struct {
			Truncated   bool `json:"truncated"`
			FilesListed bool `json:"filesListed"`
			Files       []struct {
				Path         string `json:"path"`
				SrcPath      string `json:"srcPath"`
				HunksMissing bool   `json:"hunksMissing"`
			} `json:"files"`
		}
		// The first value only: prDiffRun hands back stderr after stdout, and
		// a cut diff's note is on stderr (TestPRDiffSaysOnStderrWhenTheServerCutIt).
		if err := json.NewDecoder(strings.NewReader(out)).Decode(&d); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !d.Truncated || !d.FilesListed || len(d.Files) != 4 {
			t.Fatalf("doc = %+v", d)
		}
		missing := map[string]string{}
		for _, f := range d.Files {
			if f.HunksMissing {
				missing[f.Path] = f.SrcPath
			}
		}
		if len(missing) != 2 || missing[cappedFile] != cappedFile ||
			missing["src/domain/synthetic-spruce.ts"] != "src/domain/synthetic-pine.ts" {
			t.Errorf("hunksMissing files = %v", missing)
		}
	})
}
