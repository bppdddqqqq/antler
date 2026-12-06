package gitlabv4

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

func TestIssueNormalisesWhatTheModelCarries(t *testing.T) {
	a, asked := body(t, []string{oneProject}, oneIssue)
	iss, err := a.Issue(context.Background(), "acme/widgets#42", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The whole namespace goes in as ONE escaped segment; a "/" left raw
	// would address a project called "acme" and a path called "widgets".
	if want := "/api/v4/projects/acme%2Fwidgets/issues/42"; (*asked)[0] != want {
		t.Errorf("asked %q, want %q", (*asked)[0], want)
	}
	if iss.Key != "acme/widgets#42" {
		t.Errorf("key is %q, want the server's own references.full", iss.Key)
	}
	if iss.Status != "opened" || iss.StatusCategory != "new" {
		t.Errorf("status %q/%q, want opened/new", iss.Status, iss.StatusCategory)
	}
	if iss.Assignee == nil || iss.Assignee.ID != "a.assignee" {
		t.Errorf("assignee is %+v, want the first of assignees", iss.Assignee)
	}
	if iss.Reporter == nil || iss.Reporter.ID != "r.reporter" {
		t.Errorf("reporter is %+v, want the author", iss.Reporter)
	}
	if got := strings.Join(iss.FixVersions, ","); got != "2026.10" {
		t.Errorf("fixVersions is %q, want the milestone title", got)
	}
	// NOT the upvotes, deliberately. The fixture carries `"upvotes": 2`, and
	// this asserts they do not reach VoteCount: an upvote is one named award
	// emoji and a vote is a workflow signal Jira alone has, so presenting the
	// first as the second would make "votes=2" mean something the server
	// never said. See tracker.IssueVoter.
	if iss.VoteCount != 0 {
		t.Errorf("voteCount is %d; a thumbs-up is a reaction, not a vote", iss.VoteCount)
	}
	if iss.Type != "issue" || strings.Join(iss.Labels, ",") != "bug,grid" {
		t.Errorf("type %q labels %v", iss.Type, iss.Labels)
	}
}

// The description is Markdown, and reading it as Jira wiki markup is
// destructive rather than merely unhelpful. This is the assertion that says
// which parser the adapter chose: "## Steps" must become a heading, and
// "!not-an-image!" must survive as itself.
func TestTheDescriptionIsReadAsMarkdownNotWikiMarkup(t *testing.T) {
	a, _ := body(t, []string{oneProject}, oneIssue)
	iss, err := a.Issue(context.Background(), "acme/widgets#42", nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := iss.Description.Rows
	if len(rows) == 0 || rows[0].Text != "Steps" || rows[0].Style != "heading" {
		t.Fatalf("first row is %+v, want the Markdown heading", rows)
	}
	if !strings.Contains(iss.Description.Text(), "!not-an-image!") {
		t.Errorf("description is %q, want the exclamation marks left alone", iss.Description.Text())
	}
}

// Spec D1. A bare number is the common case and must work; with more than one
// project configured it must be refused BY NAME, because guessing which
// project a number belongs to is how somebody comments on the wrong issue.
func TestABareNumberResolvesAgainstOneProjectAndIsRefusedAgainstTwo(t *testing.T) {
	for _, typed := range []string{"42", "#42"} {
		a, asked := body(t, []string{deepProject}, oneIssue)
		if _, err := a.Issue(context.Background(), typed, nil); err != nil {
			t.Fatalf("Issue(%q): %v", typed, err)
		}
		if want := "/api/v4/projects/acme%2Fgroup%2Fsub%2Fwidgets/issues/42"; (*asked)[0] != want {
			t.Errorf("Issue(%q) asked %q, want %q", typed, (*asked)[0], want)
		}
	}

	a, asked := body(t, []string{oneProject, otherProject}, oneIssue)
	_, err := a.Issue(context.Background(), "42", nil)
	if err == nil {
		t.Fatal("two configured projects and a bare number: want a refusal, got an issue")
	}
	if len(*asked) != 0 {
		t.Errorf("the refusal made %d request(s); it must refuse before asking", len(*asked))
	}
	for _, want := range []string{"ambiguous", oneProject + "#42", otherProject + "#42"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %q", err, want)
		}
	}
}

// A path may hold any number of slashes, which is why the whole namespace is
// one escaped segment and not a three-way split.
func TestADeepNamespaceAddressesOneProject(t *testing.T) {
	a, asked := body(t, nil, oneIssue)
	if _, err := a.Issue(context.Background(), deepProject+"#7", nil); err != nil {
		t.Fatal(err)
	}
	if want := "/api/v4/projects/acme%2Fgroup%2Fsub%2Fwidgets/issues/7"; (*asked)[0] != want {
		t.Errorf("asked %q, want %q", (*asked)[0], want)
	}
}

// Spec D8: the refusal a user meets first. A 403 on a feature endpoint says
// the two things it can be and does not guess between them.
func TestADisabledFeatureIsANamedRefusalRatherThanABare403(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"403 Forbidden"}`))
	})
	_, err := a.Issue(context.Background(), "acme/widgets#42", nil)
	if err == nil {
		t.Fatal("want a refusal")
	}
	for _, want := range []string{"issues", oneProject, "disabled", "credential"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not mention %q", err, want)
		}
	}
}

// A 404 is NOT the feature refusal: an issue that does not exist and a
// project with issues switched off send a reader to different places, and
// translating both into one sentence is the defect D8 exists to prevent.
func TestANotFoundIsNotTheDisabledFeatureRefusal(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"404 Not found"}`))
	})
	_, err := a.Issue(context.Background(), "acme/widgets#42", nil)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "disabled") {
		t.Errorf("a 404 rendered as the disabled-feature refusal: %v", err)
	}
}

// Spec D2, stated as the absences they are. A capability declared here that
// the adapter cannot honour is a refusal discovered as a 400 instead.
func TestCapabilitiesDeclareTwoFeaturesAndTwoAbsences(t *testing.T) {
	a, _ := body(t, nil, `{}`)
	c := a.Capabilities()
	if !c.Can(tracker.FeatureAssigneeByLogin) {
		t.Error("GitLab takes assignee_username directly, so the login feature must be declared")
	}
	if !c.Speaks(tracker.LanguageGLQL) || c.Speaks(tracker.LanguageJQL) {
		t.Errorf("GitLab's query language is GLQL, and only GLQL; declared %+v", c)
	}
	for _, f := range []string{tracker.FeatureIssueLinks, tracker.FeatureSprint} {
		if c.Can(f) {
			t.Errorf("%q is declared, and GitLab has no such thing", f)
		}
	}
}

// Attachments is refused rather than answered empty: "this issue has none" is
// a different claim from "this tracker has no such concept", and it is the
// first one a person acts on.
func TestAttachmentsIsRefusedByNameRatherThanAnsweredEmpty(t *testing.T) {
	a, asked := body(t, []string{oneProject}, `[]`)
	atts, err := a.Attachments(context.Background(), "acme/widgets#42")
	if err == nil {
		t.Fatalf("want a refusal, got %d attachment(s)", len(atts))
	}
	if len(*asked) != 0 {
		t.Errorf("the refusal made %d request(s)", len(*asked))
	}
}
