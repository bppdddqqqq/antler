// Package gitlabv4 implements wiki.Wiki over GitLab's /api/v4 project wikis:
// reads only.
//
// Named for the REST contract rather than the deployment, like its siblings.
// It is a separate package from pkg/tracker/gitlabv4 and
// pkg/forge/gitlabv4 for the reason those two are separate from each
// other: they implement different interfaces over different endpoints and
// share a hostname, not a contract.
//
// The contract here was MEASURED against gitlab.com rather than read. Three
// shapes matter and none is guessable: a wiki LIST carries no content at all,
// so reading a page is always a second request; the list is the whole wiki
// whatever it is asked, since per_page and page are ignored (see Pages); and a
// project with the wiki switched off answers 403, not 404 and not an empty
// list.
package gitlabv4

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	trackergl "github.com/bppdddqqqq/antler/pkg/tracker/gitlabv4"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// Adapter reads one GitLab source's project wikis.
type Adapter struct {
	c      *transport.Client
	source string
	// projects is the configured project list, in configuration order. A
	// GitLab project is the container for all three roles, so the wiki role
	// addresses the same repos the code role does and needs no configuration
	// key of its own (spec D9). It is also, literally, what Spaces returns.
	projects []string
	lastRaw  []byte
}

// New builds the adapter around an already-authenticated client.
func New(c *transport.Client, source string, projects []string) *Adapter {
	return &Adapter{c: c, source: source, projects: projects}
}

// Capabilities declares nothing, and the emptiness is the statement.
//
// wiki.FeatureStructuredQuery is what Confluence's CQL earns. GitLab's wiki
// has no query language and no per-project wiki search in this API version,
// and the package doc on that constant already named this adapter as the one
// that would leave it out rather than pretending its text search were one.
func (a *Adapter) Capabilities() wiki.Capabilities { return wiki.Capabilities{} }

// LastRaw is the bytes of the most recent read, for --json-raw.
func (a *Adapter) LastRaw() []byte { return a.lastRaw }

// Words: a project's own wiki, which is GitLab's, not a product of its own.
func (a *Adapter) Words() wiki.Words { return wiki.Words{Product: "GitLab wiki"} }

func base(project string) string {
	return "/api/v4/projects/" + url.PathEscape(project) + "/wikis"
}

// wirePage is one GET /projects/:p/wikis/:slug response. A LIST entry is the
// same shape with Content absent, which is the measured fact that makes a
// body always cost a second request (spec D7).
type wirePage struct {
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Content string `json:"content"`
}

// toPage normalises one entry.
//
// Version is 0, and that is the true answer rather than an unfilled one:
// GitLab's wiki API carries no version number on a page. The history is a
// separate concept reached through the repository behind the wiki, which this
// adapter does not read.
//
// Body is handed back as stored. GitLab wikis are Markdown (or asciidoc, rst
// or org, per Format), and wiki.Page.Body is defined as text already converted
// from whatever the server stores -- for Confluence that means storage-format
// HTML becomes text, and for Markdown it means nothing to do. Converting it
// further would only delete characters a reader typed.
func toPage(w wirePage, project string) wiki.Page {
	return wiki.Page{
		ID:    w.Slug,
		Title: w.Title,
		Space: spaceFor(project),
		Body:  w.Content,
	}
}

// spaceFor is one project as a Space.
//
// wiki.Space models the CONTAINER a page lives in, deliberately not "a
// Confluence space", which is exactly what lets a GitLab project fill it.
// Key is the whole namespace path, because that is what addresses the project
// and what a --space narrows by; Name is the project's own last segment,
// which is what a person reads in a listing.
func spaceFor(project string) wiki.Space {
	name := project
	if i := strings.LastIndex(project, "/"); i >= 0 && i < len(project)-1 {
		name = project[i+1:]
	}
	return wiki.Space{Key: project, Name: name}
}

// project decides which project a ref addresses: the one it names, or the
// single configured one. With more than one configured and none named it is
// refused by name, the same rule and for the same reason the tracker adapter
// applies to a bare issue number.
func (a *Adapter) project(space string) (string, error) {
	if space != "" {
		return space, nil
	}
	switch len(a.projects) {
	case 0:
		return "", fmt.Errorf("no project was named, and source %q has none configured", a.source)
	case 1:
		return a.projects[0], nil
	}
	return "", fmt.Errorf("no project was named, and source %q has %d configured, so the page is ambiguous.\n"+
		"  narrow with --space <group>/<project>:  %s",
		a.source, len(a.projects), strings.Join(a.projects, "  "))
}

// Page fetches one page.
//
// A GitLab wiki page is addressed by SLUG, which is what PageRef.ID carries
// here -- there are no page ids. A title lookup costs a listing plus a fetch,
// because the listing carries no content; see PagesTitled.
func (a *Adapter) Page(ctx context.Context, ref wiki.PageRef) (*wiki.Page, error) {
	project, err := a.project(ref.Space)
	if err != nil {
		return nil, err
	}
	if ref.ByID() {
		return a.bySlug(ctx, project, ref.ID)
	}
	pages, err := a.PagesTitled(ctx, ref)
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		// The sentinel, not a sentence: the caller has the title and the
		// space the person typed and renders them the way it renders every
		// other value. See wiki.ErrPageNotFound.
		return nil, wiki.ErrPageNotFound
	}
	return &pages[0], nil
}

func (a *Adapter) bySlug(ctx context.Context, project, slug string) (*wiki.Page, error) {
	var w wirePage
	// The slug may itself hold slashes -- a page under a directory is
	// "ops/runbooks/restart" -- and it is ONE path segment to GitLab, so it
	// is escaped whole, the same way the project path is.
	raw, _, err := a.c.JSONRaw(ctx, base(project)+"/"+url.PathEscape(slug), nil, &w)
	if err != nil {
		return nil, trackergl.FeatureRefusal(err, project, "the wiki")
	}
	a.lastRaw = raw
	p := toPage(w, project)
	return &p, nil
}

// PagesTitled returns every page whose title matches, not just the first.
//
// It is the same escape hatch the Confluence adapter offers and for the same
// reason: choosing one match and warning about the rest is CLI policy, and an
// adapter that silently picked would take that decision away from the only
// layer that can report it to a person.
//
// The listing carries no content, so each match costs a second request. Only
// the matches are fetched, never the whole wiki: a title lookup on a large
// wiki should not turn into a crawl.
func (a *Adapter) PagesTitled(ctx context.Context, ref wiki.PageRef) ([]wiki.Page, error) {
	project, err := a.project(ref.Space)
	if err != nil {
		return nil, err
	}
	list, err := a.list(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []wiki.Page
	for _, w := range list {
		if !strings.EqualFold(strings.TrimSpace(w.Title), strings.TrimSpace(ref.Title)) {
			continue
		}
		p, err := a.bySlug(ctx, project, w.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// list is one project's wiki listing: every page's slug and title, no content.
func (a *Adapter) list(ctx context.Context, project string) ([]wirePage, error) {
	var list []wirePage
	raw, _, err := a.c.JSONRaw(ctx, base(project), nil, &list)
	if err != nil {
		return nil, trackergl.FeatureRefusal(err, project, "the wiki")
	}
	a.lastRaw = raw
	return list, nil
}

// Pages lists one project's pages, in the server's own order, with no bodies.
// It is wiki.PageLister, and it exists because Search cannot: a GitLab
// project's spaces row was otherwise one a person could see and not enter
// (#176).
//
// One request, whatever limit is, and that was measured rather than read: on
// gitlab.com, 2026-09-24, wireshark/wireshark's wiki answered all 974 pages in
// one 95 KB response, per_page=5 and page=2 changed nothing, and neither
// X-Total nor X-Next-Page came back. So limit trims what is returned and saves
// no request, and nothing here pages. The order is the wiki repository's file
// paths ("FP-Hint" before "FP", because "-" sorts before ".md"'s "."), which
// is near-alphabetical and is left alone: re-sorting would put this adapter's
// idea of order in place of the server's.
func (a *Adapter) Pages(ctx context.Context, space string, limit int) ([]wiki.Page, error) {
	project, err := a.project(space)
	if err != nil {
		return nil, err
	}
	list, err := a.list(ctx, project)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	out := make([]wiki.Page, 0, len(list))
	for _, w := range list {
		out = append(out, toPage(w, project))
	}
	return out, nil
}

// Search is refused, by capability rather than by approximation (spec D7).
//
// GitLab's wiki has no CQL and no per-project wiki search in this API
// version. The alternative -- fetching every page and matching client-side --
// would look like search and behave like a crawl, and a crawl that reports
// its own partial result as a match count is the silent wrong answer the
// capability exists to prevent.
func (a *Adapter) Search(ctx context.Context, q wiki.Query, limit int) ([]wiki.Page, int, error) {
	return nil, 0, fmt.Errorf("GitLab's wiki cannot be searched through this API: it has no query language, " +
		"and matching every page client-side would be a crawl rather than a search.\n" +
		"  list the pages of one project instead:  antler spaces, then antler page --title <title> --space <group>/<project>")
}

// Spaces lists the CONFIGURED projects, one Space each, and calls nothing.
//
// GitLab has no "list wikis across projects" endpoint. Inventing one by
// walking every project the token can see would turn a listing into an
// unbounded crawl -- and on a large instance, one that never finishes.
//
// limit bounds the result for the same reason it bounds every other listing,
// even though nothing is fetched: a caller that asked for ten should get ten.
func (a *Adapter) Spaces(ctx context.Context, limit int) ([]wiki.Space, error) {
	projects := a.projects
	if limit > 0 && len(projects) > limit {
		projects = projects[:limit]
	}
	out := make([]wiki.Space, 0, len(projects))
	for _, p := range projects {
		out = append(out, spaceFor(p))
	}
	return out, nil
}

var (
	_ wiki.Wiki       = (*Adapter)(nil)
	_ wiki.PageLister = (*Adapter)(nil)
)
