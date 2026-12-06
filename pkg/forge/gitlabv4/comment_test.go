package gitlabv4

import (
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// orphanedDiscussionPayload is one /merge_requests/{iid}/discussions page: a
// single discussion whose one note carries a position with BOTH old_line and
// new_line null. GitLab has no explicit "orphaned" flag the way Bitbucket's
// commentAnchor does -- this null/null pairing (position present, but
// neither side names a surviving line) is what happens when the diff moves
// out from under the note, and is this adapter's read of the same signal.
const orphanedDiscussionPayload = `[
  {
    "id": "disc-orphan-1",
    "individual_note": false,
    "notes": [
      {
        "id": 5001, "type": "DiffNote", "body": "this line moved out from under me",
        "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
        "created_at": "2026-09-10T10:00:00.000Z",
        "resolvable": true, "resolved": false, "system": false,
        "position": {
          "base_sha": "aaa", "start_sha": "bbb", "head_sha": "ccc",
          "old_path": "src/grid.go", "new_path": "src/grid.go",
          "position_type": "text", "old_line": null, "new_line": null
        }
      }
    ]
  }
]`

// threadedDiscussionPayload is one discussions page whose single discussion
// carries three notes -- an opener and two replies, GitLab's own flat
// threading (never nested more than one level, unlike Bitbucket's recursive
// comment.comments).
const threadedDiscussionPayload = `[
  {
    "id": "disc-thread-1",
    "individual_note": false,
    "notes": [
      {
        "id": 6001, "type": null, "body": "what about this branch",
        "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
        "created_at": "2026-09-10T10:00:00.000Z",
        "resolvable": true, "resolved": false, "system": false
      },
      {
        "id": 6002, "type": null, "body": "good point, fixing it",
        "author": {"username": "b.dev", "name": "B Dev", "state": "active"},
        "created_at": "2026-09-10T10:05:00.000Z",
        "resolvable": true, "resolved": false, "system": false
      },
      {
        "id": 6003, "type": null, "body": "done",
        "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
        "created_at": "2026-09-10T10:10:00.000Z",
        "resolvable": true, "resolved": true, "system": false
      }
    ]
  }
]`

func TestAnOrphanedInlineDiscussionSaysSo(t *testing.T) {
	a, _ := harness(t, orphanedDiscussionPayload)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "255213", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("got %d comments, want 1", len(cs))
	}
	if cs[0].Anchor == nil {
		t.Fatal("an inline note must keep its anchor")
	}
	if !cs[0].Anchor.Orphaned {
		t.Fatal("both old_line and new_line null is the only signal this note lost its place; it must survive into the model")
	}
}

func TestGitLabRepliesNestUnderTheirParent(t *testing.T) {
	a, _ := harness(t, threadedDiscussionPayload)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "255213", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("got %d top-level comments, want 1 -- a reply is not a sibling discussion", len(cs))
	}
	if len(cs[0].Replies) != 2 {
		t.Fatalf("got %d replies, want 2", len(cs[0].Replies))
	}
	if cs[0].ID != 6001 {
		t.Errorf("top comment ID = %d, want 6001 (the discussion's first note)", cs[0].ID)
	}
}

// TestGitLabAddedLineAnchorsToTheDestinationSide pins the non-orphaned side
// of decodeAnchor: new_line present, old_line null is an added line, which
// must read as Side=destination, LineType=added -- the same pairing the
// Bitbucket adapter's fileType=TO/lineType=ADDED case reads.
func TestGitLabAddedLineAnchorsToTheDestinationSide(t *testing.T) {
	body := `[{"id": "d1", "notes": [{
		"id": 1, "body": "why this way", "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
		"created_at": "2026-09-10T10:00:00.000Z", "resolved": false, "system": false,
		"position": {"old_path": "a.go", "new_path": "a.go", "old_line": null, "new_line": 12}
	}]}]`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	an := cs[0].Anchor
	if an == nil {
		t.Fatal("Anchor is nil, want the note's position decoded")
	}
	if an.Side != "destination" || an.LineType != "added" || an.Line == nil || *an.Line != 12 || an.File != "a.go" {
		t.Fatalf("Anchor = %+v, want {File: a.go, Line: 12, Side: destination, LineType: added}", an)
	}
}

// TestGitLabRemovedLineAnchorsToTheSourceSide is the mirror: old_line
// present, new_line null.
func TestGitLabRemovedLineAnchorsToTheSourceSide(t *testing.T) {
	body := `[{"id": "d1", "notes": [{
		"id": 1, "body": "why remove this", "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
		"created_at": "2026-09-10T10:00:00.000Z", "resolved": false, "system": false,
		"position": {"old_path": "a.go", "new_path": "a.go", "old_line": 8, "new_line": null}
	}]}]`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	an := cs[0].Anchor
	if an == nil || an.Side != "source" || an.LineType != "removed" || an.Line == nil || *an.Line != 8 {
		t.Fatalf("Anchor = %+v, want {Line: 8, Side: source, LineType: removed}", an)
	}
}

// TestGitLabContextLineAnchorHasBothSideNumbers: both old_line and new_line
// present is a comment on an unchanged (context) line.
func TestGitLabContextLineAnchorHasBothSideNumbers(t *testing.T) {
	body := `[{"id": "d1", "notes": [{
		"id": 1, "body": "asking about existing code", "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
		"created_at": "2026-09-10T10:00:00.000Z", "resolved": false, "system": false,
		"position": {"old_path": "a.go", "new_path": "a.go", "old_line": 8, "new_line": 9}
	}]}]`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	an := cs[0].Anchor
	if an == nil || an.LineType != "context" || an.Side != "destination" || an.Line == nil || *an.Line != 9 {
		t.Fatalf("Anchor = %+v, want {Line: 9, Side: destination, LineType: context}", an)
	}
}

// TestGitLabGeneralNoteHasNoAnchor: a discussion with no "position" key at
// all is a general (non-diff) comment, and must decode to a nil Anchor.
func TestGitLabGeneralNoteHasNoAnchor(t *testing.T) {
	body := `[{"id": "d1", "notes": [{
		"id": 1, "body": "looks good overall", "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
		"created_at": "2026-09-10T10:00:00.000Z", "resolved": false, "system": false
	}]}]`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].Anchor != nil {
		t.Fatalf("Anchor = %+v, want nil", cs[0].Anchor)
	}
}

// TestGitLabFileLevelPositionIsNotOrphaned pins Ruling 26 (task 10 fix
// round 1): a file-level note's position carries old_line/new_line null on
// BOTH sides by design -- it was never anchored to a line, so unlike a real
// orphan it never lost one either. The brief's own null/null rule, applied
// unconditionally, would report Orphaned on every file-level comment; this
// is the deliberate narrowing to position_type=="text" that stops that
// false alarm.
func TestGitLabFileLevelPositionIsNotOrphaned(t *testing.T) {
	body := `[{"id": "d1", "notes": [{
		"id": 1, "body": "this whole file needs a rename", "author": {"username": "a.dev", "name": "A Dev", "state": "active"},
		"created_at": "2026-09-10T10:00:00.000Z", "resolved": false, "system": false,
		"position": {"old_path": "a.go", "new_path": "a.go", "position_type": "file", "old_line": null, "new_line": null}
	}]}]`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	an := cs[0].Anchor
	if an == nil {
		t.Fatal("Anchor is nil, want the note's position decoded (file-level notes still carry a position)")
	}
	if an.Orphaned {
		t.Error("Orphaned = true, want false -- a file-level note's null/null position is by design, not a lost line")
	}
}

// TestGitLabSystemNotesAreNotComments: a discussion made entirely of system
// notes (e.g. "changed the description") is not a comment thread and must
// not appear at all -- not as an empty thread with no visible text.
func TestGitLabSystemNotesAreNotComments(t *testing.T) {
	body := `[
		{"id": "d1", "notes": [{"id": 1, "body": "changed the description", "system": true, "author": {"username": "a.dev", "name": "A Dev", "state": "active"}, "created_at": "2026-09-10T10:00:00.000Z"}]},
		{"id": "d2", "notes": [{"id": 2, "body": "a real comment", "system": false, "author": {"username": "a.dev", "name": "A Dev", "state": "active"}, "created_at": "2026-09-10T10:00:00.000Z", "resolved": false}]}
	]`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("got %d comments, want 1 -- the system-only discussion must be dropped entirely", len(cs))
	}
	if cs[0].Text != "a real comment" {
		t.Fatalf("Text = %q, want the real comment", cs[0].Text)
	}
}

func TestGitLabCommentsWithNoThreadsIsAnEmptySliceNotNil(t *testing.T) {
	a, _ := harness(t, `[]`)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cs == nil {
		t.Fatal("Comments returned nil, want an empty (non-nil) slice")
	}
}

// TestGitLabCommentsSendsTheConfiguredLimit mirrors the Bitbucket adapter's
// own limit test: limit has to reach the request as per_page, GitLab's own
// page-size parameter, rather than being silently dropped.
func TestGitLabCommentsSendsTheConfiguredLimit(t *testing.T) {
	a, asked := requestHarness(t, `[]`)
	if _, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 7); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0].RawQuery, "per_page=7") {
		t.Fatalf("request = %v, want it to carry per_page=7", *asked)
	}
}

// No limit used to leave the page size to the server, which is twenty
// discussions and the end of the read (D1). It now means every discussion,
// walked in GitLab's largest pages.
func TestGitLabCommentsWithNoLimitAsksForTheLargestPage(t *testing.T) {
	a, asked := requestHarness(t, `[]`)
	if _, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0].RawQuery, "per_page=100") {
		t.Fatalf("request = %v, want per_page=100", *asked)
	}
}

func TestGitLabCommentFieldsMarshalCleanly(t *testing.T) {
	a, _ := harness(t, threadedDiscussionPayload)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("group/project"), "1", 0)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnexpectedNulls(t, cs[0])
	assertNoUnexpectedNulls(t, cs[0].Author)
}
