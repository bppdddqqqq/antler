package bitbucketv1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// capHarness answers by path AND query, which neither harness nor
// multiHarness can: the changes list is paged by `start` on one path, and the
// per-file diff lives under the whole-PR diff's own path. A key is the path
// suffix, optionally followed by "?" and the exact raw query; a value of ""
// answers 500. Every request is recorded as path?query.
func capHarness(t *testing.T, routes map[string]string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath()+"?"+r.URL.RawQuery)
		for key, body := range routes {
			suffix, query, hasQuery := strings.Cut(key, "?")
			if !strings.HasSuffix(r.URL.EscapedPath(), suffix) || (hasQuery && r.URL.RawQuery != query) {
				continue
			}
			if body == "" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
			return
		}
		t.Errorf("unexpected request for %s?%s", r.URL.EscapedPath(), r.URL.RawQuery)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "bitbucket"},
		secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

// cappedDiff is a whole-PR diff Bitbucket cut short: one generated file ate
// the budget, so the source file a reader asks for is absent.
var cappedDiff = buildDiffPayload("generated/big.ts", 3, true)

// wantedFileDiff is the per-file diff endpoint's answer for that source file.
var wantedFileDiff = buildDiffPayload("src/wanted file.ts", 2, false)

func asked(xs []string, sub string) int {
	n := 0
	for _, x := range xs {
		if strings.Contains(x, sub) {
			n++
		}
	}
	return n
}

// #205: a file the capped whole-PR diff lacks is asked for on its own, the
// way PrepareAnchor already does for an anchor -- instead of "not in this
// diff" for a file that is. The path is quoted as PrepareAnchor quotes it.
func TestAFileMissingFromACappedDiffIsFetchedOnItsOwn(t *testing.T) {
	a, got := capHarness(t, map[string]string{
		"/pull-requests/932/diff":                      cappedDiff,
		"/pull-requests/932/diff/src/wanted%20file.ts": wantedFileDiff,
	})
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "src/wanted file.ts", 3, 1<<20)
	if err != nil {
		t.Fatalf("err = %v, want the file from the per-file endpoint", err)
	}
	if len(d.Files) != 1 || d.Files[0].Path != "src/wanted file.ts" || len(d.Files[0].Hunks) != 1 {
		t.Fatalf("files = %+v", d.Files)
	}
	if d.Truncated {
		t.Error("the per-file answer was whole; Truncated describes the file shown, not the whole-PR fetch that missed it")
	}
	if asked(*got, "/diff/src/wanted%20file.ts?contextLines=3") != 1 {
		t.Errorf("asked %v, want one per-file request carrying the same contextLines", *got)
	}
}

// The fallback is only for a capped diff: a whole one that lacks the file is
// the answer, and a second request would cost a round trip for nothing.
func TestAFileMissingFromAWholeDiffIsNotFetchedAgain(t *testing.T) {
	a, got := capHarness(t, map[string]string{
		"/pull-requests/932/diff": buildDiffPayload("generated/big.ts", 3, false),
	})
	_, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "src/wanted.ts", 3, 1<<20)
	var notFound *forge.FileNotInDiffError
	if !errors.As(err, &notFound) || notFound.Truncated {
		t.Fatalf("err = %v, want an untruncated FileNotInDiffError", err)
	}
	if len(*got) != 1 {
		t.Errorf("asked %v, want only the whole-PR diff", *got)
	}
}

// A failed per-file read is not fatal: the capped answer stands, and the
// refusal still says the list it hands back is truncated.
func TestAFailedPerFileReadLeavesTheCappedRefusal(t *testing.T) {
	a, _ := capHarness(t, map[string]string{
		"/pull-requests/932/diff":               cappedDiff,
		"/pull-requests/932/diff/src/wanted.ts": "",
	})
	_, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "src/wanted.ts", 3, 1<<20)
	var notFound *forge.FileNotInDiffError
	if !errors.As(err, &notFound) {
		t.Fatalf("err = %v (%T), want a *forge.FileNotInDiffError", err, err)
	}
	if !notFound.Truncated || len(notFound.Available) != 1 || notFound.Available[0] != "generated/big.ts" {
		t.Errorf("refusal = %+v", notFound)
	}
}

const changesPage1 = `{"isLastPage":false,"nextPageStart":2,"values":[
  {"path":{"toString":"generated/big.ts"},"type":"MODIFY"},
  {"path":{"toString":"src/added.ts"},"type":"ADD"}
]}`

const changesPage2 = `{"isLastPage":true,"values":[
  {"path":{"toString":"src/gone.ts"},"type":"DELETE"},
  {"path":{"toString":"src/moved.ts"},"srcPath":{"toString":"src/old.ts"},"type":"MOVE"}
]}`

// #206: past the cap the file list is completed from the paged changes
// endpoint, every page of it, so the list stops depending on which files the
// budget happened to admit. A file the diff carried keeps its hunks and is
// not listed twice.
func TestACappedDiffListsEveryChangedPath(t *testing.T) {
	a, got := capHarness(t, map[string]string{
		"/pull-requests/932/diff":                      cappedDiff,
		"/pull-requests/932/changes?limit=500":         changesPage1,
		"/pull-requests/932/changes?limit=500&start=2": changesPage2,
	})
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || !d.FilesListed {
		t.Errorf("Truncated = %v, FilesListed = %v; want both: the hunks are still missing, the list is whole", d.Truncated, d.FilesListed)
	}
	type row struct {
		path, src string
		missing   bool
		hunks     int
	}
	want := []row{
		{"generated/big.ts", "generated/big.ts", false, 1},
		{"src/added.ts", "", true, 0},
		{"src/gone.ts", "src/gone.ts", true, 0},
		{"src/moved.ts", "src/old.ts", true, 0},
	}
	if len(d.Files) != len(want) {
		t.Fatalf("files = %+v", d.Files)
	}
	for i, w := range want {
		f := d.Files[i]
		if (row{f.Path, f.SrcPath, f.HunksMissing, len(f.Hunks)}) != w {
			t.Errorf("files[%d] = %+v, want %+v", i, f, w)
		}
	}
	if asked(*got, "/changes") != 2 {
		t.Errorf("asked %v, want both pages of the changes list", *got)
	}
}

// A whole diff already names every file; the changes list is not read.
func TestAWholeDiffDoesNotReadTheChangesList(t *testing.T) {
	a, got := capHarness(t, map[string]string{"/pull-requests/932/diff": smallDiffPayload})
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if d.FilesListed || len(*got) != 1 {
		t.Errorf("FilesListed = %v, asked %v", d.FilesListed, *got)
	}
}

// A failed changes read leaves the capped diff as it was, and FilesListed
// unset says the list may be missing paths -- never a half-read list
// presented as complete.
func TestAFailedChangesReadLeavesTheCappedDiff(t *testing.T) {
	a, _ := capHarness(t, map[string]string{
		"/pull-requests/932/diff":                      cappedDiff,
		"/pull-requests/932/changes?limit=500":         changesPage1,
		"/pull-requests/932/changes?limit=500&start=2": "",
	})
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatalf("a failed changes read must not fail the diff: %v", err)
	}
	if d.FilesListed || len(d.Files) != 1 || !d.Truncated {
		t.Errorf("diff = %+v", d)
	}
}

// A cut Bitbucket flags on one entry rather than on the payload is still the
// server cutting the diff, and Truncated says so. It does not start the
// paged changes read, which is kept to the payload's own flag: a flag on one
// file is not the payload saying files are missing, and that read pages.
func TestADiffCutOnOneEntryIsTruncated(t *testing.T) {
	a, got := capHarness(t, map[string]string{
		"/pull-requests/932/diff": entryCut(t, buildDiffPayload("generated/big.ts", 3, false)),
	})
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || d.FilesListed {
		t.Errorf("Truncated = %v, FilesListed = %v; want truncated, and no list read", d.Truncated, d.FilesListed)
	}
	if len(*got) != 1 {
		t.Errorf("asked %v, want only the whole-PR diff", *got)
	}
}

// --file past such a cut reads the one file, as it does past the payload's
// own flag: `pr diff` names --file as the way to read one, and it has to be
// able to.
func TestAFileMissingFromADiffCutOnOneEntryIsFetchedOnItsOwn(t *testing.T) {
	a, got := capHarness(t, map[string]string{
		"/pull-requests/932/diff":               entryCut(t, buildDiffPayload("generated/big.ts", 3, false)),
		"/pull-requests/932/diff/src/wanted.ts": buildDiffPayload("src/wanted.ts", 2, false),
	})
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", "src/wanted.ts", 3, 1<<20)
	if err != nil {
		t.Fatalf("err = %v, want the file from the per-file endpoint", err)
	}
	if len(d.Files) != 1 || d.Files[0].Path != "src/wanted.ts" {
		t.Fatalf("files = %+v", d.Files)
	}
	if asked(*got, "/diff/src/wanted.ts?contextLines=3") != 1 {
		t.Errorf("asked %v, want one per-file request", *got)
	}
}

// The two new keys are additive and omitted when false, so a diff no list
// filled -- every GitLab and GitHub diff -- marshals exactly as before.
func TestTheNewDiffKeysAreOmittedWhenUnset(t *testing.T) {
	plain, err := json.Marshal(forge.Diff{Files: []forge.FileDiff{{Path: "a", Hunks: []forge.Hunk{}}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "filesListed") || strings.Contains(string(plain), "hunksMissing") {
		t.Errorf("unset keys leaked into %s", plain)
	}
	filled, err := json.Marshal(forge.Diff{Truncated: true, FilesListed: true,
		Files: []forge.FileDiff{{Path: "a", Hunks: []forge.Hunk{}, HunksMissing: true}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"filesListed":true`, `"hunksMissing":true`} {
		if !strings.Contains(string(filled), k) {
			t.Errorf("%s missing from %s", k, filled)
		}
	}
}
