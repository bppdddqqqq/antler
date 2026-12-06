package forge_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/forge/bitbucketv1"
	"github.com/bppdddqqqq/antler/pkg/forge/gitlabv4"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The payloads below are transcribed from recorded Bitbucket Data Center
// traffic under tests/fixtures/replay/prdiff*/ -- every hunk boundary and
// every source/destination number is the server's own, carried across
// digit for digit. Only the line TEXT is replaced with placeholders, for
// two reasons: a recorded body must not be quoted into source, and the real
// ones contain embedded CRLFs, which have no representation in the
// unified-diff text the GitLab half of each case has to be written as.
//
// Transcribed rather than hand-composed deliberately. The previous version
// of this test copied pkg/forge/bitbucket/diff_test.go's sampleDiff,
// which is hand-typed and self-inconsistent (see the comment there), so it
// graded GitLab against a made-up account of Bitbucket's behaviour instead
// of Bitbucket's behaviour, and agreed with the off-by-one it was written
// to catch. Numbers that came off the wire cannot do that.

// mixedHunkBitbucket is one hunk with leading context, two consecutive
// REMOVED lines, four ADDED lines and trailing context -- enough for every
// line type, and for both "does not consume this side" cases, in one
// decode. Recorded shape: header 143,8 143,10; the two removed lines report
// destination 146 twice (the next unconsumed destination, not the 145 a
// last-consumed rule would give), and all four added lines report source
// 148 (the next unconsumed source, not 147).
const mixedHunkBitbucket = `{
  "fromHash": "a", "toHash": "b", "contextLines": 3, "whitespace": "SHOW",
  "diffs": [
    {
      "source": {"toString": "src/example/module.ts"},
      "destination": {"toString": "src/example/module.ts"},
      "hunks": [
        {
          "sourceLine": 143, "sourceSpan": 8, "destinationLine": 143, "destinationSpan": 10,
          "segments": [
            {"type": "CONTEXT", "lines": [
              {"source": 143, "destination": 143, "line": "context one"},
              {"source": 144, "destination": 144, "line": "context two"},
              {"source": 145, "destination": 145, "line": "context three"}
            ]},
            {"type": "REMOVED", "lines": [
              {"source": 146, "destination": 146, "line": "removed one"},
              {"source": 147, "destination": 146, "line": "removed two"}
            ]},
            {"type": "ADDED", "lines": [
              {"source": 148, "destination": 146, "line": "added one"},
              {"source": 148, "destination": 147, "line": "added two"},
              {"source": 148, "destination": 148, "line": "added three"},
              {"source": 148, "destination": 149, "line": "added four"}
            ]},
            {"type": "CONTEXT", "lines": [
              {"source": 148, "destination": 150, "line": "context four"},
              {"source": 149, "destination": 151, "line": "context five"},
              {"source": 150, "destination": 152, "line": "context six"}
            ]}
          ]
        }
      ],
      "truncated": false, "lineComments": []
    }
  ],
  "truncated": false
}`

// mixedHunkGitLab is the SAME logical diff as mixedHunkBitbucket, in the
// unified-diff text GitLab's /diffs endpoint returns. It carries no line
// numbers at all -- the header's two start numbers are everything
// parseUnifiedDiff has to work from, which is exactly why the two halves
// agreeing is worth asserting.
const mixedHunkGitLab = `[
  {
    "old_path": "src/example/module.ts",
    "new_path": "src/example/module.ts",
    "diff": "@@ -143,8 +143,10 @@\n context one\n context two\n context three\n-removed one\n-removed two\n+added one\n+added two\n+added three\n+added four\n context four\n context five\n context six\n"
  }
]`

// newFileBitbucket is a file added by the pull request. Recorded shape:
// Bitbucket sends a null source, a header of 0,0, and source 0 on every
// added line -- never a negative number, on any payload. It is in this
// table because it is where an added line's source is most easily got
// wrong: the source cursor starts at 0 and nothing ever consumes it, so a
// rule that reaches one line further back than the cursor underflows past
// the bottom of the file instead of merely being off by one. New files are
// the common case in a merge request, not an edge case.
const newFileBitbucket = `{
  "fromHash": "a", "toHash": "b", "contextLines": 3, "whitespace": "SHOW",
  "diffs": [
    {
      "source": null,
      "destination": {"toString": "src/example/added.ts"},
      "hunks": [
        {
          "sourceLine": 0, "sourceSpan": 0, "destinationLine": 1, "destinationSpan": 3,
          "segments": [
            {"type": "ADDED", "lines": [
              {"source": 0, "destination": 1, "line": "added one"},
              {"source": 0, "destination": 2, "line": "added two"},
              {"source": 0, "destination": 3, "line": "added three"}
            ]}
          ]
        }
      ],
      "truncated": false, "lineComments": []
    }
  ],
  "truncated": false
}`

// newFileGitLab is the same added file as GitLab returns it: git's own
// `@@ -0,0 +1,3 @@`, which is where parseUnifiedDiff's source cursor gets
// its 0.
const newFileGitLab = `[
  {
    "old_path": "src/example/added.ts",
    "new_path": "src/example/added.ts",
    "diff": "@@ -0,0 +1,3 @@\n+added one\n+added two\n+added three\n"
  }
]`

// diffAdapterHarness points a forge.Code at a local server that always
// answers with body, the same shape bitbucket's and gitlab's own per-package
// harness() helpers build -- duplicated here rather than exported from
// either package, because a test-only helper is not worth widening either
// adapter's public surface for.
func diffAdapterHarness(t *testing.T, kind, body string) forge.Code {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: kind},
		secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	switch kind {
	case "bitbucket":
		return bitbucketv1.New(c, "code.example.invalid", "test-code")
	case "gitlab":
		return gitlabv4.New(c, "code.example.invalid", "test-code")
	default:
		t.Fatalf("unknown kind %q", kind)
		return nil
	}
}

// TestBothAdaptersAgreeOnLineNumbersForTheSameLogicalDiff runs both real
// adapters over the same logical diff in their two different wire formats
// and requires an identical []forge.Line. Bitbucket's half is the server's
// own numbers echoed; GitLab's is parseUnifiedDiff deriving them from a
// header. So a difference here is always the derivation being wrong about
// what the server does -- which is the failure this test exists for, since
// P2 builds inline-comment anchors from these numbers and a bad anchor is
// accepted by Bitbucket and silently orphaned rather than refused.
func TestBothAdaptersAgreeOnLineNumbersForTheSameLogicalDiff(t *testing.T) {
	cases := []struct {
		name      string
		bitbucket string
		gitlab    string
	}{
		{"context, removed and added in one hunk", mixedHunkBitbucket, mixedHunkGitLab},
		{"a file the pull request adds", newFileBitbucket, newFileGitLab},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bb := diffAdapterHarness(t, "bitbucket", tc.bitbucket)
			gl := diffAdapterHarness(t, "gitlab", tc.gitlab)

			bbDiff, err := bb.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 3, 1<<20)
			if err != nil {
				t.Fatalf("bitbucket Diff: %v", err)
			}
			glDiff, err := gl.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", 0, 1<<20)
			if err != nil {
				t.Fatalf("gitlab Diff: %v", err)
			}

			bbHunk := onlyHunk(t, bbDiff)
			glHunk := onlyHunk(t, glDiff)

			if bbHunk.Header != glHunk.Header {
				t.Errorf("Header: bitbucket = %q, gitlab = %q", bbHunk.Header, glHunk.Header)
			}
			if len(bbHunk.Lines) != len(glHunk.Lines) {
				t.Fatalf("bitbucket produced %d lines, gitlab produced %d: %+v vs %+v",
					len(bbHunk.Lines), len(glHunk.Lines), bbHunk.Lines, glHunk.Lines)
			}
			for i := range bbHunk.Lines {
				if bbHunk.Lines[i] != glHunk.Lines[i] {
					t.Errorf("line[%d]: bitbucket = %+v, gitlab = %+v -- same logical diff must produce the same forge.Line",
						i, bbHunk.Lines[i], glHunk.Lines[i])
				}
			}
		})
	}
}

// TestNoRecordedDiffNumberIsNegative guards the specific way an added
// line's source can go wrong without any adapter disagreeing: for a file
// the pull request adds, the source side is never consumed at all, so a
// rule that looks one line further back than the cursor produces -1 and
// emits it in --json. Bitbucket sends 0 there and has never sent a negative
// line number on any recorded payload, so a negative is wrong whatever
// produced it.
func TestNoRecordedDiffNumberIsNegative(t *testing.T) {
	for _, tc := range []struct{ kind, body string }{
		{"bitbucket", newFileBitbucket},
		{"gitlab", newFileGitLab},
		{"bitbucket", mixedHunkBitbucket},
		{"gitlab", mixedHunkGitLab},
	} {
		a := diffAdapterHarness(t, tc.kind, tc.body)
		d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 0, 1<<20)
		if err != nil {
			t.Fatalf("%s Diff: %v", tc.kind, err)
		}
		for _, l := range onlyHunk(t, d).Lines {
			if l.SourceLine < 0 || l.DestLine < 0 {
				t.Errorf("%s: %+v has a negative line number; a diff line number is a file position and 0 is the floor", tc.kind, l)
			}
		}
	}
}

// onlyHunk returns the single hunk of a single-file diff -- both adapters
// put the same one file/one hunk shape here, and asserting that rather than
// indexing blindly keeps a shape change from reading as a number mismatch.
func onlyHunk(t *testing.T, d *forge.Diff) forge.Hunk {
	t.Helper()
	if len(d.Files) != 1 {
		t.Fatalf("Files = %d entries, want 1", len(d.Files))
	}
	if len(d.Files[0].Hunks) != 1 {
		t.Fatalf("Hunks = %d entries, want 1", len(d.Files[0].Hunks))
	}
	return d.Files[0].Hunks[0]
}
