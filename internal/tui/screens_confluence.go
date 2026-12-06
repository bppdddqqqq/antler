package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// The Confluence screens, which render wiki.Page and wiki.Space rather than
// decoding a server's payload -- the same move amendment A1 made for the code
// host, applied to the wiki role in phase 1. A screen therefore cannot tell one
// wiki from another, which is what lets a GitLab wiki draw these views in phase
// 6 without a line changing here. The one place a screen asks is Enter on a
// space, and it asks the wiki's own declaration rather than its kind (#176).
//
// What they still do not do is decide what a bare word means: `antler cql` owns
// that rule and the caller hands it over.

const (
	wikiSpaceLimit  = 100
	wikiSearchLimit = 50
)

var errNoWiki = errors.New("no wiki source to read from")

// spacePick and pagePick are what a row carries: which space, which page.
//
// A page carries its space as well as its id, because an id is not always
// global: a GitLab page is a slug inside a project, and "home" is in every
// project's wiki. Without the space, opening one with several projects
// configured is ambiguous, and two projects' "home" would share one cache
// entry. Confluence's ids are global and it ignores the space on a fetch by id.
type spacePick struct{ Key string }
type pagePick struct{ ID, Space string }

// ---------- the menu ----------

// wikiSearchable is whether the menu offers Search: one answer for the menu
// and for the root row that names it. With no wiki the menu is never opened.
func wikiSearchable(w wiki.Wiki) bool {
	return w == nil || w.Capabilities().Can(wiki.FeatureStructuredQuery)
}

// wikiRowLabel is the root menu's row for the wiki: its source's name, and
// what its menu offers. "GitLab wiki - search" led to a menu with no Search.
func wikiRowLabel(w wiki.Wiki) string {
	if wikiSearchable(w) {
		return wikiWord(w) + " - search"
	}
	return wikiWord(w) + " - spaces"
}

// Search is offered only where the wiki can be searched -- the rule Enter on a
// space follows (#176). A GitLab wiki cannot, and the row led to a prompt
// whose every answer was the adapter's refusal under the red banner: a row
// that fails on Enter is worse than no row, as the issues menu has it.
func confluenceMenuScreen(c *cache, opts Options) Screen {
	rows := []listRow{
		{Cells: []string{"  Spaces"}, Payload: menuRow{go_: "spaces"}},
	}
	if wikiSearchable(opts.Wiki) {
		rows = append(rows, listRow{Cells: []string{"  Search"}, Payload: menuRow{go_: "cql"}})
	}
	return Screen{
		org:    opts.Org,
		Name:   "cf-menu",
		Title:  wikiWord(opts.Wiki),
		rowsFn: func() []listRow { return rows },
		onEnter: func(payload any) tea.Cmd {
			r, ok := payload.(menuRow)
			if !ok {
				return nil
			}
			if r.go_ == "spaces" {
				return push(spacesScreen(c, opts))
			}
			return ask("search: ", func(query string) tea.Cmd {
				if query == "" {
					return nil
				}
				return push(cqlScreen(c, opts, query))
			})
		},
	}
}

// ---------- spaces ----------

// spaceColumns is the spaces list: the key, then the name in whatever room is
// left.
//
// The key carries a MinWidth rather than a Width: a Cloud personal space key
// is "~" followed by the account id, far past 12, and the key is the one cell
// a reader retypes into `antler cql 'space=...'` or a browser -- the hand-rolled
// "  %-12s %s" this replaced overflowed the same way, and cutting it with an
// ellipsis would make it unusable for the one thing it exists to be copied
// for.
var spaceColumns = []column{
	{Name: "key", MinWidth: 12},
	{Name: "name"},
}

func spacesScreen(c *cache, opts Options) Screen {
	k := scopedKey(opts.Org, "cf", "spaces")
	return Screen{
		org:     opts.Org,
		Name:    "spaces",
		Title:   "Spaces",
		Key:     k,
		Columns: spaceColumns,
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				spaces, _ := v.([]wiki.Space)
				if len(spaces) == 0 {
					return []listRow{{Cells: []string{"  no spaces"}, Style: "dim"}}
				}
				out := make([]listRow, 0, len(spaces))
				for _, s := range spaces {
					out = append(out, listRow{
						Cells:   []string{s.Key, s.Name},
						Payload: spacePick{Key: s.Key},
					})
				}
				return out
			})
		},
		onEnter: func(payload any) tea.Cmd {
			p, ok := payload.(spacePick)
			if !ok || p.Key == "" {
				return nil
			}
			// Most recently changed first, which is what a space is for.
			// Landing on an unordered dump of everything in it would make a
			// space a dead end rather than a way in.
			//
			// Only where the wiki can be searched. A GitLab wiki cannot, so
			// this used to open a screen that could only show the refusal
			// (#176); there the space's own page list is the way in, and a
			// wiki with neither says so rather than offering a dead end.
			if opts.Wiki == nil || opts.Wiki.Capabilities().Can(wiki.FeatureStructuredQuery) {
				return push(cqlScreen(c, opts, spaceCQL(p.Key)))
			}
			if _, ok := opts.Wiki.(wiki.PageLister); ok {
				return push(spacePagesScreen(c, opts, p.Key))
			}
			// The space before the placeholder, so a narrow status line cuts
			// the part a person fills in rather than the part they cannot.
			return say("this wiki cannot list a space's pages; use antler page --space " + p.Key + " --title <title>")
		},
		load: func() tea.Cmd {
			return func() tea.Msg {
				if opts.Wiki == nil {
					return loadedMsg{key: k, err: errNoWiki}
				}
				spaces, err := opts.Wiki.Spaces(context.Background(), wikiSpaceLimit)
				if err != nil {
					return loadedMsg{key: k, err: err}
				}
				return loadedMsg{key: k, value: spaces, bound: capBound(len(spaces), wikiSpaceLimit)}
			}
		},
	}
}

// ---------- one space's pages ----------

// spacePagesScreen is a space's pages on a wiki with no query language, listed
// through wiki.PageLister rather than searched (#176). Every page, not a first
// fifty: the one lister there is, GitLab's, was measured to answer the whole
// wiki in one response whatever it is asked, so a limit here would hide pages
// and save no request.
func spacePagesScreen(c *cache, opts Options, space string) Screen {
	k := scopedKey(opts.Org, "cf", "pages", space)
	return Screen{
		org:     opts.Org,
		Name:    "space-pages",
		Title:   "Pages: " + render.Fit(space, 40),
		Key:     k,
		Columns: pageColumns,
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				pages, _ := v.([]wiki.Page)
				return pageRows(pages)
			})
		},
		onSelect: pageDetail(c, opts),
		onEnter:  enterPage(c, opts),
		load: func() tea.Cmd {
			return func() tea.Msg {
				lister, ok := opts.Wiki.(wiki.PageLister)
				if !ok {
					return loadedMsg{key: k, err: errNoWiki}
				}
				pages, err := lister.Pages(context.Background(), space, 0)
				if err != nil {
					return loadedMsg{key: k, err: err}
				}
				return loadedMsg{key: k, value: pages}
			}
		},
	}
}

// ---------- search ----------

// pageColumns is the search results: the id, the space it is in, then the
// title in whatever room is left.
//
// The title used to be capped at 44 runes whatever the terminal was, which is
// a number in the source pretending to know the pane's width. The last column
// takes the room that is left instead.
//
// The id column carries a MinWidth rather than a Width: a Cloud page id can
// run to nine digits, and the id is the one cell a reader retypes into a
// browser -- growing past 8 keeps it whole, where cutting it with an
// ellipsis would make it unusable for that.
var pageColumns = []column{
	{Name: "id", MinWidth: 8},
	{Name: "space"},
	{Name: "title"},
}

func cqlScreen(c *cache, opts Options, query string) Screen {
	k := scopedKey(opts.Org, "cf", "cql", query)
	return Screen{
		org:     opts.Org,
		Name:    "cql",
		Title:   "Search: " + render.Fit(query, 40),
		Key:     k,
		Columns: pageColumns,
		rowsFn: func() []listRow {
			return cachedRows(c, k, func(v any) []listRow {
				results, _ := v.([]wiki.Page)
				return pageRows(results)
			})
		},
		onSelect: pageDetail(c, opts),
		onEnter:  enterPage(c, opts),
		load: func() tea.Cmd {
			return func() tea.Msg {
				if opts.Wiki == nil {
					return loadedMsg{key: k, err: errNoWiki}
				}
				q := query
				if opts.CQL != nil {
					// Bare words become a text search. The rule is `antler
					// cql`'s, handed over, so what a typed word means here
					// and on the command line cannot drift.
					q = opts.CQL(q)
				}
				pages, total, err := opts.Wiki.Search(context.Background(),
					wiki.Query{Raw: q}, wikiSearchLimit)
				if err != nil {
					return loadedMsg{key: k, err: err}
				}
				return loadedMsg{key: k, value: pages, bound: searchBound(len(pages), wikiSearchLimit, total)}
			}
		},
	}
}

// spaceClause and spaceCQL are "the pages in this space", in CQL -- the query
// Enter on the spaces list asks for, and the one a dashboard section naming a
// space asks for too, so the two cannot come to spell it differently.
// Most recently changed first, which is what a space is for.
func spaceClause(spaceKey string) string { return fmt.Sprintf(`space = "%s"`, spaceKey) }
func spaceCQL(spaceKey string) string    { return spaceClause(spaceKey) + " ORDER BY lastmodified DESC" }

// pageRows is a list of pages as rows, shared by the search results, a
// dashboard wiki section and a space's page list.
func pageRows(results []wiki.Page) []listRow {
	if len(results) == 0 {
		return []listRow{{Cells: []string{"  nothing found"}, Style: "dim"}}
	}
	out := make([]listRow, 0, len(results))
	for _, r := range results {
		out = append(out, listRow{
			Cells:   []string{r.ID, "[" + r.Space.Key + "]", r.Title},
			Payload: pagePick{ID: r.ID, Space: r.Space.Key},
		})
	}
	return out
}

// enterPage opens the page a row names.
func enterPage(c *cache, opts Options) func(any) tea.Cmd {
	return func(payload any) tea.Cmd {
		p, ok := payload.(pagePick)
		if !ok || p.ID == "" {
			return nil
		}
		return push(pageScreen(c, opts, p))
	}
}

// ---------- one page ----------

func pageScreen(c *cache, opts Options, p pagePick) Screen {
	rows := []listRow{{Cells: []string{"  Content"}, Payload: p}}
	return Screen{
		org:      opts.Org,
		Name:     "page",
		Title:    "Page " + p.ID,
		Key:      pageKey(opts.Org, p),
		rowsFn:   func() []listRow { return rows },
		onSelect: pageDetail(c, opts),
	}
}

func pageKey(org string, p pagePick) cacheKey { return scopedKey(org, "cf", "page", p.Space, p.ID) }

func pageDetail(c *cache, opts Options) func(any, int) (detail, detailFetch) {
	return func(payload any, width int) (detail, detailFetch) {
		p, ok := payload.(pagePick)
		if !ok || p.ID == "" {
			return detail{}, nil
		}
		k := pageKey(opts.Org, p)
		if v, _, ok := c.get(k); ok {
			page, _ := v.(*wiki.Page)
			return renderPage(page), nil
		}
		return detail{Title: "Page " + p.ID, Text: "loading..."}, loadOne(k, func(ctx context.Context) tea.Msg {
			if opts.Wiki == nil {
				return loadedMsg{key: k, err: errNoWiki}
			}
			page, err := opts.Wiki.Page(ctx, wiki.PageRef{ID: p.ID, Space: p.Space})
			if err != nil {
				return loadedMsg{key: k, err: err}
			}
			return loadedMsg{key: k, value: page}
		})
	}
}

// renderPage is one page, in the Overview's shape (detailstyle.go) as a pull
// request and an issue are since G-P6: its title, its facts with their
// labels in one column, then its content under a heading -- where it read
// `id=…  space=…  version=…` over `--- content ---` (P4-D's H).
//
// The body arrives already converted to text: the adapter owns that, because
// the encoding is the adapter's fact -- storage-format HTML on Confluence, ADF
// on Cloud, Markdown on GitLab. This file used to call render.HTMLToText
// itself, which was a second place that had to know which of those it had.
// Each of its lines is a row, a blank one a paragraph break, as the pane
// keeps one.
func renderPage(page *wiki.Page) detail {
	if page == nil {
		return detail{}
	}
	space := render.Line(page.Space.Key)
	if name := render.Line(page.Space.Name); name != "" && name != space {
		space = name + " (" + space + ")"
	}
	version := ""
	if page.Version > 0 {
		version = strconv.Itoa(page.Version)
	}
	rows := []markup.Row{{Text: render.Line(page.Title), Style: "heading"}, {}}
	rows = append(rows, fieldRows([]field{
		{"Space", space},
		{"Id", page.ID},
		{"Version", version},
	})...)
	rows = append(rows, markup.Row{}, sectionHead("Content", -1))
	if page.Body == "" {
		rows = append(rows, markup.Row{Text: "(empty)", Style: "dim"})
	} else {
		for _, line := range strings.Split(page.Body, "\n") {
			rows = append(rows, markup.Row{Text: line})
		}
	}
	return detail{Title: render.Line(page.Title), Rows: rows}
}
