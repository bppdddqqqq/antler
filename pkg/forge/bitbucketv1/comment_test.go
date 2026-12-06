package bitbucketv1

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// orphanedCommentPayload is one /pull-requests/{id}/activities page (the
// shape internal/cli/bitbucket_diff.go's old runPRComments walked, and the
// real recorded fixture at
// tests/fixtures/replay/prcom/GET_..._activities_limit=100.json agrees
// with) carrying a single COMMENTED activity whose commentAnchor is
// orphaned=true -- Bitbucket's own admission that the line this comment was
// anchored to no longer exists in the diff.
const orphanedCommentPayload = `{
  "values": [
    {
      "id": 900001,
      "action": "COMMENTED",
      "user": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
      "commentAnchor": {
        "fromHash": "0000aaa", "toHash": "1111bbb",
        "line": 42, "lineType": "ADDED", "fileType": "TO",
        "path": "src/grid.go", "srcPath": "src/grid.go",
        "diffType": "EFFECTIVE", "orphaned": true
      },
      "comment": {
        "id": 501, "version": 0, "text": "this line moved out from under me",
        "author": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
        "createdDate": 1757000000000, "updatedDate": 1757000000000,
        "severity": "NORMAL", "state": "OPEN", "threadResolved": false,
        "comments": []
      }
    }
  ]
}`

// threadedCommentPayload is one activities page carrying a single COMMENTED
// activity whose comment has two replies nested under it -- the shape
// Bitbucket uses for a thread, and the shape decodeComment's recursion into
// comment.comments exists to walk.
const threadedCommentPayload = `{
  "values": [
    {
      "id": 900002,
      "action": "COMMENTED",
      "user": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
      "comment": {
        "id": 601, "version": 0, "text": "what about this branch",
        "author": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
        "createdDate": 1757000000000, "updatedDate": 1757000000000,
        "severity": "NORMAL", "state": "OPEN", "threadResolved": false,
        "comments": [
          {
            "id": 602, "version": 0, "text": "good point, fixing it",
            "author": {"name": "b.dev", "displayName": "B Dev", "emailAddress": "b@example.invalid", "active": true},
            "createdDate": 1757000100000, "updatedDate": 1757000100000,
            "severity": "NORMAL", "state": "OPEN", "threadResolved": false,
            "comments": []
          },
          {
            "id": 603, "version": 0, "text": "done",
            "author": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
            "createdDate": 1757000200000, "updatedDate": 1757000200000,
            "severity": "NORMAL", "state": "RESOLVED", "threadResolved": true,
            "comments": []
          }
        ]
      }
    }
  ]
}`

func TestAnOrphanedInlineCommentSaysSo(t *testing.T) {
	a, _ := harness(t, orphanedCommentPayload)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].Anchor == nil {
		t.Fatal("an inline comment must keep its anchor")
	}
	if !cs[0].Anchor.Orphaned {
		t.Fatal("an orphaned anchor is the only signal the comment lost its place; it must survive into the model")
	}
}

func TestRepliesNestUnderTheirParent(t *testing.T) {
	a, _ := harness(t, threadedCommentPayload)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("got %d top-level comments, want 1 -- a reply is not a sibling", len(cs))
	}
	if len(cs[0].Replies) != 2 {
		t.Fatalf("got %d replies, want 2", len(cs[0].Replies))
	}
}

// TestAnUnorphanedAnchorKeepsItsLineAndSide pins the non-orphaned side of
// decodeAnchor: File, Line, LineType and Side are read off the same
// commentAnchor object the orphaned test uses, so a regression that zeroes
// one silently (e.g. reading the wrong key) has something to fail against
// beyond Orphaned alone.
func TestAnUnorphanedAnchorKeepsItsLineAndSide(t *testing.T) {
	a, _ := harness(t, orphanedCommentPayload)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	an := cs[0].Anchor
	if an.File != "src/grid.go" {
		t.Errorf("File = %q, want %q", an.File, "src/grid.go")
	}
	if an.Line == nil || *an.Line != 42 {
		t.Errorf("Line = %v, want 42", an.Line)
	}
	if an.LineType != "added" {
		t.Errorf("LineType = %q, want %q -- Bitbucket's ADDED normalised", an.LineType, "added")
	}
	if an.Side != "destination" {
		t.Errorf("Side = %q, want %q -- fileType TO is the destination side", an.Side, "destination")
	}
}

// TestRemovedLineAnchorsToTheSourceSide pins the other half of
// normaliseAnchorSide/normaliseLineType: a REMOVED line's fileType is FROM,
// which must read back as "source", not the "destination" the ADDED-line
// test above already covers. It also pins Orphaned == false on a real,
// unorphaned anchor -- every other test in this file that checks Orphaned
// feeds orphaned:true, so a decodeAnchor stuck returning Orphaned: true
// unconditionally would leave the rest of this suite green. Orphaned is the
// one field the brief calls "the ONLY signal the comment lost its place";
// a suite that cannot tell a stuck-true from a correct read makes that
// signal untrustworthy in exactly the way a false ORPHANED on every thread
// would be in the real text output.
func TestRemovedLineAnchorsToTheSourceSide(t *testing.T) {
	body := `{"values": [{
		"action": "COMMENTED",
		"commentAnchor": {"path": "a.go", "line": 9, "lineType": "REMOVED", "fileType": "FROM", "orphaned": false},
		"comment": {"id": 1, "text": "why remove this", "author": {"name": "a.dev", "displayName": "A Dev"}, "createdDate": 1757000000000, "comments": []}
	}]}`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].Anchor.Side != "source" {
		t.Errorf("Side = %q, want %q", cs[0].Anchor.Side, "source")
	}
	if cs[0].Anchor.LineType != "removed" {
		t.Errorf("LineType = %q, want %q", cs[0].Anchor.LineType, "removed")
	}
	if cs[0].Anchor.Orphaned {
		t.Error("Orphaned = true, want false -- the source payload's own orphaned is false")
	}
}

// TestAnAnchorWithNoLineTypeStaysAbsentNotContext pins the fix for a real
// finding: normaliseLineType (diff.go) was written for a diff LINE, where
// the server always sends one of three values, so its fallthrough treats
// anything unrecognised as "context" -- safe there, wrong here. A
// commentAnchor's own lineType can be genuinely absent, and the Python implementation's
// pre-forge text view printed `[]` for that (str() on a missing key), not
// `[CONTEXT]`. Absent must stay distinguishable from a real value.
func TestAnAnchorWithNoLineTypeStaysAbsentNotContext(t *testing.T) {
	body := `{"values": [{
		"action": "COMMENTED",
		"commentAnchor": {"path": "a.go", "line": 9, "fileType": "TO", "orphaned": false},
		"comment": {"id": 1, "text": "file-level comment", "author": {"name": "a.dev", "displayName": "A Dev"}, "createdDate": 1757000000000, "comments": []}
	}]}`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].Anchor.LineType != "" {
		t.Errorf("LineType = %q, want \"\" -- a missing lineType must not read as CONTEXT", cs[0].Anchor.LineType)
	}
}

// TestAGeneralCommentHasNoAnchor: a thread with no commentAnchor at all
// (the Python implementation's own "(general comment)" case) must decode to a nil Anchor,
// not a zero-valued one -- the model's own doc comment on Comment.Anchor
// says nil means "on the pull request rather than on a line", and a
// zero-valued Anchor{} would read as "anchored to file "", line 0" instead.
func TestAGeneralCommentHasNoAnchor(t *testing.T) {
	body := `{"values": [{
		"action": "COMMENTED",
		"comment": {"id": 1, "text": "looks good overall", "author": {"name": "a.dev", "displayName": "A Dev"}, "createdDate": 1757000000000, "comments": []}
	}]}`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].Anchor != nil {
		t.Fatalf("Anchor = %+v, want nil for a comment on the pull request rather than a line", cs[0].Anchor)
	}
}

// TestCommentsFiltersToCommentedActivities: the activities feed carries
// non-comment activity too (approvals, reviewer changes, an OPENED entry),
// and only COMMENTED ones are comment threads. This filter used to live in
// the CLI (internal/cli/bitbucket_diff.go's old runPRComments); it moved
// into the adapter with everything else this task migrates, and needs its
// own coverage here now that the CLI no longer does it.
func TestCommentsFiltersToCommentedActivities(t *testing.T) {
	body := `{"values": [
		{"action": "OPENED", "user": {"name": "a.dev"}},
		{"action": "COMMENTED", "comment": {"id": 1, "text": "hi", "author": {"name": "a.dev", "displayName": "A Dev"}, "createdDate": 1757000000000, "comments": []}},
		{"action": "APPROVED", "user": {"name": "b.dev"}}
	]}`
	a, _ := harness(t, body)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("got %d comments, want 1 -- OPENED and APPROVED are not comment threads", len(cs))
	}
}

// TestCommentsWithNoThreadsIsAnEmptySliceNotNil matches the Reviewers/
// Vetoes convention documented on forge.PullRequest: a pull request with
// zero comment threads must still marshal --json as [], never null.
func TestCommentsWithNoThreadsIsAnEmptySliceNotNil(t *testing.T) {
	a, _ := harness(t, `{"values": []}`)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if cs == nil {
		t.Fatal("Comments returned nil, want an empty (non-nil) slice")
	}
	if len(cs) != 0 {
		t.Fatalf("got %d comments, want 0", len(cs))
	}
}

// TestCommentsSendsTheConfiguredLimit pins the rail this task's context
// flagged proactively (Task 9's contextLines lesson): --limit is the Python implementation's
// literal query parameter to Bitbucket's activities endpoint ("activities to
// scan"), so it has to reach the request, not get silently dropped by a
// hardcoded page size inside the adapter.
func TestCommentsSendsTheConfiguredLimit(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/activities": `{"values": []}`}, nil)
	if _, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 7); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "limit=7") {
		t.Fatalf("request = %v, want it to carry limit=7", *asked)
	}
}

// TestCommentsWithNoLimitAsksForNoLimitParam: limit<=0 means "leave it to
// the server's own default page size" (forge.Code.Comments' own doc
// comment), so no `limit` key should reach the request at all -- sending
// `limit=0` would ask Bitbucket for zero activities, a different request
// than "no opinion".
func TestCommentsWithNoLimitAsksForNoLimitParam(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/activities": `{"values": []}`}, nil)
	if _, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || strings.Contains((*asked)[0], "limit=") {
		t.Fatalf("request = %v, want no limit= param", *asked)
	}
}

// TestCommentFieldsMarshalCleanly follows pr_test.go/diff_test.go's own
// convention: every non-omitempty field of an adapter's own decoded value
// marshals to something other than null.
func TestCommentFieldsMarshalCleanly(t *testing.T) {
	a, _ := harness(t, threadedCommentPayload)
	cs, err := a.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnexpectedNulls(t, cs[0])
	assertNoUnexpectedNulls(t, cs[0].Author)
}

// resolvedThreadOpenNode is one comment that is OPEN in its own right while the
// thread around it is resolved. Bitbucket sends both flags on the same node,
// and they disagree exactly here.
const resolvedThreadOpenNode = `{
  "id": 701, "version": 3, "text": "still not sure about this",
  "author": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
  "createdDate": 1757000000000, "updatedDate": 1757000000000,
  "severity": "NORMAL", "state": "OPEN", "threadResolved": true,
  "comments": []
}`

// Comment reports the node's OWN state; Comments reports the thread's.
//
// The difference is not cosmetic: `antler comment unresolve` refuses a comment
// that is already OPEN, so reading a resolved thread's open node as resolved
// would make the command refuse the one thing it was asked to do -- and
// `comment resolve` would report "already RESOLVED" for a comment that is not.
// Both readings are right for their own caller, which is why there are two.
func TestOneCommentReportsItsOwnStateNotItsThreads(t *testing.T) {
	a, _ := harness(t, resolvedThreadOpenNode)
	got, err := a.Comment(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 701)
	if err != nil {
		t.Fatal(err)
	}
	if got.Resolved {
		t.Error("the node's own state is OPEN, so Comment must not report it resolved")
	}
	if got.ID != 701 || got.Text == "" || got.Author.DisplayName == "" {
		t.Errorf("the comment came back without what the confirmation summary prints: %+v", got)
	}

	// And the other reading, from the same bytes, so the two cannot silently
	// converge on one answer.
	threaded := `{"values":[{"id":900003,"action":"COMMENTED","comment":` + resolvedThreadOpenNode + `}]}`
	b, _ := harness(t, threaded)
	cs, err := b.Comments(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "932", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !cs[0].Resolved {
		t.Error("a listing reports a node in a resolved thread as resolved; that reading must survive")
	}
}

// #87: a file-level anchor has no line and no lineType. The model must say
// "no line", not "line 0" -- an agent replying to :0 could anchor to a line
// that does not exist, and Bitbucket accepts a bad anchor silently.
func TestAFileLevelAnchorHasNoLine(t *testing.T) {
	a := decodeAnchor(map[string]any{
		"path": "src/grid.go", "diffType": "EFFECTIVE", "fileType": "TO", "orphaned": true,
		"fromHash": "aaa", "toHash": "bbb",
	})
	if a.Line != nil || a.LineTo != nil || a.LineType != "" {
		t.Fatalf("file-level anchor carries a line: %+v", a)
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), `"line"`) {
		t.Fatalf("--json emits a line for a file-level anchor: %s", raw)
	}
}

func TestALineAnchorStillCarriesItsLine(t *testing.T) {
	a := decodeAnchor(map[string]any{"path": "a.go", "line": float64(42), "lineType": "ADDED", "fileType": "TO"})
	if a.Line == nil || *a.Line != 42 {
		t.Fatalf("line lost: %+v", a)
	}
}

// A resolved thread's audit trail -- who closed it and when, and when the
// comment itself last changed -- is in the payload and was dropped. A
// consumer cannot recover any of it from what --json carried (#90).
func TestACommentCarriesWhoResolvedItAndWhen(t *testing.T) {
	c := (&Adapter{}).decodeComment(map[string]any{
		"id": float64(1), "text": "x", "state": "RESOLVED", "threadResolved": true,
		"createdDate": float64(1757000000000), "updatedDate": float64(1757000500000),
		"resolvedDate": float64(1757000400000),
		"resolver":     map[string]any{"name": "b.dev", "displayName": "B Dev"},
		"author":       map[string]any{"name": "a.dev", "displayName": "A Dev"},
	})
	if c.Updated.UnixMilli() != 1757000500000 || c.Resolver == nil || c.Resolver.Name != "b.dev" ||
		c.ResolvedAt == nil || c.ResolvedAt.UnixMilli() != 1757000400000 {
		t.Fatalf("audit fields lost: %+v", c)
	}
}

// An unresolved comment has no resolver and no resolvedDate, and those stay
// absent rather than becoming a zero user and the epoch -- absent has to
// stay distinguishable from empty.
func TestAnUnresolvedCommentCarriesNoResolver(t *testing.T) {
	c := (&Adapter{}).decodeComment(map[string]any{
		"id": float64(1), "text": "x", "state": "OPEN",
		"createdDate": float64(1757000000000), "updatedDate": float64(1757000000000),
		"author": map[string]any{"name": "a.dev"},
	})
	if c.Resolver != nil || c.ResolvedAt != nil {
		t.Fatalf("resolver invented for an open comment: %+v", c)
	}
}

// #91: notif needs every activity, not only the COMMENTED ones, because
// Bitbucket does not bump a pull request's updatedDate for a comment or a
// verdict -- so the stream is the only thing that can say when anything last
// happened. One fetch has to answer both questions, or every candidate row
// costs two requests to learn what one response already carried.
func TestActivitiesCarryEveryActionWithItsStamp(t *testing.T) {
	body := `{"values":[
	  {"id":1,"action":"APPROVED","createdDate":1757000200000,"user":{"name":"b.dev"}},
	  {"id":2,"action":"COMMENTED","createdDate":1757000100000,"user":{"name":"a.dev"},
	   "comment":{"id":501,"text":"x","createdDate":1757000100000,"author":{"name":"a.dev"},"comments":[]}},
	  {"id":3,"action":"RESCOPED","createdDate":1757000000000,"user":{"name":"a.dev"}}
	]}`
	a, requests := harness(t, body)
	acts, err := a.Activities(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"approved", "comment", "rescoped"}
	if len(acts) != len(want) {
		t.Fatalf("got %d activities, want %d", len(acts), len(want))
	}
	for i, k := range want {
		if acts[i].Kind != k {
			t.Fatalf("activity %d is %q, want %q", i, acts[i].Kind, k)
		}
	}
	if !acts[0].When.Equal(epochMS(float64(1757000200000))) {
		t.Fatalf("activity 0 stamped %v, want the approval's own createdDate", acts[0].When)
	}
	if acts[0].Actor.Name != "b.dev" {
		t.Fatalf("activity 0 actor is %q, want the user who acted", acts[0].Actor.Name)
	}
	if acts[1].Comment == nil || acts[1].Comment.ID != 501 {
		t.Fatal("the comment activity lost its comment")
	}
	if acts[0].Comment != nil || acts[2].Comment != nil {
		t.Fatal("a non-comment activity carries a comment")
	}
	if cs := forge.CommentsOf(acts); len(cs) != 1 {
		t.Fatalf("CommentsOf returned %d, want 1", len(cs))
	}
	// One request: notif asks once and derives both comments and baseline.
	if len(*requests) != 1 {
		t.Fatalf("Activities made %d requests, want 1", len(*requests))
	}
}

// An action nobody has mapped must still carry its stamp: the baseline is the
// question, and a rescope by a name this table has not met is still something
// that happened.
func TestAnUnknownActionIsStillAnActivity(t *testing.T) {
	a, _ := harness(t, `{"values":[{"id":1,"action":"AUTO_MERGE_CANCELLED","createdDate":1757000200000,"user":{"name":"a.dev"}}]}`)
	acts, err := a.Activities(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(acts) != 1 || acts[0].Kind != "other" {
		t.Fatalf("acts = %+v, want one activity of kind other", acts)
	}
}

// CommentsOf is what Comments is now made of, so a stream with no COMMENTED
// activity has to come back as [] rather than nil -- the contract
// TestCommentsWithNoThreadsIsAnEmptySliceNotNil already pins for the caller.
func TestCommentsOfWithNoCommentActivityIsAnEmptySliceNotNil(t *testing.T) {
	if cs := forge.CommentsOf([]forge.Activity{{Kind: "approved"}}); cs == nil {
		t.Fatal("CommentsOf returned nil, want an empty slice")
	}
}

// #246: the two facts a watcher needs were in the payload and dropped at
// decode. The field names are the corpus's own (tests/fixtures/replay/prcom),
// which was built from real recordings with keys kept verbatim.
func TestARescopeCarriesItsPushAndACommentItsAction(t *testing.T) {
	body := `{"values":[
	  {"id":3,"action":"RESCOPED","createdDate":1757000300000,"user":{"name":"a.dev"},
	   "fromHash":"ccc333","previousFromHash":"bbb222","toHash":"target-head","previousToHash":"target-head",
	   "added":{"commits":[{"id":"c1full","displayId":"c1"},{"id":"c2full","displayId":"c2"}],"total":2},
	   "removed":{"commits":[],"total":0}},
	  {"id":2,"action":"COMMENTED","commentAction":"ADDED","createdDate":1757000100000,"user":{"name":"a.dev"},
	   "comment":{"id":501,"text":"x","createdDate":1757000100000,"author":{"name":"a.dev"},"comments":[]}},
	  {"id":1,"action":"APPROVED","createdDate":1757000000000,"user":{"name":"b.dev"}}
	]}`
	a, _ := harness(t, body)
	acts, err := a.Activities(context.Background(), forge.ParseRepoRef("OTHER/repo-one"), "7", 100)
	if err != nil {
		t.Fatal(err)
	}
	p := acts[0].Push
	if p == nil || p.From != "bbb222" || p.To != "ccc333" {
		t.Fatalf("push = %+v, want from the old source head to the new one, never the target's", p)
	}
	if strings.Join(p.Added, ",") != "c1,c2" || p.Removed == nil || len(p.Removed) != 0 {
		t.Fatalf("push commits = %+v, want added [c1 c2] and removed []", p)
	}
	if acts[1].CommentAction != "added" {
		t.Fatalf("commentAction = %q, want the server's word lower-cased", acts[1].CommentAction)
	}
	if acts[2].Push != nil || acts[2].CommentAction != "" {
		t.Fatalf("an approval carries %+v; neither field belongs on it", acts[2])
	}
	raw, _ := json.Marshal(acts[2])
	if strings.Contains(string(raw), "push") || strings.Contains(string(raw), "commentAction") {
		t.Fatalf("an approval marshals %s; both fields must be absent, not empty", raw)
	}
}
