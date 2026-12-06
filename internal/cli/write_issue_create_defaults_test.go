package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/create"
)

func TestTheIssueDefaultsNameTheTypesAndTheRequiredFields(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryAndTeam)
	d := h.env.issueCreateDefaults(context.Background(), "")
	if d.Project != "PROJ" || !d.HasTypes || d.Type != "Task" {
		t.Fatalf("defaults = %+v", d)
	}
	if len(d.Types) != 2 || !d.Types[1].Subtask {
		t.Fatalf("types = %+v", d.Types)
	}
	if len(d.Required) != 1 || d.Required[0].ID != "customfield_10200" || d.Required[0].Name != "Team" {
		t.Fatalf("required = %+v; summary has its own line and must not be listed", d.Required)
	}
	onlyReads(t, h)
}

// The template has no Reporter line, so a screen requiring one must list it:
// hiding it would leave a refusal nothing in the template explained.
func TestARequiredReporterIsListedBecauseTheTemplateHasNoLineForIt(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, `{"values":[
  {"fieldId":"summary","name":"Summary","required":true,"schema":{"type":"string"},"operations":["set"]},
  {"fieldId":"reporter","name":"Reporter","required":true,"schema":{"type":"user"},"operations":["set"]}]}`)
	d := h.env.issueCreateDefaults(context.Background(), "")
	if len(d.Required) != 1 || d.Required[0].ID != "reporter" || d.Required[0].Name != "Reporter" {
		t.Fatalf("required = %+v; a required reporter must be listed", d.Required)
	}
}

func TestTheDefaultTypeIsTheFirstNonSubTaskWhenThereIsNoTask(t *testing.T) {
	h := newCreateScreenHarness(t,
		`{"values":[{"id":"9","name":"Sub-task","subtask":true},{"id":"7","name":"Bug","subtask":false}]}`, summaryOnly)
	if d := h.env.issueCreateDefaults(context.Background(), ""); d.Type != "Bug" {
		t.Fatalf("type = %q", d.Type)
	}
}

func TestModelDefaultsOfferNoTypes(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, func(string) string { return `{}` })
	d := h.env.issueCreateDefaults(context.Background(), "")
	if d.HasTypes || len(d.Types) != 0 || d.Project != "acme/widgets" {
		t.Fatalf("defaults = %+v", d)
	}
}

func TestTheTUIIssueWriterCreatesAndReturnsTheKey(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	w, buf, err := h.env.newTUIIssueWriter(false)
	if err != nil {
		t.Fatal(err)
	}
	key, err := w.Create(context.Background(), p)
	if err != nil || key != "PROJ-100" {
		t.Fatalf("key = %q, err = %v", key, err)
	}
	if !strings.Contains(buf.String(), "sent") {
		t.Fatalf("the gate did not report the send:\n%s", buf)
	}
}

func TestTheTUIIssueWriterPreviewsWithoutSending(t *testing.T) {
	h := newCreateScreenHarness(t, twoTypes, summaryOnly)
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Type: "Task", Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	w, buf, err := h.env.newTUIIssueWriter(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Create(context.Background(), p); err != nil {
		t.Fatalf("the preview was refused by the funnel: %v", err)
	}
	if !strings.Contains(buf.String(), "[dry-run] POST ") || !strings.Contains(buf.String(), "nothing was sent") {
		t.Fatalf("buf:\n%s", buf)
	}
	for _, r := range h.requests {
		if r.Method == "POST" {
			t.Fatal("the preview sent the create")
		}
	}
}

func TestTheTUIIssueWriterReturnsNoKeyWhenTheReplyNamesNone(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, func(string) string { return `{"title":"x"}` })
	p, err := h.env.planIssueCreate(context.Background(), create.IssueRequest{Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := h.env.newTUIIssueWriter(false)
	if err != nil {
		t.Fatal(err)
	}
	if key, err := w.Create(context.Background(), p); err != nil || key != "" {
		t.Fatalf("key = %q, err = %v; a reply with no number must not become %q", key, err, "acme/widgets#")
	}
}
