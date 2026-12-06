package githubv3

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// recorder is a Sender that records what a write asked for and answers with a
// canned body.
//
// The assertion is on the REQUEST, not on a --dry-run line: --dry-run grades
// the body a command built, and for a write whose correctness IS the request
// -- a method, a path, which fields were sent and which were deliberately not
// -- that is not enough. It is the seam Env.aimClientAtTest exists for on the
// CLI side, applied here.
type recorder struct {
	calls []call
	reply string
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
	reply := r.reply
	if reply == "" {
		reply = `{"number":7,"state":"open"}`
	}
	return []byte(reply), true, nil
}

func writer(t *testing.T) (*Adapter, *recorder) {
	t.Helper()
	r := &recorder{}
	return NewWriter(nil, "github.com", "gh", r), r
}

// Approve and request-changes are the SAME endpoint with a different event,
// not two endpoints. Getting that wrong is a 404 that reads like a missing
// pull request.
func TestAReviewIsOneEndpointWithAnEvent(t *testing.T) {
	for _, c := range []struct{ status, event string }{
		{"approved", "APPROVE"},
		{"needs-work", "REQUEST_CHANGES"},
	} {
		a, r := writer(t)
		if _, err := a.Review(context.Background(), forge.ParseRepoRef("o/r"), "7", c.status); err != nil {
			t.Fatalf("%s: %v", c.status, err)
		}
		if len(r.calls) != 1 {
			t.Fatalf("%s: %d calls, want 1", c.status, len(r.calls))
		}
		got := r.calls[0]
		if got.Method != "POST" || got.Path != "/repos/o/r/pulls/7/reviews" {
			t.Errorf("%s: %s %s", c.status, got.Method, got.Path)
		}
		if got.Body["event"] != c.event {
			t.Errorf("%s: event = %v, want %s", c.status, got.Body["event"], c.event)
		}
	}
}

// GitHub has no way to withdraw a review once given, so unapproving is refused
// BY NAME rather than mapped onto a neighbouring verdict. A reviewer who meant
// to withdraw and was recorded as something else has no way to tell.
func TestUnapprovingIsRefusedByName(t *testing.T) {
	a, r := writer(t)
	_, err := a.Review(context.Background(), forge.ParseRepoRef("o/r"), "7", "unapproved")
	if err == nil {
		t.Fatal("unapproving must be refused")
	}
	if !strings.Contains(err.Error(), "dismiss") {
		t.Errorf("refusal %q should name the nearest thing that works", err)
	}
	if len(r.calls) != 0 {
		t.Error("a refused verdict must send nothing")
	}
	if a.Capabilities().Records("unapproved") {
		t.Error("Capabilities claims a verdict the adapter refuses")
	}
	if !a.Capabilities().Records("needs-work") {
		t.Error("GitHub has REQUEST_CHANGES, so needs-work must be declared")
	}
}

// **There is no rail 11 on GitHub.** Its PATCH is a patch: an omitted field is
// left alone. Carrying the current reviewers forward, as Bitbucket's adapter
// must, would be that mistake arrived at from the other direction.
func TestEditingATitleSendsOnlyTheTitle(t *testing.T) {
	a, r := writer(t)
	title := "a new title"
	if _, err := a.EditPR(context.Background(), forge.ParseRepoRef("o/r"), "7",
		forge.EditIntent{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("%d calls, want 1 -- reviewers must not be re-sent", len(r.calls))
	}
	body := r.calls[0].Body
	if body["title"] != title {
		t.Errorf("title = %v", body["title"])
	}
	if _, ok := body["reviewers"]; ok {
		t.Error("reviewers were sent on a title-only edit; on GitHub that is not needed and not harmless")
	}
	if _, ok := body["body"]; ok {
		t.Error("an unset description was sent, which would clear it")
	}
}

// Watching one pull request is refused, because the endpoint could not be
// confirmed: it is absent from GitHub's published description, and probing it
// returned a 404 that means "not subscribed" as readily as "no such endpoint".
// Two ambiguous signals is not enough to ship a write on.
func TestWatchingOnePullRequestIsRefused(t *testing.T) {
	a, r := writer(t)
	err := a.Watch(context.Background(), forge.ParseRepoRef("o/r"), "7", true)
	if err == nil {
		t.Fatal("watching must be refused while the endpoint is unconfirmed")
	}
	if !strings.Contains(err.Error(), "repository is a different thing") {
		t.Errorf("refusal %q should say why the obvious substitute is not one", err)
	}
	if len(r.calls) != 0 {
		t.Error("a refused watch must send nothing")
	}
}

// Merging is not a state change. A caller asking to "set state merged" is
// refused rather than having the pull request quietly CLOSED, which is the
// opposite of what was asked.
func TestSettingStateToMergedIsRefused(t *testing.T) {
	a, r := writer(t)
	if _, err := a.SetState(context.Background(), forge.ParseRepoRef("o/r"), "7", "merged"); err == nil {
		t.Fatal("setting state to merged must be refused")
	}
	if len(r.calls) != 0 {
		t.Error("a refused state change must send nothing -- closing it would be the opposite of the request")
	}
}

// dryRun is a Sender under --dry-run: the gate prints the request and sends
// nothing, so every call answers not sent, with no reply and no error.
type dryRun struct{ calls int }

func (d *dryRun) Send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	d.calls++
	return nil, false, nil
}

// A state change that was not sent has no state to report. SetState handed
// back the state it was ASKED for, so a dry run of pr decline printed "PR #5
// is now DECLINED" and --json emitted {"state":"declined"} -- a preview an
// agent reads as done. Not sent is "" with no error, the zero value every
// other adapter's not-sent path answers with, which the CLI already reads as
// "stop here".
func TestADryRunStateChangeReportsNoState(t *testing.T) {
	for _, want := range []string{"declined", "open"} {
		d := &dryRun{}
		a := NewWriter(nil, "github.com", "gh", d)
		got, err := a.SetState(context.Background(), forge.ParseRepoRef("o/r"), "7", want)
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
		if d.calls != 1 {
			t.Fatalf("%s: %d requests previewed, want 1", want, d.calls)
		}
		if got != "" {
			t.Errorf("%s under --dry-run reported state %q; nothing was sent, so it has none", want, got)
		}
	}
}

// Changing draft state is a GraphQL mutation. Refused by name rather than
// silently ignored, which would report success for a change that did not
// happen.
func TestChangingDraftStateIsRefused(t *testing.T) {
	a, r := writer(t)
	draft := false
	if _, err := a.EditPR(context.Background(), forge.ParseRepoRef("o/r"), "7",
		forge.EditIntent{Draft: &draft}); err == nil {
		t.Fatal("changing draft state must be refused")
	}
	if len(r.calls) != 0 {
		t.Error("a refused draft change must send nothing")
	}
}

// Resolving a review thread has no REST endpoint at all, which is also why
// Comments reports no resolved state.
func TestResolvingAThreadIsRefused(t *testing.T) {
	a, _ := writer(t)
	if _, err := a.ResolveComment(context.Background(), forge.ParseRepoRef("o/r"), "7", 1, true); err == nil {
		t.Fatal("resolving must be refused")
	}
}

// An unanchored comment is the issue's endpoint; an anchored one is the pull
// request's. They are different things on GitHub, not one thing with a flag.
func TestAnUnanchoredCommentGoesToTheConversation(t *testing.T) {
	a, r := writer(t)
	if _, err := a.CommentPR(context.Background(), forge.ParseRepoRef("o/r"), "7",
		forge.CommentIntent{Body: "hello"}); err != nil {
		t.Fatal(err)
	}
	if r.calls[0].Path != "/repos/o/r/issues/7/comments" {
		t.Errorf("path = %s, want the issue's comments", r.calls[0].Path)
	}
}

// sideFor compared against the DIFF MODEL's vocabulary, which is lowercase
// ("removed"), while the flag that reaches it is the CLI's, which is
// uppercase ("REMOVED" -- see lineTypeChoices). The two were never
// reconciled, so the comparison never matched and every line type anchored
// RIGHT.
//
// That is a silent misanchor, which is the failure rail 12 exists to prevent:
// `--line-type REMOVED -l 393` emitted side RIGHT, byte-identical to the
// default, and line 393 on the right is a DIFFERENT line of code from 393 on
// the left. GitHub accepts it, so the comment lands on the wrong code with no
// error -- measured against a real pull request.
//
// A removed line whose number happens not to exist on the right was refused
// instead, which looked like a separate anchoring bug and was this one.
func TestARemovedLineAnchorsOnTheLeftWhateverTheCase(t *testing.T) {
	for _, lt := range []string{"removed", "REMOVED", "Removed"} {
		if got := sideFor(lt); got != SideLeft {
			t.Errorf("sideFor(%q) = %q, want %q", lt, got, SideLeft)
		}
	}
	// Everything else lives on the new file's side.
	for _, lt := range []string{"added", "ADDED", "context", "CONTEXT", ""} {
		if got := sideFor(lt); got != SideRight {
			t.Errorf("sideFor(%q) = %q, want %q", lt, got, SideRight)
		}
	}
}
