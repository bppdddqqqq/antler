package githubv3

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

const filesPath = "/repos/o/r/pulls/7/files"

const firstPageOfFiles = `[{"filename":"a/first.go","patch":"@@ -1,1 +1,2 @@\n line\n+added\n"}]`

// GitHub pages a pull request's files, and Diff reads every page: a 600-file
// pull request read one page deep answered "not in the diff" for most of its
// files. The first request is the one the read always made -- per_page=100 and
// no page -- because the recorded corpora are keyed on it.
func TestADiffReadsEveryPageOfFiles(t *testing.T) {
	a, asked := pagedFiles(t, []int{100, 30}, 0)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("o/r"), "7", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 130 || d.Files[129].Path != pageFile(2, 29) {
		t.Fatalf("Files = %d (last %q), want 130 ending %q", len(d.Files), lastPath(d), pageFile(2, 29))
	}
	if d.Truncated || d.TotalFiles != 0 {
		t.Errorf("Truncated = %v, TotalFiles = %d on a list read to its last page", d.Truncated, d.TotalFiles)
	}
	want := []string{"per_page=100", "page=2&per_page=100"}
	if strings.Join(*asked, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", *asked, want)
	}
}

// GitHub lists at most 3,000 of a pull request's files, thirty pages of a
// hundred, and the walk stops there too. A list that long may be GitHub's cut
// rather than the whole, and only the pull request's own changed_files can
// say which, so it is asked then and only then: past the cap the diff is
// Truncated and carries the server's count, so pr diff can say N of M.
func TestADiffAtGitHubsFileCapSaysHowManyThereAre(t *testing.T) {
	full := make([]int, 30)
	for i := range full {
		full[i] = 100
	}
	for _, c := range []struct {
		name      string
		changed   int
		truncated bool
		total     int
	}{
		{"more files than the cap", 3412, true, 3412},
		{"exactly the cap", 3000, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, asked := pagedFiles(t, full, c.changed)
			d, err := a.Diff(context.Background(), forge.ParseRepoRef("o/r"), "7", "", 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Files) != 3000 {
				t.Fatalf("Files = %d, want 3000", len(d.Files))
			}
			if d.Truncated != c.truncated || d.TotalFiles != c.total {
				t.Errorf("Truncated = %v, TotalFiles = %d; want %v, %d", d.Truncated, d.TotalFiles, c.truncated, c.total)
			}
			if n := len(*asked); n != 31 || (*asked)[30] != "pull" {
				t.Errorf("asked %d requests ending %q, want the 30 pages and then the pull request", n, (*asked)[n-1])
			}
		})
	}
}

// A walk that reaches its last page while GitHub still names a next one stops
// there, and says the list is cut whatever the count says.
func TestADiffStillPagedAtTheWalksEndIsTruncated(t *testing.T) {
	full := make([]int, 31)
	for i := range full {
		full[i] = 100
	}
	a, asked := pagedFiles(t, full, 0)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("o/r"), "7", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || len(d.Files) != 3000 {
		t.Errorf("Truncated = %v with %d files, want a cut list of 3000", d.Truncated, len(d.Files))
	}
	for _, q := range *asked {
		if q == "page=31&per_page=100" {
			t.Error("the walk asked for a thirty-first page")
		}
	}
}

// An anchor on a file past the first page is found, and the narrowed read
// stops at the page that holds it rather than walking the rest.
func TestAnAnchorPastTheFirstPageIsFound(t *testing.T) {
	a, asked := pagedFiles(t, []int{100, 100, 100}, 0)
	p, err := a.PrepareAnchor(context.Background(), forge.ParseRepoRef("o/r"), "7",
		forge.AnchorRequest{File: pageFile(2, 40), Line: 2, LineType: "ADDED"})
	if err != nil {
		t.Fatalf("PrepareAnchor: %v", err)
	}
	if p == nil {
		t.Fatal("no anchor prepared")
	}
	for _, q := range *asked {
		if q == "page=3&per_page=100" {
			t.Errorf("the anchor read a page past the file's: %q", *asked)
		}
	}
}

// A file in no page is still refused, and the refusal says whether the list
// it was checked against was whole.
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
			a, _ := pagedFiles(t, c.pages, 0)
			_, err := a.PrepareAnchor(context.Background(), forge.ParseRepoRef("o/r"), "7",
				forge.AnchorRequest{File: "z/in-no-page.go", Line: 2, LineType: "ADDED"})
			var notIn *forge.FileNotInDiffError
			if !errors.As(err, &notIn) {
				t.Fatalf("err = %v (%T), want a *forge.FileNotInDiffError", err, err)
			}
			if notIn.Truncated != c.cut {
				t.Errorf("Truncated = %v, want %v", notIn.Truncated, c.cut)
			}
		})
	}
}

// A file found on a later page of a cut list is that file whole: pr diff
// --file answers it, and Truncated speaks for its hunks, not for the list.
func TestANarrowedDiffFoundPastTheFirstPageIsNotTruncated(t *testing.T) {
	a, _ := pagedFiles(t, []int{100, 100, 100}, 0)
	d, err := a.Diff(context.Background(), forge.ParseRepoRef("o/r"), "7", pageFile(2, 3), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || d.Files[0].Path != pageFile(2, 3) || d.Truncated {
		t.Errorf("Files = %+v, Truncated = %v", d.Files, d.Truncated)
	}
}

// The page it reads is GitHub's largest, a hundred files: at the default of
// thirty, an anchor or a --file past file thirty was refused, honestly but for
// want of asking. It is still one request; reading every page is a walk this
// read does not make.
func TestADiffAsksForAHundredFilesAPage(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(firstPageOfFiles))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "gh", Kind: "github", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	if _, err := New(c, "github.com", "gh").Diff(context.Background(), forge.ParseRepoRef("o/r"), "7", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if query != "per_page=100" {
		t.Errorf("the files read asked %q, want per_page=100", query)
	}
}

// pageFile is the name pagedFiles gives the i-th file of a page.
func pageFile(page, i int) string { return fmt.Sprintf("p%02d/f%03d.go", page, i) }

func lastPath(d *forge.Diff) string {
	if len(d.Files) == 0 {
		return ""
	}
	return d.Files[len(d.Files)-1].Path
}

// pagedFiles serves pull request 7's files as GitHub pages them: one entry of
// sizes per page, each file one added line, a next link on every page but the
// last, and the pull request itself answering with changedFiles. asked is
// each request's query, or "pull" for the pull request's own read.
func pagedFiles(t *testing.T, sizes []int, changedFiles int) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/o/r/pulls/7":
			asked = append(asked, "pull")
			fmt.Fprintf(w, `{"number":7,"head":{"sha":"abc"},"changed_files":%d}`, changedFiles)
			return
		case filesPath:
		default:
			http.NotFound(w, r)
			return
		}
		asked = append(asked, r.URL.RawQuery)
		page := 1
		if p := r.URL.Query().Get("page"); p != "" {
			page, _ = strconv.Atoi(p)
		}
		if page < 1 || page > len(sizes) {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		if page < len(sizes) {
			w.Header().Set("Link", fmt.Sprintf(`<https://api.example.invalid/x?page=%d>; rel="next"`, page+1))
		}
		var files []map[string]string
		for i := 0; i < sizes[page-1]; i++ {
			files = append(files, map[string]string{"filename": pageFile(page, i), "patch": "@@ -1,1 +1,2 @@\n line\n+added\n"})
		}
		_ = json.NewEncoder(w).Encode(files)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "gh", Kind: "github", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "github.com", "gh"), &asked
}
