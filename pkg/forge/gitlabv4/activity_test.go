package gitlabv4

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The fixtures below are DOCUMENTED shapes, hand-written from GitLab's REST
// documentation for the Discussions and Merge request approvals APIs -- not
// measured on a server (#229). This repository does not treat a published
// spec as evidence, so a measurement that disagrees with them wins, and these
// are what to rewrite when one is made.

const activityDiscussionsPath = "/api/v4/projects/group/project/merge_requests/7/discussions"
const activityApprovalsPath = "/api/v4/projects/group/project/merge_requests/7/approvals"
const activityNotesPath = "/api/v4/projects/group/project/merge_requests/7/notes"

// activityDiscussions is one /discussions page: a resolved inline thread
// with a reply, a general comment, a system-only discussion recording a
// push (skipped), and the two verdict system notes.
const activityDiscussions = `[
  {
    "id": "d-thread", "individual_note": false,
    "notes": [
      {
        "id": 101, "type": "DiffNote", "body": "why this way",
        "author": {"username": "rev.dev", "name": "Rev Dev", "state": "active"},
        "created_at": "2026-09-10T10:00:00.000Z", "updated_at": "2026-09-10T10:00:00.000Z",
        "system": false, "resolvable": true, "resolved": true,
        "resolved_by": {"username": "rev.dev", "name": "Rev Dev", "state": "active"},
        "resolved_at": "2026-09-10T12:00:00.000Z",
        "position": {"position_type": "text", "old_path": "a.go", "new_path": "a.go", "old_line": null, "new_line": 4}
      },
      {
        "id": 102, "type": "DiffNote", "body": "because of the cache",
        "author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"},
        "created_at": "2026-09-10T11:00:00.000Z", "updated_at": "2026-09-10T11:00:00.000Z",
        "system": false, "resolvable": true, "resolved": true,
        "resolved_by": {"username": "rev.dev", "name": "Rev Dev", "state": "active"},
        "resolved_at": "2026-09-10T12:00:00.000Z"
      }
    ]
  },
  {
    "id": "d-general", "individual_note": true,
    "notes": [
      {
        "id": 201, "type": null, "body": "looks fine overall",
        "author": {"username": "other.dev", "name": "Other Dev", "state": "active"},
        "created_at": "2026-09-11T09:00:00.000Z", "updated_at": "2026-09-11T09:00:00.000Z",
        "system": false, "resolvable": false
      }
    ]
  },
  {
    "id": "d-push", "individual_note": true,
    "notes": [
      {
        "id": 301, "type": null, "body": "added 1 commit\n\n<ul><li>abc1234 - fix</li></ul>",
        "author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"},
        "created_at": "2026-09-12T08:00:00.000Z", "system": true
      }
    ]
  },
  {
    "id": "d-approve", "individual_note": true,
    "notes": [
      {
        "id": 401, "type": null, "body": "approved this merge request",
        "author": {"username": "rev.dev", "name": "Rev Dev", "state": "active"},
        "created_at": "2026-09-12T13:00:00.000Z", "system": true
      }
    ]
  },
  {
    "id": "d-unapprove", "individual_note": true,
    "notes": [
      {
        "id": 501, "type": null, "body": "unapproved this merge request",
        "author": {"username": "other.dev", "name": "Other Dev", "state": "active"},
        "created_at": "2026-09-12T14:00:00.000Z", "system": true
      }
    ]
  }
]`

// activityNotes is the documented /notes page for the same merge request,
// newest first: every note the discussions page already holds, so none of
// them may be reported twice.
const activityNotes = `[
  {"id": 501, "body": "unapproved this merge request", "system": true,
   "author": {"username": "other.dev", "name": "Other Dev", "state": "active"}, "created_at": "2026-09-12T14:00:00.000Z"},
  {"id": 401, "body": "approved this merge request", "system": true,
   "author": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "created_at": "2026-09-12T13:00:00.000Z"},
  {"id": 301, "body": "added 1 commit", "system": true,
   "author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"}, "created_at": "2026-09-12T08:00:00.000Z"},
  {"id": 201, "type": null, "body": "looks fine overall", "system": false, "resolvable": false,
   "author": {"username": "other.dev", "name": "Other Dev", "state": "active"}, "created_at": "2026-09-11T09:00:00.000Z"},
  {"id": 102, "type": "DiffNote", "body": "because of the cache", "system": false, "resolvable": true, "resolved": true,
   "resolved_by": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "resolved_at": "2026-09-10T12:00:00.000Z",
   "author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"}, "created_at": "2026-09-10T11:00:00.000Z"},
  {"id": 101, "type": "DiffNote", "body": "why this way", "system": false, "resolvable": true, "resolved": true,
   "resolved_by": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "resolved_at": "2026-09-10T12:00:00.000Z",
   "author": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "created_at": "2026-09-10T10:00:00.000Z"}
]`

// activityApprovals is the documented /approvals shape: who approves now,
// with no stamp on any approval. rev.dev's approval note is on the page
// above; late.dev's is not.
const activityApprovals = `{
  "id": 531324858, "iid": 7, "state": "opened",
  "approvals_required": 1, "approvals_left": 0,
  "approved_by": [
    {"user": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}},
    {"user": {"username": "late.dev", "name": "Late Dev", "state": "active"}}
  ]
}`

func activityFixture(t *testing.T) []forge.Activity {
	t.Helper()
	a, _ := pathHarness(t, map[string]string{
		activityDiscussionsPath: activityDiscussions,
		activityNotesPath:       activityNotes,
		activityApprovalsPath:   activityApprovals,
	})
	acts, err := a.Activities(context.Background(), forge.ParseRepoRef("group/project"), "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	return acts
}

type evKey struct {
	kind, action, actor string
	when                string
}

func keysOf(acts []forge.Activity) []evKey {
	var out []evKey
	for _, a := range acts {
		w := ""
		if !a.When.IsZero() {
			w = a.When.UTC().Format(time.RFC3339)
		}
		out = append(out, evKey{a.Kind, a.CommentAction, a.Actor.Name, w})
	}
	return out
}

func TestGitLabActivitiesReportEveryStampedEvent(t *testing.T) {
	got := keysOf(activityFixture(t))
	want := []evKey{
		{"comment", "added", "rev.dev", "2026-09-10T10:00:00Z"},
		{"comment", "replied", "auth.dev", "2026-09-10T11:00:00Z"},
		{"comment", "resolved", "rev.dev", "2026-09-10T12:00:00Z"},
		{"comment", "added", "other.dev", "2026-09-11T09:00:00Z"},
		{"approved", "", "rev.dev", "2026-09-12T13:00:00Z"},
		{"unapproved", "", "other.dev", "2026-09-12T14:00:00Z"},
		// late.dev approves now, but no note on the page says when: the
		// fact is reported, the moment is not invented.
		{"approved", "", "late.dev", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events =\n%v\nwant\n%v", got, want)
	}
}

// forge.CommentsOf over the stream must be exactly what Comments answers for
// the same discussions -- that is what lets antler log's enrichment read the
// threads off the fetch its clock already made.
func TestGitLabCommentsOfTheStreamAreTheComments(t *testing.T) {
	a, _ := pathHarness(t, map[string]string{
		activityDiscussionsPath: activityDiscussions,
		activityNotesPath:       activityNotes,
		activityApprovalsPath:   activityApprovals,
	})
	ctx, repo := context.Background(), forge.ParseRepoRef("group/project")
	acts, err := a.Activities(ctx, repo, "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := a.Comments(ctx, repo, "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := forge.CommentsOf(acts); !reflect.DeepEqual(got, cs) {
		t.Fatalf("CommentsOf(Activities) =\n%+v\nComments =\n%+v", got, cs)
	}
	if len(cs) != 2 || len(cs[0].Replies) != 1 {
		t.Fatalf("Comments = %+v, want 2 threads, the first with its one reply", cs)
	}
}

// A system note that records neither verdict -- a push, a retitle -- is not
// an event: the clock takes updated_at, which those move, beside this.
func TestASystemNoteOtherThanAVerdictIsNotAnEvent(t *testing.T) {
	a, _ := pathHarness(t, map[string]string{
		activityDiscussionsPath: `[{"id": "d", "individual_note": true, "notes": [{
			"id": 1, "body": "added 1 commit", "system": true,
			"author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"},
			"created_at": "2026-09-12T08:00:00.000Z"}]}]`,
		activityNotesPath:     `[]`,
		activityApprovalsPath: `{"approved_by": []}`,
	})
	acts, err := a.Activities(context.Background(), forge.ParseRepoRef("group/project"), "7", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(acts) != 0 {
		t.Fatalf("events = %+v, want none", acts)
	}
	if acts == nil {
		t.Fatal("an empty stream must be [], not nil")
	}
}

// The limit is the caller's and reaches the server as per_page, for the
// reason Comments' does.
func TestGitLabActivitiesSendTheLimitAsPerPage(t *testing.T) {
	a, asked := pathHarness(t, map[string]string{
		activityDiscussionsPath: `[]`,
		activityNotesPath:       `[]`,
		activityApprovalsPath:   `{"approved_by": []}`,
	})
	if _, err := a.Activities(context.Background(), forge.ParseRepoRef("group/project"), "7", 42); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/api/v4/projects/group%2Fproject/merge_requests/7/discussions?per_page=42",
		"/api/v4/projects/group%2Fproject/merge_requests/7/notes?order_by=updated_at&per_page=42&sort=desc",
		"/api/v4/projects/group%2Fproject/merge_requests/7/approvals",
	}
	if !reflect.DeepEqual(*asked, want) {
		t.Fatalf("asked %v, want %v", *asked, want)
	}
}

// A merge request longer than a page (#229's review): GitLab lists
// discussions oldest first, so a page of 100 pushes holds none of the newest
// events. The newest-first notes page must still put them in the stream --
// a comment, a reply's thread resolution and an approval past the
// discussions page -- stamped and attributed, with no invented thread, so the
// threads are still exactly what Comments answers.
func TestAnEventPastTheOldestDiscussionsPageIsStillReported(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < 100; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id": "push-%d", "individual_note": true, "notes": [{"id": %d, "body": "added 1 commit", "system": true,
			"author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"}, "created_at": "2026-09-01T08:00:00.000Z"}]}`, i, 1000+i)
	}
	b.WriteString("]")
	a, _ := pathHarness(t, map[string]string{
		activityDiscussionsPath: b.String(),
		activityNotesPath: `[
		  {"id": 9003, "body": "approved this merge request", "system": true,
		   "author": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "created_at": "2026-09-20T12:00:00.000Z"},
		  {"id": 9002, "type": "DiscussionNote", "body": "fixed", "system": false, "resolvable": true, "resolved": true,
		   "resolved_by": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "resolved_at": "2026-09-20T11:00:00.000Z",
		   "author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"}, "created_at": "2026-09-20T10:30:00.000Z"},
		  {"id": 9001, "type": "DiscussionNote", "body": "is this safe", "system": false, "resolvable": true, "resolved": true,
		   "resolved_by": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "resolved_at": "2026-09-20T11:00:00.000Z",
		   "author": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}, "created_at": "2026-09-20T10:00:00.000Z"},
		  {"id": 1099, "body": "added 1 commit", "system": true,
		   "author": {"username": "auth.dev", "name": "Auth Dev", "state": "active"}, "created_at": "2026-09-01T08:00:00.000Z"}
		]`,
		activityApprovalsPath: `{"approved_by": [{"user": {"username": "rev.dev", "name": "Rev Dev", "state": "active"}}]}`,
	})
	ctx, repo := context.Background(), forge.ParseRepoRef("group/project")
	acts, err := a.Activities(ctx, repo, "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []evKey{
		{"approved", "", "rev.dev", "2026-09-20T12:00:00Z"},
		{"comment", "", "auth.dev", "2026-09-20T10:30:00Z"},
		{"comment", "resolved", "rev.dev", "2026-09-20T11:00:00Z"},
		{"comment", "", "rev.dev", "2026-09-20T10:00:00Z"},
	}
	if got := keysOf(acts); !reflect.DeepEqual(got, want) {
		t.Fatalf("events =\n%v\nwant\n%v", got, want)
	}
	for _, ev := range acts {
		if ev.Comment != nil {
			t.Errorf("%+v carries a Comment, but its thread was never read", ev)
		}
	}
	cs, err := a.Comments(ctx, repo, "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := forge.CommentsOf(acts); !reflect.DeepEqual(got, cs) {
		t.Fatalf("CommentsOf(Activities) = %+v, want Comments' %+v", got, cs)
	}
}
