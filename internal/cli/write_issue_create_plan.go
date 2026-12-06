package cli

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/render"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/tracker/jirav2"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// missingFieldsError is a create the planner refused because the create
// screen requires fields the request does not carry. It holds the block
// `antler issue create` has always printed, so the CLI prints it to stdout as
// before and the TUI shows it in the editor -- a planner that printed would
// scribble over the alt screen.
type missingFieldsError struct{ report string }

func (e *missingFieldsError) Error() string {
	return strings.Trim(e.report, "\n") + "\nnothing was changed."
}

// planIssueCreate is everything `antler issue create` decides before it asks:
// the type, the create screen's fields, the sub-task rule, the links and the
// summary the confirmation prints. It is the TUI's too, through
// Options.PlanIssueCreate, for the reason planPRCreate is: a create planned a
// second time somewhere else is how the two come to send different things.
//
// It reads and never prints.
func (e *Env) planIssueCreate(ctx context.Context, r create.IssueRequest) (create.IssuePlan, error) {
	r, err := parentFromFields(r)
	if err != nil {
		return create.IssuePlan{}, err
	}
	project := e.jiraProject(r.Project)
	// The branch comes BEFORE the client, not after. jiraClient() refuses a
	// gitlab source by name, so opening one first meant `antler issue create`
	// failed with "this command cannot read yet" no matter what came next.
	if !pkgclient.KindHasCustomFields(e.settingSection(config.RoleIssues)) {
		return e.planIssueCreateByModel(ctx, r, project)
	}
	// After the branch, so a GitLab source keeps its adapter's own refusal,
	// and before the client, so this write never reaches a server with
	// {"project": {"key": ""}} in its payload.
	// A sub-task goes where its parent is (#271). The parent's key already
	// says which project is meant, so falling back to the configured default
	// was a guess -- and a wrong guess files a ticket the whole team sees,
	// which nobody without admin rights can delete. A named --project that
	// disagrees is refused rather than either one winning silently.
	//
	// That is a SUB-TASK's rule, and only the create screen says whether the
	// type is one, so until the type is resolved the parent's project is
	// provisional. A Story or Task under an epic (#264, #265) is not moved:
	// an epic gathers issues from other projects as a matter of course, so
	// --project or the configured default stands, and --parent only picks
	// the field the epic goes in.
	configured := project
	parentProject := jiraKeyProject(r.Parent)
	if r.Project == "" && parentProject != "" {
		project = parentProject
	}
	if project == "" {
		return create.IssuePlan{}, e.noProjectErr("creating an issue")
	}
	// Before the client: the create screen is looked up BY type, so there is
	// nothing to ask the server without one.
	if r.Type == "" {
		return create.IssuePlan{}, fmt.Errorf("Jira needs an issue type: pass --type (antler issue fields lists this project's)")
	}
	c, _, err := e.jiraClient()
	if err != nil {
		return create.IssuePlan{}, err
	}
	t, err := e.resolveType(ctx, project, r.Type)
	if err != nil {
		return create.IssuePlan{}, err
	}
	from := ""
	if subtask, _ := t["subtask"].(bool); subtask && parentProject != "" {
		if r.Project != "" && !strings.EqualFold(r.Project, parentProject) {
			return create.IssuePlan{}, fmt.Errorf("--parent %s is in project %s, but --project %s was given; "+
				"a sub-task is filed in its parent's project, so drop --project or name the parent you meant",
				r.Parent, parentProject, r.Project)
		}
		if r.Project == "" {
			from = " (from --parent " + r.Parent + ")"
		}
	} else if r.Project == "" {
		// Not a sub-task: the parent's project was only a guess at one, so
		// the create goes back to the configured default -- and without one
		// it is refused as any create naming no project is.
		if !strings.EqualFold(project, configured) {
			if project = configured; project == "" {
				return create.IssuePlan{}, e.noProjectErr("creating an issue")
			}
			if t, err = e.resolveType(ctx, project, r.Type); err != nil {
				return create.IssuePlan{}, err
			}
		}
		from = " (the configured default; --project to change it)"
	}
	meta, err := e.typeFields(ctx, c, project, str(t["id"]))
	if err != nil {
		return create.IssuePlan{}, err
	}

	payload := newOrdered().
		set("project", newOrdered().set("key", project)).
		set("issuetype", newOrdered().set("id", str(t["id"])))
	if r.Summary != "" {
		payload.set("summary", r.Summary)
	}
	if r.Description != "" {
		payload.set("description", r.Description)
	}
	if r.Assignee != "" {
		payload.set("assignee", newOrdered().set("name", r.Assignee))
	}
	if r.Labels != "" {
		payload.set("labels", splitCommas(r.Labels))
	}
	subtask, _ := t["subtask"].(bool)
	parentLine := ""
	if r.Parent != "" {
		if parentLine, err = e.planJiraParent(ctx, c, meta, payload, project, t, r); err != nil {
			return create.IssuePlan{}, err
		}
	} else if subtask {
		return create.IssuePlan{}, fmt.Errorf("%s is a sub-task type and needs --parent <KEY>", pyRepr(str(t["name"])))
	}

	typeName := str(t["name"])
	if err := applyFields(meta, r.Fields, payload,
		fmt.Sprintf("the create screen for %s/%s (see: antler issue fields --type %s)",
			project, typeName, typeName)); err != nil {
		return create.IssuePlan{}, err
	}
	if report := missingReport(meta, payload, fmt.Sprintf("create %s/%s", project, typeName)); report != "" {
		return create.IssuePlan{}, &missingFieldsError{report: report}
	}

	// Links do not live in `fields` on create -- Jira takes them in the
	// sibling `update` block, which keeps the link atomic with the issue: a
	// bad link type fails the whole call instead of leaving a ticket behind
	// unlinked. Only ONE fits there, though, so the adapter sends the rest
	// after the create, and the confirmation says so.
	var related []string
	for _, k := range r.RelatedTo {
		if k = strings.TrimSpace(k); k != "" {
			related = append(related, k)
		}
	}
	// The intent carries BOTH forms, for the reason pkg/client's IssueQuery does: the
	// coerced `payload` is Jira's, already checked against the create
	// screen's own field schemas, and the named fields are what a tracker
	// with no such screen reads. Neither derives from the other.
	intent := tracker.CreateIntent{
		Project: project, Type: typeName,
		Summary:     r.Summary,
		Description: r.Description,
		Assignee:    r.Assignee,
		Labels:      splitCommas(r.Labels),
		Parent:      r.Parent,
		Fields:      payload.Object,
	}
	for _, k := range related {
		intent.Links = append(intent.Links, tracker.LinkAdd{Type: r.LinkType, Key: k})
	}
	relatedLine := ""
	if len(related) > 0 {
		relatedLine = fmt.Sprintf("    %s: %s\n", strings.ToLower(r.LinkType), strings.Join(related, ", "))
		if len(related) > 1 {
			relatedLine += "      (the first in the create, each other one as its own request after it)\n"
		}
	}
	summary := fmt.Sprintf("  CREATE a %s in Jira project %s%s?\n    summary: %s\n%s%s"+
		"  This files a real ticket the whole team can see.",
		typeName, project, from, r.Summary, parentLine, relatedLine)
	return create.IssuePlan{Intent: intent, Summary: summary}, nil
}

// planJiraParent puts --parent into a Jira create's payload, and returns the
// line the confirmation prints for it, so the person confirms WHERE the issue
// will hang and by which field.
//
// Jira has two hierarchy fields, and which one a parent goes in is the
// deployment's and the types' to say (#264, #265):
//
//   - a sub-task type takes `parent` on both deployments;
//   - Cloud takes `parent` on every type: it retired Epic Link, and a
//     standard issue under an epic reads back with parent = <epic>;
//   - Data Center keeps `parent` for sub-tasks, and hangs a standard issue off
//     an epic through the Epic Link custom field, whose id differs per server
//     -- so it is resolved by NAME on this type's create screen, the same
//     lookup --field uses (#266), and never hardcoded.
//
// The deployment is the contract's (jiraIsCloud), never the host. On Data
// Center the parent's type is read here, before the confirmation: it is the
// only way to tell an epic from an issue that cannot be a parent, and a
// missing parent then refuses with nothing filed. The create stays one request.
func (e *Env) planJiraParent(ctx context.Context, c *transport.Client, meta *fieldMeta, payload *ordered,
	project string, t map[string]any, r create.IssueRequest) (string, error) {
	subtask, _ := t["subtask"].(bool)
	if subtask || e.jiraIsCloud() {
		payload.set("parent", newOrdered().set("key", r.Parent))
		return fmt.Sprintf("    parent: %s\n", render.Line(r.Parent)), nil
	}
	parentType, err := jiraIssueTypeName(ctx, c, r.Parent)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(parentType, "Epic") {
		// The sentence this has always been, word for word: an issue that is
		// neither a sub-task's parent nor an epic has no route on Data Center.
		return "", fmt.Errorf("--parent only applies to sub-task types; %s is not one.\n"+
			"  Sub-task types here: %s", pyRepr(str(t["name"])),
			strings.Join(e.subtaskTypeNames(ctx, project), ", "))
	}
	typeName := str(t["name"])
	where := fmt.Sprintf("the create screen for %s/%s (see: antler issue fields --type %s)", project, typeName, typeName)
	fid, err := meta.resolve(epicLinkField, where)
	if err != nil {
		return "", fmt.Errorf("--parent %s is an Epic, which a %s joins through the %s field: %w",
			r.Parent, typeName, epicLinkField, err)
	}
	// --field would be applied after this and overwrite it silently; two
	// spellings naming the epic is refused, as two naming the parent is.
	for _, f := range r.Fields {
		if k, _, ok := strings.Cut(f, "="); ok {
			if id, err := meta.resolve(strings.TrimSpace(k), where); err == nil && id == fid {
				return "", fmt.Errorf("--parent %s and --field %s both set the epic; pass one", r.Parent, strings.TrimSpace(k))
			}
		}
	}
	v, err := coerce(meta.get(fid), r.Parent)
	if err != nil {
		return "", err
	}
	payload.set(fid, v)
	return fmt.Sprintf("    %s: %s (%s)\n", render.Line(str(meta.get(fid)["name"])), render.Line(r.Parent), fid), nil
}

// epicLinkField is the NAME Data Center's create screen gives the field that
// hangs an issue off an epic. A name, not an id: the id is minted per server.
const epicLinkField = "Epic Link"

// jiraIssueTypeName reads one issue's type name, and nothing else.
func jiraIssueTypeName(ctx context.Context, c *transport.Client, key string) (string, error) {
	var d map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/2/issue/"+url.PathEscape(key), urlValues("fields", "issuetype"), &d); err != nil {
		return "", err
	}
	f, _ := d["fields"].(map[string]any)
	it, _ := f["issuetype"].(map[string]any)
	return str(it["name"]), nil
}

// jiraIsCloud reports whether the issues role is an Atlassian Cloud Jira. It
// reads the deployment the source's contract declares -- the fact jirav2's
// own isCloud reads -- and never the host.
func (e *Env) jiraIsCloud() bool {
	s, err := e.source(config.RoleIssues)
	if err != nil {
		return false
	}
	return pkgclient.Target(s).Deployment == jirav2.DeploymentCloud
}

// parentFromFields reads `--field parent=KEY` as --parent (#214). The create
// screen lists `parent` among a sub-task's fields, which invites exactly that
// spelling, and --parent is checked before any --field is applied -- so it
// was refused as a missing --parent with the value sitting right there. A
// parent is also what decides the project (#271), which is why this runs
// before anything else is planned.
func parentFromFields(r create.IssueRequest) (create.IssueRequest, error) {
	var rest []string
	for _, f := range r.Fields {
		k, v, ok := strings.Cut(f, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "parent") {
			rest = append(rest, f)
			continue
		}
		v = strings.TrimSpace(v)
		if r.Parent != "" && !strings.EqualFold(r.Parent, v) {
			return r, fmt.Errorf("--parent %s and --field parent=%s name different parents; pass one", r.Parent, v)
		}
		r.Parent = v
	}
	r.Fields = rest
	return r, nil
}

// planIssueCreateByModel is the half for a tracker with no create screen:
// GitLab and GitHub, which have no custom fields and no sub-task types.
func (e *Env) planIssueCreateByModel(ctx context.Context, r create.IssueRequest, project string) (create.IssuePlan, error) {
	if len(r.Fields) > 0 {
		return create.IssuePlan{}, fmt.Errorf("this tracker has no custom fields, so --field has nothing to set")
	}
	var resolver tracker.ParentResolver
	if r.Parent != "" {
		var err error
		if resolver, err = e.parentRoute(); err != nil {
			return create.IssuePlan{}, err
		}
	}
	project = e.modelIssueProject(project)
	in := tracker.CreateIntent{
		Project:     project,
		Type:        r.Type,
		Summary:     r.Summary,
		Description: r.Description,
		Assignee:    r.Assignee,
		Labels:      splitCommas(r.Labels),
		Parent:      strings.TrimSpace(r.Parent),
	}
	for _, k := range r.RelatedTo {
		if k = strings.TrimSpace(k); k != "" {
			in.Links = append(in.Links, tracker.LinkAdd{Type: r.LinkType, Key: k})
		}
	}
	parentLine := ""
	if in.Parent != "" {
		parentLine = fmt.Sprintf("    parent: %s\n", render.Line(in.Parent))
	}
	if resolver != nil {
		// A read, before the confirmation: the parent's id and the child
		// type's are what the one write carries, so a parent that is not
		// there is refused here with nothing filed, and the prompt can say
		// what the issue will hang under.
		ref, err := resolver.ResolveParent(ctx, in)
		if err != nil {
			return create.IssuePlan{}, err
		}
		in.ParentRef = ref
		in.Type = ref.Type
		parentLine = fmt.Sprintf("    parent: %s (%s), filed as a %s under it\n"+
			"      (GitLab's work-item hierarchy is not yet measured against a live server)\n",
			render.Line(ref.Key), render.Line(ref.Title), render.Line(ref.Type))
	}
	what := "an issue"
	if in.Type != "" {
		what = "a " + in.Type
	}
	summary := fmt.Sprintf("  CREATE %s in %s?\n    summary: %s\n%s"+
		"  This files a real ticket the whole team can see.", what, project, render.Line(in.Summary), parentLine)
	return create.IssuePlan{Intent: in, Summary: summary}, nil
}

// refuseParentUnlessNested refuses --parent on a tracker with no sub-issues,
// by name and before anything is read from stdin or sent.
func (e *Env) refuseParentUnlessNested() error {
	_, err := e.parentRoute()
	return err
}

// parentRoute is how --parent reaches a tracker without a create screen, or
// its refusal. A ParentResolver -- GitLab -- has the parent read first (a
// non-nil resolver); a tracker declaring FeatureSubIssues takes it in its
// create (GitHub's sub-issues; nil resolver). The resolver is asked for
// explicitly, and FIRST, rather than through the feature: GitLab's work-item
// hierarchy is written from its documentation and not yet measured (#263), so
// it must not be DECLARED, yet the live measurement needs the route
// reachable -- and asking it first means declaring the feature once measured
// cannot move GitLab's read to after the confirmation. Anything else is
// refused.
func (e *Env) parentRoute() (tracker.ParentResolver, error) {
	issues, _, err := e.issues(config.RoleIssues)
	if err != nil {
		return nil, err
	}
	if r, ok := issues.(tracker.ParentResolver); ok {
		return r, nil
	}
	if issues.Capabilities().Can(tracker.FeatureSubIssues) {
		return nil, nil
	}
	return nil, fmt.Errorf("this tracker has no sub-task types, so --parent has no meaning here")
}

// modelIssueProject names the one repository a source is configured with when
// nothing else named a project, so the prompt and the closing line can say
// where the issue goes. The adapter would pick the same one, but a prompt
// reading "in ?" asks the user to confirm a write to nowhere.
func (e *Env) modelIssueProject(project string) string {
	if project != "" {
		return project
	}
	if s, err := e.source(config.RoleIssues); err == nil {
		if repos := pkgclient.Projects(e.Cfg.Eff, s); len(repos) == 1 {
			return repos[0]
		}
	}
	return ""
}

// issueNumberField is where a create's reply names the number it minted on a
// tracker without keys: GitLab's iid, GitHub's number (#188).
func (e *Env) issueNumberField() string {
	if e.settingSection(config.RoleIssues) == "github" {
		return "number"
	}
	return "iid"
}

// createdIssueKey is the key a create's reply names, in the form `antler issue`
// and the TUI's issue screen take, or "" when the reply names none.
func (e *Env) createdIssueKey(res []byte, project string) string {
	if pkgclient.KindHasCustomFields(e.settingSection(config.RoleIssues)) {
		return jsonField(res, "key")
	}
	if n := jsonNumberField(res, e.issueNumberField()); n != "" {
		return project + "#" + n
	}
	return ""
}

// jiraKeyProject is the project half of a Jira issue key -- OTHER for
// OTHER-7 -- or "" when key is not one. Uppercased first, because Jira
// answers a lowercase key and files it under the uppercase project.
func jiraKeyProject(key string) string {
	key = strings.ToUpper(strings.TrimSpace(key))
	if !jiraKeyRe.MatchString(key) {
		return ""
	}
	return key[:strings.LastIndexByte(key, '-')]
}
