package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

const twoTypes = `{"values":[{"id":"10001","name":"Task","subtask":false},{"id":"10002","name":"Sub-task","subtask":true}]}`

const summaryOnly = `{"values":[{"fieldId":"summary","name":"Summary","required":true,"schema":{"type":"string"},"operations":["set"]}]}`

const summaryAndTeam = `{"values":[
  {"fieldId":"summary","name":"Summary","required":true,"schema":{"type":"string"},"operations":["set"]},
  {"fieldId":"customfield_10200","name":"Team","required":true,"schema":{"type":"string"},"operations":["set"]}]}`

// newCreateScreenHarness is a Jira whose create screen is the given JSON: the
// project's issue types, and every type's fields. newIssueWriteHarness's
// screen is fixed at one Bug with a summary, which can test neither a
// sub-task nor a missing required field.
func newCreateScreenHarness(t *testing.T, types, fields string) *issueWriteHarness {
	t.Helper()
	return newCreateScreenHarnessOn(t, types, fields, "", "PROJ", nil)
}

// newCreateScreenHarnessOn is newCreateScreenHarness held to a contract ("" is
// the unpinned default, Data Center) and answering GET /rest/api/2/issue/<KEY>
// from issues, keyed by KEY -- the parent read #265 makes before it confirms.
// project is the configured default; "" configures none.
func newCreateScreenHarnessOn(t *testing.T, types, fields, contract, project string, issues map[string]string) *issueWriteHarness {
	t.Helper()
	h := &issueWriteHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.requests = append(h.requests, recordedRequest{r.Method, r.URL.Path, r.URL.Query(), body})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/createmeta/") && strings.Contains(r.URL.Path, "/issuetypes/"):
			_, _ = w.Write([]byte(fields))
		case strings.Contains(r.URL.Path, "/createmeta/"):
			_, _ = w.Write([]byte(types))
		case strings.HasSuffix(r.URL.Path, "/field"):
			_, _ = w.Write([]byte(`[]`))
		case r.Method == "GET" && issues[strings.TrimPrefix(r.URL.Path, "/rest/api/2/issue/")] != "":
			_, _ = w.Write([]byte(issues[strings.TrimPrefix(r.URL.Path, "/rest/api/2/issue/")]))
		case r.Method == "POST":
			_, _ = w.Write([]byte(`{"id":"90001","key":"PROJ-100"}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"jira": {"project": "`+project+`"},
	  "targets": [{"name": "jira", "host": "`+host+`", "credentialKey": "svc", "kind": "jira"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	t.Setenv("ANTLER_STATE", t.TempDir())
	// A warm field cache on the machine would answer for the server.
	t.Setenv("ANTLER_CACHE", t.TempDir())
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := cfg.Resolution.Source(config.RoleIssues); ok {
		s.Host, s.CredentialKey, s.Kind, s.Contract = host, "svc", "jira", contract
		cfg.Resolution.Roles[config.RoleIssues] = s
	}
	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

func onlyReads(t *testing.T, h *issueWriteHarness) {
	t.Helper()
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Fatalf("planning sent a %s %s; it must only read", r.Method, r.Path)
		}
	}
	if h.stdout.Len() != 0 || h.stderr.Len() != 0 {
		t.Fatalf("planning printed:\n%q\n%q", h.stdout, h.stderr)
	}
}

func TestTheIssuePlanIsWhatIssueCreateWouldSend(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{
		Type: "task", Summary: "It broke", Labels: "a, b", RelatedTo: []string{" PROJ-1 "}, LinkType: "Relates",
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Intent.Project != "PROJ" || p.Intent.Type != "Task" || p.Intent.Summary != "It broke" {
		t.Fatalf("intent = %+v", p.Intent)
	}
	if strings.Join(p.Intent.Labels, "|") != "a|b" || len(p.Intent.Links) != 1 || p.Intent.Links[0].Key != "PROJ-1" {
		t.Fatalf("labels/links = %v / %+v", p.Intent.Labels, p.Intent.Links)
	}
	for _, want := range []string{"CREATE a Task in Jira project PROJ (the configured default; --project to change it)?", "summary: It broke", "relates: PROJ-1"} {
		if !strings.Contains(p.Summary, want) {
			t.Fatalf("summary lacks %q:\n%s", want, p.Summary)
		}
	}
	onlyReads(t, h)
}

func TestTheIssuePlanRefusesAMissingRequiredFieldWithoutPrinting(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryAndTeam)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x"})
	var missing *missingFieldsError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want the missing-fields refusal", err)
	}
	for _, want := range []string{"customfield_10200", "Team", "nothing was changed."} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err lacks %q:\n%v", want, err)
		}
	}
	onlyReads(t, h)
}

// The block the CLI has always printed, printed by the CLI and not by the
// planner: the TUI must be able to plan without writing on its alt screen.
func TestTheCLIStillPrintsTheMissingFieldsBlock(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryAndTeam)
	err := h.run(t, issueCreateRegistration(), "--type", "Task", "--summary", "x")
	if err == nil || err.Error() != "nothing was changed." {
		t.Fatalf("err = %v", err)
	}
	// Exact, because the block is the CLI's own output and must stay
	// byte-identical across the planner split: a reworded line fails here.
	want := "\ncannot create PROJ/Task - required field(s) missing:\n\n" +
		"  customfield_10200        Team\n" +
		"\n  supply each with:  --field customfield_10200=<value>\n"
	if out := h.stdout.String(); out != want {
		t.Fatalf("stdout:\n%q\nwant:\n%q", out, want)
	}
	for _, r := range h.requests {
		if r.Method == "POST" {
			t.Fatal("a create missing a required field was sent")
		}
	}
}

func TestTheIssuePlanRefusesASubTaskWithoutAParent(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Sub-task", Summary: "x"})
	if err == nil || !strings.Contains(err.Error(), "is a sub-task type and needs --parent") {
		t.Fatalf("err = %v", err)
	}
}

func TestTheIssuePlanRefusesAParentOnANonSubTask(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x", Parent: "PROJ-1"})
	if err == nil || !strings.Contains(err.Error(), "--parent only applies to sub-task types") || !strings.Contains(err.Error(), "Sub-task") {
		t.Fatalf("err = %v", err)
	}
}

func TestTheModelIssuePlanRefusesFieldsAndNamesItsRepository(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, func(string) string { return `{}` })
	ctx := context.Background()
	if _, err := h.env.planIssueCreate(ctx, create.IssueRequest{Summary: "x", Fields: []string{"a=b"}}); err == nil ||
		!strings.Contains(err.Error(), "no custom fields") {
		t.Fatalf("fields: err = %v", err)
	}
	p, err := h.env.planIssueCreate(ctx, create.IssueRequest{Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Intent.Project != "acme/widgets" || !strings.Contains(p.Summary, "CREATE an issue in acme/widgets?") {
		t.Fatalf("plan = %+v", p)
	}
}

// #271: a sub-task goes where its parent is. The configured default is PROJ,
// so a create that reached for it would file OTHER-7's sub-task in the wrong
// project, where the whole team sees it and nobody without admin can delete it.
func TestASubTaskIsPlannedInItsParentsProject(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Sub-task", Summary: "x", Parent: "OTHER-7"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Intent.Project != "OTHER" {
		t.Fatalf("project = %q, want OTHER", p.Intent.Project)
	}
	if b, _ := json.Marshal(p.Intent.Fields); !strings.Contains(string(b), `"project":{"key":"OTHER"}`) {
		t.Fatalf("payload = %s, want project OTHER", b)
	}
	if !strings.Contains(p.Summary, "in Jira project OTHER (from --parent OTHER-7)?") {
		t.Fatalf("summary does not say where the project came from:\n%s", p.Summary)
	}
	for _, r := range h.requests {
		if strings.Contains(r.Path, "/createmeta/PROJ") {
			t.Fatalf("asked the default project's create screen: %s", r.Path)
		}
	}
	onlyReads(t, h)
}

func TestAParentInAnotherProjectThanTheOneNamedIsRefused(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Sub-task", Summary: "x", Parent: "OTHER-7", Project: "PROJ"})
	if err == nil || !strings.Contains(err.Error(), "OTHER-7") || !strings.Contains(err.Error(), "--project PROJ") {
		t.Fatalf("err = %v, want a refusal naming both", err)
	}
	// Only reads: whether the type is a sub-task -- the one kind this rule
	// binds -- is the create screen's answer, so the refusal follows it.
	onlyReads(t, h)
}

func TestAParentInTheProjectNamedIsPlannedThere(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Sub-task", Summary: "x", Parent: "other-7", Project: "OTHER"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Intent.Project != "OTHER" || !strings.Contains(p.Summary, "in Jira project OTHER?") {
		t.Fatalf("project = %q, summary:\n%s", p.Intent.Project, p.Summary)
	}
}

// The default is the guess, so the prompt says it is one: an agent passing
// --yes does not read the prompt, but the person reviewing its transcript does.
func TestACreateOnTheConfiguredDefaultSaysSo(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Summary, "in Jira project PROJ (the configured default; --project to change it)?") {
		t.Fatalf("summary:\n%s", p.Summary)
	}
}

// A tracker that declares FeatureSubIssues takes --parent, and the prompt
// names the parent -- the person is confirming WHERE the issue will hang, not
// only what it says. GitLab declares nothing yet and reaches its own route
// (TestAGitLabParentIsResolvedBeforeTheConfirmation).
func TestTheModelIssuePlanCarriesAParentWhereTheTrackerNestsIssues(t *testing.T) {
	h := newListHarness(t, "github", []string{"acme/widgets"}, func(string) string { return `{}` })
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Summary: "x", Parent: "#50"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Intent.Parent != "#50" {
		t.Errorf("intent parent = %q", p.Intent.Parent)
	}
	if !strings.Contains(p.Summary, "parent: #50") {
		t.Errorf("summary does not name the parent:\n%s", p.Summary)
	}
	if len(h.asked) != 0 {
		t.Errorf("planning asked the server %v; the parent is read by the create, after confirmation", h.asked)
	}
}

// #214: the create screen lists `parent`, so --field parent=KEY is the
// spelling it invites; it is --parent, and decides the project as --parent does.
func TestAFieldNamedParentIsTheParent(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Sub-task", Summary: "x", Fields: []string{"parent=OTHER-7"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Intent.Parent != "OTHER-7" || p.Intent.Project != "OTHER" {
		t.Fatalf("parent %q project %q", p.Intent.Parent, p.Intent.Project)
	}
	_, err = h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Sub-task", Summary: "x",
		Parent: "OTHER-7", Fields: []string{"Parent=OTHER-8"}})
	if err == nil || !strings.Contains(err.Error(), "name different parents") {
		t.Fatalf("err = %v", err)
	}
}

// ---------- --parent on Jira: Cloud's parent, Data Center's Epic Link ----------

const epicAndTask = `{"values":[{"id":"10000","name":"Epic","subtask":false},` +
	`{"id":"10001","name":"Task","subtask":false},{"id":"10002","name":"Sub-task","subtask":true}]}`

// A Data Center Task's create screen: Epic Link under an id no other test
// uses, so a hardcoded id cannot pass by coincidence.
const summaryAndEpicLink = `{"values":[
  {"fieldId":"summary","name":"Summary","required":true,"schema":{"type":"string"},"operations":["set"]},
  {"fieldId":"customfield_14321","name":"Epic Link","required":false,
   "schema":{"type":"any","custom":"com.pyxis.greenhopper.jira:gh-epic-link","customId":14321},"operations":["set"]}]}`

var parentIssues = map[string]string{
	"PROJ-5":  `{"key":"PROJ-5","fields":{"issuetype":{"id":"10000","name":"Epic","subtask":false}}}`,
	"PROJ-6":  `{"key":"PROJ-6","fields":{"issuetype":{"id":"10001","name":"Task","subtask":false}}}`,
	"OTHER-5": `{"key":"OTHER-5","fields":{"issuetype":{"id":"10000","name":"Epic","subtask":false}}}`,
}

// #265: on Data Center a Task hangs off an epic through Epic Link, resolved by
// NAME on this type's create screen, and the parent's type is read to know it
// is an epic -- before the confirmation, and as a read. `parent` itself is a
// sub-task's field there and must not be sent.
func TestADataCenterTaskUnderAnEpicIsPlannedThroughEpicLink(t *testing.T) {
	h := newCreateScreenHarnessOn(t, epicAndTask, summaryAndEpicLink, "", "PROJ", parentIssues)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x", Parent: "PROJ-5"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p.Intent.Fields)
	if !strings.Contains(string(b), `"customfield_14321":"PROJ-5"`) {
		t.Errorf("payload = %s, want Epic Link (customfield_14321) = PROJ-5", b)
	}
	if strings.Contains(string(b), `"parent"`) {
		t.Errorf("payload = %s; Data Center's parent is a sub-task's field", b)
	}
	if !strings.Contains(p.Summary, "Epic Link: PROJ-5 (customfield_14321)") {
		t.Errorf("the confirmation does not say how the issue hangs off the epic:\n%s", p.Summary)
	}
	read := false
	for _, r := range h.requests {
		if r.Path == "/rest/api/2/issue/PROJ-5" && r.Query.Get("fields") == "issuetype" {
			read = true
		}
	}
	if !read {
		t.Errorf("the parent's type was not read: %+v", h.requests)
	}
	onlyReads(t, h)
}

// Where neither route applies -- a Data Center parent that is no epic, under
// a type that is no sub-task -- the refusal is the sentence it has always been.
func TestADataCenterParentThatIsNoEpicIsRefusedAsBefore(t *testing.T) {
	h := newCreateScreenHarnessOn(t, epicAndTask, summaryAndEpicLink, "", "PROJ", parentIssues)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x", Parent: "PROJ-6"})
	want := "--parent only applies to sub-task types; 'Task' is not one.\n  Sub-task types here: Sub-task"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %q", err, want)
	}
	onlyReads(t, h)
}

// An epic parent on a screen with no Epic Link field is refused by name, not
// sent as `parent` for the server to refuse after the person confirmed.
func TestAnEpicParentOnAScreenWithoutEpicLinkIsRefusedByName(t *testing.T) {
	h := newCreateScreenHarnessOn(t, epicAndTask, summaryOnly, "", "PROJ", parentIssues)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x", Parent: "PROJ-5"})
	if err == nil || !strings.Contains(err.Error(), "PROJ-5 is an Epic") || !strings.Contains(err.Error(), "'Epic Link' is not available") {
		t.Fatalf("err = %v", err)
	}
	onlyReads(t, h)
}

// Two spellings of the epic would have the later --field overwrite --parent
// in silence; they are refused, as two spellings of the parent are (#214).
func TestAnEpicNamedByBothParentAndFieldIsRefused(t *testing.T) {
	h := newCreateScreenHarnessOn(t, epicAndTask, summaryAndEpicLink, "", "PROJ", parentIssues)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x", Parent: "PROJ-5",
		Fields: []string{"epic link=PROJ-9"}})
	if err == nil || !strings.Contains(err.Error(), "both set the epic") {
		t.Fatalf("err = %v", err)
	}
}

// #264: Cloud retired Epic Link; `parent` is its one hierarchy field, on every
// type, so a Task takes it as a sub-task does and nothing is read to decide.
// The deployment is the contract's: the harness host is 127.0.0.1, which no
// host rule would read as Cloud.
func TestACloudTaskTakesParentDirectly(t *testing.T) {
	h := newCreateScreenHarnessOn(t, epicAndTask, summaryAndEpicLink, "jira-cloud", "PROJ", parentIssues)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x", Parent: "PROJ-5"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p.Intent.Fields)
	if !strings.Contains(string(b), `"parent":{"key":"PROJ-5"}`) || strings.Contains(string(b), "customfield_14321") {
		t.Errorf("payload = %s, want parent PROJ-5 and no Epic Link", b)
	}
	if !strings.Contains(p.Summary, "parent: PROJ-5") {
		t.Errorf("summary does not name the parent:\n%s", p.Summary)
	}
	for _, r := range h.requests {
		if strings.HasPrefix(r.Path, "/rest/api/2/issue/PROJ-") {
			t.Errorf("Cloud read the parent (%s); its parent field takes any type", r.Path)
		}
	}
	onlyReads(t, h)
}

// The whole command, --dry-run: one create, and the body is the Epic Link one.
func TestIssueCreateDryRunUnderADataCenterEpicIsOneRequest(t *testing.T) {
	h := newCreateScreenHarnessOn(t, epicAndTask, summaryAndEpicLink, "", "PROJ", parentIssues)
	if err := h.run(t, issueCreateRegistration(), "--type", "Task", "--summary", "x", "--parent", "PROJ-5", "--dry-run"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Fatalf("a dry run sent %s %s", r.Method, r.Path)
		}
	}
	out := h.stdout.String() + h.stderr.String()
	if n := strings.Count(out, "[dry-run] POST "); n != 1 {
		t.Errorf("%d dry-run requests printed, want the one create:\n%s", n, out)
	}
	want := `{"fields": {"project": {"key": "PROJ"}, "issuetype": {"id": "10001"}, "summary": "x", "customfield_14321": "PROJ-5"}}`
	if !strings.Contains(out, "[dry-run] POST ") || !strings.Contains(out, want) {
		t.Errorf("dry run lacks the create body\n  want %s\n%s", want, out)
	}
}

// The #271 rule is a sub-task's: an epic gathers issues from other projects,
// so a Story or Task under one stays where --project or the configured default
// puts it, on both deployments, and --parent only picks the field.
func TestAnIssueUnderAnEpicInAnotherProjectStaysInItsOwnProject(t *testing.T) {
	for _, contract := range []string{"", "jira-cloud"} {
		t.Run("contract="+contract, func(t *testing.T) {
			for _, named := range []string{"PROJ", ""} {
				h := newCreateScreenHarnessOn(t, epicAndTask, summaryAndEpicLink, contract, "PROJ", parentIssues)
				p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x",
					Parent: "OTHER-5", Project: named})
				if err != nil {
					t.Fatalf("--project %q: %v", named, err)
				}
				b, _ := json.Marshal(p.Intent.Fields)
				if p.Intent.Project != "PROJ" || !strings.Contains(string(b), `"project":{"key":"PROJ"}`) {
					t.Errorf("--project %q: project %q, payload %s; want PROJ", named, p.Intent.Project, b)
				}
				if strings.Contains(p.Summary, "from --parent") {
					t.Errorf("--project %q: the summary credits the parent with the project:\n%s", named, p.Summary)
				}
				if named == "" && !strings.Contains(p.Summary, "(the configured default; --project to change it)") {
					t.Errorf("the default is a guess and the summary does not say so:\n%s", p.Summary)
				}
				onlyReads(t, h)
			}
		})
	}
}

// With no --project and no configured default, a Task under an epic is refused
// as any create naming no project is, rather than borrowing the epic's.
func TestAnIssueUnderAnEpicWithNoProjectIsRefusedForTheProject(t *testing.T) {
	h := newCreateScreenHarnessOn(t, epicAndTask, summaryAndEpicLink, "", "", parentIssues)
	_, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x", Parent: "OTHER-5"})
	if want := noProjectErr("creating an issue"); err == nil || err.Error() != want.Error() {
		t.Fatalf("err = %v, want %v", err, want)
	}
	onlyReads(t, h)
}
