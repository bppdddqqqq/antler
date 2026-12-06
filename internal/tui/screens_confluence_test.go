package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// errTest stands in for anything the network can do: a dead PAT, a dropped
// VPN. What matters is that it reaches the screen.
var errTest = errors.New("Is the VPN up?")

// fakeWiki stands in for an adapter. It records the query it was asked for,
// which is how the CQL test still checks the caller's rule reached the server
// now that the screens no longer build a URL.
type fakeWiki struct {
	spaces   []wiki.Space
	pages    []wiki.Page
	page     *wiki.Page
	err      error
	gotQuery []wiki.Query
}

func (f *fakeWiki) Page(_ context.Context, ref wiki.PageRef) (*wiki.Page, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.page, nil
}

func (f *fakeWiki) Search(_ context.Context, q wiki.Query, _ int) ([]wiki.Page, int, error) {
	f.gotQuery = append(f.gotQuery, q)
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.pages, len(f.pages), nil
}

func (f *fakeWiki) Spaces(_ context.Context, _ int) ([]wiki.Space, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.spaces, nil
}

func (f *fakeWiki) Capabilities() wiki.Capabilities {
	return wiki.Capabilities{Features: []string{wiki.FeatureStructuredQuery}}
}

func (f *fakeWiki) LastRaw() []byte { return nil }

// Words is Confluence's, the vocabulary every golden was drawn in, as
// fakeCode's is Bitbucket's.
func (f *fakeWiki) Words() wiki.Words { return wiki.Words{Product: "Confluence"} }

// wikiOpts is a caller-shaped Options for the Confluence screens. The
// bare-words-to-CQL rule is handed in for the same reason the JQL builders
// are: `antler cql` already owns it, and a second copy would let the TUI and the
// command disagree about what a typed word means.
func wikiOpts(w wiki.Wiki) Options {
	return Options{
		Wiki: w,
		CQL: func(q string) string {
			if strings.ContainsAny(q, "~=<>") {
				return q
			}
			return `text ~ "` + q + `"`
		},
	}
}

func TestTheConfluenceMenuOffersSpacesAndSearch(t *testing.T) {
	opts := wikiOpts(&fakeWiki{})
	m := newModel(opts)
	rows := screenRows(t, &m, confluenceMenuScreen(m.cache, opts))
	var joined string
	for _, r := range rows {
		joined += r.text() + "\n"
	}
	for _, want := range []string{"Spaces", "Search"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the menu does not offer %q:\n%s", want, joined)
		}
	}
}

// Nor does the root menu's row promise one: it read "GitLab wiki - search"
// over a menu that has no Search row. It names what the menu does offer.
func TestTheRootRowOfAWikiThatCannotBeSearchedSaysSpaces(t *testing.T) {
	w := &gitlabWiki{fakeWiki: fakeWiki{spaces: []wiki.Space{{Key: "acme/widgets", Name: "widgets"}}}}
	s := newSession(t, wikiOpts(w), 80, 16)
	s.press("0")
	if sc := s.screen(); sc.contains("- search") || !sc.contains("Confluence - spaces") {
		t.Fatalf("the root row of a wiki that cannot be searched:\n%s", sc)
	}
	searchable := demoOptions(t)
	if sc := newSession(t, searchable, 80, 24).screen(); !sc.contains("Confluence - search") {
		t.Fatalf("the root row of a wiki that can be searched:\n%s", sc)
	}
}

// A wiki that cannot be searched is not offered a Search row: on a GitLab
// wiki it led to a prompt whose every answer was the adapter's refusal, under
// the red banner -- the dead end #176 took off Enter on a space, left on the
// menu. Found by walking the TUI against the GitLab corpus.
//
// Regenerate with: go test ./internal/tui/ -run TestAWikiThatCannotBeSearchedIsOfferedNoSearch -update
func TestAWikiThatCannotBeSearchedIsOfferedNoSearch(t *testing.T) {
	w := &gitlabWiki{fakeWiki: fakeWiki{spaces: []wiki.Space{{Key: "acme/widgets", Name: "widgets"}}}}
	s := newSession(t, wikiOpts(w), 80, 16)
	s.press("enter") // the wiki menu
	s.assertFrame(t)
	sc := s.screen()
	if !sc.contains("Spaces") || sc.contains("Search") {
		t.Fatalf("the menu of a wiki that cannot be searched offers Search:\n%s", sc)
	}
	sc.assertMatchesGolden(t, "wiki-menu-unsearchable")
	s.press("j", "enter") // where Search would have been: still the spaces
	if len(w.gotQuery) != 0 {
		t.Fatalf("searched %v on a wiki that declares no structured query", w.gotQuery)
	}
}

func TestTheSpacesScreenListsKeyAndName(t *testing.T) {
	opts := wikiOpts(&fakeWiki{spaces: []wiki.Space{{Key: "ENG", Name: "Engineering"}}})
	m := newModel(opts)
	rows := screenRows(t, &m, spacesScreen(m.cache, opts))
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	if !strings.Contains(rows[0].text(), "ENG") || !strings.Contains(rows[0].text(), "Engineering") {
		t.Fatalf("row = %q, want the key and the name", rows[0].text())
	}
}

// A Confluence Cloud personal space key is "~" followed by the user's account
// id, which runs well past the 12 the fixed column used to give it. It must
// grow the column rather than lose characters to render.Fit's ellipsis: the
// key is the one cell a reader retypes into `antler cql 'space=...'` or a
// browser, and no fixture key is ever long enough to catch a regression back
// to a fixed Width -- spaceColumns' own declaration is what this reads, not a
// column built for the test.
func TestALongSpaceKeyGrowsTheColumnRatherThanBeingCut(t *testing.T) {
	long := "~62a1b3c4d5e6f7a8b9c0d1e2"
	rows := []listRow{{Cells: []string{long, "Personal Space"}}}
	cols := resolveColumns(spaceColumns, cellsOf(rows))
	got := renderCells(rows[0].Cells, cols, 60)
	if !strings.HasPrefix(got, long+" ") {
		t.Fatalf("row = %q, want the key intact and followed by its neighbour", got)
	}
	if strings.Contains(got, "…") {
		t.Fatalf("row = %q, the space key must never be cut with an ellipsis", got)
	}
}

// Entering a space searches inside it, most recently changed first -- which is
// what a space is for. Anything else would make a space a dead end.
func TestEnteringASpaceSearchesInsideIt(t *testing.T) {
	opts := wikiOpts(&fakeWiki{})
	m := newModel(opts)
	s := spacesScreen(m.cache, opts)
	pushed := pushedBy(t, s.onEnter(spacePick{Key: "ENG"}))
	if pushed.Name != "cql" {
		t.Fatalf("entered %q", pushed.Name)
	}
	if !strings.Contains(pushed.Key.String(), "ENG") {
		t.Fatalf("key = %s, want the space entered", pushed.Key)
	}
}

// gitlabWiki is fakeWiki shaped like GitLab's: no structured query, and a page
// list per space instead (#176). It records which spaces were listed and which
// refs were opened, since the space a row carries is the point.
type gitlabWiki struct {
	fakeWiki
	listed  []string
	fetched []wiki.PageRef
}

func (g *gitlabWiki) Capabilities() wiki.Capabilities { return wiki.Capabilities{} }

func (g *gitlabWiki) Pages(_ context.Context, space string, _ int) ([]wiki.Page, error) {
	g.listed = append(g.listed, space)
	out := make([]wiki.Page, 0, len(g.pages))
	for _, p := range g.pages {
		p.Space = wiki.Space{Key: space}
		out = append(out, p)
	}
	return out, nil
}

func (g *gitlabWiki) Page(_ context.Context, ref wiki.PageRef) (*wiki.Page, error) {
	g.fetched = append(g.fetched, ref)
	return &wiki.Page{ID: ref.ID, Title: "Home", Space: wiki.Space{Key: ref.Space}, Body: "welcome"}, nil
}

// unsearchableWiki can neither be searched nor list a space's pages.
type unsearchableWiki struct{ fakeWiki }

func (u *unsearchableWiki) Capabilities() wiki.Capabilities { return wiki.Capabilities{} }

// #176. On a wiki with no query language, Enter on a space used to push a CQL
// search the wiki could only refuse. It lists the space's pages instead, and
// opening one asks for it IN that space: a GitLab page is a slug inside a
// project, and with two projects configured an id alone is ambiguous.
func TestEnteringASpaceOnAWikiThatCannotBeSearchedListsItsPages(t *testing.T) {
	w := &gitlabWiki{fakeWiki: fakeWiki{
		spaces: []wiki.Space{{Key: "acme/widgets", Name: "widgets"}, {Key: "acme/gadgets", Name: "gadgets"}},
		pages:  []wiki.Page{{ID: "home", Title: "Home"}, {ID: "ops/restart", Title: "Restart"}},
	}}
	s := newSession(t, wikiOpts(w), 100, 20)
	s.press("enter", "enter", "j", "enter") // the wiki menu, Spaces, the second space
	sc := s.screen()
	sc.assertWellFormed(t, 100, 20)
	for _, want := range []string{"Pages: acme/gadgets", "ops/restart", "Restart"} {
		if !sc.contains(want) {
			t.Errorf("the pages list does not show %q:\n%s", want, sc)
		}
	}
	if len(w.gotQuery) != 0 {
		t.Errorf("searched %v on a wiki that declares no structured query", w.gotQuery)
	}
	if len(w.listed) != 1 || w.listed[0] != "acme/gadgets" {
		t.Errorf("listed %v, want the space entered", w.listed)
	}
	s.press("enter") // the first page
	want := wiki.PageRef{ID: "home", Space: "acme/gadgets"}
	if len(w.fetched) == 0 || w.fetched[len(w.fetched)-1] != want {
		t.Fatalf("opened %v, want %+v -- the page in the space it was listed from", w.fetched, want)
	}
	if sc := s.screen(); !sc.contains("welcome") {
		t.Errorf("the page's body is not on screen:\n%s", sc)
	}
	s.assertFrame(t)
}

// A wiki with neither a query language nor a page list offers no dead end:
// Enter stays on the spaces list and the status line says why.
func TestEnteringASpaceOnAWikiWithNeitherSaysSo(t *testing.T) {
	w := &unsearchableWiki{fakeWiki{spaces: []wiki.Space{{Key: "acme/widgets", Name: "widgets"}}}}
	s := newSession(t, wikiOpts(w), 100, 20)
	s.press("enter", "enter", "enter")
	sc := s.screen()
	if !sc.contains("cannot list a space's pages") || !sc.contains("--space acme/widgets") {
		t.Errorf("the status line does not say why:\n%s", sc)
	}
	if !sc.contains("Spaces") {
		t.Errorf("Enter left the spaces list:\n%s", sc)
	}
	if len(w.gotQuery) != 0 {
		t.Errorf("searched %v on a wiki that declares no structured query", w.gotQuery)
	}
	s.assertFrame(t)
}

// Bare words become a text search, and a query that is already CQL is left
// alone. The rule is the caller's; this only checks the TUI asks for it.
func TestASearchRunsTheQueryTheCallerBuilt(t *testing.T) {
	src := &fakeWiki{pages: []wiki.Page{
		{ID: "12345", Title: "Release notes", Space: wiki.Space{Key: "ENG"}},
	}}
	opts := wikiOpts(src)
	m := newModel(opts)
	rows := screenRows(t, &m, cqlScreen(m.cache, opts, "release notes"))
	if len(rows) != 1 || !strings.Contains(rows[0].text(), "Release notes") {
		t.Fatalf("rows = %+v", rows)
	}
	if got := src.gotQuery[0].Raw; got != `text ~ "release notes"` {
		t.Fatalf("asked for cql=%q, want the caller's rule applied", got)
	}
	if !strings.Contains(rows[0].text(), "ENG") {
		t.Fatalf("row = %q, want the space it is in", rows[0].text())
	}
}

// A Cloud page id can run to nine digits, past the 8 the fixed column used to
// give it. It must grow the column rather than lose a digit to render.Fit's
// ellipsis: the id is the one cell a reader retypes into a browser, and no
// fixture id is ever long enough to catch a regression back to a fixed
// Width -- pageColumns' own declaration is what this reads.
func TestALongPageIDGrowsTheColumnRatherThanBeingCut(t *testing.T) {
	long := "123456789"
	rows := []listRow{{Cells: []string{long, "[ENG]", "A page title"}}}
	cols := resolveColumns(pageColumns, cellsOf(rows))
	got := renderCells(rows[0].Cells, cols, 60)
	if !strings.HasPrefix(got, long+" ") {
		t.Fatalf("row = %q, want the id intact and followed by its neighbour", got)
	}
	if strings.Contains(got, "…") {
		t.Fatalf("row = %q, the page id must never be cut with an ellipsis", got)
	}
}

// The pane shows what the adapter converted, and nothing here converts again.
// Body arriving as text is the adapter's contract -- storage-format HTML on
// Confluence, ADF on Cloud, Markdown on GitLab -- so a screen that still knew
// which of those it had would be the second place that had to.
//
// And it reads as the other details do since G-P6 (P4-D's H): the title, the
// facts with their labels in one column, then a titled section -- where it
// read `id=12345  space=ENG  version=7` over `--- content ---`.
func TestAPageReadsLikeTheOverview(t *testing.T) {
	page := &wiki.Page{
		ID: "12345", Title: "Release notes",
		Space:   wiki.Space{Key: "ENG", Name: "Engineering"},
		Version: 7,
		Body:    "First para\n\nSecond para",
	}
	d := renderPage(page)
	text := rowsText(d.Rows)
	for _, not := range []string{"id=", "space=", "version=", "--- content"} {
		if strings.Contains(text, not) {
			t.Errorf("the page still reads %q:\n%s", not, text)
		}
	}
	for _, want := range []string{"Release notes", "Engineering (ENG)", "12345", "First para", "Second para"} {
		if !strings.Contains(text, want) {
			t.Errorf("the page does not carry %q:\n%s", want, text)
		}
	}
	if !headed(d.Rows, "Release notes") || !headed(d.Rows, "Content") {
		t.Errorf("the page is not headed as the Overview heads a section:\n%s", text)
	}
	col := valueColumn(d.Rows, "Space")
	for _, label := range []string{"Id", "Version"} {
		if got := valueColumn(d.Rows, label); got != col || col < 0 {
			t.Errorf("%s's value starts at %d, Space's at %d; they must line up:\n%s", label, got, col, text)
		}
	}
	// The paragraph break survives: a blank row between the two.
	if !strings.Contains(text, "First para\n\nSecond para") {
		t.Errorf("the body's paragraphs ran together:\n%s", text)
	}
}

func TestAnEmptyPageSaysSo(t *testing.T) {
	got := rowsText(renderPage(&wiki.Page{ID: "1", Title: "Empty"}).Rows)
	if !strings.Contains(got, "(empty)") {
		t.Fatalf("an empty body must say so:\n%s", got)
	}
}

func TestEachConfluenceScreenIsKeyedSeparately(t *testing.T) {
	opts := wikiOpts(&fakeWiki{})
	c := newCache(nil)
	screens := []Screen{
		spacesScreen(c, opts),
		cqlScreen(c, opts, "one"),
		cqlScreen(c, opts, "two"),
		pageScreen(c, opts, pagePick{ID: "12345"}),
		spacePagesScreen(c, opts, "acme/widgets"),
		pageScreen(c, opts, pagePick{ID: "home", Space: "acme/widgets"}),
		pageScreen(c, opts, pagePick{ID: "home", Space: "acme/gadgets"}),
	}
	seen := map[string]string{}
	for _, s := range screens {
		if other, clash := seen[s.Key.joined]; clash {
			t.Fatalf("%s and %s share the cache key %s", other, s.Name, s.Key)
		}
		seen[s.Key.joined] = s.Name
	}
}

// A dead VPN or PAT must not read as "there are no spaces". The error reaches
// the screen rather than being swallowed into an empty list.
func TestAFailedConfluenceReadSaysSoRatherThanShowingAnEmptyList(t *testing.T) {
	opts := wikiOpts(&fakeWiki{err: errTest})
	m := newModel(opts)
	s := spacesScreen(m.cache, opts)
	m.push(s)
	var got error
	for _, msg := range runCmd(t, s.load()) {
		if l, ok := msg.(loadedMsg); ok {
			got = l.err
		}
	}
	if got == nil {
		t.Fatal("the read failed and the screen was told nothing")
	}
}

// An organisation with no wiki must not be offered a wiki row that fails on
// Enter. The menu asks what the organisation fills rather than naming three
// systems it assumes are there -- which is what phase 1 changed, and what a
// Cloud or GitLab organisation needs before its own screens can exist.
func TestTheRootMenuOffersOnlyTheRolesAnOrganisationFills(t *testing.T) {
	opts := wikiOpts(&fakeWiki{})
	opts.Wiki = nil             // this organisation fills no wiki role
	opts.Issues = &fakeIssues{} // but it does fill the other two
	m := newModel(opts)
	rows := screenRows(t, &m, rootScreen(m.cache, opts))
	for _, r := range rows {
		if strings.Contains(r.text(), "Confluence") {
			t.Fatalf("the menu offers %q for an organisation with no wiki role", r.text())
		}
	}
	if len(rows) == 0 {
		t.Fatal("the menu is empty; an organisation with no wiki still has the others")
	}
}

// And the key keeps its meaning. 3 is the wiki whether or not this
// organisation has one -- a keymap that renumbers itself per organisation is
// one nobody can build a habit on -- so the unfilled case says so rather than
// opening whatever happens to be third.
func TestAKeyForAnUnfilledRoleSaysSoRatherThanOpeningSomethingElse(t *testing.T) {
	opts := wikiOpts(&fakeWiki{})
	opts.Wiki = nil
	m := newModel(opts)
	m.openSystem("confluence")
	if m.status == "" {
		t.Fatal("pressing 3 with no wiki role said nothing at all")
	}
	if strings.Contains(m.status, "not in this build") {
		t.Errorf("status is %q, which is the wrong sentence: the build has a wiki "+
			"adapter, this organisation has no wiki source", m.status)
	}
}
