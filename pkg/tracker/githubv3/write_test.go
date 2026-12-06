package githubv3

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// recorder records what a write asked for. The assertion is on the REQUEST:
// --dry-run grades the body a command built, which is not the same thing as
// the method and path it was sent to.
type recorder struct {
	calls []call
	reply string
	// dryRun answers every request as --dry-run does: printed, not sent.
	dryRun bool
	// failAt fails the Nth request (1-based) with failErr; 0 fails none.
	failAt  int
	failErr error
}

type call struct {
	Method string
	Path   string
	Body   map[string]any
}

func (r *recorder) Send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	c := call{Method: method, Path: path}
	if body != nil {
		raw, _ := json.Marshal(body)
		_ = json.Unmarshal(raw, &c.Body)
	}
	r.calls = append(r.calls, c)
	if r.failAt == len(r.calls) {
		return nil, false, r.failErr
	}
	if r.dryRun {
		return nil, false, nil
	}
	reply := r.reply
	if reply == "" {
		reply = `{"number":7}`
	}
	return []byte(reply), true, nil
}

func writer(t *testing.T, repos ...string) (*Adapter, *recorder) {
	t.Helper()
	r := &recorder{}
	if len(repos) == 0 {
		repos = []string{"o/r"}
	}
	return NewWriter(nil, "gh", repos, r), r
}

// Clearing an assignee sends an empty list, not an omitted field: GitHub's
// `assignees` REPLACES the list, so an omission leaves it alone and would
// report success for a clear that did not happen.
func TestClearingAnAssigneeSendsAnEmptyList(t *testing.T) {
	a, r := writer(t)
	if _, err := a.Assign(context.Background(), "o/r#7", nil); err != nil {
		t.Fatal(err)
	}
	got, ok := r.calls[0].Body["assignees"].([]any)
	if !ok {
		t.Fatalf("assignees = %v, want an empty array", r.calls[0].Body["assignees"])
	}
	if len(got) != 0 {
		t.Errorf("assignees = %v, want empty", got)
	}
	if r.calls[0].Path != "/repos/o/r/issues/7" {
		t.Errorf("path = %s", r.calls[0].Path)
	}
}

// GitHub has no workflow: an issue is open or closed. Anything else is refused
// BEFORE a request, or it reaches the server and comes back as a 422 about a
// field the user never typed.
func TestATransitionThatIsNotOpenOrClosedIsRefused(t *testing.T) {
	a, r := writer(t)
	_, err := a.Transition(context.Background(), "o/r#7", tracker.TransitionIntent{To: "In Review"})
	if err == nil {
		t.Fatal("an invented state must be refused")
	}
	if !strings.Contains(err.Error(), "close") {
		t.Errorf("refusal %q should name what IS available", err)
	}
	if len(r.calls) != 0 {
		t.Error("a refused transition must send nothing")
	}
	// The two that exist do work.
	for _, to := range []string{"closed", "open"} {
		a2, r2 := writer(t)
		if _, err := a2.Transition(context.Background(), "o/r#7", tracker.TransitionIntent{To: to}); err != nil {
			t.Fatalf("%s: %v", to, err)
		}
		if r2.calls[0].Body["state"] != to {
			t.Errorf("%s: state = %v", to, r2.calls[0].Body["state"])
		}
	}
}

// Adding one label must not drop the others. GitHub REPLACES the list, so a
// delta has to be resolved against what is there -- and resolving it needs a
// read first, which is the only honest way.
func TestAddingALabelKeepsTheOnesAlreadyThere(t *testing.T) {
	if got := mergeLabels([]string{"bug", "urgent"}, []string{"triaged"}, nil); strings.Join(got, ",") != "bug,urgent,triaged" {
		t.Errorf("merge gave %v", got)
	}
	if got := mergeLabels([]string{"bug", "urgent"}, nil, []string{"urgent"}); strings.Join(got, ",") != "bug" {
		t.Errorf("remove gave %v", got)
	}
	// A label added and removed in one call is removed: the explicit removal
	// is the later intent and silently keeping it would be surprising.
	if got := mergeLabels([]string{"bug"}, []string{"x"}, []string{"x"}); strings.Join(got, ",") != "bug" {
		t.Errorf("add+remove gave %v", got)
	}
}

// What GitHub has not got is refused rather than dropped. A create that
// silently ignored an issue type would file something missing what the caller
// asked for, which is worse than not filing it -- it looks like it worked.
func TestCreateRefusesWhatGitHubHasNotGot(t *testing.T) {
	for _, c := range []struct {
		name string
		in   tracker.CreateIntent
		want string
	}{
		{"an issue type", tracker.CreateIntent{Summary: "s", Type: "Bug"}, "issue types"},
		{"typed links", tracker.CreateIntent{Summary: "s", Links: []tracker.LinkAdd{{}}}, "links"},
	} {
		a, r := writer(t)
		_, err := a.Create(context.Background(), c.in)
		if err == nil {
			t.Errorf("%s: must be refused", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: refusal %q does not name it", c.name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: a refused create must send nothing", c.name)
		}
	}
}

// A plain create works and goes to the right place.
func TestCreateFilesTheIssue(t *testing.T) {
	a, r := writer(t)
	if _, err := a.Create(context.Background(), tracker.CreateIntent{
		Summary: "a title", Description: "a body", Labels: []string{"bug"},
	}); err != nil {
		t.Fatal(err)
	}
	if r.calls[0].Method != "POST" || r.calls[0].Path != "/repos/o/r/issues" {
		t.Errorf("%s %s", r.calls[0].Method, r.calls[0].Path)
	}
	if r.calls[0].Body["title"] != "a title" {
		t.Errorf("title = %v", r.calls[0].Body["title"])
	}
}

// Custom fields do not exist on GitHub, so --field is refused rather than
// silently dropped.
func TestEditRefusesCustomFields(t *testing.T) {
	a, r := writer(t)
	f := jsonorder.New().Set("customfield_10007", "x")
	if _, err := a.Edit(context.Background(), "o/r#7", tracker.EditIntent{Fields: f}); err == nil {
		t.Fatal("custom fields must be refused")
	}
	if len(r.calls) != 0 {
		t.Error("a refused edit must send nothing")
	}
}
