package jirav2

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// projectsFixture is one of the two project listings under tests/fixtures/jira.
func projectsFixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "fixtures", "jira", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// documented shape, not measured: Atlassian's Data Center reference has GET
// /rest/api/2/project answer every project the account can browse as one
// array, with no paging; nobody has listed one from a live server for this.
// The list is cut to the limit here, and more says there were others.
func TestProjectsOnDataCenterReadsTheArray(t *testing.T) {
	a, asked := requestHarness(t, projectsFixture(t, "projects-dc.json"))
	var _ tracker.ProjectLister = a
	got, more, err := a.Projects(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []tracker.Project{{Key: "ALPHA", Name: "Alpha"}, {Key: "BETA", Name: "Beta Service Desk"}}
	if !reflect.DeepEqual(got, want) || !more {
		t.Fatalf("got %+v, more %v; want %+v, more true", got, more, want)
	}
	if len(*asked) != 1 || (*asked)[0].Path != "/rest/api/2/project" || (*asked)[0].RawQuery != "" {
		t.Fatalf("asked %v", *asked)
	}
	// Every project fitting under the limit is not "more".
	a, _ = requestHarness(t, projectsFixture(t, "projects-dc.json"))
	if got, more, err := a.Projects(context.Background(), 3); err != nil || len(got) != 3 || more {
		t.Fatalf("limit 3: %d projects, more %v, %v", len(got), more, err)
	}
}

// documented shape, not measured: Atlassian's Cloud reference pages GET
// /rest/api/2/project/search as {values, isLast, ...}; Cloud serves the v2
// path as it does the rest of /rest/api/2 (pkg/client's jira-cloud row).
func TestProjectsOnCloudReadsTheSearchPage(t *testing.T) {
	a, asked := requestHarness(t, projectsFixture(t, "projects-cloud-search.json"))
	a = New(a.c, DeploymentCloud)
	got, more, err := a.Projects(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []tracker.Project{{Key: "ALPHA", Name: "Alpha"}, {Key: "BETA", Name: "Beta"}}
	if !reflect.DeepEqual(got, want) || !more {
		t.Fatalf("got %+v, more %v; want %+v, more true (isLast is false)", got, more, want)
	}
	if len(*asked) != 1 {
		t.Fatalf("asked %d times", len(*asked))
	}
	u := (*asked)[0]
	if u.Path != "/rest/api/2/project/search" || u.Query().Get("maxResults") != "2" || u.Query().Get("orderBy") != "key" {
		t.Fatalf("asked %s?%s", u.Path, u.RawQuery)
	}
	// A full page the server calls the last is the whole list: isLast is
	// what decides, not how full the page is.
	last := strings.Replace(projectsFixture(t, "projects-cloud-search.json"), `"isLast": false`, `"isLast": true`, 1)
	a, _ = requestHarness(t, last)
	a = New(a.c, DeploymentCloud)
	if got, more, err := a.Projects(context.Background(), 2); err != nil || len(got) != 2 || more {
		t.Fatalf("isLast true: %d projects, more %v, %v", len(got), more, err)
	}
}
