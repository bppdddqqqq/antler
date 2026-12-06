package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/create"
)

// A create on a tracker with no create screen names what it made from the
// server's own reply, and each tracker spells the number differently:
// GitLab's iid, GitHub's number. Reading iid alone printed "created #" and
// a bare "#" for the link the first time a GitHub issue was filed for real
// (#188), and the prompt read "CREATE a  in ?" because nothing had named
// the one repository the source is configured with.
func TestACreateNamesTheIssueItMadeOnEachTracker(t *testing.T) {
	for _, c := range []struct {
		kind, reply, created, link string
	}{
		{"github", `{"number":188,"title":"x","html_url":"https://github.com/acme/widgets/issues/188"}`,
			"created acme/widgets#188", "/acme/widgets/issues/188"},
		{"gitlab", `{"iid":42,"title":"x","web_url":"https://gitlab.example/acme/widgets/-/issues/42"}`,
			"created acme/widgets#42", "/acme/widgets/-/issues/42"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			reply := c.reply
			h := newListHarness(t, c.kind, []string{"acme/widgets"}, func(path string) string {
				if strings.HasSuffix(path, "/issues") {
					return reply
				}
				return `{}`
			})
			// No --type: neither tracker has a type worth naming, and GitHub
			// refuses any but "issue".
			if err := h.run(t, issueCreateRegistration(), "create", "-s", "A summary", "--yes"); err != nil {
				t.Fatalf("%v\n%s%s", err, h.stdout, h.stderr)
			}
			out := h.stdout.String()
			for _, w := range []string{"CREATE an issue in acme/widgets?", c.created + "\n", c.link} {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}
		})
	}
}

// A reply naming no number still says where the issue went, rather than
// printing a key with nothing after the sigil.
func TestACreateWhoseReplyNamesNoNumberSaysSoRatherThanPrintingAHalfKey(t *testing.T) {
	h := newListHarness(t, "github", []string{"acme/widgets"}, func(string) string { return `{"title":"x"}` })
	if err := h.run(t, issueCreateRegistration(), "create", "-s", "A summary", "--yes"); err != nil {
		t.Fatal(err)
	}
	out := h.stdout.String()
	if strings.Contains(out, "created acme/widgets#\n") || !strings.Contains(out, "created an issue in acme/widgets") {
		t.Fatalf("closing lines:\n%s", out)
	}
}

// --type stopped being a flag-level requirement because two trackers have
// no use for it. Jira still has one, and must still refuse before anything
// is read -- the create screen is looked up by type.
func TestAJiraCreateWithNoTypeIsRefusedBeforeAnythingIsSent(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	err := h.run(t, issueCreateRegistration(), "--project", "PROJ", "-s", "A summary")
	if err == nil || !strings.Contains(err.Error(), "--type") {
		t.Fatalf("err %v", err)
	}
	if len(h.requests) != 0 {
		t.Fatalf("%d requests before refusing: %+v", len(h.requests), h.requests)
	}
}

// `-d -` reads the description from stdin on create, as it does on `issue
// edit`, `issue comment -m -` and `pr create -d -`. It used to be sent as
// given, filing a ticket whose description was a lone "-" with output that
// looked like success (#204). Both paths: Jira's coerced payload and the
// model a tracker with no create screen is sent.
func TestACreateReadsItsDescriptionFromStdinOnADash(t *testing.T) {
	t.Run("jira", func(t *testing.T) {
		h := newIssueWriteHarness(t, false, false)
		h.env.Stdin = strings.NewReader("From stdin\nsecond line\n")
		if err := h.run(t, issueCreateRegistration(),
			"--project", "PROJ", "--type", "Bug", "--summary", "It broke", "-d", "-"); err != nil {
			t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
		}
		body, _ := h.mutation(t).jsonBody(t).(map[string]any)
		fields, _ := body["fields"].(map[string]any)
		if got := fields["description"]; got != "From stdin\nsecond line" {
			t.Fatalf("description is %q, want the stdin text", got)
		}
	})
	t.Run("github", func(t *testing.T) {
		h := newListHarness(t, "github", []string{"acme/widgets"}, func(string) string {
			return `{"number":1,"html_url":"https://github.com/acme/widgets/issues/1"}`
		})
		h.env.Stdin = strings.NewReader("From stdin\n")
		if err := h.run(t, issueCreateRegistration(), "create", "-s", "A summary", "-d", "-", "--yes"); err != nil {
			t.Fatalf("%v\n%s%s", err, h.stdout, h.stderr)
		}
		sent := strings.Join(h.bodies, "\n")
		if !strings.Contains(sent, `"From stdin"`) || strings.Contains(sent, `"-"`) {
			t.Fatalf("request bodies:\n%s", sent)
		}
	})
}

// ---------- --parent on GitLab: one GraphQL workItemCreate (#263) ----------

// gitlabGraphQLResolved and gitlabGraphQLCreated are DOCUMENTED shapes, written
// by hand from GitLab's GraphQL reference, not measured: the hierarchy has not
// been exercised live yet. They grade what antler sends, not what GitLab does.
const (
	gitlabGraphQLResolved = `{"data":{` +
		`"child":{"workItemTypes":{"nodes":[` +
		`{"id":"gid://gitlab/WorkItems::Type/1","name":"Issue"},` +
		`{"id":"gid://gitlab/WorkItems::Type/5","name":"Task"}]}},` +
		`"parent":{"workItems":{"nodes":[` +
		`{"id":"gid://gitlab/WorkItem/9910001","iid":"42","title":"Sorting drops the last row","workItemType":{"name":"Issue"}}]}}}}`
	gitlabGraphQLCreated = `{"data":{"workItemCreate":{"workItem":{"id":"gid://gitlab/WorkItem/9910057","iid":"57",` +
		`"title":"a step","webUrl":"https://example.invalid/acme/widgets/-/work_items/57","workItemType":{"name":"Task"}},"errors":[]}}}`
)

// gitlabChildHarness answers GitLab's GraphQL endpoint: the resolve read with
// its two ids, the mutation with the work item it made. They share one path,
// so the body tells them apart.
func gitlabChildHarness(t *testing.T) *listHarness {
	t.Helper()
	var h *listHarness
	h = newListHarness(t, "gitlab", []string{"acme/widgets"}, func(path string) string {
		if path != "/api/graphql" {
			return `{}`
		}
		if strings.Contains(h.bodies[len(h.bodies)-1], "workItemCreate") {
			return gitlabGraphQLCreated
		}
		return gitlabGraphQLResolved
	})
	return h
}

func countAsked(h *listHarness, uri string) int {
	n := 0
	for _, a := range h.asked {
		if a == uri {
			n++
		}
	}
	return n
}

// The parent is READ before the confirmation -- its work-item global id and
// the Task type's -- so the prompt names what the issue will hang under, says
// the route is unmeasured, and a planner sends nothing.
func TestAGitLabParentIsResolvedBeforeTheConfirmation(t *testing.T) {
	h := gitlabChildHarness(t)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Summary: "a step", Parent: "#42"})
	if err != nil {
		t.Fatal(err)
	}
	ref := p.Intent.ParentRef
	if ref == nil || ref.ID != "gid://gitlab/WorkItem/9910001" || ref.TypeID != "gid://gitlab/WorkItems::Type/5" {
		t.Fatalf("parent ref = %+v", ref)
	}
	for _, w := range []string{
		"CREATE a Task in acme/widgets?",
		"parent: acme/widgets#42 (Sorting drops the last row), filed as a Task under it",
		"not yet measured against a live server",
	} {
		if !strings.Contains(p.Summary, w) {
			t.Errorf("summary lacks %q:\n%s", w, p.Summary)
		}
	}
	if len(h.asked) != 1 || h.asked[0] != "/api/graphql" {
		t.Errorf("planning asked %v, want the one GraphQL read", h.asked)
	}
	if strings.Contains(strings.Join(h.bodies, "\n"), "mutation") {
		t.Errorf("planning sent a mutation: %v", h.bodies)
	}
}

// The whole command, --dry-run: the resolve is read, and the one write it
// prints is the GraphQL mutation -- never REST's /issues -- with both ids.
func TestIssueCreateDryRunUnderAGitLabParentIsOneGraphQLWrite(t *testing.T) {
	h := gitlabChildHarness(t)
	if err := h.run(t, issueCreateRegistration(), "create", "-s", "a step", "--parent", "#42", "--dry-run"); err != nil {
		t.Fatalf("%v\n%s%s", err, h.stdout, h.stderr)
	}
	out := h.stdout.String() + h.stderr.String()
	if n := strings.Count(out, "[dry-run] POST "); n != 1 || !strings.Contains(out, "[dry-run] POST https://") ||
		!strings.Contains(out, "/api/graphql\n") {
		t.Fatalf("want one dry-run POST to /api/graphql:\n%s", out)
	}
	want := `[dry-run] body: {"query": "mutation($input: WorkItemCreateInput!) { workItemCreate(input: $input) { ` +
		`workItem { id iid title webUrl workItemType { name } } errors } }", "variables": {"input": {` +
		`"namespacePath": "acme/widgets", "title": "a step", "workItemTypeId": "gid://gitlab/WorkItems::Type/5", ` +
		`"hierarchyWidget": {"parentId": "gid://gitlab/WorkItem/9910001"}}}}`
	if !strings.Contains(out, want) {
		t.Errorf("dry run lacks the mutation\n  want %s\n%s", want, out)
	}
	if countAsked(h, "/api/graphql") != 1 || strings.Contains(strings.Join(h.bodies, "\n"), "mutation") {
		t.Errorf("a dry run reached the server with %v", h.bodies)
	}
}

// Sent, the closing line names the child from the work item the mutation
// returned, as a REST create's iid is named.
func TestAGitLabChildCreateNamesWhatItMade(t *testing.T) {
	h := gitlabChildHarness(t)
	if err := h.run(t, issueCreateRegistration(), "create", "-s", "a step", "--parent", "#42", "--yes"); err != nil {
		t.Fatalf("%v\n%s%s", err, h.stdout, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "created acme/widgets#57\n") {
		t.Errorf("closing lines:\n%s", h.stdout)
	}
	if countAsked(h, "/api/graphql") != 2 {
		t.Errorf("asked %v, want the resolve and the one mutation", h.asked)
	}
	for _, a := range h.asked {
		if strings.HasSuffix(a, "/issues") {
			t.Errorf("a child was also sent to REST's %s", a)
		}
	}
}
