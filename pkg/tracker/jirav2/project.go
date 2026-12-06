package jirav2

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// wireProject is the two fields a project listing is read for, on either
// deployment.
type wireProject struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// wireProjectSearch is Cloud's paged listing. IsLast is *bool for the
// reason a missing total is *int elsewhere: absent is not "last".
type wireProjectSearch struct {
	Values []wireProject `json:"values"`
	IsLast *bool         `json:"isLast"`
}

var _ tracker.ProjectLister = (*Adapter)(nil)

// Projects lists the projects the credential can browse, at most limit of
// them, for `antler setup` to offer by number.
//
// The two deployments answer it differently, both from Atlassian's documents
// and neither measured (A15): Data Center's /rest/api/2/project is every
// project in one array, with no paging, so the list is cut here and more says
// it was; Cloud's /rest/api/2/project/search is a page of maxResults with
// isLast, ordered by key so the first page is the same every time. A Cloud
// page without isLast is read as more when it is full: a count that claims
// to be complete must have been told so.
func (a *Adapter) Projects(ctx context.Context, limit int) ([]tracker.Project, bool, error) {
	if a.deployment == DeploymentCloud {
		q := url.Values{"maxResults": {strconv.Itoa(limit)}, "orderBy": {"key"}}
		var w wireProjectSearch
		raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/project/search", q, &w)
		if err != nil {
			return nil, false, err
		}
		a.lastRaw = raw
		more := len(w.Values) >= limit
		if w.IsLast != nil {
			more = !*w.IsLast
		}
		out := projectsOf(w.Values)
		if len(out) > limit {
			out, more = out[:limit], true
		}
		return out, more, nil
	}
	var w []wireProject
	raw, _, err := a.c.JSONRaw(ctx, "/rest/api/2/project", nil, &w)
	if err != nil {
		return nil, false, err
	}
	a.lastRaw = raw
	out := projectsOf(w)
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

func projectsOf(w []wireProject) []tracker.Project {
	out := make([]tracker.Project, 0, len(w))
	for _, p := range w {
		out = append(out, tracker.Project{Key: p.Key, Name: p.Name})
	}
	return out
}
