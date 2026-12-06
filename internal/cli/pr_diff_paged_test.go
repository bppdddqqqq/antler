package cli

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// replayRecording is one file of a replay corpus, in the shape
// tests/fixtures/replay-* hold: the status, the headers and the body.
func replayRecording(t *testing.T, headers map[string]string, body any) []byte {
	t.Helper()
	h := map[string]string{"Content-Type": "application/json; charset=utf-8"}
	for k, v := range headers {
		h[k] = v
	}
	raw, err := json.Marshal(map[string]any{"status": 200, "headers": h, "body": body})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// stillCutGitHub is pull request 77 of the GitHub corpus's repo-one as GitHub
// would answer one past its 3,000-file cap: thirty full pages of files, the
// last naming no next page, and the pull request counting 3,412.
func stillCutGitHub(t *testing.T) map[string][]byte {
	t.Helper()
	const base = "GET_repos_walk-org_repo-one_pulls_77_"
	out := map[string][]byte{
		base + ".json": replayRecording(t, nil, map[string]any{
			"number": 77, "state": "open", "title": "Synthetic sweep", "head": map[string]any{"sha": "d4d4"},
			"changed_files": 3412,
		}),
	}
	for page := 1; page <= 30; page++ {
		var files []map[string]any
		for i := 0; i < 100; i++ {
			files = append(files, map[string]any{
				"filename": fmt.Sprintf("sweep/p%02d/f%03d.go", page, i),
				"patch":    "@@ -1,1 +1,2 @@\n line\n+added\n",
			})
		}
		headers := map[string]string{}
		key := base + "files_per_page=100.json"
		if page > 1 {
			key = fmt.Sprintf("%sfiles_page=%d&per_page=100.json", base, page)
		}
		if page < 30 {
			headers["Link"] = fmt.Sprintf(`<https://api.github.com/x?page=%d>; rel="next"`, page+1)
		}
		out[key] = replayRecording(t, headers, files)
	}
	return out
}

// stillCutGitLab is merge request 77 of the GitLab corpus's repo-one still
// naming a next page where the walk stops, thirty pages in, with GitLab's
// count of 3,412.
func stillCutGitLab(t *testing.T) map[string][]byte {
	t.Helper()
	const base = "GET_api_v4_projects_walk-group%2Frepo-one_merge_requests_77_diffs_"
	out := map[string][]byte{}
	for page := 1; page <= 30; page++ {
		var list []map[string]any
		for i := 0; i < 100; i++ {
			p := fmt.Sprintf("sweep/p%02d/f%03d.go", page, i)
			list = append(list, map[string]any{"old_path": p, "new_path": p, "diff": "@@ -0,0 +1,1 @@\n+added\n"})
		}
		key := base + "per_page=100.json"
		if page > 1 {
			key = fmt.Sprintf("%spage=%d&per_page=100.json", base, page)
		}
		out[key] = replayRecording(t, map[string]string{"X-Next-Page": fmt.Sprint(page + 1), "X-Total": "3412"}, list)
	}
	return out
}

// A diff GitHub or GitLab still had more of where the paged read stopped says
// how much of it is shown -- "N of M" from the server's own count -- in the
// header, on stderr in every mode, and as totalFiles under --json. A bare
// "3000 changed files (TRUNCATED)" read as a count of the pull request.
func TestPRDiffSaysNOfMWhenAPagedListIsStillCut(t *testing.T) {
	for _, c := range []struct {
		corpus, org, repo string
		extra             map[string][]byte
	}{
		{"replay-github", "walk-github", "walk-org/repo-one", stillCutGitHub(t)},
		{"replay-gitlab", "walk-gitlab", "walk-group/repo-one", stillCutGitLab(t)},
	} {
		t.Run(c.corpus, func(t *testing.T) {
			out, code := corpusRunWith(t, c.corpus, c.org, c.extra, "pr", "diff", "77", "--repo", c.repo)
			if code != 0 {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			for _, want := range []string{
				"PR #77: 3000 of 3412 changed files  (TRUNCATED)",
				"PR #77's diff came back cut short (3000 of 3412 files)",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("pr diff does not say %q:\n%s", want, firstLines(out, 6))
				}
			}

			out, code = corpusRunWith(t, c.corpus, c.org, c.extra, "pr", "diff", "77", "--repo", c.repo, "--full", "--max-lines", "5")
			if code != 0 || !strings.Contains(out, "PR #77: 3000 of 3412 changed files, +3000 -0") {
				t.Errorf("exit %d; --full's header does not say N of M:\n%s", code, firstLines(out, 4))
			}

			out, code = corpusRunWith(t, c.corpus, c.org, c.extra, "pr", "diff", "77", "--repo", c.repo, "--json")
			if code != 0 {
				t.Fatalf("exit %d:\n%s", code, firstLines(out, 4))
			}
			var doc struct {
				Files      []json.RawMessage `json:"files"`
				Truncated  bool              `json:"truncated"`
				TotalFiles int               `json:"totalFiles"`
			}
			if err := json.NewDecoder(strings.NewReader(out)).Decode(&doc); err != nil {
				t.Fatal(err)
			}
			if len(doc.Files) != 3000 || !doc.Truncated || doc.TotalFiles != 3412 {
				t.Errorf("--json files = %d, truncated = %v, totalFiles = %d; want 3000, true, 3412",
					len(doc.Files), doc.Truncated, doc.TotalFiles)
			}
		})
	}
}

// The GitHub and GitLab walk corpora each hold a pull request of 130 files,
// recorded over two pages (pr-files-paged, mr-diffs-paged). pr diff lists all
// of them as a whole, --file reads one from the second page, and an inline
// comment on it is prepared -- each refused as "not in the diff" while one
// page was all that was read.
func TestTheCorporasPagedPullRequestIsReadWhole(t *testing.T) {
	const past = "importer/birch/step_120.go"
	for _, c := range []struct{ corpus, org, repo, id string }{
		{"replay-github", "walk-github", "walk-org/repo-one", "14"},
		{"replay-gitlab", "walk-gitlab", "walk-group/repo-one", "8"},
	} {
		t.Run(c.corpus, func(t *testing.T) {
			out, code := corpusRun(t, c.corpus, c.org, "pr", "diff", c.id, "--repo", c.repo)
			if code != 0 || !strings.Contains(out, "PR #"+c.id+": 130 changed files\n") ||
				!strings.Contains(out, "importer/birch/step_129.go") || strings.Contains(out, "TRUNCATED") {
				t.Errorf("exit %d; want 130 files, the last listed, nothing cut:\n%s", code, firstLines(out, 4))
			}

			out, code = corpusRun(t, c.corpus, c.org, "pr", "diff", c.id, "--repo", c.repo, "--file", past)
			if code != 0 || !strings.Contains(out, "Synthetic birch step 120.") {
				t.Errorf("exit %d; --file on the second page:\n%s", code, out)
			}

			// The anchor is prepared -- the preview names the file and line --
			// before the replay seam, which covers reads only, refuses the
			// write itself, --dry-run or not.
			out, _ = corpusRun(t, c.corpus, c.org, "pr", "comment", c.id, "--repo", c.repo,
				"--file", past, "--line", "2", "--line-type", "ADDED", "-m", "Synthetic note.", "--dry-run")
			preview := regexp.MustCompile(`COMMENT on PR #` + c.id + ` in ` + c.repo + ` .*` + regexp.QuoteMeta(past) + `.*\b2\b`)
			if strings.Contains(out, "not in") || !preview.MatchString(out) ||
				!strings.Contains(out, "the fixture seams cover reads only") {
				t.Errorf("the anchor on the second page was not prepared:\n%s", out)
			}
		})
	}
}
