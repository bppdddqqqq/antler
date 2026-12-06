package gitlabv4

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// glqlFields is the display-field list a GLQL request asks for: what a list
// row needs. Every name is on the server's own display-field list for work
// items -- measured on gitlab.com, where a name that is not (`iid`, which the
// response carries regardless) is refused with a 400 listing the valid ones.
const glqlFields = "title, state, assignee, author, updated, created, type, project"

// glqlMaxLimit is GLQL's own ceiling on a page.
const glqlMaxLimit = 100

// wireGLQL is POST /api/v4/glql's response, as far as a row needs it.
//
// Measured on gitlab.com (2026-09-23) rather than read: the documentation
// does not show a node, and the node is a GraphQL work item rather than the
// REST issue the rest of this adapter decodes -- `state` is OPEN/CLOSED where
// REST says opened/closed, the assignees are a connection, and the project is
// an object carrying fullPath.
type wireGLQL struct {
	Success *bool  `json:"success"`
	Error   string `json:"error"`
	Data    struct {
		Count *int       `json:"count"`
		Nodes []glqlNode `json:"nodes"`
	} `json:"data"`
}

type glqlNode struct {
	IID       string `json:"iid"`
	Title     string `json:"title"`
	State     string `json:"state"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	Project   struct {
		FullPath string `json:"fullPath"`
	} `json:"project"`
	WorkItemType struct {
		Name string `json:"name"`
	} `json:"workItemType"`
	Author    *wireUser `json:"author"`
	Assignees struct {
		Nodes []wireUser `json:"nodes"`
	} `json:"assignees"`
}

// searchGLQL sends a GLQL query VERBATIM (#162). Nothing here checks it: the
// server's own refusal is a readable sentence -- "`project or group` is
// required for work items", "Unexpected token at end of input" -- and a
// second parser in front of it would be a second answer to what GLQL is.
//
// The query is written into the YAML document as a JSON string, which is a
// valid YAML double-quoted scalar: a query containing a colon or a quote would
// otherwise change the document's shape rather than the query's.
func (a *Adapter) searchGLQL(ctx context.Context, raw string, limit int) ([]tracker.Issue, int, error) {
	if limit <= 0 || limit > glqlMaxLimit {
		limit = glqlMaxLimit
	}
	quoted, err := json.Marshal(raw)
	if err != nil {
		return nil, 0, err
	}
	doc := fmt.Sprintf("query: %s\nfields: %s\nlimit: %d", quoted, glqlFields, limit)
	var w wireGLQL
	body, err := a.c.PostJSON(ctx, "/api/v4/glql", map[string]string{"glql_yaml": doc}, &w)
	if err != nil {
		return nil, 0, err
	}
	a.lastRaw = body
	if w.Success != nil && !*w.Success {
		return nil, 0, fmt.Errorf("GitLab refused the GLQL query: %s", w.Error)
	}
	out := make([]tracker.Issue, 0, len(w.Data.Nodes))
	for _, n := range w.Data.Nodes {
		out = append(out, n.toIssue())
	}
	total := TotalUnknown
	if w.Data.Count != nil {
		total = *w.Data.Count
	}
	return out, total, nil
}

func (n glqlNode) toIssue() tracker.Issue {
	state := strings.ToLower(n.State)
	if state == "open" {
		state = "opened" // the REST spelling, which every other row here uses
	}
	iss := tracker.Issue{
		Key:            n.Project.FullPath + "#" + n.IID,
		Summary:        n.Title,
		Type:           strings.ToLower(n.WorkItemType.Name),
		Status:         state,
		StatusCategory: statusCategory(state),
		Reporter:       n.Author.toUser(),
		Updated:        n.UpdatedAt,
		Created:        n.CreatedAt,
	}
	if len(n.Assignees.Nodes) > 0 {
		iss.Assignee = n.Assignees.Nodes[0].toUser()
	}
	return iss
}
