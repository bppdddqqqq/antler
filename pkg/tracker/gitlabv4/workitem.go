package gitlabv4

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// GitLab's issue hierarchy, for `antler issue create --parent` (#263).
//
// UNMEASURED: GitLab has no REST endpoint for a parent. The hierarchy is a
// work-item feature, set by the GraphQL mutation workItemCreate with
// hierarchyWidget.parentId, and every shape below -- the global-id formats
// (gid://gitlab/WorkItem/<id>, gid://gitlab/WorkItems::Type/<id>), the
// project's workItemTypes and workItems(iid:) reads, and WorkItemCreateInput --
// is written from GitLab's GraphQL reference, not measured against a server.
// This repository has learned not to treat a published contract as evidence
// (the documented line_code example was wrong), so tracker.FeatureSubIssues
// stays undeclared until a live create on a sanctioned project has been read;
// the route is reachable through tracker.ParentResolver meanwhile, and the
// confirmation says it is unmeasured.
//
// On GitLab's free tier an issue's only child type is Task (Issue under Epic
// is a paid tier's), which is why Task is the default type of a child.

// graphqlPath is the instance's one GraphQL endpoint. It is reached through
// the same transport.Client as every REST path, so the rails hold for it
// unchanged: a read that answers HTML dies, a cross-host redirect drops the
// credential, a 429 on the read is retried and on the mutation is not.
const graphqlPath = "/api/graphql"

// defaultChildType is the work-item type a child is filed as when --type
// names none: the one child type a free-tier issue allows.
const defaultChildType = "Task"

// resolveParentQuery is one read for both halves of a child create: the
// type ids the child's project offers, and the parent's global id. Aliased,
// so a parent in another project is still one round trip.
const resolveParentQuery = "query($project: ID!, $parentProject: ID!, $iid: String!) { " +
	"child: project(fullPath: $project) { workItemTypes { nodes { id name } } } " +
	"parent: project(fullPath: $parentProject) { workItems(iid: $iid) { nodes { id iid title workItemType { name } } } } }"

// createChildMutation files the child and hangs it under the parent in ONE
// write: unlike GitHub's two, there is no orphan to leave behind. One line,
// because --dry-run prints the body and a multi-line query prints as \n.
const createChildMutation = "mutation($input: WorkItemCreateInput!) { workItemCreate(input: $input) { " +
	"workItem { id iid title webUrl workItemType { name } } errors } }"

// graphqlError is one entry of a GraphQL response's top-level `errors`.
type graphqlError struct {
	Message string `json:"message"`
}

// graphqlErrors is the sentence a non-empty `errors` makes. A GraphQL server
// answers a failed query with HTTP 200 and this array, so a caller that only
// trusted the status would read a refusal as an empty success.
func graphqlErrors(errs []graphqlError) error {
	if len(errs) == 0 {
		return nil
	}
	msgs := make([]string, len(errs))
	for i, e := range errs {
		msgs[i] = e.Message
	}
	return fmt.Errorf("GitLab's GraphQL API refused the request: %s", strings.Join(msgs, "; "))
}

type wireResolve struct {
	Data struct {
		Child *struct {
			WorkItemTypes struct {
				Nodes []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"nodes"`
			} `json:"workItemTypes"`
		} `json:"child"`
		Parent *struct {
			WorkItems struct {
				Nodes []struct {
					ID           string `json:"id"`
					IID          string `json:"iid"`
					Title        string `json:"title"`
					WorkItemType struct {
						Name string `json:"name"`
					} `json:"workItemType"`
				} `json:"nodes"`
			} `json:"workItems"`
		} `json:"parent"`
	} `json:"data"`
	Errors []graphqlError `json:"errors"`
}

// ResolveParent reads the parent's work-item global id and the child type's
// id, before the confirmation. A missing parent, a project the credential
// cannot see, or a type the project does not offer is refused here, with
// nothing filed.
func (a *Adapter) ResolveParent(ctx context.Context, in tracker.CreateIntent) (*tracker.ParentRef, error) {
	if err := refuseChildExtras(in); err != nil {
		return nil, err
	}
	project, err := a.createProject(in)
	if err != nil {
		return nil, err
	}
	parent, err := a.parseKey(in.Parent)
	if err != nil {
		return nil, err
	}
	want := strings.TrimSpace(in.Type)
	if want == "" {
		want = defaultChildType
	}
	body := map[string]any{
		"query": resolveParentQuery,
		"variables": map[string]any{
			"project": project, "parentProject": parent.Project, "iid": parent.IID,
		},
	}
	var w wireResolve
	if _, err := a.c.PostJSON(ctx, graphqlPath, body, &w); err != nil {
		return nil, err
	}
	if err := graphqlErrors(w.Errors); err != nil {
		return nil, err
	}
	if w.Data.Child == nil {
		return nil, fmt.Errorf("GitLab has no project %s that this credential can see, so nothing was filed", project)
	}
	if w.Data.Parent == nil {
		return nil, fmt.Errorf("GitLab has no project %s that this credential can see, so the parent %s "+
			"could not be read and nothing was filed", parent.Project, parent)
	}
	if len(w.Data.Parent.WorkItems.Nodes) == 0 {
		return nil, fmt.Errorf("the parent %s could not be read, so nothing was filed: GitLab has no such issue", parent)
	}
	p := w.Data.Parent.WorkItems.Nodes[0]
	ref := &tracker.ParentRef{Key: parent.String(), Title: p.Title, ID: p.ID}
	var names []string
	for _, t := range w.Data.Child.WorkItemTypes.Nodes {
		names = append(names, t.Name)
		if strings.EqualFold(t.Name, want) {
			ref.Type, ref.TypeID = t.Name, t.ID
		}
	}
	if ref.TypeID == "" {
		sort.Strings(names)
		return nil, fmt.Errorf("project %s has no work-item type %q to file under %s.\n  its types: %s",
			project, want, parent, strings.Join(names, ", "))
	}
	if ref.ID == "" {
		return nil, fmt.Errorf("GitLab's reply named the parent %s but carried no id to file under, so nothing was filed", parent)
	}
	return ref, nil
}

// refuseChildExtras refuses what a GraphQL create would need further reads to
// carry. Labels go in by GLOBAL ID there (labelsWidget.labelIds), not by name
// as on REST, and dropping them silently would file an issue missing what was
// asked for -- which looks like it worked.
func refuseChildExtras(in tracker.CreateIntent) error {
	if in.Fields != nil && len(in.Fields.Keys()) > 0 {
		return fmt.Errorf("GitLab has no custom fields, so --field cannot be supplied on create")
	}
	if len(in.Links) > 0 {
		return fmt.Errorf("GitLab cannot create a link with an issue: typed issue links are Jira's, " +
			"and GitLab's related issues are a paid-tier feature with a different vocabulary")
	}
	if len(in.Labels) > 0 {
		return fmt.Errorf("--labels cannot go with --parent on GitLab: a child is filed through GraphQL, " +
			"which takes labels by id; file it, then add them with antler issue edit <key> --add-label")
	}
	return nil
}

// createProject is the project a create files in: the one named, or the one
// configured.
func (a *Adapter) createProject(in tracker.CreateIntent) (string, error) {
	if in.Project != "" {
		return in.Project, nil
	}
	r, err := a.parseKey("#1") // resolve the configured project, not the issue
	if err != nil {
		return "", err
	}
	return r.Project, nil
}

type wireCreated struct {
	Data struct {
		WorkItemCreate *struct {
			WorkItem json.RawMessage `json:"workItem"`
			Errors   []string        `json:"errors"`
		} `json:"workItemCreate"`
	} `json:"data"`
	Errors []graphqlError `json:"errors"`
}

// createChild files the issue under its parent: ONE GraphQL write.
//
// The reply returned is the work item the server made -- its `iid`, `webUrl`
// and the rest, in the server's own key order -- not the GraphQL envelope, so
// the closing line finds the iid where it finds a REST create's.
//
// A GraphQL mutation that fails answers HTTP 200, so both of its error lists
// are read: the top-level `errors` (the request itself was refused) and the
// mutation's own `errors` (the input was).
func (a *Adapter) createChild(ctx context.Context, in tracker.CreateIntent) ([]byte, error) {
	if err := refuseChildExtras(in); err != nil {
		return nil, err
	}
	if a.sender == nil {
		return nil, errNoSender
	}
	ref := in.ParentRef
	if ref == nil {
		r, err := a.ResolveParent(ctx, in)
		if err != nil {
			return nil, err
		}
		ref = r
	}
	project, err := a.createProject(in)
	if err != nil {
		return nil, err
	}
	input := jsonorder.New().
		Set("namespacePath", project).
		Set("title", in.Summary).
		Set("workItemTypeId", ref.TypeID)
	if in.Description != "" {
		input.Set("descriptionWidget", jsonorder.New().Set("description", in.Description))
	}
	if in.Assignee != "" {
		id, err := a.userID(ctx, in.Assignee)
		if err != nil {
			return nil, err
		}
		input.Set("assigneesWidget", jsonorder.New().Set("assigneeIds", []string{fmt.Sprintf("gid://gitlab/User/%d", id)}))
	}
	input.Set("hierarchyWidget", jsonorder.New().Set("parentId", ref.ID))
	body := jsonorder.New().
		Set("query", createChildMutation).
		Set("variables", jsonorder.New().Set("input", input))
	raw, sent, err := a.sender.Send(ctx, "POST", graphqlPath, nil, body)
	if err != nil || !sent {
		return nil, err
	}
	var w wireCreated
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, fmt.Errorf("GitLab's reply to the create was not the GraphQL document expected (%v); "+
			"check %s for the issue before running the create again", err, ref.Key)
	}
	made := w.Data.WorkItemCreate
	var errs []string
	for _, e := range w.Errors {
		errs = append(errs, e.Message)
	}
	if made != nil {
		errs = append(errs, made.Errors...)
	}
	filed := made != nil && len(made.WorkItem) > 0 && string(made.WorkItem) != "null"
	if len(errs) > 0 {
		if filed {
			var wi struct {
				IID string `json:"iid"`
			}
			_ = json.Unmarshal(made.WorkItem, &wi)
			return nil, fmt.Errorf("GitLab reported errors on the create, but its reply also names %s#%s as made: %s\n"+
				"  check it before running the create again, which may file a duplicate",
				project, wi.IID, strings.Join(errs, "; "))
		}
		return nil, fmt.Errorf("GitLab refused the create, and nothing was filed: %s", strings.Join(errs, "; "))
	}
	if !filed {
		return nil, fmt.Errorf("GitLab's reply to the create named no work item; check %s for the issue "+
			"before running the create again", ref.Key)
	}
	return made.WorkItem, nil
}

var _ tracker.ParentResolver = (*Adapter)(nil)
