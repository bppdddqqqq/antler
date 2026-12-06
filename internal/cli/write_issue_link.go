package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func issueLinkRegistration() registration {
	return registration{
		spec: Spec{
			Name: "link",
			Args: []Arg{{Name: "key", Nargs: "?"}, {Name: "other", Nargs: "?", Metavar: "OTHER-KEY"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}, {Index: 1, Role: config.RoleIssues},
				{Index: -1, Flag: "remove", Role: config.RoleIssues}},
			Flags: append(writeFlags(),
				Flag{Long: "--type", Kind: String,
					Help: "link type name (default: Relates). <key> takes the outward " +
						"side, so 'A B --type Blocks' records \"A blocks B\""},
				Flag{Long: "--remove", Kind: String,
					Help: "remove the link to this issue instead of adding one"},
				Flag{Long: "--types", Kind: Bool,
					Help: "list the configured link types, with their directions"}),
		},
		help:   "WRITE: link two issues (Jira only; --types lists types)",
		writes: scopeShared,
		// runIssueLink answers --types before anything else, whatever else is given.
		readsWith: "--types",
		group:     "issue",
		retired:   []string{"issue-link"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: link two issues (Jira only; --types lists types)", runIssueLink)
		},
	}
}

// linkTypes is the Jira instance's link types, kept raw as well as parsed
// because --types prints the server's own key order.
func (e *Env) linkTypes(ctx context.Context, c *transport.Client) (rawList, error) {
	raw, _, err := c.JSONRaw(ctx, "/rest/api/2/issueLinkType", nil, nil)
	if err != nil {
		return rawList{}, err
	}
	field, err := rawField(raw, "issueLinkTypes")
	if err != nil {
		return rawList{}, err
	}
	return decodeRawList(field)
}

// resolveLinkType matches a link type name case-insensitively, and fails listing
// the real ones.
func (e *Env) resolveLinkType(ctx context.Context, c *transport.Client, name string) (map[string]any, error) {
	types, err := e.linkTypes(ctx, c)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, types.Len())
	for i := 0; i < types.Len(); i++ {
		t := types.at(i)
		names = append(names, str(t["name"]))
		if strings.EqualFold(str(t["name"]), name) {
			return t, nil
		}
	}
	return nil, fmt.Errorf("no link type %s on this Jira. Available: %s\n"+
		"  See them with their directions: antler issue link --types",
		pyRepr(name), strings.Join(names, ", "))
}

// existingLink is one link on `key` that touches `other`: its id, its type name,
// and the label as `key` reads it.
type existingLink struct {
	id, name, label string
}

// existingLinks are the links on `key` that touch `other`, optionally filtered
// by type name.
func (e *Env) existingLinks(ctx context.Context, c *transport.Client, key, other, name string) ([]existingLink, error) {
	var d map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+key,
		urlValues("fields", "issuelinks"), &d); err != nil {
		return nil, err
	}
	f, _ := d["fields"].(map[string]any)
	var hits []existingLink
	for _, raw := range list_(f["issuelinks"]) {
		l, _ := raw.(map[string]any)
		t, _ := l["type"].(map[string]any)
		if name != "" && !strings.EqualFold(str(t["name"]), name) {
			continue
		}
		for _, side := range []struct{ key, label string }{
			{"outwardIssue", str(t["outward"])},
			{"inwardIssue", str(t["inward"])},
		} {
			i, _ := l[side.key].(map[string]any)
			if i == nil {
				continue
			}
			if strings.EqualFold(str(i["key"]), other) {
				hits = append(hits, existingLink{str(l["id"]), str(t["name"]), side.label})
			}
		}
	}
	return hits, nil
}

func runIssueLink(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	out := env.Stdout

	// Typed links are Jira's, so the adapter is asked for one before
	// anything else happens.
	linker, sender, err := env.issueLinker(flags)
	if err != nil {
		return err
	}

	// --types is the one read in this command and goes through the adapter.
	// Linking or unlinking two issues still resolves a link type through
	// env.linkTypes/resolveLinkType below, kept raw on purpose: the write
	// needs the type's own name/outward/inward as map[string]any to build
	// its request body verbatim, which tracker.LinkType's own fields already
	// cover, but duplicating that resolution through the adapter for one
	// caller and not the other would be two places deciding the same match.
	if flags.Bool("types") {
		issues, _, err := env.issues(config.RoleIssues)
		if err != nil {
			return err
		}
		types, err := issues.LinkTypes(ctx)
		if err != nil {
			return err
		}

		// Same split runIssue and runComments make: --json-raw hands back the
		// link-type array this command has always printed, read off the
		// adapter's LastRaw(); plain --json emits the normalised model.
		if handled, err := emitModelOrRaw(env, issues, types); handled {
			return err
		}
		fmt.Fprintf(out, "\n  %d link type(s). 'antler issue link A B --type T' always records A as the\n"+
			"  outward side, so read the middle column as the sentence it creates:\n", len(types))
		for _, t := range types {
			fmt.Fprintf(out, "    %-14s A %-16s B        (B %s A)\n", t.Name, t.Outward, t.Inward)
		}
		return nil
	}

	var key, otherArg string
	if len(args) > 0 {
		key = args[0]
	}
	if len(args) > 1 {
		otherArg = args[1]
	}
	remove := flags.String("remove")
	if key == "" {
		return fmt.Errorf("issue-link needs <key> <other-key>, or --types to list the link types")
	}
	if remove != "" && otherArg != "" {
		return fmt.Errorf("give either <other-key> or --remove <KEY>, not both")
	}
	other := remove
	if other == "" {
		other = otherArg
	}
	if other == "" {
		return fmt.Errorf("issue-link needs the other issue key, or --remove <KEY>")
	}
	wantType := flags.String("type")

	// The client is opened only once the arguments make sense: an argument
	// error is argparse's to report, and must not depend on a credential
	// lookup succeeding first.
	c, _, err := env.jiraClient()
	if err != nil {
		return err
	}

	if remove != "" {
		// Only filter by type when the user named one: with no --type, an
		// ambiguous pair should list what is there rather than guess at Relates
		// and miss.
		hits, err := env.existingLinks(ctx, c, key, other, wantType)
		if err != nil {
			return err
		}
		if len(hits) == 0 {
			of := ""
			if wantType != "" {
				of = " of type " + pyRepr(wantType)
			}
			return fmt.Errorf("no link between %s and %s%s.", key, other, of)
		}
		if len(hits) > 1 {
			var b strings.Builder
			for i, h := range hits {
				if i > 0 {
					b.WriteString("\n")
				}
				fmt.Fprintf(&b, "    %-14s (%s %s %s)", h.name, key, h.label, other)
			}
			return fmt.Errorf("%d links between %s and %s; name one with --type:\n%s",
				len(hits), key, other, b.String())
		}
		h := hits[0]
		summary := fmt.Sprintf("  UNLINK in Jira: %s %s %s?\n    %s\n"+
			"  This drops a link record the whole team can see.",
			key, h.label, other, env.jiraURL(key))
		approval, err := write.Confirm(env.gate(flags), summary)
		if err != nil {
			return err
		}
		sender.approve(approval)
		res, err := linker.Link(ctx, key, tracker.LinkIntent{Remove: true, RemoveID: h.id})
		if err != nil || res == nil {
			return err
		}
		if handled, err := render.EmitRaw(out, res, env.Opts.JSON); handled {
			return err
		}
		fmt.Fprintf(out, "\n  removed the %s link between %s and %s\n", pyRepr(h.name), key, other)
		fmt.Fprintf(out, "  %s\n", env.jiraURL(key))
		return nil
	}

	name := wantType
	if name == "" {
		name = "Relates"
	}
	t, err := env.resolveLinkType(ctx, c, name)
	if err != nil {
		return err
	}
	hits, err := env.existingLinks(ctx, c, key, other, str(t["name"]))
	if err != nil {
		return err
	}
	if len(hits) > 0 {
		return fmt.Errorf("%s and %s are already linked as %s; nothing to do.",
			key, other, pyRepr(str(t["name"])))
	}
	f, err := env.jiraIssueSummary(ctx, c, key, "summary")
	if err != nil {
		return err
	}

	summary := fmt.Sprintf("  LINK in Jira: %s %s %s?\n    %s: %s\n"+
		"    the other side reads: %s %s %s\n"+
		"  This is a real link the whole team can see.",
		key, str(t["outward"]), other, key, str(f["summary"]),
		other, str(t["inward"]), key)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	res, err := linker.Link(ctx, key, tracker.LinkIntent{Type: str(t["name"]), Other: other})
	if err != nil || res == nil {
		return err
	}
	if handled, err := render.EmitRaw(out, res, env.Opts.JSON); handled {
		return err
	}
	fmt.Fprintf(out, "\n  linked: %s %s %s\n", key, str(t["outward"]), other)
	fmt.Fprintf(out, "  %s\n", env.jiraURL(key))
	return nil
}
