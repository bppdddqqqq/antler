package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

func issueFieldsRegistration() registration {
	return registration{
		spec: Spec{
			Name: "fields",
			Flags: []Flag{
				{Long: "--type", Short: "-t", Kind: String, Help: "issue type name; omit to list the types"},
				{Long: "--project", Kind: String, Help: "Jira project key (default: from config)"},
			},
		},
		help:    "what a Jira issue type requires before it can be created",
		group:   "issue",
		retired: []string{"issue-fields"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "what a Jira issue type requires before it can be created", runIssueFields)
		},
	}
}

// issueTypes are the create-meta issue types for a project.
func (e *Env) issueTypes(ctx context.Context, project string) ([]any, error) {
	client, _, err := e.jiraClient()
	if err != nil {
		return nil, err
	}
	var d map[string]any
	if _, _, err := client.JSONRaw(ctx,
		"/rest/api/2/issue/createmeta/"+project+"/issuetypes",
		urlValues("maxResults", "100"), &d); err != nil {
		return nil, err
	}
	return list_(d["values"]), nil
}

func runIssueFields(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	project := env.jiraProject(flags.String("project"))
	// Before the header: it names the project, and issueTypes interpolates it
	// into the createmeta path, so an empty one printed "issue types in :" and
	// then asked for /issue/createmeta//issuetypes. The kind check keeps a
	// tracker without custom fields refusing by name in jiraClient instead,
	// which is the more useful answer for it.
	// Nothing resolved is said before the header, which would otherwise
	// print "issue types in :" ahead of the failure.
	if env.Cfg.Resolution == nil {
		return resolutionFailure(env.Cfg)
	}
	if pkgclient.KindHasCustomFields(env.settingSection(config.RoleIssues)) && project == "" {
		return noProjectErr("listing issue types")
	}
	out := env.Stdout

	// Read-only: what a given issue type needs before it can be created.
	if flags.String("type") == "" {
		// The header is printed before the fetch, as the Python side does.
		// It matters on the failure path: there, the header has already been
		// written and the error follows it, and the harness diffs stdout.
		fmt.Fprintf(out, "\nissue types in %s:\n\n", project)
		types, err := env.issueTypes(ctx, project)
		if err != nil {
			return err
		}
		for _, raw := range types {
			t, _ := raw.(map[string]any)
			marker := ""
			if b, _ := t["subtask"].(bool); b {
				marker = "(sub-task)"
			}
			fmt.Fprintf(out, "  %-22s %s\n", str(t["name"]), marker)
		}
		fmt.Fprintf(out, "\n  detail with:  antler issue fields --type <name>\n")
		return nil
	}

	want := flags.String("type")
	types, err := env.issueTypes(ctx, project)
	if err != nil {
		return err
	}
	var picked map[string]any
	for _, raw := range types {
		t, _ := raw.(map[string]any)
		if strings.EqualFold(str(t["name"]), want) {
			picked = t
			break
		}
	}
	if picked == nil {
		names := make([]string, 0, len(types))
		for _, raw := range types {
			t, _ := raw.(map[string]any)
			names = append(names, str(t["name"]))
		}
		sort.Strings(names)
		return fmt.Errorf("no issue type %s in %s. Available: %s",
			pyRepr(want), project, strings.Join(names, ", "))
	}

	// The type-to-id lookup above stays raw (env.issueTypes): `issue create`'s
	// write path resolves the very same name against the very same list, and
	// this command has no business reimplementing that lookup differently.
	// What moves here is the read the id then unlocks -- one issue type's own
	// create screen -- through the adapter's CreateMeta.
	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	fields, err := issues.CreateMeta(ctx, project, str(picked["id"]))
	if err != nil {
		return err
	}

	// Same split runIssue and runComments make: --json-raw hands back the
	// create screen's own array -- what this command has always printed --
	// read off the adapter's LastRaw() rather than asking a second time;
	// plain --json emits the normalised model.
	if handled, err := emitModelOrRaw(env, issues, fields); handled {
		return err
	}

	fmt.Fprintf(out, "\n%s / %s  (issuetype id %s)\n\n", project, str(picked["name"]), str(picked["id"]))
	for _, group := range []struct {
		label string
		want  bool
	}{{"required", true}, {"optional", false}} {
		var rows []tracker.FieldSchema
		for _, f := range fields {
			if f.Required == group.want {
				rows = append(rows, f)
			}
		}
		if len(rows) == 0 {
			continue
		}
		fmt.Fprintf(out, "  %s:\n", group.label)
		for _, f := range rows {
			kind := f.Type
			if kind == "" {
				kind = "?"
			}
			extra := ""
			if len(f.AllowedValues) > 0 {
				names := make([]string, 0, 6)
				for _, av := range f.AllowedValues {
					if len(names) == 6 {
						break
					}
					names = append(names, av.Label)
				}
				more := ""
				if len(f.AllowedValues) > 6 {
					more = " ..."
				}
				extra = "  allowed: " + strings.Join(names, ", ") + more
			}
			// The name leads, the id follows. This screen is the answer to
			// "which fields does this workflow need", and the id alone cannot
			// be one: a required customfield_10804 says nothing a person or an
			// agent can act on, while the same payload carries its name one key
			// away. The id stays because it is what --field takes.
			fmt.Fprintf(out, "    %-24s %-22s %-10s%s\n", f.Name, f.ID, kind, extra)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "  supply any of these with:  --field <fieldId>=<value>\n")
	return nil
}

// firstOf renders the first present key the way Python's
// str(x.get("value") or x.get("name") or x.get("key")) does -- including the
// literal "None" when none of them is there.
func firstOf(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil && v != "" {
			if s, ok := v.(string); ok {
				return s
			}
			return fmt.Sprintf("%v", v)
		}
	}
	return "None"
}
