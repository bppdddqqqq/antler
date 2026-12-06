package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// One page of the feed in the shape Bitbucket Data Center was measured to
// send: a thread whose reply has no activity of its own, an approval, and a
// push. Stamps are a minute apart from 2026-10-09T10:00:00Z.
const activityPage = `{"isLastPage":true,"values":[
  {"id":4,"action":"RESCOPED","createdDate":1791540180000,"user":{"name":"a.dev","displayName":"A Dev"},
   "fromHash":"ccc333","previousFromHash":"bbb222",
   "added":{"commits":[{"displayId":"c1"},{"displayId":"c2"}]},"removed":{"commits":[]}},
  {"id":3,"action":"APPROVED","createdDate":1791540120000,"user":{"name":"b.dev","displayName":"B Dev"}},
  {"id":1,"action":"COMMENTED","commentAction":"ADDED","createdDate":1791540000000,"user":{"name":"a.dev","displayName":"A Dev"},
   "commentAnchor":{"path":"src/grid.go","line":42,"lineType":"ADDED","fileType":"TO"},
   "comment":{"id":501,"text":"why this way?\nsecond line","createdDate":1791540000000,"updatedDate":1791540000000,
     "author":{"name":"a.dev","displayName":"A Dev"},
     "comments":[{"id":502,"text":"because","createdDate":1791540060000,"updatedDate":1791540060000,
       "author":{"name":"b.dev","displayName":"B Dev"},"comments":[]}]}}
]}`

func activityHarness(t *testing.T, bodies ...string) (*modelHarness, *int) {
	t.Helper()
	n := 0
	h := newModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		body := bodies[min(n, len(bodies)-1)]
		n++
		if body == "" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	return h, &n
}

func TestActivityPrintsEveryEventOldestFirstAndTheCursor(t *testing.T) {
	h, _ := activityHarness(t, activityPage)
	out := h.run(t, prActivityRegistration(), "activity", "7")
	want := strings.Join([]string{
		"2026-10-09T10:00:00.000Z  A Dev  comment/added  #501 src/grid.go:42  why this way? second line",
		"2026-10-09T10:01:00.000Z  B Dev  comment/replied  #502  because",
		"2026-10-09T10:02:00.000Z  B Dev  approved",
		"2026-10-09T10:03:00.000Z  A Dev  rescoped  c1 c2",
		"cursor: 2026-10-09T10:03:00.000Z",
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestActivitySinceIsExclusiveAndAnEmptyAnswerHandsTheCursorBack(t *testing.T) {
	h, _ := activityHarness(t, activityPage)
	out := h.run(t, prActivityRegistration(), "activity", "7", "--since", "2026-10-09T10:01:00.000Z")
	if strings.Contains(out, "replied") || !strings.Contains(out, "approved") {
		t.Fatalf("--since must drop the event stamped at it and keep the ones after:\n%s", out)
	}

	h, _ = activityHarness(t, activityPage)
	out = h.run(t, prActivityRegistration(), "activity", "7", "--since", "2026-10-09T10:03:00.000Z", "--json")
	var doc struct {
		Events []forge.Activity `json:"events"`
		Cursor string           `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("--json did not decode: %v\n%s", err, out)
	}
	if doc.Events == nil || len(doc.Events) != 0 || doc.Cursor != "2026-10-09T10:03:00.000Z" {
		t.Fatalf("got %+v, want no events and the cursor passed in", doc)
	}
	if !strings.Contains(out, `"events": []`) {
		t.Fatalf("an empty feed must marshal as [], not null:\n%s", out)
	}
}

func TestActivityJSONCarriesTheModelsNewFields(t *testing.T) {
	h, _ := activityHarness(t, activityPage)
	out := h.run(t, prActivityRegistration(), "activity", "7", "--json")
	var doc struct {
		Events []forge.Activity `json:"events"`
		Cursor string           `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) != 4 || doc.Events[1].CommentAction != "replied" || doc.Events[3].Push == nil ||
		strings.Join(doc.Events[3].Push.Added, ",") != "c1,c2" {
		t.Fatalf("events = %+v", doc.Events)
	}
}

func TestABadCursorIsRefusedBeforeAnyRequest(t *testing.T) {
	h, asked := activityHarness(t, activityPage)
	err := h.try(prActivityRegistration(), "activity", "7", "--since", "yesterday")
	if err == nil || !strings.Contains(err.Error(), "not a cursor") {
		t.Fatalf("err = %v, want the cursor refused by name", err)
	}
	if *asked != 0 {
		t.Fatalf("%d requests were sent for a command that was refused", *asked)
	}
}

func TestFollowRefusesAnIntervalBelowTheFloor(t *testing.T) {
	h, asked := activityHarness(t, activityPage)
	err := h.try(prActivityRegistration(), "activity", "7", "--follow", "--interval", "5s")
	if err == nil || !strings.Contains(err.Error(), "floor") {
		t.Fatalf("err = %v, want the interval refused", err)
	}
	if *asked != 0 {
		t.Fatalf("%d requests were sent for a command that was refused", *asked)
	}
}

// Two polls, the second returning one new event on top of what the first
// saw, then a merge: --follow must print each event once, keep going past a
// failed poll, and stop by itself at the merge.
func TestFollowPrintsOnlyWhatIsNewAndStopsAtTheMerge(t *testing.T) {
	second := strings.Replace(activityPage, `"values":[`, `"values":[
  {"id":5,"action":"APPROVED","createdDate":1791540240000,"user":{"name":"c.dev","displayName":"C Dev"}},`, 1)
	third := strings.Replace(second, `"values":[`, `"values":[
  {"id":6,"action":"MERGED","createdDate":1791540300000,"user":{"name":"c.dev","displayName":"C Dev"}},`, 1)
	h, asked := activityHarness(t, activityPage, "", second, third)
	waits := 0
	h.env.activityWait = func(context.Context, time.Duration) error {
		waits++
		if waits > 5 {
			return errors.New("the loop did not stop at the merge")
		}
		return nil
	}
	out := h.run(t, prActivityRegistration(), "activity", "7", "--follow", "--since", "2026-10-09T10:02:00.000Z", "--json")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var kinds []string
	for _, l := range lines {
		var ev forge.Activity
		if err := json.Unmarshal([]byte(l), &ev); err != nil {
			t.Fatalf("line %q is not one JSON event: %v", l, err)
		}
		kinds = append(kinds, ev.Kind+"@"+ev.Actor.Name)
	}
	if got := strings.Join(kinds, " "); got != "rescoped@a.dev approved@c.dev merged@c.dev" {
		t.Fatalf("events = %s, want each new event once", got)
	}
	if *asked != 4 || waits != 3 {
		t.Fatalf("asked %d times and waited %d, want four polls (one failed) and three waits", *asked, waits)
	}
	if !strings.Contains(h.stderr.String(), "poll failed") {
		t.Fatalf("the failed poll said nothing on stderr: %q", h.stderr.String())
	}
}

func TestFollowsFirstFailureEndsTheCommand(t *testing.T) {
	h, _ := activityHarness(t, "")
	h.env.activityWait = func(context.Context, time.Duration) error { return errors.New("waited after a first failure") }
	if err := h.try(prActivityRegistration(), "activity", "7", "--follow"); err == nil || strings.Contains(err.Error(), "waited") {
		t.Fatalf("err = %v, want the first poll's own failure", err)
	}
}

// A host that keeps no feed is refused by name, before a request.
func TestActivityOnAHostWithNoFeedIsRefusedByName(t *testing.T) {
	for _, kind := range []string{"gitlab", "github"} {
		t.Run(kind, func(t *testing.T) {
			h := newCodeListHarness(t, kind, []string{"acme/widgets"})
			lh := &listHarness{env: h.env, stdout: h.stdout, stderr: h.stderr}
			err := lh.run(t, prActivityRegistration(), "activity", "7")
			if err == nil || !strings.Contains(err.Error(), "no activity feed") {
				t.Fatalf("err = %v, want a refusal naming the missing feed", err)
			}
			if len(h.asked) != 0 {
				t.Fatalf("asked %v, want nothing", h.asked)
			}
		})
	}
}

// A follower is an agent or a script, and a seen mark is what its human has
// read. The env claims a terminal, which is the one thing the mark gate
// checks, so a mark written by mistake would land rather than be gated.
func TestActivityLeavesTheStateFileAlone(t *testing.T) {
	state := filepath.Join(t.TempDir(), "seen.json")
	before := []byte(`{"version":2,"seen":{"test-code:OTHER/repo-one#7":1}}` + "\n")
	if err := os.WriteFile(state, before, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_STATE", state)
	h, _ := activityHarness(t, activityPage)
	h.env.IsTTY = true
	h.run(t, prActivityRegistration(), "activity", "7")
	after, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("state file changed:\nbefore %s\nafter  %s", before, after)
	}
}

// --follow never returns, so MCP must neither offer it nor accept it -- the
// read without it is a tool like any other.
func TestFollowIsNotAnMCPParameter(t *testing.T) {
	var found bool
	for _, tool := range mcpTools(config.Builtin()) {
		if tool.Name != "antler_pr_activity" {
			continue
		}
		found = true
		props, _ := tool.InputSchema["properties"].(map[string]any)
		if _, ok := props["follow"]; ok {
			t.Error("antler_pr_activity offers follow")
		}
		if _, ok := props["since"]; !ok {
			t.Error("antler_pr_activity lost since")
		}
	}
	if !found {
		t.Fatal("antler_pr_activity is not a tool")
	}
	if _, err := mcpArgv("antler_pr_activity", map[string]any{"id": "7", "follow": true}); err == nil {
		t.Fatal("a call naming follow built an argv")
	}
}
