package gitlabv4

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The GraphQL documents below are DOCUMENTED shapes, written by hand from
// GitLab's GraphQL reference (Project.workItemTypes, Project.workItems(iid:),
// Mutation.workItemCreate and its WorkItemCreateInput) -- not measured. No
// live create has been read yet (#263), so these grade the request antler
// builds against what GitLab says it takes, and nothing more.
const (
	resolvedReply = `{"data":{` +
		`"child":{"workItemTypes":{"nodes":[` +
		`{"id":"gid://gitlab/WorkItems::Type/1","name":"Issue"},` +
		`{"id":"gid://gitlab/WorkItems::Type/5","name":"Task"}]}},` +
		`"parent":{"workItems":{"nodes":[` +
		`{"id":"gid://gitlab/WorkItem/9910001","iid":"42","title":"Sorting drops the last row","workItemType":{"name":"Issue"}}]}}}}`
	createdWorkItem = `{"id":"gid://gitlab/WorkItem/9910057","iid":"57","title":"a step",` +
		`"webUrl":"https://example.invalid/acme/widgets/-/work_items/57","workItemType":{"name":"Task"}}`
	createdReply = `{"data":{"workItemCreate":{"workItem":` + createdWorkItem + `,"errors":[]}}}`
)

// graphqlRead is one read the adapter made, with the body it POSTed.
type graphqlRead struct {
	method, path string
	body         map[string]any
}

// childRig is an adapter whose READS reach a server answering GraphQL with
// graphql and the user directory with one login, and whose WRITES reach a
// recorder replying with reply -- so what was read and what was sent can be
// told apart, as githubv3's childWriter does for its sub-issues.
func childRig(t *testing.T, graphql, reply string) (*Adapter, *recorder, *[]graphqlRead) {
	t.Helper()
	var reads []graphqlRead
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, r *http.Request) {
		rd := graphqlRead{method: r.Method, path: r.URL.EscapedPath()}
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &rd.body)
		}
		reads = append(reads, rd)
		switch {
		case strings.HasSuffix(rd.path, "/users"):
			_, _ = w.Write([]byte(`[{"id":77,"username":"a.dev"}]`))
		case rd.path == "/api/graphql":
			_, _ = w.Write([]byte(graphql))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	rec := &recorder{reply: []byte(reply)}
	a.sender = rec
	return a, rec, &reads
}

// The whole child create: one read for the two ids, then ONE write -- the
// GraphQL mutation, never REST's /issues -- carrying the parent's work-item
// global id in hierarchyWidget.parentId and the Task type's in
// workItemTypeId. The body is graded byte for byte, because it is what
// --dry-run prints and what the live measurement will be compared against.
func TestAGitLabChildIsOneWorkItemCreateUnderTheParentsGlobalID(t *testing.T) {
	a, rec, reads := childRig(t, resolvedReply, createdReply)
	res, err := a.Create(ctx(), tracker.CreateIntent{
		Project: oneProject, Summary: "a step", Description: "the <first> one",
		Assignee: "a.dev", Parent: "#42",
	})
	if err != nil {
		t.Fatal(err)
	}
	var gql []graphqlRead
	for _, r := range *reads {
		if r.path == "/api/graphql" {
			gql = append(gql, r)
		}
	}
	if len(gql) != 1 || gql[0].method != "POST" {
		t.Fatalf("GraphQL reads = %+v, want the one resolve", gql)
	}
	vars, _ := gql[0].body["variables"].(map[string]any)
	if vars["project"] != oneProject || vars["parentProject"] != oneProject || vars["iid"] != "42" {
		t.Errorf("resolve variables = %v", vars)
	}
	if q, _ := gql[0].body["query"].(string); q != resolveParentQuery {
		t.Errorf("resolve query = %q", q)
	}
	if rec.method != "POST" || rec.path != "/api/graphql" {
		t.Fatalf("write = %s %s, want POST /api/graphql", rec.method, rec.path)
	}
	got, err := transport.MarshalNoEscape(rec.body)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"query":"mutation($input: WorkItemCreateInput!) { workItemCreate(input: $input) { ` +
		`workItem { id iid title webUrl workItemType { name } } errors } }",` +
		`"variables":{"input":{"namespacePath":"acme/widgets","title":"a step",` +
		`"workItemTypeId":"gid://gitlab/WorkItems::Type/5",` +
		`"descriptionWidget":{"description":"the <first> one"},` +
		`"assigneesWidget":{"assigneeIds":["gid://gitlab/User/77"]},` +
		`"hierarchyWidget":{"parentId":"gid://gitlab/WorkItem/9910001"}}}}`
	if string(got) != want {
		t.Errorf("mutation body\n  got  %s\n  want %s", got, want)
	}
	// The reply handed back is the work item, so the closing line finds its
	// iid where it finds a REST create's.
	if string(res) != createdWorkItem {
		t.Errorf("reply = %s, want the work item", res)
	}
}

// A parent the planner already resolved is not read again: the request sent
// is built from the reads the person confirmed.
func TestAResolvedParentIsNotReadAgainByTheCreate(t *testing.T) {
	a, rec, reads := childRig(t, resolvedReply, createdReply)
	ref := &tracker.ParentRef{Key: "acme/widgets#42", ID: "gid://gitlab/WorkItem/1", Type: "Task", TypeID: "gid://gitlab/WorkItems::Type/5"}
	if _, err := a.Create(ctx(), tracker.CreateIntent{Project: oneProject, Summary: "s", Parent: "#42", ParentRef: ref}); err != nil {
		t.Fatal(err)
	}
	if len(*reads) != 0 {
		t.Errorf("reads = %+v, want none", *reads)
	}
	if !strings.Contains(string(mustJSON(t, rec.body)), `"hierarchyWidget":{"parentId":"gid://gitlab/WorkItem/1"}`) {
		t.Errorf("body = %s", mustJSON(t, rec.body))
	}
}

// A GraphQL server refuses with HTTP 200 and an `errors` array. Reading the
// status alone would take that for a parent with no work items, or a create
// that worked; every one of these must fail, and the ones before the write
// must send nothing.
func TestGraphQLErrorsUnderA200AreFailures(t *testing.T) {
	for _, c := range []struct {
		name, graphql, reply, want string
		sent                       bool
	}{
		{
			name:    "the resolve's top-level errors",
			graphql: `{"data":null,"errors":[{"message":"Field 'workItems' doesn't exist on type 'Project'"}]}`,
			want:    "Field 'workItems' doesn't exist",
		},
		{
			name:    "no such parent",
			graphql: `{"data":{"child":{"workItemTypes":{"nodes":[{"id":"gid://gitlab/WorkItems::Type/5","name":"Task"}]}},"parent":{"workItems":{"nodes":[]}}}}`,
			want:    "the parent acme/widgets#42 could not be read, so nothing was filed",
		},
		{
			name:    "no such project",
			graphql: `{"data":{"child":null,"parent":null}}`,
			want:    "GitLab has no project acme/widgets",
		},
		{
			name:    "the mutation's top-level errors",
			graphql: resolvedReply,
			reply:   `{"data":{"workItemCreate":null},"errors":[{"message":"The resource that you are attempting to access does not exist"}]}`,
			want:    "GitLab refused the create, and nothing was filed: The resource",
			sent:    true,
		},
		{
			name:    "the mutation's own errors",
			graphql: resolvedReply,
			reply:   `{"data":{"workItemCreate":{"workItem":null,"errors":["Parent type is not allowed"]}}}`,
			want:    "GitLab refused the create, and nothing was filed: Parent type is not allowed",
			sent:    true,
		},
		{
			name:    "errors beside a work item",
			graphql: resolvedReply,
			reply:   `{"data":{"workItemCreate":{"workItem":` + createdWorkItem + `,"errors":["something partial"]}}}`,
			want:    "names acme/widgets#57 as made",
			sent:    true,
		},
		{
			name:    "a reply naming no work item",
			graphql: resolvedReply,
			reply:   `{"data":{"workItemCreate":{"workItem":null,"errors":[]}}}`,
			want:    "named no work item",
			sent:    true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			reply := c.reply
			if reply == "" {
				reply = createdReply
			}
			a, rec, _ := childRig(t, c.graphql, reply)
			res, err := a.Create(ctx(), tracker.CreateIntent{Project: oneProject, Summary: "s", Parent: "#42"})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want one containing %q", err, c.want)
			}
			if res != nil {
				t.Errorf("a failure returned a reply: %s", res)
			}
			if rec.sent != c.sent {
				t.Errorf("sent = %v, want %v", rec.sent, c.sent)
			}
		})
	}
}

// An SSO portal answers the GraphQL endpoint as it answers REST -- HTTP 200
// and a login page -- and the read dies on it the same way.
func TestTheGraphQLReadDiesOnHTML(t *testing.T) {
	a, rec, _ := childRig(t, "<!DOCTYPE html><html>sign in</html>", createdReply)
	_, err := a.ResolveParent(ctx(), tracker.CreateIntent{Project: oneProject, Summary: "s", Parent: "#42"})
	if !errors.Is(err, transport.ErrNotJSON) {
		t.Fatalf("err = %v, want ErrNotJSON", err)
	}
	if rec.sent {
		t.Error("a write was sent")
	}
}

// --type picks the work-item type by name, case aside; a name the project
// does not offer is refused listing the ones it does.
func TestTheChildTypeIsResolvedByName(t *testing.T) {
	a, _, _ := childRig(t, resolvedReply, createdReply)
	ref, err := a.ResolveParent(ctx(), tracker.CreateIntent{Project: oneProject, Summary: "s", Parent: "acme/widgets#42", Type: "issue"})
	if err != nil {
		t.Fatal(err)
	}
	if ref.Type != "Issue" || ref.TypeID != "gid://gitlab/WorkItems::Type/1" || ref.Key != "acme/widgets#42" ||
		ref.Title != "Sorting drops the last row" || ref.ID != "gid://gitlab/WorkItem/9910001" {
		t.Errorf("ref = %+v", ref)
	}
	_, err = a.ResolveParent(ctx(), tracker.CreateIntent{Project: oneProject, Summary: "s", Parent: "#42", Type: "Epic"})
	if err == nil || !strings.Contains(err.Error(), `no work-item type "Epic"`) || !strings.Contains(err.Error(), "Issue, Task") {
		t.Fatalf("err = %v", err)
	}
}

// Labels go in by global id over GraphQL. Refused before any request, rather
// than dropped from an issue that would then look filed as asked.
func TestLabelsWithAGitLabParentAreRefusedBeforeAnyRequest(t *testing.T) {
	a, rec, reads := childRig(t, resolvedReply, createdReply)
	_, err := a.Create(ctx(), tracker.CreateIntent{Project: oneProject, Summary: "s", Parent: "#42", Labels: []string{"bug"}})
	if err == nil || !strings.Contains(err.Error(), "--labels cannot go with --parent") {
		t.Fatalf("err = %v", err)
	}
	if len(*reads) != 0 || rec.sent {
		t.Errorf("reads %v, sent %v; want neither", *reads, rec.sent)
	}
}

// The route is reachable but the feature is NOT declared: GitLab's hierarchy
// is unmeasured (#263), and declaring FeatureSubIssues is the measurement's
// to do.
func TestGitLabReachesItsParentRouteWithoutDeclaringSubIssues(t *testing.T) {
	var issues tracker.Issues = New(nil, "src", []string{oneProject})
	if issues.Capabilities().Can(tracker.FeatureSubIssues) {
		t.Error("gitlabv4 declares FeatureSubIssues before its hierarchy has been measured")
	}
	if _, ok := issues.(tracker.ParentResolver); !ok {
		t.Error("gitlabv4 is not a ParentResolver, so --parent cannot reach its route")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := transport.MarshalNoEscape(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
