package confluencev1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// serve follows pkg/forge/bitbucket's own seam rather than adding a
// second way to point a client at a test server: one way is how the rails stay
// on the one everybody uses.
func serve(t *testing.T, body string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", Kind: "confluence",
	}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, ""), &asked
}

// A page's body arrives as storage-format HTML and must leave as text. The
// adapter owns that conversion because the encoding is the adapter's fact, and
// this is the assertion that says so.
func TestPageConvertsStorageFormatToText(t *testing.T) {
	a, _ := serve(t, `{"id":"12345","title":"Release Notes",
		"space":{"key":"OPS","name":"Operations"},"version":{"number":7},
		"body":{"storage":{"value":"<p>Hello <b>world</b></p>"}}}`)
	p, err := a.Page(context.Background(), wiki.PageRef{ID: "12345"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(p.Body) != "Hello world" {
		t.Errorf("body is %q, want the converted text", p.Body)
	}
	if p.Space.Key != "OPS" || p.Space.Name != "Operations" || p.Version != 7 {
		t.Errorf("got space %+v version %d", p.Space, p.Version)
	}
	if p.ID != "12345" || p.Title != "Release Notes" {
		t.Errorf("got id %q title %q", p.ID, p.Title)
	}
}

// The server's own total is not len(results). Printing the page length as the
// total understates every space with more pages than fit on one page -- "5
// matching; showing 5" where the truth is "214 matching; showing 5".
func TestSearchReportsTheServersTotalNotThePageLength(t *testing.T) {
	a, _ := serve(t, `{"totalSize":214,"results":[{"id":"1","title":"One"}]}`)
	pages, total, err := a.Search(context.Background(), wiki.Query{Raw: `text ~ "x"`}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || total != 214 {
		t.Errorf("got %d pages and total %d, want 1 and 214", len(pages), total)
	}
}

// A server that reports no total at all falls back to the page length, which is
// what this command has always printed.
func TestSearchFallsBackToThePageLengthWhenNoTotalIsReported(t *testing.T) {
	a, _ := serve(t, `{"results":[{"id":"1"},{"id":"2"}]}`)
	_, total, err := a.Search(context.Background(), wiki.Query{Text: "x"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Errorf("total is %d, want the page length 2", total)
	}
}

func TestStructuredQueryIsDeclared(t *testing.T) {
	if !New(nil, "").Capabilities().Can(wiki.FeatureStructuredQuery) {
		t.Error("Confluence has CQL; the adapter must declare it")
	}
}

// A title lookup narrowed by a space must send spaceKey. Without it the lookup
// searches the whole site and --space silently does nothing -- a wrong answer
// with no error, which is the failure mode worth a test.
func TestATitleLookupNarrowedBySpaceSendsSpaceKey(t *testing.T) {
	a, asked := serve(t, `{"results":[{"id":"9","title":"Runbook"}]}`)
	if _, err := a.Page(context.Background(),
		wiki.PageRef{Title: "Runbook", Space: "OPS"}); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "spaceKey=OPS") {
		t.Errorf("request was %v, which does not narrow by space", *asked)
	}
}

// --json-raw promises the output as it was, and `antler page --title` has never
// printed the search envelope. LastRaw must therefore be the chosen page.
func TestLastRawIsTheChosenPageNotTheSearchEnvelope(t *testing.T) {
	a, _ := serve(t, `{"size":1,"results":[{"id":"9","title":"Runbook"}]}`)
	if _, err := a.Page(context.Background(), wiki.PageRef{Title: "Runbook"}); err != nil {
		t.Fatal(err)
	}
	raw := string(a.LastRaw())
	if strings.Contains(raw, `"size"`) || !strings.Contains(raw, `"id":"9"`) {
		t.Errorf("LastRaw is %q, want the chosen page rather than the envelope", raw)
	}
}

// A title matching nothing returns the sentinel, so the caller can render the
// sentence naming what the person typed.
func TestATitleMatchingNothingReturnsTheSentinel(t *testing.T) {
	a, _ := serve(t, `{"results":[]}`)
	_, err := a.Page(context.Background(), wiki.PageRef{Title: "Nope"})
	if !errors.Is(err, wiki.ErrPageNotFound) {
		t.Errorf("got %v, want wiki.ErrPageNotFound", err)
	}
}

// The interface is what the CLI and the TUI both hold.
var _ wiki.Wiki = (*Adapter)(nil)

// Confluence v1 is /rest/api on Data Center and /wiki/rest/api on Cloud --
// one version, two base paths, so the version cannot disambiguate them and
// the HOST must.
//
// Measured in P0: on a *.atlassian.net site /rest/api/space answers 404 and
// /wiki/rest/api/space answers 401, so the prefix is required rather than
// merely tolerated. Before this, `antler auth test` against a Cloud Confluence
// reported "404 not found: /rest/api/user/current" for a credential that was
// perfectly good.
// TestTheBasePathIsGivenNotDerived. This package used to compute the base path
// from the host: "/wiki/rest/api" when it ended ".atlassian.net", "/rest/api"
// otherwise. That rule is gone -- which deployment a source is, is
// configuration, and the contract it declares carries the path here.
//
// The host-suffix edge cases that used to live in this test went with the
// rule. They were checking a guess, and the guess was removed rather than
// relocated: a Cloud site on a custom domain and a Data Center behind an
// atlassian.net vanity host each broke it, in opposite directions.
func TestTheBasePathIsGivenNotDerived(t *testing.T) {
	for _, c := range []struct{ given, want string }{
		{"", DefaultBasePath},
		{"/rest/api", "/rest/api"},
		{"/wiki/rest/api", "/wiki/rest/api"},
	} {
		if got := New(nil, c.given).base; got != c.want {
			t.Errorf("New(nil, %q).base = %q, want %q", c.given, got, c.want)
		}
	}
	// Capabilities must still answer without a client at all.
	if !New(nil, "").Capabilities().Can(wiki.FeatureStructuredQuery) {
		t.Error(`New(nil, "") stopped working`)
	}
}

// servePages answers each request by its `start`, the way Confluence pages a
// space listing: up to two results a page, and `_links.next` until the last.
func servePages(t *testing.T, keys []string) (*Adapter, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		start := 0
		fmt.Sscan(r.URL.Query().Get("start"), &start)
		end := start + 2 // the server's own cap, below what was asked
		if end > len(keys) {
			end = len(keys)
		}
		var results []string
		for _, k := range keys[start:end] {
			results = append(results, `{"key":"`+k+`","name":"Space `+k+`"}`)
		}
		next := ""
		if end < len(keys) {
			next = `,"next":"/rest/api/space?start=` + fmt.Sprint(end) + `"`
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"results":[%s],"start":%d,"size":%d,"_links":{"base":"x"%s}}`,
			strings.Join(results, ","), start, end-start, next)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", Kind: "confluence",
	}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c, ""), &asked
}

// #209: one request was all a listing sent, so a server capping its page
// below -n answered a list that looked complete.
func TestASpaceListingFollowsTheServersPagesUpToTheLimit(t *testing.T) {
	a, asked := servePages(t, []string{"A", "B", "C", "D", "E"})
	got, err := a.Spaces(context.Background(), 4)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, s := range got {
		keys = append(keys, s.Key)
	}
	if strings.Join(keys, "") != "ABCD" {
		t.Fatalf("keys = %v, want A..D across two pages", keys)
	}
	if len(*asked) != 2 || !strings.Contains((*asked)[1], "start=2") {
		t.Fatalf("asked %v", *asked)
	}
	for _, q := range *asked {
		if !strings.Contains(q, "type=global") {
			t.Fatalf("Spaces stopped asking for global spaces: %s", q)
		}
	}
	// --json-raw: one document holding every page's results, not the first page
	var raw struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(a.LastRaw(), &raw); err != nil || len(raw.Results) != 4 {
		t.Fatalf("LastRaw = %s (%v)", a.LastRaw(), err)
	}
}

func TestASpaceListingStopsWhenTheServerRunsOut(t *testing.T) {
	a, asked := servePages(t, []string{"A", "B", "C"})
	got, err := a.SpacesOfType(context.Background(), 50, wiki.SpaceTypeAll)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %v, %v", got, err)
	}
	if len(*asked) != 2 {
		t.Fatalf("asked %v; want two pages and no third", *asked)
	}
	for _, q := range *asked {
		if strings.Contains(q, "type=") {
			t.Fatalf("--type all still filtered: %s", q)
		}
	}
	// a single page hands its own bytes back
	one, _ := servePages(t, []string{"A"})
	if _, err := one.SpacesOfType(context.Background(), 50, wiki.SpaceTypePersonal); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(one.LastRaw()), `"_links"`) {
		t.Fatalf("a one-page listing's raw was rebuilt: %s", one.LastRaw())
	}
}

// #225: a page's attachments, across Confluence's pages, each with a path to
// its bytes under the application's context path.
func TestPageAttachmentsFollowPagesAndKeepTheContextPath(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("start") == "" {
			fmt.Fprint(w, `{"results":[{"id":"att1","title":"spec v2.yaml",
				"extensions":{"mediaType":"text/yaml","fileSize":1234},
				"_links":{"download":"/download/attachments/77/spec%20v2.yaml?version=1&api=v2"}}],
				"_links":{"next":"/rest/api/content/77/child/attachment?start=1"}}`)
			return
		}
		fmt.Fprint(w, `{"results":[{"id":"att2","title":"diagram.png","extensions":{},
			"_links":{"download":"/download/attachments/77/diagram.png"}}],"_links":{}}`)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", Kind: "confluence"}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())

	for base, prefix := range map[string]string{"": "", "/wiki/rest/api": "/wiki"} {
		asked = nil
		got, err := New(c, base).PageAttachments(context.Background(), "77")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || len(asked) != 2 {
			t.Fatalf("base %q: %d attachments over %d requests (%v)", base, len(got), len(asked), asked)
		}
		if got[0].Filename != "spec v2.yaml" || got[0].Size == nil || *got[0].Size != 1234 || got[0].MimeType != "text/yaml" {
			t.Fatalf("base %q: first = %+v", base, got[0])
		}
		if want := prefix + "/download/attachments/77/spec%20v2.yaml?version=1&api=v2"; got[0].ContentPath != want {
			t.Fatalf("base %q: path %q, want %q", base, got[0].ContentPath, want)
		}
		if got[1].Size != nil {
			t.Fatalf("an unreported size read as %d rather than absent", *got[1].Size)
		}
	}
}
