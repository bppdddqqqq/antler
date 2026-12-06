package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/jira"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
	"path/filepath"
)

// ---------- page attachments (#225) ----------
//
// A file attached to a wiki page -- an interface definition, a diagram --
// could only be fetched in a browser. These are issue attachments' two
// commands for a page, and attachment-get shares its download path with the
// issue one rather than having a second.

func pageAttachmentsRegistration() registration {
	return registration{
		spec:  Spec{Name: "attachments", Args: []Arg{{Name: "id"}}, Keys: []KeyArg{{Index: 0, Role: config.RoleWiki}}},
		help:  "list a Confluence page's attachments",
		group: "page",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "list a Confluence page's attachments", runPageAttachments)
		},
	}
}

func pageAttachmentGetRegistration() registration {
	return registration{
		spec: Spec{
			Name: "attachment-get",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleWiki}},
			Flags: []Flag{
				{Long: "--name", Kind: String, Help: "filename to fetch (case-insensitive)"},
				{Long: "--id", Kind: String, Help: "attachment id to fetch, as antler page attachments lists it"},
				{Long: "--all", Kind: Bool, Help: "fetch every attachment"},
				// No --out and no --force (B1): see jira.AttachRoot.
				{Long: "--max-bytes", Kind: Int, DefInt: maxAttachmentBytes,
					Help: "skip anything larger; 0 for no cap"},
			},
		},
		// A read, not a local write: it changes nothing anywhere but antler's
		// own scratch folder, which no caller can move, so it neither prompts
		// nor queues, and an agent gets it as a read tool.
		help:  "download a Confluence page's attachments",
		group: "page",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "download a Confluence page's attachments", runPageAttachmentGet)
		},
	}
}

// pageAttachmentDir is where a page's files land: beside an issue's, under a
// name no issue key can take, since a key always has a dash and a letter
// first and "page-1234" would otherwise be read as one.
func pageAttachmentDir(id string) string {
	return filepath.Join(jira.AttachRoot(), "page-"+jira.SafeFilename(id, "page"))
}

func (e *Env) pageAttachments(ctx context.Context, id string) (wiki.Wiki, []wiki.Attachment, error) {
	w, _, err := e.wikiFor(config.RoleWiki)
	if err != nil {
		return nil, nil, err
	}
	l, ok := w.(wiki.AttachmentLister)
	if !ok {
		return nil, nil, fmt.Errorf("this wiki keeps no attachment list: an upload is a link in the page's own text, so read the page")
	}
	atts, err := l.PageAttachments(ctx, id)
	return w, atts, err
}

func runPageAttachments(env *Env, spec Spec, flags flagLookup, args []string) error {
	id := args[0]
	w, atts, err := env.pageAttachments(context.Background(), id)
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, w, atts); handled {
		return err
	}
	out := env.Stdout
	if len(atts) == 0 {
		fmt.Fprintf(out, "\npage %s: no attachments\n", id)
		return nil
	}
	plural := "s"
	if len(atts) == 1 {
		plural = ""
	}
	fmt.Fprintf(out, "\npage %s: %d attachment%s\n\n", id, len(atts), plural)
	fmt.Fprintf(out, "  %-14s %9s  %s\n", "id", "size", "filename")
	for _, at := range atts {
		fmt.Fprintf(out, "  %-14s %9s  %s\n", orQuestion(at.ID), render.HumanSize(at.Size), render.Line(orQuestion(at.Filename)))
	}
	fmt.Fprintf(out, "\n  fetch: antler page attachment-get %s --all\n", id)
	fmt.Fprintf(out, "  into:  %s\n", render.Tilde(pageAttachmentDir(id)))
	return nil
}

func runPageAttachmentGet(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	id := args[0]
	_, atts, err := env.pageAttachments(ctx, id)
	if err != nil {
		return err
	}
	// The selector and the downloader speak tracker.Attachment; a page's
	// carries the same four facts they read.
	as := make([]tracker.Attachment, 0, len(atts))
	for _, a := range atts {
		as = append(as, tracker.Attachment{ID: a.ID, Filename: a.Filename, Size: a.Size, ContentPath: a.ContentPath})
	}
	picked, err := selectAttachments(as, flags.String("name"), flags.String("id"), flags.Bool("all"), "page")
	if err != nil {
		return err
	}
	for _, p := range picked {
		if p.ContentPath == "" {
			return fmt.Errorf("the server named no download link for %s, so there is nothing to fetch", pyRepr(p.Filename))
		}
	}
	client, _, err := env.client(config.RoleWiki)
	if err != nil {
		return err
	}
	return downloadAttachments(ctx, env, flags, client, "page-"+id, pageAttachmentDir(id), picked)
}

func orQuestion(s string) string {
	if s == "" {
		return "?"
	}
	return s
}
