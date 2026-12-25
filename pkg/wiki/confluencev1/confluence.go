// Package confluencev1 implements wiki.Wiki over Confluence's /rest/api.
//
// Named for the REST contract rather than the deployment. The version is what
// actually differs between servers, and a name like "confluencedc" hides that:
// Cloud's /api/v2 is a different contract, not the same one in a different
// place. Confluence v1 is /rest/api on Data Center and /wiki/rest/api on Cloud
// -- one version, two base paths -- so the base path belongs to the adapter and
// phase 7 supplies it. Nothing here hardcodes a host.
package confluencev1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// pageExpand is what a rendered page needs. In one place because the two page
// requests must ask for the same thing -- otherwise a title lookup would render
// differently from an id lookup, which is the kind of difference nobody reports
// as a bug because it looks like the page changed.
const pageExpand = "body.storage,version,space"

// Adapter reads one Confluence source.
type Adapter struct {
	c       *transport.Client
	base    string
	lastRaw []byte
}

// New returns an adapter over an already-targeted client.
//
// The base path is derived from the HOST, which is the wrinkle the package
// doc already names: Confluence v1 is /rest/api on Data Center and
// /wiki/rest/api on Cloud -- one version, two base paths, so the version
// cannot disambiguate them and the deployment must.
//
// Measured (P0, 2026-09-21): on a *.atlassian.net site /rest/api/space
// answers 404 while /wiki/rest/api/space answers 401, so the prefix is
// required rather than merely accepted. Before this, `antler auth test` against
// a Cloud Confluence reported "404 not found: /rest/api/user/current" -- a
// working credential reading as a missing endpoint.
// New takes the base path rather than deriving it. An empty one means the
// Data Center default, which keeps every existing caller and test correct.
//
// A nil client is legitimate: Capabilities() answers without one, and a test
// that only asks what this adapter can express should not have to stand up a
// server to find out.
func New(c *transport.Client, basePath string) *Adapter {
	if basePath == "" {
		basePath = DefaultBasePath
	}
	return &Adapter{c: c, base: basePath}
}

// DefaultBasePath is what a source that declares no contract gets, and is
// what Data Center serves.
//
// The base path used to be sniffed from the host: "/wiki/rest/api" when it
// ended ".atlassian.net", "/rest/api" otherwise. That rule is gone from this
// package, along with the two other copies of it. Which deployment a source is
// is configuration -- the source declares its contract, the contract carries
// the base path, and it arrives here as an argument.
const DefaultBasePath = "/rest/api"

// Capabilities declares CQL. GitLab Wiki will not, which is the point.
func (a *Adapter) Capabilities() wiki.Capabilities {
	return wiki.Capabilities{Features: []string{wiki.FeatureStructuredQuery}}
}

func (a *Adapter) LastRaw() []byte { return a.lastRaw }

// Words: Confluence, on Data Center and Cloud alike.
func (a *Adapter) Words() wiki.Words { return wiki.Words{Product: "Confluence"} }

func (a *Adapter) Page(ctx context.Context, ref wiki.PageRef) (*wiki.Page, error) {
	if ref.ByID() {
		var d map[string]any
		raw, _, err := a.c.JSONRaw(ctx, a.base+"/content/"+ref.ID,
			url.Values{"expand": {pageExpand}}, &d)
		if err != nil {
			return nil, err
		}
		a.lastRaw = raw
		return pageFrom(d), nil
	}
	pages, err := a.pagesTitled(ctx, ref)
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		// The sentinel, not a sentence: the caller has the title and the space
		// the person typed and renders them the way it renders every other
		// value. See wiki.ErrPageNotFound.
		return nil, wiki.ErrPageNotFound
	}
	return &pages[0], nil
}

// PagesTitled returns every page matching a title ref, not just the first.
//
// Choosing one and warning about the rest is CLI policy -- the command prints
// "[N matches; showing first. Narrow with --space]" -- and an adapter that
// silently picked would take that decision away from the only layer that can
// report it to a person.
func (a *Adapter) PagesTitled(ctx context.Context, ref wiki.PageRef) ([]wiki.Page, error) {
	return a.pagesTitled(ctx, ref)
}

func (a *Adapter) pagesTitled(ctx context.Context, ref wiki.PageRef) ([]wiki.Page, error) {
	q := url.Values{"title": {ref.Title}, "expand": {pageExpand}, "limit": {"5"}}
	if ref.Space != "" {
		q["spaceKey"] = []string{ref.Space}
	}
	var res map[string]any
	raw, _, err := a.c.JSONRaw(ctx, a.base+"/content", q, &res)
	if err != nil {
		return nil, err
	}
	// LastRaw is the CHOSEN PAGE, not the search envelope: --json-raw promises
	// the output as it was, and this command has never printed the envelope.
	if first, ok := firstElement(raw, "results"); ok {
		a.lastRaw = first
	}
	var out []wiki.Page
	for _, r := range listOf(res["results"]) {
		m, _ := r.(map[string]any)
		out = append(out, *pageFrom(m))
	}
	return out, nil
}

func (a *Adapter) Search(ctx context.Context, q wiki.Query, limit int) ([]wiki.Page, int, error) {
	cql := q.Raw
	if cql == "" {
		cql = q.Text
	}
	var d map[string]any
	raw, _, err := a.c.JSONRaw(ctx, a.base+"/content/search",
		url.Values{"cql": {cql}, "limit": {fmt.Sprint(limit)}, "expand": {"space,version"}}, &d)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = raw
	var out []wiki.Page
	for _, r := range listOf(d["results"]) {
		m, _ := r.(map[string]any)
		out = append(out, *pageFrom(m))
	}
	// The server's own total, falling back to the page length when it reports
	// none -- which is what this command has always printed.
	total := len(out)
	if v, ok := d["totalSize"]; ok {
		total = int(numOf(v))
	}
	return out, total, nil
}

func (a *Adapter) Spaces(ctx context.Context, limit int) ([]wiki.Space, error) {
	return a.SpacesOfType(ctx, limit, wiki.SpaceTypeGlobal)
}

// spacePageCap bounds how many pages one listing walks, so a server whose
// `next` never ends cannot hold the command for ever.
const spacePageCap = 50

// SpacesOfType lists spaces of one type -- global, personal, or all -- and
// follows `_links.next` until it has limit of them (#209). One request used to
// be all it sent, so a server capping its page below limit answered a list
// that looked complete and was not, which is exactly the wrong thing for the
// question this command is usually asked: "can I see that space?".
func (a *Adapter) SpacesOfType(ctx context.Context, limit int, typ wiki.SpaceType) ([]wiki.Space, error) {
	var out []wiki.Space
	var raws []any
	var first map[string]any
	start := 0
	for page := 0; page < spacePageCap && len(out) < limit; page++ {
		q := url.Values{"limit": {fmt.Sprint(limit - len(out))}}
		// The first request is the one this command always sent, byte for
		// byte -- the recorded corpus is keyed on it -- so `start` rides only
		// on the pages after it.
		if start > 0 {
			q.Set("start", fmt.Sprint(start))
		}
		if typ != wiki.SpaceTypeAll {
			q.Set("type", string(typ))
		}
		var d map[string]any
		raw, _, err := a.c.JSONRaw(ctx, a.base+"/space", q, &d)
		if err != nil {
			return nil, err
		}
		if first == nil {
			first, a.lastRaw = d, raw
		}
		results := listOf(d["results"])
		raws = append(raws, results...)
		for _, r := range results {
			m, _ := r.(map[string]any)
			out = append(out, wiki.Space{Key: strOf(m["key"]), Name: strOf(m["name"])})
		}
		links, _ := d["_links"].(map[string]any)
		if len(results) == 0 || strOf(links["next"]) == "" {
			break
		}
		start += len(results)
	}
	if len(out) > limit {
		out, raws = out[:limit], raws[:limit]
	}
	// --json-raw promises the output as it was: one response hands its own
	// bytes back, several are one document with every page's results in it.
	if len(raws) != len(listOf(first["results"])) {
		first["results"], first["size"], first["start"] = raws, len(raws), 0
		delete(first, "_links")
		if b, err := json.Marshal(first); err == nil {
			a.lastRaw = b
		}
	}
	return out, nil
}

// attachmentPageCap bounds how many pages of attachments one listing walks,
// so a server whose `next` never ends cannot hold the command for ever.
const attachmentPageCap = 50

// PageAttachments lists a page's attachments, following `_links.next` to the
// last (#225). The download link the server gives is relative to the
// application's context path, which this adapter already knows as its base
// path less the REST suffix -- /wiki on Cloud, often empty on Data Center.
//
// UNMEASURED: written from Atlassian's documented v1 shape
// (/content/{id}/child/attachment, extensions.fileSize, _links.download)
// with no live server to check it against, which this repository has learned
// not to treat as evidence. The tests grade the documented shape; the first
// live run should be read, not assumed.
func (a *Adapter) PageAttachments(ctx context.Context, pageID string) ([]wiki.Attachment, error) {
	prefix := strings.TrimSuffix(a.base, "/rest/api")
	var out []wiki.Attachment
	start := 0
	for page := 0; page < attachmentPageCap; page++ {
		q := url.Values{"limit": {"100"}}
		if start > 0 {
			q.Set("start", fmt.Sprint(start))
		}
		var d map[string]any
		raw, _, err := a.c.JSONRaw(ctx, a.base+"/content/"+url.PathEscape(pageID)+"/child/attachment", q, &d)
		if err != nil {
			return nil, err
		}
		if page == 0 {
			a.lastRaw = raw
		}
		results := listOf(d["results"])
		for _, r := range results {
			m, _ := r.(map[string]any)
			ext, _ := m["extensions"].(map[string]any)
			links, _ := m["_links"].(map[string]any)
			at := wiki.Attachment{
				ID: strOf(m["id"]), Filename: strOf(m["title"]),
				MimeType: strOf(ext["mediaType"]),
			}
			if v, ok := ext["fileSize"]; ok {
				n := int64(numOf(v))
				at.Size = &n
			}
			if dl := strOf(links["download"]); dl != "" {
				at.ContentPath = prefix + dl
			}
			out = append(out, at)
		}
		links, _ := d["_links"].(map[string]any)
		if len(results) == 0 || strOf(links["next"]) == "" {
			break
		}
		start += len(results)
	}
	return out, nil
}

func pageFrom(d map[string]any) *wiki.Page {
	space, _ := d["space"].(map[string]any)
	version, _ := d["version"].(map[string]any)
	body, _ := d["body"].(map[string]any)
	storage, _ := body["storage"].(map[string]any)
	return &wiki.Page{
		ID:      strOf(d["id"]),
		Title:   strOf(d["title"]),
		Space:   wiki.Space{Key: strOf(space["key"]), Name: strOf(space["name"])},
		Version: int(numOf(version["number"])),
		Body:    markup.HTMLToText(strOf(storage["value"])),
		Blocks:  markup.HTMLToBlocks(strOf(storage["value"])),
	}
}

// firstElement returns the first element of a named array, with its bytes
// untouched.
//
// internal/cli has rawList, which keeps a whole array parsed and raw in step so
// a filtered list can still print the server's key order. This needs one
// element and nothing else, so it does not reach across for that type: ten
// call sites there would have had to move for a use that wants none of it.
func firstElement(doc []byte, field string) ([]byte, bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, false
	}
	v, ok := m[field]
	if !ok || len(bytes.TrimSpace(v)) == 0 {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(v, &items); err != nil || len(items) == 0 {
		return nil, false
	}
	return items[0], true
}

func listOf(v any) []any {
	l, _ := v.([]any)
	return l
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func numOf(v any) int64 {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return i
	case float64:
		return int64(n)
	case int64:
		return n
	}
	return 0
}
