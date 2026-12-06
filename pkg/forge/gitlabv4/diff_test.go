package gitlabv4

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// buildDiffPayload is GET .../merge_requests/{iid}/diffs' real shape: an
// array of {old_path, new_path, diff}, diff being one unified-diff string
// per file (GitLab's own documented response, unlike Bitbucket's pre-split
// JSON). Built from a line count rather than hand-typed so the total byte
// size stays an explicit, checkable knob.
func buildDiffPayload(path string, lines int) string {
	var body strings.Builder
	fmt.Fprintf(&body, "@@ -1,0 +1,%d @@\n", lines)
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&body, "+synthetic added line number %d\n", i)
	}
	doc := []map[string]any{
		{"old_path": path, "new_path": path, "diff": body.String()},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// bigDiffPayload has 20 added lines of ~30 bytes each -- comfortably past a
// 64-byte cap with lines left unread, so the cap's own pre-check is what
// stops it rather than merely running out of input.
var bigDiffPayload = buildDiffPayload("src/big.ts", 20)

// smallDiffPayload is one line, nowhere near even a 64-byte cap let alone
// the 1MiB one TestAnUncappedDiffDoesNotClaimTruncation uses.
var smallDiffPayload = buildDiffPayload("src/small.ts", 1)

func TestACappedDiffSetsTruncated(t *testing.T) {
	a, _ := harness(t, bigDiffPayload)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated {
		t.Fatal("a diff cut by the byte cap must set Truncated: both agent documents promise --json carries it")
	}
}

func TestAnUncappedDiffDoesNotClaimTruncation(t *testing.T) {
	a, _ := harness(t, smallDiffPayload)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if d.Truncated {
		t.Fatal("nothing was cut, so Truncated must be false")
	}
}

// sampleDiff is one file with a context, a removed and two added lines in
// one hunk -- the same shape TestParseUnifiedDiff below pins directly, here
// exercised through the full Diff call.
const sampleDiff = `[
  {
    "old_path": "src/domain/preferences/defaults.ts",
    "new_path": "src/domain/preferences/defaults.ts",
    "diff": "@@ -10,3 +10,4 @@\n unchanged\n-old line\n+new line 1\n+new line 2\n"
  }
]`

func TestDiffDecodesHunksAndLinesIntoTheModel(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 {
		t.Fatalf("Files = %d entries, want 1", len(d.Files))
	}
	fd := d.Files[0]
	if fd.Path != "src/domain/preferences/defaults.ts" || fd.SrcPath != fd.Path {
		t.Errorf("Path = %q, SrcPath = %q", fd.Path, fd.SrcPath)
	}
	if len(fd.Hunks) != 1 {
		t.Fatalf("Hunks = %d entries, want 1", len(fd.Hunks))
	}
	h := fd.Hunks[0]
	if h.Header != "@@ -10,3 +10,4 @@" {
		t.Errorf("Header = %q", h.Header)
	}
	want := []forge.Line{
		{Type: "context", Text: "unchanged", SourceLine: 10, DestLine: 10},
		{Type: "removed", Text: "old line", SourceLine: 11, DestLine: 11},
		{Type: "added", Text: "new line 1", SourceLine: 12, DestLine: 11},
		{Type: "added", Text: "new line 2", SourceLine: 12, DestLine: 12},
	}
	if len(h.Lines) != len(want) {
		t.Fatalf("Lines = %d entries, want %d: %+v", len(h.Lines), len(want), h.Lines)
	}
	for i, wl := range want {
		if h.Lines[i] != wl {
			t.Errorf("Lines[%d] = %+v, want %+v", i, h.Lines[i], wl)
		}
	}
	if d.Truncated {
		t.Error("nothing was truncated")
	}
}

func TestDiffNarrowsToOneFile(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932",
		"src/domain/preferences/defaults.ts", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 {
		t.Fatalf("Files = %d entries, want exactly 1 once narrowed", len(d.Files))
	}
}

func TestDiffFileNotFoundListsWhatIsThere(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	_, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "no/such/file.ts", 0, 1<<20)
	if err == nil {
		t.Fatal("want an error for a file not in the diff")
	}
	var notFound *forge.FileNotInDiffError
	if !errors.As(err, &notFound) {
		t.Fatalf("err = %v (%T), want a *forge.FileNotInDiffError", err, err)
	}
	if notFound.File != "no/such/file.ts" {
		t.Errorf("File = %q", notFound.File)
	}
	if len(notFound.Available) != 1 || notFound.Available[0] != "src/domain/preferences/defaults.ts" {
		t.Errorf("Available = %v", notFound.Available)
	}
}

func TestDiffMarshalsWithNoUnexpectedNulls(t *testing.T) {
	a, _ := harness(t, sampleDiff)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnexpectedNulls(t, *d)
	for _, fd := range d.Files {
		assertNoUnexpectedNulls(t, fd)
		for _, h := range fd.Hunks {
			assertNoUnexpectedNulls(t, h)
		}
	}
}

// GitLab pages a merge request's diffs, and Diff reads every page: one page
// was all it read, so an anchor or a --file past file 100 was refused as not
// in the diff. The first request is the one the read always made, which the
// recorded corpora are keyed on.
func TestADiffReadsEveryPageOfDiffs(t *testing.T) {
	a, asked := pagedDiffs(t, []int{100, 30}, "")
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 130 || d.Files[129].Path != pagePath(2, 29) {
		t.Fatalf("Files = %d, want 130 ending %q", len(d.Files), pagePath(2, 29))
	}
	if d.Truncated || d.TotalFiles != 0 {
		t.Errorf("Truncated = %v, TotalFiles = %d on a list read to its last page", d.Truncated, d.TotalFiles)
	}
	want := []string{"per_page=100", "page=2&per_page=100"}
	if strings.Join(*asked, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", *asked, want)
	}
}

// The walk is bounded: thirty pages of a hundred, three thousand files. One
// still naming a next page there is cut, and says how many there are when
// GitLab counted them (X-Total), so pr diff can say N of M.
func TestADiffStillPagedAtTheWalksEndIsTruncatedWithTheServersCount(t *testing.T) {
	full := make([]int, 31)
	for i := range full {
		full[i] = 100
	}
	for _, c := range []struct {
		name, total string
		want        int
	}{{"counted", "3412", 3412}, {"not counted", "", 0}} {
		t.Run(c.name, func(t *testing.T) {
			a, asked := pagedDiffs(t, full, c.total)
			d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", 0, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if !d.Truncated || len(d.Files) != 3000 || d.TotalFiles != c.want {
				t.Errorf("Truncated = %v, Files = %d, TotalFiles = %d; want true, 3000, %d",
					d.Truncated, len(d.Files), d.TotalFiles, c.want)
			}
			if len(*asked) != 30 {
				t.Errorf("asked %d pages, want 30", len(*asked))
			}
		})
	}
}

// An anchor on a file past the first page is found, against diff_refs from
// the single merge request read (the list carries none), and the narrowed read
// stops at the page holding the file.
func TestAnAnchorPastTheFirstPageIsFound(t *testing.T) {
	a, asked := pagedDiffs(t, []int{100, 100, 100}, "")
	p, err := a.PrepareAnchor(context.Background(), forge.ParseRepoRef("group/repo-one"), "932",
		forge.AnchorRequest{File: pagePath(2, 40), Line: 1, LineType: "added"})
	if err != nil {
		t.Fatalf("PrepareAnchor: %v", err)
	}
	raw, _ := json.Marshal(p.Wire())
	if !strings.Contains(string(raw), `"head_sha":"bbb"`) {
		t.Errorf("the position does not carry the single read's diff_refs: %s", raw)
	}
	for _, q := range *asked {
		if q == "page=3&per_page=100" {
			t.Errorf("the anchor read a page past the file's: %q", *asked)
		}
	}
}

// A file in no page is still refused, saying whether the list was whole.
func TestAnAnchorInNoPageIsRefusedSayingWhetherTheListWasCut(t *testing.T) {
	full := make([]int, 31)
	for i := range full {
		full[i] = 100
	}
	for _, c := range []struct {
		name  string
		pages []int
		cut   bool
	}{{"a whole list", []int{100, 5}, false}, {"a list still paged at the walk's end", full, true}} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := pagedDiffs(t, c.pages, "")
			_, err := a.PrepareAnchor(context.Background(), forge.ParseRepoRef("group/repo-one"), "932",
				forge.AnchorRequest{File: "z/in-no-page.ts", Line: 2, LineType: "added"})
			var notFound *forge.FileNotInDiffError
			if !errors.As(err, &notFound) {
				t.Fatalf("err = %v (%T), want a *forge.FileNotInDiffError", err, err)
			}
			if notFound.Truncated != c.cut {
				t.Errorf("Truncated = %v, want %v", notFound.Truncated, c.cut)
			}
		})
	}
}

// A file found on a later page is that file whole.
func TestANarrowedDiffFoundPastTheFirstPageIsNotTruncated(t *testing.T) {
	a, _ := pagedDiffs(t, []int{100, 100, 100}, "")
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", pagePath(2, 3), 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || d.Files[0].Path != pagePath(2, 3) || d.Truncated {
		t.Errorf("Files = %+v, Truncated = %v", d.Files, d.Truncated)
	}
}

// pagePath is the name pagedDiffs gives the i-th file of a page.
func pagePath(page, i int) string { return fmt.Sprintf("p%02d/f%03d.ts", page, i) }

// pagedDiffs serves merge request 932's diffs as GitLab pages them: one entry
// of sizes per page, each file one added line, X-Next-Page on every page but
// the last, and X-Total when total is set. The merge request itself answers
// with its diff_refs. asked is each diffs request's query.
func pagedDiffs(t *testing.T, sizes []int, total string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/diffs") {
			_, _ = w.Write([]byte(`{"iid": 932, "diff_refs": {"base_sha": "aaa", "start_sha": "aaa", "head_sha": "bbb"}}`))
			return
		}
		asked = append(asked, r.URL.RawQuery)
		page := 1
		if p := r.URL.Query().Get("page"); p != "" {
			page, _ = strconv.Atoi(p)
		}
		if total != "" {
			w.Header().Set("X-Total", total)
		}
		if page < 1 || page > len(sizes) {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		next := ""
		if page < len(sizes) {
			next = strconv.Itoa(page + 1)
		}
		w.Header().Set("X-Next-Page", next)
		var list []map[string]any
		for i := 0; i < sizes[page-1]; i++ {
			p := pagePath(page, i)
			list = append(list, map[string]any{"old_path": p, "new_path": p, "diff": "@@ -0,0 +1,1 @@\n+added\n"})
		}
		_ = json.NewEncoder(w).Encode(list)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "code.example.invalid", "test-code"), &asked
}

// TestDiffIgnoresContextLines pins that GitLab's adapter accepts and
// silently ignores contextLines: GitLab's diffs endpoint has no equivalent
// request parameter (see Diff's own doc comment), so passing 0, 3 or any
// other value must not change the request GitLab is asked, and must not
// error either.
func TestDiffIgnoresContextLines(t *testing.T) {
	a, asked := requestHarness(t, sampleDiff)
	for _, cl := range []int{0, 3, 7} {
		if _, err := a.Diff(context.Background(), forge.ParseRepoRef("group/repo-one"), "932", "", cl, 1<<20); err != nil {
			t.Fatal(err)
		}
	}
	if len(*asked) != 3 {
		t.Fatalf("asked = %v", *asked)
	}
	for i, u := range *asked {
		if strings.Contains(u.RawQuery, "context") {
			t.Errorf("request %d query = %q, want no trace of contextLines", i, u.RawQuery)
		}
	}
}
