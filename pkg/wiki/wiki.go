// Package wiki is the wiki abstraction: one interface, with a per-kind
// implementation, the same arrangement pkg/forge has for code hosts and
// pkg/tracker has for issue trackers.
//
// It is NOT Jira wiki markup. markup.WikiToLines converts that -- a text format
// found inside a Jira description -- and shares nothing with this package but
// the word. The collision is stated here, first, because the two are one import
// away from each other and a reader who conflates them will go looking for a
// parser that is not in this directory.
package wiki

import (
	"context"
	"errors"

	"github.com/bppdddqqqq/antler/pkg/markup"
)

// ErrPageNotFound is returned when a ref matches no page.
//
// A sentinel rather than a formatted message, because the sentence a person
// reads names the title and the space they typed, and rendering a value the way
// the rest of the CLI renders one is internal/cli's job. An adapter that
// formatted it would be writing user-facing copy from behind two layers.
var ErrPageNotFound = errors.New("no such page")

// Feature names a capability a wiki may or may not have.
const (
	// FeatureStructuredQuery: Search honours Query.Raw as a server-side query
	// language. Confluence has CQL. GitLab Wiki has no equivalent and will
	// leave this out rather than pretending its text search is one -- which is
	// the whole reason a capability is declared rather than assumed.
	FeatureStructuredQuery = "structured-query"
)

// Capabilities declares what a wiki can express, so a refusal is declared
// rather than discovered as a 400.
type Capabilities struct{ Features []string }

// Can reports whether a feature is one this wiki has.
func (c Capabilities) Can(feature string) bool {
	for _, f := range c.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// Space is the container a page lives in.
//
// Deliberately not "a Confluence space": GitLab's wiki pages live in a project,
// and modelling the container rather than one vendor's name for it is what lets
// that adapter fill this in without introducing a second concept.
type Space struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// PageRef addresses one page, either by id or by title within a space.
//
// One type rather than two methods, because the command is one command: `antler
// page` takes an id or --title, and splitting it here would put "which did the
// user give me" in internal/cli and again in internal/tui.
type PageRef struct {
	ID    string
	Title string
	// Space is optional. It narrows a Title lookup, and on a wiki whose ids
	// are only unique within a space -- a GitLab slug inside a project -- it
	// is what makes an ID lookup unambiguous. Confluence ignores it by ID.
	Space string
}

// ByID reports whether this ref addresses a page by its identifier. The adapter
// sends a different request for each, so guessing wrong is a lookup against the
// wrong endpoint rather than a near miss.
func (r PageRef) ByID() bool { return r.ID != "" }

// Page is one wiki page.
type Page struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Space   Space  `json:"space"`
	Version int    `json:"version"`
	// Body is text, already converted from whatever the server stores --
	// storage-format HTML here, ADF on Cloud, Markdown on GitLab. The adapter
	// owns that conversion because the encoding is the adapter's fact; a caller
	// handed the raw form would have to know which form it had.
	Body string `json:"body"`
	// Blocks is the same page as structure, for a client that can draw a table
	// or a callout. nil where the server stores Markdown: Body is that Markdown
	// already. Kept out of --json, whose reader has Body.
	Blocks []markup.Block `json:"-"`
}

// Query is a wiki search.
type Query struct {
	// Text is a plain-words search, which every wiki can do.
	Text string
	// Raw is a server-side query language, honoured only by an adapter that
	// declares FeatureStructuredQuery.
	Raw string
}

// Wiki is the read interface. Every method addresses ONE source.
//
// There is no WikiWriter. antler has no wiki write command, and an interface with
// no implementation is a claim nothing checks -- the reason pkg/tracker
// gave for deferring its own writer, applied here before the same thing could
// happen twice.
type Wiki interface {
	// Page fetches one page.
	Page(ctx context.Context, ref PageRef) (*Page, error)
	// Search returns pages matching q, at most limit of them, plus the server's
	// own reported total.
	//
	// The total is a second return value for the reason tracker.Issues.Search
	// carries one: once limit bounds a page, len(results) and "how many match"
	// are different questions, and printing the first understates every space
	// with more pages than fit on one page.
	Search(ctx context.Context, q Query, limit int) ([]Page, int, error)
	// Spaces lists the containers pages live in.
	Spaces(ctx context.Context, limit int) ([]Space, error)
	// Capabilities declares what this wiki can express.
	Capabilities() Capabilities
	// LastRaw returns the server payload behind the last call, for --json-raw.
	LastRaw() []byte
}

// Words is how a wiki names itself: forge.Words' Product, for the wiki role.
type Words struct {
	// Product is the wiki as a person reading a terminal names it --
	// "Confluence", or "GitLab wiki" for a project's own -- never a contract
	// id.
	Product string
}

// Vocabulary is a wiki that says what it calls itself.
//
// Optional, and asked for by type assertion, for forge.Vocabulary's reason:
// the alternative is a caller comparing a source's kind to a list of names it
// keeps, a second answer to "which wiki is this" that the next adapter would
// not be in. A caller holding a wiki without it keeps its own word.
type Vocabulary interface {
	Words() Words
}

// SpaceType narrows a space listing. Confluence has global and personal
// spaces; a personal one is a person's own, and there are usually far more of
// them, which is why a listing asks for global unless told otherwise.
type SpaceType string

const (
	SpaceTypeGlobal   SpaceType = "global"
	SpaceTypePersonal SpaceType = "personal"
	SpaceTypeAll      SpaceType = "all"
)

// SpaceTypeLister is a wiki whose spaces have a type to list by (#209).
// Optional, and asked for by type assertion: only Confluence has the
// distinction, so a GitLab wiki refuses --type by name rather than ignoring it.
type SpaceTypeLister interface {
	SpacesOfType(ctx context.Context, limit int, typ SpaceType) ([]Space, error)
}

// Attachment is one file attached to a page (#225).
type Attachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Size     *int64 `json:"size,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	// ContentPath is the already-escaped path to the bytes on this source's
	// own host, which the adapter derives from the server's download link --
	// tracker.Attachment's field, for its reason.
	ContentPath string `json:"-"`
}

// AttachmentLister is a wiki that can list a page's attachments. Optional,
// and asked for by type assertion: a GitLab wiki's uploads are links in the
// page's own text, so it refuses by name rather than reading prose for them --
// the reason tracker/gitlabv4 gives for issues.
type AttachmentLister interface {
	PageAttachments(ctx context.Context, pageID string) ([]Attachment, error)
}

// PageLister is a wiki that can list one space's pages without a query
// language. Optional, and asked for by type assertion (#176).
//
// It is not on Wiki because not every wiki needs it to answer "what is in this
// space": Confluence asks that with CQL, which also orders the answer by what
// changed last. A wiki WITHOUT FeatureStructuredQuery has no such query, and
// without this its spaces were a list a person could see and not enter. Only
// the GitLab adapter implements it; a caller that finds neither this nor the
// structured query refuses by name.
//
// Page.Body is empty on what it returns: the listing is the titles, and a body
// is fetched when a page is opened, the way Page already does.
type PageLister interface {
	// Pages lists the pages in space, at most limit of them, or all of them
	// when limit is 0 or less.
	Pages(ctx context.Context, space string, limit int) ([]Page, error)
}
