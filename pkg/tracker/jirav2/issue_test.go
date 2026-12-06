package jirav2

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

const oneIssue = `{
  "key": "ABC-1",
  "fields": {
    "summary": "It broke",
    "issuetype": {"name": "Bug"},
    "status": {"name": "In Progress"},
    "priority": {"name": "High"},
    "assignee": {"name": "a.person", "displayName": "A Person"},
    "reporter": {"name": "b.person", "displayName": "B Person"},
    "labels": ["regression"],
    "components": [{"name": "console"}],
    "fixVersions": [{"name": "6.0.0"}],
    "versions": [{"name": "4.4.0"}, {"name": "4.4.1"}],
    "updated": "2026-09-19T10:00:00.000+0000",
    "created": "2026-09-01T09:00:00.000+0000",
    "description": "h1. Background\n\n* it broke\n",
    "attachment": [
      {"id": "9", "filename": "log.txt", "size": 1536, "mimeType": "text/plain",
       "created": "2026-09-02T09:00:00.000+0000",
       "author": {"name": "a.person", "displayName": "A Person"}}
    ]
  }
}`

func TestIssueMapsTheFieldsAntlerPrints(t *testing.T) {
	a, asked := harness(t, oneIssue)
	iss, err := a.Issue(context.Background(), "ABC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if iss.Key != "ABC-1" || iss.Summary != "It broke" || iss.Type != "Bug" ||
		iss.Status != "In Progress" || iss.Priority != "High" {
		t.Fatalf("issue = %+v", iss)
	}
	if iss.Assignee == nil || iss.Assignee.DisplayName != "A Person" {
		t.Fatalf("assignee = %+v", iss.Assignee)
	}
	if len(iss.Labels) != 1 || iss.Labels[0] != "regression" {
		t.Fatalf("labels = %v", iss.Labels)
	}
	if len(iss.Components) != 1 || iss.Components[0] != "console" {
		t.Fatalf("components = %v", iss.Components)
	}
	if want := "/rest/api/2/issue/ABC-1"; (*asked)[0] != want {
		t.Fatalf("asked %v, want %s", *asked, want)
	}
}

// Affects Version is Jira's `versions` field: asked for with the baseline and
// carried as affectsVersions, so a rule about which release a defect was found
// in can be checked from one read.
func TestIssueCarriesTheAffectedVersions(t *testing.T) {
	a, asked := requestHarness(t, oneIssue)
	iss, err := a.Issue(context.Background(), "ABC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(iss.AffectsVersions, []string{"4.4.0", "4.4.1"}) {
		t.Fatalf("affectsVersions = %v", iss.AffectsVersions)
	}
	if got := strings.Split((*asked)[0].Query().Get("fields"), ","); !contains(got, "versions") {
		t.Fatalf("fields = %v, want versions among them", got)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// The description arrives as wiki markup and must reach the model already
// converted: a renderer downstream must not learn which wire format it came
// from, which is the whole reason Doc carries rows.
func TestIssueConvertsTheDescriptionToRows(t *testing.T) {
	a, _ := harness(t, oneIssue)
	iss, err := a.Issue(context.Background(), "ABC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := iss.Description.Rows
	if len(rows) == 0 || rows[0].Text != "Background" || rows[0].Style != "heading" {
		t.Fatalf("first row = %+v, want the heading converted", rows)
	}
}

// The extra fields a caller asked for reach the query, because --field is
// what they came from and an adapter that dropped them would answer a
// different question silently.
func TestIssueAsksForTheExtraFields(t *testing.T) {
	a, asked := requestHarness(t, oneIssue)
	if _, err := a.Issue(context.Background(), "ABC-1", []string{"customfield_10007"}); err != nil {
		t.Fatal(err)
	}
	if got := (*asked)[0].Query().Get("fields"); !strings.Contains(got, "customfield_10007") {
		t.Fatalf("fields = %q, want it to carry customfield_10007", got)
	}
}

// IssueWithFields exists because Issue's own field list is additive-only --
// fields there only ever appends to issueFields, it cannot narrow it. This
// pins the point of the second entry point: it asks for exactly what it is
// given, not issueFields plus it. A caller that read three of Issue's
// eighteen fields through IssueWithFields and quietly got all eighteen back
// on the wire (issueFields leaking in some way) would still pass every
// assertion in TestIssueMapsTheFieldsAntlerPrints, which is why that test is
// not enough on its own.
func TestIssueWithFieldsAsksOnlyForWhatItIsGiven(t *testing.T) {
	a, asked := requestHarness(t, oneIssue)
	iss, err := a.IssueWithFields(context.Background(), "ABC-1", "summary,status,updated")
	if err != nil {
		t.Fatal(err)
	}
	if iss.Key != "ABC-1" || iss.Summary != "It broke" || iss.Status != "In Progress" {
		t.Fatalf("issue = %+v", iss)
	}
	if got := (*asked)[0].Query().Get("fields"); got != "summary,status,updated" {
		t.Fatalf("fields = %q, want exactly the narrow list, not issueFields", got)
	}
}

func TestAttachmentsComeFromTheIssueItself(t *testing.T) {
	a, asked := harness(t, oneIssue)
	as, err := a.Attachments(context.Background(), "ABC-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(as) != 1 || as[0].Filename != "log.txt" || as[0].Size == nil || *as[0].Size != 1536 {
		t.Fatalf("attachments = %+v", as)
	}
	// One request, not two: attachments are a field on the issue.
	if len(*asked) != 1 {
		t.Fatalf("made %d requests, want 1", len(*asked))
	}
}

// attachmentContentIssue is oneIssue with a server-supplied "content" URL on
// the one attachment -- everything else is the same fixture, so this only
// exercises ContentPath.
const attachmentContentIssue = `{
  "key": "ABC-1",
  "fields": {
    "summary": "It broke",
    "attachment": [
      {"id": "9", "filename": "log.txt", "size": 1536,
       "content": "http://REPLACED/rest/api/2/attachment/content/9"}
    ]
  }
}`

// A content URL on this Jira's own host is preferred over the Data Center
// fallback path: it already carries whatever route and escaping this
// instance uses, where the fallback is a guess. harness points the adapter's
// client at an httptest server, so "on this host" means that server's own
// host:port -- the fixture's literal REPLACED is swapped for it before the
// server hands the body back, the same way a real Jira's content URL would
// name its own host rather than a placeholder.
func TestAttachmentContentPathPrefersAServerSuppliedURLOnThisHost(t *testing.T) {
	var host string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(strings.ReplaceAll(attachmentContentIssue, "REPLACED", host)))
	}))
	defer srv.Close()
	host = strings.TrimPrefix(srv.URL, "http://")
	c, err := transport.New(config.Target{
		Name: "t", Kind: "jira", Host: host, CredentialKey: "k",
	}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	a := New(c, "")

	as, err := a.Attachments(context.Background(), "ABC-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(as) != 1 {
		t.Fatalf("attachments = %+v", as)
	}
	if want := "/rest/api/2/attachment/content/9"; as[0].ContentPath != want {
		t.Fatalf("ContentPath = %q, want %q", as[0].ContentPath, want)
	}
}

// TestAttachmentContentPathReturnsAnAlreadyEscapedPath pins the fix for the
// regression transport.Client.Do's escaping contract opened, moved here from
// internal/cli's own attachmentPath when that logic moved into the adapter
// (Task 6): attachmentContentPath must hand back a value Do can pass straight
// through, not the decoded u.Path url.Parse produces. A real filename that
// itself contains a percent-escape (Jira encodes it as e.g. a%252Fb.txt on
// the wire, for a file actually named "a%2Fb.txt") would otherwise have its
// embedded "%2F" read as a literal path separator by the server, turning one
// path segment into two.
func TestAttachmentContentPathReturnsAnAlreadyEscapedPath(t *testing.T) {
	const host = "jira.example.invalid"
	for _, tc := range []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "a filename containing its own percent-escape round-trips",
			content: "https://" + host + "/secure/attachment/12345/a%252Fb.txt",
			want:    "/secure/attachment/12345/a%252Fb.txt",
		},
		{
			name:    "a filename containing an escaped percent-sign round-trips",
			content: "https://" + host + "/secure/attachment/12345/100%2520pct.pdf",
			want:    "/secure/attachment/12345/100%2520pct.pdf",
		},
		{
			name:    "an ordinary filename with no escaping is unaffected",
			content: "https://" + host + "/secure/attachment/12345/plain.txt",
			want:    "/secure/attachment/12345/plain.txt",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := attachmentContentPath(tc.content, "12345", "unused", host)
			if got != tc.want {
				t.Fatalf("attachmentContentPath = %q, want %q", got, tc.want)
			}
		})
	}
}

// A content URL is not followed when it is absent, or when it names a
// different host: Data Center's own fallback path is what attachment-get
// used before this adapter existed, and it is still what a foreign or
// missing URL falls back to -- honouring someone else's netloc would turn a
// field in a JSON response into a fetch from wherever it pointed.
func TestAttachmentContentPathFallsBackWithoutOrAcrossAHost(t *testing.T) {
	for name, body := range map[string]string{
		"absent": oneIssue,
		"foreign host": `{"key":"ABC-1","fields":{"attachment":[
			{"id":"9","filename":"log.txt","size":1536,
			 "content":"http://attacker.example.invalid/steal/9"}
		]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := harness(t, body)
			as, err := a.Attachments(context.Background(), "ABC-1")
			if err != nil {
				t.Fatal(err)
			}
			if len(as) != 1 {
				t.Fatalf("attachments = %+v", as)
			}
			if want := "/secure/attachment/9/log.txt"; as[0].ContentPath != want {
				t.Fatalf("ContentPath = %q, want %q", as[0].ContentPath, want)
			}
		})
	}
}

// richIssue carries, at NON-ZERO values, everything the one committed replay
// fixture has only at zero or not at all: a link populated on its outward
// side and one on its inward side, two subtasks, a real status category, and
// watch and vote counts with both flags set.
//
// That gap is the reason this exists. dev/parity.py grades the printed text
// against the Python implementation, but tests/fixtures/replay/issue carries one link and it
// is inward-only, its "subtasks" is [], and its watchCount and votes are 0 --
// so toLinks' outward branch, the outward-before-inward ordering its own
// comment calls load-bearing, toSubtasks, and the watch/vote mapping were
// observed only where a bug yielding coincidental zeros would pass.
// StatusCategory is worse than untested there: render.Painter.Paint no-ops
// under !Pretty, so a wrong category is structurally invisible to parity
// (sabotaging it left 123 of 123 green).
const richIssue = `{
  "key": "ABC-2",
  "fields": {
    "summary": "It broke again",
    "issuetype": {"name": "Bug"},
    "status": {"name": "In Progress", "statusCategory": {"key": "indeterminate"}},
    "priority": {"name": "High"},
    "labels": [],
    "components": [],
    "fixVersions": [],
    "updated": "2026-09-19T10:00:00.000+0000",
    "created": "2026-09-01T09:00:00.000+0000",
    "description": "",
    "attachment": [],
    "issuelinks": [
      {"type": {"inward": "is blocked by", "outward": "blocks"},
       "outwardIssue": {"key": "ABC-9", "fields": {"summary": "the thing it blocks"}}},
      {"type": {"inward": "is caused by", "outward": "causes"},
       "inwardIssue": {"key": "ABC-8", "fields": {"summary": "the cause"}}}
    ],
    "subtasks": [
      {"key": "ABC-3", "fields": {"summary": "first child",
       "status": {"name": "Done", "statusCategory": {"key": "done"}}}},
      {"key": "ABC-4", "fields": {"summary": "second child",
       "status": {"name": "To Do", "statusCategory": {"key": "new"}}}}
    ],
    "watches": {"watchCount": 3, "isWatching": true},
    "votes": {"votes": 2, "hasVoted": true}
  }
}`

// TestIssueMapsLinksSubtasksWatchesAndCategory reads each of those back at a
// value a zero could not fake.
func TestIssueMapsLinksSubtasksWatchesAndCategory(t *testing.T) {
	a, _ := harness(t, richIssue)
	iss, err := a.Issue(context.Background(), "ABC-2", nil)
	if err != nil {
		t.Fatal(err)
	}

	// A raw issuelink carries BOTH phrasings and only one populated side.
	// The outward one must read "blocks", not "is blocked by": picking the
	// label for the side that is absent is a silent wrong sentence, not an
	// error, and it is the mistake toLinks exists to make once rather than
	// at every caller.
	want := []tracker.IssueLink{
		{Label: "blocks", Key: "ABC-9", Summary: "the thing it blocks"},
		{Label: "is caused by", Key: "ABC-8", Summary: "the cause"},
	}
	if !reflect.DeepEqual(iss.Links, want) {
		t.Fatalf("links = %+v, want %+v", iss.Links, want)
	}

	wantSubs := []tracker.Subtask{
		{Key: "ABC-3", Status: "Done", StatusCategory: "done", Summary: "first child"},
		{Key: "ABC-4", Status: "To Do", StatusCategory: "new", Summary: "second child"},
	}
	if !reflect.DeepEqual(iss.Subtasks, wantSubs) {
		t.Fatalf("subtasks = %+v, want %+v", iss.Subtasks, wantSubs)
	}

	if iss.StatusCategory != "indeterminate" {
		t.Errorf("statusCategory = %q, want indeterminate -- `antler issue` colours the "+
			"status line by it, and a wrong one is invisible without colour", iss.StatusCategory)
	}
	if iss.WatchCount != 3 || !iss.Watching {
		t.Errorf("watches = %d/%v, want 3/true", iss.WatchCount, iss.Watching)
	}
	if iss.VoteCount != 2 || !iss.HasVoted {
		t.Errorf("votes = %d/%v, want 2/true", iss.VoteCount, iss.HasVoted)
	}
}

// TestALinkPopulatedOnBothSidesKeepsOutwardFirst pins the within-a-link
// ordering toLinks' own comment names as load-bearing: it is the order
// internal/cli's issuelinks loop walked, so the printed "related:" list is
// unchanged. Nothing else observes it -- a real response populates one side,
// so this is the only place the order is even visible.
func TestALinkPopulatedOnBothSidesKeepsOutwardFirst(t *testing.T) {
	ls := toLinks([]wireIssueLink{{
		Type: struct {
			Inward  string `json:"inward"`
			Outward string `json:"outward"`
		}{Inward: "is blocked by", Outward: "blocks"},
		OutwardIssue: &wireLinkedIssue{Key: "ABC-9"},
		InwardIssue:  &wireLinkedIssue{Key: "ABC-8"},
	}})
	if len(ls) != 2 || ls[0].Key != "ABC-9" || ls[1].Key != "ABC-8" {
		t.Fatalf("links = %+v, want the outward side first", ls)
	}
	if ls[0].Label != "blocks" || ls[1].Label != "is blocked by" {
		t.Fatalf("labels = %q/%q, want blocks/is blocked by", ls[0].Label, ls[1].Label)
	}
}

// #215: Jira keeps who FILED an issue apart from its reporter, which anyone
// can edit. The adapter asks for it and carries it.
func TestIssueCarriesTheCreatorApartFromTheReporter(t *testing.T) {
	var gotFields string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotFields = r.URL.Query().Get("fields")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"key":"ABC-1","fields":{"summary":"s",
			"reporter":{"name":"r.one","displayName":"Reporter One"},
			"creator":{"name":"c.two","displayName":"Creator Two"}}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Kind: "jira",
		Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	iss, err := New(c, "").Issue(context.Background(), "ABC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(","+gotFields+",", ",creator,") {
		t.Fatalf("fields asked: %q; creator is not among them", gotFields)
	}
	if iss.Creator == nil || iss.Creator.DisplayName != "Creator Two" ||
		iss.Reporter == nil || iss.Reporter.DisplayName != "Reporter One" {
		t.Fatalf("creator %+v, reporter %+v", iss.Creator, iss.Reporter)
	}
}

// #216: every custom field the issue has a value in, named, in one request.
func TestCustomFieldsNamesEverySetFieldInOneRequest(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"key":"ABC-1","fields":{"summary":"s",
			"customfield_10804":"Example Product",
			"customfield_10008":"ABC-0",
			"customfield_10500":null,
			"customfield_10600":"",
			"customfield_10700":{"value":"Yes"}},
			"names":{"customfield_10804":"Product","customfield_10008":"Epic Link","customfield_10700":"Committed"}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Kind: "jira",
		Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"}, secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	got, err := New(c, "").CustomFields(context.Background(), "ABC-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "fields=%2Aall") || !strings.Contains(asked[0], "expand=names") {
		t.Fatalf("asked %v", asked)
	}
	var names []string
	for _, f := range got {
		names = append(names, f.Name+"="+f.Value+"@"+f.ID)
	}
	want := "Committed=Yes@customfield_10700|Epic Link=ABC-0@customfield_10008|Product=Example Product@customfield_10804"
	if strings.Join(names, "|") != want {
		t.Fatalf("got %q\nwant %q", strings.Join(names, "|"), want)
	}
}
