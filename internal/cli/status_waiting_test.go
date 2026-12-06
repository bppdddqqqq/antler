package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

const waitT0 = int64(1_700_000_000_000)

// waitingRoutes is one repository with four open pull requests:
//
//	#1 mine                               -> "my open pull requests"
//	#2 I review, have said nothing        -> "reviews waiting on me"
//	#3 I review, have approved            -> "reviewed, waiting on them"
//	#4 somebody else's, I am no reviewer  -> no section, no request
//
// #1's activity feed answers 500, which must degrade to updated.
func waitingRoutes(me string) map[string]http.HandlerFunc {
	pr := func(id int, author string, reviewers string) string {
		return fmt.Sprintf(`{"id":%d,"title":"PR %d","state":"OPEN","updatedDate":%d,
		  "author":{"user":{"name":%q}},"reviewers":[%s],
		  "fromRef":{"displayId":"feature/%d"},"toRef":{"displayId":"master"},
		  "links":{"self":[{"href":"https://code.example.invalid/pr/%d"}]}}`,
			id, id, waitT0, author, reviewers, id, id)
	}
	rev := func(name, status string) string {
		return fmt.Sprintf(`{"user":{"name":%q},"status":%q}`, name, status)
	}
	listing := fmt.Sprintf(`{"values":[%s,%s,%s,%s],"isLastPage":true}`,
		pr(1, me, rev("other.reviewer", "UNAPPROVED")),
		pr(2, "author.two", rev(me, "UNAPPROVED")),
		pr(3, "author.three", rev(me, "APPROVED")),
		pr(4, "author.four", rev("other.reviewer", "UNAPPROVED")))
	acts := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }
	}
	base := "GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests"
	return map[string]http.HandlerFunc{
		"GET /rest/api/1.0/projects": acts(`{"values":[]}`),
		base:                         acts(listing),
		base + "/1/activities": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"errors":[]}`, http.StatusInternalServerError)
		},
		// #2 waits on me: my own later comment must not move since.
		base + "/2/activities": acts(fmt.Sprintf(`{"values":[
		  {"createdDate":%d,"user":{"name":%q},"action":"UPDATED"},
		  {"createdDate":%d,"user":{"name":"author.two"},"action":"UPDATED"}]}`,
			waitT0+4000, me, waitT0+2000)),
		// #3 waits on them: newest activity is theirs at +3000.
		base + "/3/activities": acts(fmt.Sprintf(`{"values":[
		  {"createdDate":%d,"user":{"name":"author.three"},"action":"UPDATED"}]}`, waitT0+3000)),
		base + "/4/activities": acts(`{"values":[]}`),
	}
}

// waitingHarness serves waitingRoutes. The routes name the harness's own
// login, which exists only once the harness does, so the map is filled after:
// the server reads the same map on every request.
func waitingHarness(t *testing.T) *writeHarness {
	t.Helper()
	routes := map[string]http.HandlerFunc{}
	h := newWriteHarness(t, routes)
	for k, v := range waitingRoutes(h.me) {
		routes[k] = v
	}
	answerIssues(t, h, routes)
	return h
}

func activityRequests(h *writeHarness) []recordedRequest {
	var got []recordedRequest
	for _, r := range h.requests {
		if strings.HasSuffix(r.Path, "/activities") {
			got = append(got, r)
		}
	}
	return got
}

// waitingKey mints a row key the way status does, so the test does not spell
// the harness's source name.
func waitingKey(t *testing.T, h *writeHarness) func(id int) string {
	t.Helper()
	src, err := h.env.codeSource()
	if err != nil {
		t.Fatal(err)
	}
	return func(id int) string { return prRefKey(src, "PROJ/repo-one", int64(id)) }
}

// waitingState writes a state file with a ping on #2 and #3 and a watch on
// #3 and on a pull request no section lists, and points ANTLER_STATE at it --
// without this the run would read the developer's own ledger.
func waitingState(t *testing.T, h *writeHarness) string {
	t.Helper()
	key := waitingKey(t, h)
	path := filepath.Join(t.TempDir(), "seen.json")
	body := fmt.Sprintf(`{"version":2,"seen":{},"watch":[%q,%q],"ping":{%q:%d,%q:%d}}`,
		key(3), key(99), key(2), waitT0+9000, key(3), waitT0+1000)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_STATE", path)
	return path
}

func TestStatusWaitingAsksOneActivityPageForEachRowItShows(t *testing.T) {
	h := waitingHarness(t)
	waitingState(t, h)
	if err := h.run(t, statusRegistration(), "status", "--waiting", "--json"); err != nil {
		t.Fatalf("status --waiting: %v\n%s", err, h.stderr)
	}
	base := "/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/"
	seen := map[string]int{}
	for _, r := range activityRequests(h) {
		seen[r.Path]++
		if r.Query.Get("limit") != "100" {
			t.Fatalf("%s asked with limit=%q, want 100", r.Path, r.Query.Get("limit"))
		}
	}
	want := map[string]int{base + "1/activities": 1, base + "2/activities": 1, base + "3/activities": 1}
	if len(seen) != len(want) {
		t.Fatalf("activity requests = %v, want exactly %v (#4 is in no section)", seen, want)
	}
	for p, n := range want {
		if seen[p] != n {
			t.Fatalf("activity requests = %v, want exactly %v", seen, want)
		}
	}
}

func TestStatusWithoutWaitingAsksNoActivityAndAddsNothing(t *testing.T) {
	h := waitingHarness(t)
	waitingState(t, h)
	if err := h.run(t, statusRegistration(), "status", "--json"); err != nil {
		t.Fatalf("status: %v\n%s", err, h.stderr)
	}
	if got := activityRequests(h); len(got) != 0 {
		t.Fatalf("activity requests = %d, want 0 without --waiting", len(got))
	}
	out := h.stdout.String()
	if strings.Contains(out, `"waiting"`) || strings.Contains(out, "reviewed, waiting on them") {
		t.Fatalf("plain status carries --waiting output:\n%s", out)
	}
}

func TestStatusWaitingFillsEachRow(t *testing.T) {
	h := waitingHarness(t)
	waitingState(t, h)
	if err := h.run(t, statusRegistration(), "status", "--waiting", "--json"); err != nil {
		t.Fatalf("status --waiting: %v\n%s", err, h.stderr)
	}
	var sections []statusSection
	if err := json.Unmarshal(h.stdout.Bytes(), &sections); err != nil {
		t.Fatalf("decode: %v\n%s", err, h.stdout)
	}
	rows := map[string]statusRow{}
	where := map[string]string{}
	for _, s := range sections {
		for _, r := range s.Rows {
			rows[r.Key] = r
			where[r.Key] = s.Title
		}
	}
	key := waitingKey(t, h)

	if where[key(3)] != "reviewed, waiting on them" {
		t.Fatalf("#3 is in %q, want \"reviewed, waiting on them\"; sections: %+v", where[key(3)], sections)
	}
	if _, ok := rows[key(4)]; ok {
		t.Fatalf("#4 (not mine, not a reviewer) was listed in %q", where[key(4)])
	}
	if w := rows[key(99)]; where[key(99)] != "watched" || w.Waiting != nil {
		t.Fatalf("watched #99: section %q, waiting %+v; want watched with no waiting", where[key(99)], w.Waiting)
	}
	for _, s := range sections {
		if s.Title == "watched" {
			for _, r := range s.Rows {
				if r.Key == key(3) {
					t.Fatal("#3 is printed again under watched")
				}
			}
		}
	}

	cases := []struct {
		id                        int
		on                        string
		since, pinged, staleAfter int64
	}{
		{1, "them", waitT0, 0, 48 * 3600000},                    // fetch failed: updated
		{2, "me", waitT0 + 2000, waitT0 + 9000, 24 * 3600000},   // theirs, not mine; ping ignored
		{3, "them", waitT0 + 3000, waitT0 + 1000, 48 * 3600000}, // activity beats an earlier ping
	}
	for _, c := range cases {
		w := rows[key(c.id)].Waiting
		if w == nil {
			t.Fatalf("#%d has no waiting object", c.id)
		}
		if w.On != c.on || w.SinceMs != c.since || w.PingedMs != c.pinged || w.StaleAfterMs != c.staleAfter {
			t.Fatalf("#%d waiting = %+v, want on=%s since=%d pinged=%d staleAfter=%d",
				c.id, *w, c.on, c.since, c.pinged, c.staleAfter)
		}
		if w.QuietMs <= 0 {
			t.Fatalf("#%d quietMs = %d, want > 0", c.id, w.QuietMs)
		}
	}
}

// A code host with no activity feed costs nothing and falls back to updated.
func TestStatusWaitingForWithNoReaderUsesUpdated(t *testing.T) {
	pr := forge.PullRequest{ID: 7, Updated: time.UnixMilli(waitT0)}
	w := statusWaitingFor(context.Background(), nil, forge.RepoRef{}, pr, "them", "author", "me", 0, waitT0+1000, 5)
	if w.SinceMs != waitT0 || w.QuietMs != 1000 || w.StaleAfterMs != 5 || w.Who != "author" {
		t.Fatalf("waiting = %+v", *w)
	}
}

func TestStatusWaitingTextShowsTheSectionAndTheQuiet(t *testing.T) {
	h := waitingHarness(t)
	waitingState(t, h)
	if err := h.run(t, statusRegistration(), "status", "--waiting"); err != nil {
		t.Fatalf("status --waiting: %v\n%s", err, h.stderr)
	}
	out := h.stdout.String()
	if !strings.Contains(out, "\nreviewed, waiting on them\n") {
		t.Fatalf("no \"reviewed, waiting on them\" heading:\n%s", out)
	}
	if strings.Count(out, " · quiet ") != 3 {
		t.Fatalf("want \" · quiet \" on the three PR rows:\n%s", out)
	}

	h2 := waitingHarness(t)
	waitingState(t, h2)
	if err := h2.run(t, statusRegistration(), "status"); err != nil {
		t.Fatalf("status: %v\n%s", err, h2.stderr)
	}
	if strings.Contains(h2.stdout.String(), "quiet") {
		t.Fatalf("plain status prints a quiet time:\n%s", h2.stdout)
	}
}

// status --waiting reads the ping ledger and still writes nothing: not the
// seen marks, and not the prune `antler log` would make of a ping whose pull
// request has moved since. Run under a terminal (listRun), the one condition
// under which a stray write would actually land.
func TestStatusWaitingNeverWritesState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	before := `{"version":2,"seen":{"example-code:OTHER/repo-one#932":1},"watch":[],"ping":{"example-code:OTHER/repo-one#932":1}}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := listRun(t, "notif", path, "status", "--waiting", "-n", "5")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out, "PR #932") {
		t.Fatalf("the fixture served no #932 row, so the ping could not be pruned:\n%s", out)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Fatalf("status --waiting rewrote the state file:\n before %s\n after  %s", before, after)
	}
}

// A time in --json is ISO 8601 whichever command printed it. status wrote its
// row's updated and its waiting object's since and pinged as epoch numbers, so
// a reader of one command's output could not reuse the parser it wrote for
// another's. Durations (quietMs, staleAfterMs) stay numbers.
func TestStatusJSONWritesItsTimesAsISO8601(t *testing.T) {
	h := waitingHarness(t)
	waitingState(t, h)
	if err := h.run(t, statusRegistration(), "status", "--waiting", "--json"); err != nil {
		t.Fatalf("status --waiting: %v\n%s", err, h.stderr)
	}
	var raw []struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v\n%s", err, h.stdout)
	}
	checked := 0
	for _, s := range raw {
		for _, r := range s.Rows {
			// A watched row the server was never asked about has no stamp:
			// null, where it was 0 and read as 1970.
			if u, isStr := r["updated"].(string); r["updated"] != nil && (!isStr || parseISOMillis(u) == 0) {
				t.Errorf("row %v: updated = %#v, want an ISO 8601 string", r["key"], r["updated"])
			}
			w, ok := r["waiting"].(map[string]any)
			if !ok {
				continue
			}
			checked++
			for _, gone := range []string{"sinceMs", "pingedMs"} {
				if _, has := w[gone]; has {
					t.Errorf("row %v: waiting still carries %s", r["key"], gone)
				}
			}
			if since, ok := w["since"].(string); !ok || parseISOMillis(since) == 0 {
				t.Errorf("row %v: since = %#v", r["key"], w["since"])
			}
			if _, ok := w["quietMs"].(float64); !ok {
				t.Errorf("row %v: quietMs = %#v, want a number of milliseconds", r["key"], w["quietMs"])
			}
		}
	}
	if checked == 0 {
		t.Fatal("no row carried a waiting object to check")
	}
}
