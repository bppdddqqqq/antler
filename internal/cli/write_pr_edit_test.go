package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// The eight reviewers PR #854 lost, in one order the server gave them. Bitbucket
// returns a PR's reviewers in no stable order from one GET to the next, so the
// echo sorts them rather than keeping the server's.
var eightReviewers = []string{
	"jan.novak", "reviewer.eight", "eva.dvorak", "lukas.svoboda",
	"marie.cerna", "tomas.horak", "anna.mala", "jiri.velky",
}

func prBody(t *testing.T, reviewers []string, extra map[string]any) []byte {
	t.Helper()
	rs := make([]any, 0, len(reviewers))
	for _, n := range reviewers {
		rs = append(rs, map[string]any{
			"user":   map[string]any{"name": n},
			"status": "UNAPPROVED",
		})
	}
	d := map[string]any{
		"id": 854, "version": 3, "state": "OPEN", "draft": false,
		"title": "Wire the events grid to the paging API",
		"toRef": map[string]any{"displayId": "master"},
		"links": map[string]any{},
		"author": map[string]any{
			"user": map[string]any{"name": "pat.sample"}},
		"reviewers": rs,
	}
	for k, v := range extra {
		d[k] = v
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// sent returns the body of the one mutating request, and fails if there was not
// exactly one.
func (h *prEditHarness) sent(t *testing.T) map[string]any {
	t.Helper()
	var found []recordedRequest
	for _, r := range h.requests {
		if r.Method == "PUT" {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d PUTs, want 1", len(found))
	}
	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader(found[0].Body))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		t.Fatalf("PUT body is not JSON: %s", found[0].Body)
	}
	return body
}

func reviewerNames(t *testing.T, body map[string]any) []string {
	t.Helper()
	raw, ok := body["reviewers"]
	if !ok {
		t.Fatal("the request omitted `reviewers` entirely -- Bitbucket reads that as " +
			"\"clear the list\" and every reviewer comes off the PR")
	}
	var out []string
	for _, x := range list_(raw) {
		r, _ := x.(map[string]any)
		out = append(out, nameOf(userOf(r), "name"))
	}
	return out
}

// Rail 11, asserted on the request rather than on --dry-run.
//
// PUT /pull-requests/{id} reads an OMITTED `reviewers` as "clear the list", so
// a PUT carrying only a title silently strips every reviewer off the pull
// request. This cost PR #854 all eight of its reviewers once. --dry-run cannot
// catch a regression here, because it prints the body the command built and a
// body that is wrong on the wire is wrong the same way in that print -- what is
// needed is a server that sees the request, which is what this is.
func TestARetitleReSendsEveryReviewer(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	if err := h.run(t, "854", "--title", "A better title", "--yes"); err != nil {
		t.Fatal(err)
	}
	got := reviewerNames(t, h.sent(t))
	want := append([]string{}, eightReviewers...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("the request carries %v, want every reviewer, sorted: %v", got, want)
	}
}

// The body cannot depend on the order the server listed the reviewers in.
// Bitbucket's order changes from one GET to the next, and a queued write is
// previewed once for the person and again just before the send. With the
// server's order in the body the two previews never matched, so an approved
// `pr edit` was refused as "changed after the person approved it" every time.
func TestTheReviewerOrderDoesNotFollowTheServer(t *testing.T) {
	reversed := make([]string, len(eightReviewers))
	for i, n := range eightReviewers {
		reversed[len(eightReviewers)-1-i] = n
	}
	var bodies []string
	for _, order := range [][]string{eightReviewers, reversed} {
		h := newPREditHarness(t, prBody(t, order, nil))
		if err := h.run(t, "854", "--title", "x", "--yes"); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, strings.Join(reviewerNames(t, h.sent(t)), ","))
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("two server orders gave two bodies:\n  %s\n  %s", bodies[0], bodies[1])
	}
}

// The same rail for the other two echoed fields: a PUT that changes only the
// reviewers must not blank the title, and must not drop the description.
func TestAddingAReviewerKeepsTheTitleAndDescription(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, map[string]any{
		"description": "Closes SAMPLE-355."}))
	if err := h.run(t, "854", "--reviewer", "nova.reviewer", "--yes"); err != nil {
		t.Fatal(err)
	}
	body := h.sent(t)
	if body["title"] != "Wire the events grid to the paging API" {
		t.Fatalf("title = %v, want the PR's own", body["title"])
	}
	if body["description"] != "Closes SAMPLE-355." {
		t.Fatalf("description = %v, want the PR's own", body["description"])
	}
	got := reviewerNames(t, body)
	if len(got) != 9 || !containsStr(got, "nova.reviewer") {
		t.Fatalf("reviewers = %v, want the eight plus the new one", got)
	}
}

// A description is not echoed when the PR never had one: sending "" would be a
// change nobody asked for, and Python omits the key.
func TestNoDescriptionIsNotSentAsAnEmptyOne(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	if err := h.run(t, "854", "--title", "x", "--yes"); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.sent(t)["description"]; ok {
		t.Fatal("the request carries a description the PR did not have")
	}
}

// The version is echoed, which is Bitbucket's optimistic-locking check: a PUT
// without it, or with a stale one, is a 409.
func TestTheVersionIsEchoedBack(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	if err := h.run(t, "854", "--title", "x", "--yes"); err != nil {
		t.Fatal(err)
	}
	body := h.sent(t)
	v, ok := body["version"].(json.Number)
	if !ok || v.String() != "3" {
		t.Fatalf("version = %v, want the PR's own 3", body["version"])
	}
}

// --ready flips `draft` on this same PUT; there is no publish endpoint.
func TestReadyPublishesOnTheSamePut(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, map[string]any{"draft": true}))
	if err := h.run(t, "854", "--ready", "--yes"); err != nil {
		t.Fatal(err)
	}
	body := h.sent(t)
	if body["draft"] != false {
		t.Fatalf("draft = %v, want false", body["draft"])
	}
	if got := reviewerNames(t, body); len(got) != 8 {
		t.Fatalf("publishing dropped reviewers: %v", got)
	}
}

// Rail 9 still holds on the newest write: no terminal and no --yes means
// nothing is sent.
func TestPREditRefusesWithoutATerminal(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	err := h.run(t, "854", "--title", "x")
	if err == nil {
		t.Fatal("it wrote without confirmation")
	}
	if !strings.Contains(err.Error(), "refusing to write without confirmation") {
		t.Fatalf("got %v", err)
	}
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Fatalf("a %s went out after the refusal", r.Method)
		}
	}
}

// --dry-run sends nothing at all, and says so.
func TestPREditDryRunSendsNothing(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	if err := h.run(t, "854", "--title", "x", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Fatalf("--dry-run sent a %s", r.Method)
		}
	}
	if !strings.Contains(h.stdout.String(), "[dry-run] nothing was sent.") {
		t.Fatalf("got %q", h.stdout.String())
	}
	// And what it printed is the body a real run would send, reviewers and all.
	if !strings.Contains(h.stdout.String(), fmt.Sprintf(`"name": "%s"`, eightReviewers[7])) {
		t.Fatalf("the printed body is missing a reviewer:\n%s", h.stdout.String())
	}
}

// #88: the approval write.Confirm mints has to reach write.Call by the whole
// path, and exactly one PUT is both halves of that -- a token that never
// arrives refuses the send, and a request built twice would send twice. The
// closing line is checked here too because it is what a person tailing the
// output reads as "it landed".
func TestAConfirmedEditSendsExactlyOnePut(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	if err := h.run(t, "854", "--title", "x", "--yes"); err != nil {
		t.Fatal(err)
	}
	puts := 0
	for _, r := range h.requests {
		if r.Method == "PUT" {
			puts++
		}
	}
	if puts != 1 {
		t.Fatalf("%d PUTs, want exactly 1", puts)
	}
	if !strings.Contains(h.stdout.String(), "--yes given; sent.") {
		t.Fatalf("the sent line is missing:\n%s", h.stdout.String())
	}
}

// F1: I am a reviewer, not the author. Retitling must not remove me. The
// exclusion exists because Bitbucket refuses the AUTHOR as a reviewer, so it
// applies to the author alone. Python had the same defect; this is a
// deliberate divergence, recorded here and in the commit.
func TestARetitleByAReviewerKeepsThatReviewer(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil))
	h.me = "reviewer.eight" // X-AUSERNAME; a reviewer, not "pat.sample" the author
	if err := h.run(t, "854", "--title", "A better title", "--yes"); err != nil {
		t.Fatal(err)
	}
	got := reviewerNames(t, h.sent(t))
	if len(got) != len(eightReviewers) || !containsStr(got, "reviewer.eight") {
		t.Fatalf("the caller was dropped from the reviewers: %v", got)
	}
	if !strings.Contains(h.stdout.String(), "8 kept") {
		t.Fatalf("summary disagrees with the body:\n%s", h.stdout.String())
	}
}

// The author adding themselves is still refused silently-by-omission, as
// before: Bitbucket would 409 the PUT otherwise.
func TestTheAuthorIsNeverSentAsAReviewer(t *testing.T) {
	h := newPREditHarness(t, prBody(t, eightReviewers, nil)) // me == author
	if err := h.run(t, "854", "--reviewer", "pat.sample", "--yes"); err != nil {
		t.Fatal(err)
	}
	if containsStr(reviewerNames(t, h.sent(t)), "pat.sample") {
		t.Fatal("the author was sent as a reviewer")
	}
}
