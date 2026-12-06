package gitlabv4

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// Invented project names: the shipped GitLab profile is confidential, so its
// repositories are terms the boundary scanner looks for in Go source.
const (
	oneProject   = "acme/widgets"
	otherProject = "acme/gadgets"
)

func serve(t *testing.T, projects []string, h http.HandlerFunc) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.EscapedPath())
		w.Header().Set("Content-Type", "application/json")
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Kind: "gitlab",
		Host:          strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k",
	}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, "src", projects), &asked
}

// The two shapes, measured: a LIST entry carries no content, and a page does.
const (
	wikiList = `[
  {"format":"markdown","slug":"home","title":"Home","wiki_page_meta_id":1},
  {"format":"markdown","slug":"ops/restart","title":"Restart","wiki_page_meta_id":2}
]`
	wikiPage = `{"content":"# Restart\n\n1. stop\n2. start","encoding":"UTF-8",
  "format":"markdown","slug":"ops/restart","title":"Restart","front_matter":{}}`
)

// Spec D7. The list carries no content, so a body is ALWAYS a second request
// -- the shape of the API, not an optimisation to be discovered later.
func TestATitleLookupCostsAListingAndThenAFetch(t *testing.T) {
	a, asked := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/wikis") {
			_, _ = w.Write([]byte(wikiList))
			return
		}
		_, _ = w.Write([]byte(wikiPage))
	})
	p, err := a.Page(context.Background(), wiki.PageRef{Title: "Restart"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/api/v4/projects/acme%2Fwidgets/wikis",
		// The slug holds a slash and is ONE segment, like the project path.
		"/api/v4/projects/acme%2Fwidgets/wikis/ops%2Frestart",
	}
	if len(*asked) != 2 || (*asked)[0] != want[0] || (*asked)[1] != want[1] {
		t.Fatalf("asked %v, want %v", *asked, want)
	}
	if p.ID != "ops/restart" || p.Title != "Restart" {
		t.Errorf("got id %q title %q", p.ID, p.Title)
	}
	if !strings.Contains(p.Body, "1. stop") {
		t.Errorf("body is %q, want the stored Markdown", p.Body)
	}
	if p.Space.Key != oneProject || p.Space.Name != "widgets" {
		t.Errorf("space is %+v, want the project path keyed and its own name read", p.Space)
	}
}

// Only the matches are fetched. A title lookup on a large wiki must not turn
// into a crawl of every page it holds.
func TestOnlyTheMatchingPagesAreFetched(t *testing.T) {
	a, asked := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.EscapedPath(), "/wikis") {
			_, _ = w.Write([]byte(wikiList))
			return
		}
		_, _ = w.Write([]byte(wikiPage))
	})
	if _, err := a.Page(context.Background(), wiki.PageRef{Title: "Restart"}); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 2 {
		t.Errorf("made %d requests for a 2-page wiki with 1 match: %v", len(*asked), *asked)
	}
}

func TestATitleThatMatchesNothingIsTheSentinel(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(wikiList))
	})
	_, err := a.Page(context.Background(), wiki.PageRef{Title: "Nothing Like This"})
	if !errors.Is(err, wiki.ErrPageNotFound) {
		t.Errorf("got %v, want wiki.ErrPageNotFound -- the caller renders the sentence", err)
	}
}

// Spec D7. Spaces lists the configured projects and calls NOTHING: GitLab has
// no "list wikis across projects" endpoint, and walking every project the
// token can see would turn a listing into an unbounded crawl.
func TestSpacesAreTheConfiguredProjectsAndCostNoRequest(t *testing.T) {
	a, asked := serve(t, []string{oneProject, otherProject}, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("Spaces made a request; there is no endpoint for it to have called")
		_, _ = w.Write([]byte(`[]`))
	})
	spaces, err := a.Spaces(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 0 {
		t.Errorf("made %d request(s)", len(*asked))
	}
	if len(spaces) != 2 || spaces[0].Key != oneProject || spaces[1].Key != otherProject {
		t.Fatalf("got %+v, want the configured projects in configuration order", spaces)
	}
	bounded, err := a.Spaces(context.Background(), 1)
	if err != nil || len(bounded) != 1 {
		t.Errorf("limit 1 gave %d spaces (%v)", len(bounded), err)
	}
}

// Spec D7. Refused, not approximated: fetching every page and matching
// client-side would look like search and behave like a crawl.
func TestSearchIsRefusedRatherThanCrawled(t *testing.T) {
	a, asked := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(wikiList))
	})
	_, _, err := a.Search(context.Background(), wiki.Query{Text: "restart"}, 20)
	if err == nil {
		t.Fatal("want a refusal")
	}
	if len(*asked) != 0 {
		t.Errorf("the refusal made %d request(s) -- that is the crawl it exists to refuse", len(*asked))
	}
	if a.Capabilities().Can(wiki.FeatureStructuredQuery) {
		t.Error("the structured-query capability is declared, and GitLab's wiki has none")
	}
}

// Spec D8, the same refusal the tracker adapter gives and deliberately the
// same sentence: a project with the wiki switched off answers 403, which is
// indistinguishable from a token lacking scope unless somebody says so.
func TestADisabledWikiIsANamedRefusal(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"403 Forbidden"}`))
	})
	_, err := a.Page(context.Background(), wiki.PageRef{ID: "home"})
	if err == nil {
		t.Fatal("want a refusal")
	}
	for _, want := range []string{"the wiki", oneProject, "disabled", "credential"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not mention %q", err, want)
		}
	}
}

// With more than one project configured and no --space, a page is ambiguous
// and is refused by name -- the same rule the tracker applies to a bare issue
// number, and for the same reason.
func TestAnUnnamedProjectIsRefusedWhenSeveralAreConfigured(t *testing.T) {
	a, asked := serve(t, []string{oneProject, otherProject}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(wikiPage))
	})
	_, err := a.Page(context.Background(), wiki.PageRef{ID: "home"})
	if err == nil {
		t.Fatal("want a refusal")
	}
	if len(*asked) != 0 {
		t.Errorf("the refusal made %d request(s)", len(*asked))
	}
	for _, want := range []string{"ambiguous", oneProject, otherProject, "--space"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %q", err, want)
		}
	}
}

// #176. A project's spaces row is entered through Pages, since Search cannot
// be. One listing request and nothing else: the list carries no content, so a
// body is the second request Page makes when a row is opened, not something
// to fetch for every row. Each page names the project it came from, because a
// slug such as "home" exists in every project's wiki.
func TestPagesIsOneListingAndCarriesTheProject(t *testing.T) {
	a, asked := serve(t, []string{oneProject, otherProject}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("sent query %q; the listing was measured to ignore paging, so none is sent", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(wikiList))
	})
	pages, err := a.Pages(context.Background(), otherProject, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/api/v4/projects/acme%2Fgadgets/wikis"}; len(*asked) != 1 || (*asked)[0] != want[0] {
		t.Fatalf("asked %v, want %v", *asked, want)
	}
	if len(pages) != 2 || pages[0].ID != "home" || pages[1].ID != "ops/restart" || pages[1].Title != "Restart" {
		t.Fatalf("got %+v, want both listed pages in the server's order", pages)
	}
	for _, p := range pages {
		if p.Space.Key != otherProject {
			t.Errorf("page %q names space %q, want %q", p.ID, p.Space.Key, otherProject)
		}
		if p.Body != "" {
			t.Errorf("page %q carries a body; a listing has none", p.ID)
		}
	}
	// The limit trims what is returned and saves no request: the server
	// answers every page at once.
	bounded, err := a.Pages(context.Background(), otherProject, 1)
	if err != nil || len(bounded) != 1 || bounded[0].ID != "home" {
		t.Errorf("limit 1 gave %+v (%v)", bounded, err)
	}
}

// The two refusals Page already gives reach Pages too: an unnamed project with
// several configured, before any request, and a disabled wiki by name.
func TestPagesRefusesAsPageDoes(t *testing.T) {
	a, asked := serve(t, []string{oneProject, otherProject}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(wikiList))
	})
	if _, err := a.Pages(context.Background(), "", 0); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("an unnamed project gave %v, want the ambiguity refusal", err)
	}
	if len(*asked) != 0 {
		t.Errorf("the refusal made %d request(s)", len(*asked))
	}
	off, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"403 Forbidden"}`))
	})
	if _, err := off.Pages(context.Background(), "", 0); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("a disabled wiki gave %v, want the named refusal", err)
	}
}
