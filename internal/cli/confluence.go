package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

func (e *Env) confluenceClient() (*transport.Client, error) {
	c, _, err := e.client(config.RoleWiki)
	return c, err
}

func (e *Env) confluenceHost() string { return e.host(config.RoleWiki) }

// ---------- page ----------

func pageRegistration() registration {
	return registration{
		spec: Spec{
			Name: "page",
			Args: []Arg{{Name: "id", Nargs: "?"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleWiki, Hint: "space"}},
			Flags: []Flag{
				{Long: "--title", Short: "-t", Kind: String},
				{Long: "--space", Short: "-s", Kind: String},
			},
		},
		help: "fetch a wiki page by id or title",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "fetch a wiki page by id or title", runPage)
		},
	}
}

func runPage(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	id := ""
	if len(args) > 0 {
		id = args[0]
	}
	title := flags.String("title")
	if id == "" && title == "" {
		return fmt.Errorf("page needs an id or --title")
	}
	w, _, err := env.wikiFor(config.RoleWiki)
	if err != nil {
		return err
	}

	space := flags.String("space")
	if space == "" {
		space = env.Cfg.Eff.String("confluence", "space")
	}
	ref := wiki.PageRef{ID: id, Title: title, Space: space}

	var p *wiki.Page
	if ref.ByID() {
		p, err = w.Page(ctx, ref)
		if err != nil {
			return err
		}
	} else {
		// Choosing among several matches, and saying so, is this layer's job:
		// the adapter returns every match because it cannot report to a person.
		matches, mErr := pagesTitled(ctx, w, ref)
		if mErr != nil {
			return mErr
		}
		if len(matches) == 0 {
			in := ""
			if space != "" {
				in = " in space " + space
			}
			return fmt.Errorf("no page titled %s%s", pyRepr(title), in)
		}
		if len(matches) > 1 {
			fmt.Fprintf(env.Stderr, "[%d matches; showing first. Narrow with --space]\n", len(matches))
		}
		p = &matches[0]
	}

	if handled, err := emitModelOrRaw(env, w, p); handled {
		return err
	}

	out := env.Stdout
	fmt.Fprintf(out, "\n%s\n", render.Line(p.Title))
	// No version where the wiki has none: GitLab's wiki API carries no
	// version number on a page, and printing "version=0" invites somebody to
	// read it as "never edited".
	if p.Version > 0 {
		fmt.Fprintf(out, "  id=%s  space=%s  version=%d\n", p.ID, p.Space.Key, p.Version)
	} else {
		fmt.Fprintf(out, "  id=%s  space=%s\n", p.ID, p.Space.Key)
	}
	// No url line at all rather than an empty one: a wiki this tool cannot
	// build a link for should say nothing, not print "url=".
	if u := env.wikiPageURL(p.Space.Key, p.ID); u != "" {
		fmt.Fprintf(out, "  url=%s\n", u)
	}
	fmt.Fprintf(out, "\n--- content ---\n")
	if p.Body == "" {
		fmt.Fprintln(out, "(empty)")
	} else {
		fmt.Fprintln(out, render.Trunc(p.Body, env.Opts.MaxChars))
	}
	return nil
}

// pagesTitled reaches the adapter's every-match lookup when it has one, and
// falls back to the interface's single answer when it does not. A second
// adapter that cannot enumerate matches still works; it simply never prints the
// "N matches" note, which is honest rather than wrong.
func pagesTitled(ctx context.Context, w wiki.Wiki, ref wiki.PageRef) ([]wiki.Page, error) {
	type enumerator interface {
		PagesTitled(context.Context, wiki.PageRef) ([]wiki.Page, error)
	}
	if e, ok := w.(enumerator); ok {
		return e.PagesTitled(ctx, ref)
	}
	p, err := w.Page(ctx, ref)
	if err != nil {
		if errors.Is(err, wiki.ErrPageNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return []wiki.Page{*p}, nil
}

// ---------- cql ----------

func cqlRegistration() registration {
	return registration{
		spec: Spec{
			Name:  "cql",
			Args:  []Arg{{Name: "query"}},
			Flags: []Flag{{Long: "--limit", Short: "-n", Kind: Int, DefInt: 20, Help: "at most N pages"}},
		},
		// CQL is Confluence's own, the same way JQL is Jira's: a GitLab wiki
		// has no query language at all, so the one line says so rather than
		// leaving it to a refusal.
		help: "search Confluence by CQL or words (Confluence only)",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "search Confluence by CQL or words (Confluence only)", runCQL)
		},
	}
}

func runCQL(env *Env, spec Spec, flags flagLookup, args []string) error {
	w, _, err := env.wikiFor(config.RoleWiki)
	if err != nil {
		return err
	}
	if !w.Capabilities().Can(wiki.FeatureStructuredQuery) {
		// The adapter refuses this too, but the refusal reads better from
		// here, where the command the person typed is known. CQL is
		// Atlassian's and exists nowhere else.
		return fmt.Errorf("antler cql is Confluence-only: CQL is Atlassian's query language, and the wiki role is %s.\n"+
			"  list what there is instead:  antler spaces, then antler page --title <title> --space <space>",
			env.settingSection(config.RoleWiki))
	}
	limit := flags.Int("limit")
	// The call to CQLQuery stays here, where the flag is: a second copy in the adapter
	// would let the two disagree about what a typed word means, which is a
	// search that quietly matches something else.
	pages, total, err := w.Search(context.Background(),
		wiki.Query{Raw: pkgclient.CQLQuery(args[0])}, limit)
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, w, pages); handled {
		return err
	}
	out := env.Stdout
	fmt.Fprintf(out, "\n%d matching; showing %d\n\n", total, len(pages))
	for _, p := range pages {
		fmt.Fprintf(out, "  %-12s [%s] %s\n", p.ID, p.Space.Key, render.Trunc(render.Line(p.Title), 64))
	}
	if len(pages) > 0 {
		fmt.Fprintf(out, "\n  read one with:  antler page <id>\n")
	}
	return nil
}

// ---------- spaces ----------

func spacesRegistration() registration {
	return registration{
		spec: Spec{
			Name: "spaces",
			Flags: []Flag{
				{Long: "--limit", Short: "-n", Kind: Int, DefInt: 50, Help: "at most N spaces"},
				{Long: "--type", Kind: String, DefStr: "global", Choices: []string{"global", "personal", "all"}, Help: "which spaces to list (Confluence only)"},
			},
		},
		help: "list the wiki's spaces",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "list the wiki's spaces", runSpaces)
		},
	}
}

func runSpaces(env *Env, spec Spec, flags flagLookup, args []string) error {
	w, _, err := env.wikiFor(config.RoleWiki)
	if err != nil {
		return err
	}
	typ := wiki.SpaceType(flags.String("type"))
	var spaces []wiki.Space
	if l, ok := w.(wiki.SpaceTypeLister); ok {
		spaces, err = l.SpacesOfType(context.Background(), flags.Int("limit"), typ)
	} else if typ != wiki.SpaceTypeGlobal {
		// Only Confluence types its spaces. Ignoring the flag would answer a
		// question about personal spaces with a list that is not one.
		return fmt.Errorf("this wiki has no space types, so --type %s has nothing to select", typ)
	} else {
		spaces, err = w.Spaces(context.Background(), flags.Int("limit"))
	}
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, w, spaces); handled {
		return err
	}
	fmt.Fprintln(env.Stdout)
	for _, sp := range spaces {
		fmt.Fprintf(env.Stdout, "  %-16s %s\n", sp.Key, sp.Name)
	}
	return nil
}

// wikiPageURL is the browser link for a page. Factored out so the TUI's `o`
// opens the same address this command prints, rather than assembling a second
// one that could drift.
//
// It branches on the wiki source's KIND, because the two wikis do not address
// a page the same way: Confluence has a numeric page id and a single viewpage
// route, while a GitLab page is a slug inside a project and has no id at all.
// Printing Confluence's route for a GitLab page would be a link that looks
// right and goes nowhere -- the one kind of wrongness a cosmetic line can
// still cause.
//
// space is the container the page came from, which Confluence ignores and
// GitLab needs. When it is empty and exactly one project is configured, that
// one is used; with none or several there is nothing honest to build, so the
// link is empty and runPage prints no url line rather than a wrong one.
func (e *Env) wikiPageURL(space, id string) string {
	host := e.confluenceHost()
	if host == "" {
		return ""
	}
	if e.settingSection(config.RoleWiki) != "gitlab" {
		return fmt.Sprintf("https://%s/pages/viewpage.action?pageId=%s", host, id)
	}
	if space == "" {
		if repos := e.Cfg.Eff.Strings("gitlab", "repos"); len(repos) == 1 {
			space = repos[0]
		}
	}
	if space == "" {
		return ""
	}
	return fmt.Sprintf("https://%s/%s/-/wikis/%s", host, space, id)
}
