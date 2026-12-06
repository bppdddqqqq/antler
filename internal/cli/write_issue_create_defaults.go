package cli

import (
	"context"
	"strings"

	"github.com/bppdddqqqq/antler/internal/create"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// standardFields are the create-screen fields an issue template has a line
// or the body for, so they are never listed as required beyond the summary.
// Only those: a field the template has no line for (reporter, say) must be
// listed when required, or the refusal it earns is one nothing in the
// template explained.
var standardFields = map[string]bool{
	"summary": true, "description": true, "project": true, "issuetype": true,
	"assignee": true, "labels": true, "parent": true,
}

// issueCreateDefaults reads what an issue template is pre-filled with: the
// project, its issue types, a type to start from, and the fields that type
// requires beyond the summary. These are the same reads planIssueCreate makes,
// asked earlier, so a person sees what Jira will demand before they have
// written a description rather than after.
//
// A failed read is a Problems line and never an error. It reads and never
// prints.
func (e *Env) issueCreateDefaults(ctx context.Context, project string) create.IssueDefaults {
	d := create.IssueDefaults{Project: e.jiraProject(project)}
	if !pkgclient.KindHasCustomFields(e.settingSection(config.RoleIssues)) {
		d.Project = e.modelIssueProject(d.Project)
		return d
	}
	d.HasTypes = true
	if d.Project == "" {
		d.Problems = append(d.Problems, "the issue types: no project is configured to read them from")
		return d
	}
	types, err := e.issueTypes(ctx, d.Project)
	if err != nil {
		d.Problems = append(d.Problems, "the issue types: "+err.Error())
		return d
	}
	for _, raw := range types {
		t, _ := raw.(map[string]any)
		sub, _ := t["subtask"].(bool)
		d.Types = append(d.Types, create.IssueType{Name: str(t["name"]), Subtask: sub})
	}
	name, id := defaultIssueType(types)
	if name == "" {
		return d
	}
	d.Type = name
	c, _, err := e.jiraClient()
	if err != nil {
		d.Problems = append(d.Problems, "the fields "+name+" requires: "+err.Error())
		return d
	}
	meta, err := e.typeFields(ctx, c, d.Project, id)
	if err != nil {
		d.Problems = append(d.Problems, "the fields "+name+" requires: "+err.Error())
		return d
	}
	for _, fid := range meta.order {
		spec := meta.byID[fid]
		if req, _ := spec["required"].(bool); req && !standardFields[fid] {
			d.Required = append(d.Required, create.RequiredField{ID: fid, Name: str(spec["name"])})
		}
	}
	return d
}

// defaultIssueType is the type a template starts from: "Task" where the
// project has one, else the first type that is not a sub-task, in the
// server's own order. Nothing in a profile names a default type, and a guess
// the person can see and change in the header beats an empty line Jira
// refuses.
func defaultIssueType(types []any) (name, id string) {
	var first map[string]any
	for _, raw := range types {
		t, _ := raw.(map[string]any)
		if sub, _ := t["subtask"].(bool); sub {
			continue
		}
		if strings.EqualFold(str(t["name"]), "Task") {
			return str(t["name"]), str(t["id"])
		}
		if first == nil {
			first = t
		}
	}
	if first == nil {
		return "", ""
	}
	return str(first["name"]), str(first["id"])
}
