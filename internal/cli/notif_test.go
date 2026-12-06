package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// TestNotifFetchOneAsksOnlyForTheThreeFieldsItReads pins the watched-issue
// refresh's actual request, not just what the adapter method returns.
//
// This is the wiring the plain adapter test (jirav2's
// TestIssueWithFieldsAsksOnlyForWhatItIsGiven) cannot see: that test proves
// IssueWithFields itself is narrow, but notifFetchOneAs could still reach
// Issue instead -- as it once did, widening every watched-issue refresh from
// three fields to Issue's full eighteen-field baseline, unnoticed by every
// other test in this package or dev/parity.py (there is no live-fetch notif
// case; see task-11-report.md). Driving notifFetchOneAs itself against a real
// HTTP server and reading back the query string it actually sent is what
// closes that gap.
func TestNotifFetchOneAsksOnlyForTheThreeFieldsItReads(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
		  "key": "ABC-1",
		  "fields": {
		    "summary": "It broke",
		    "status": {"name": "In Progress"},
		    "updated": "2026-09-19T10:00:00.000+0000"
		  }
		}`)
	}))
	t.Cleanup(srv.Close)

	env := notifIssueTestEnv(t, srv)
	// The key is the one loadState's migration makes of a v1 "jira:ABC-1":
	// a watch list written before phase 2 reaches this function already
	// naming its source. A v1 key handed in raw names a source called
	// "jira", which nothing binds, and is skipped rather than read from the
	// acting tracker (ruling 15) -- the same reading that refreshed another
	// server's entity under a watched ref.
	row := env.notifFetchOneAs(context.Background(), "house-jira:ABC-1", env.notifLogins("me"))
	if row == nil {
		t.Fatal("notifFetchOneAs returned nil, want a row")
	}
	if row.key != "house-jira:ABC-1" || row.title != "It broke" {
		t.Fatalf("row = %+v", row)
	}
	if len(queries) != 1 {
		t.Fatalf("requests made = %d, want exactly 1: %v", len(queries), queries)
	}
	q, err := url.ParseQuery(queries[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := q.Get("fields"); got != "summary,status,updated" {
		t.Fatalf("fields = %q, want exactly the narrow list notifIssueRow reads -- "+
			"a wider one means the watched-issue refresh regressed back onto Issue's "+
			"full baseline", got)
	}
}

// notifIssueTestEnv builds an Env whose issues role resolves to a real
// jirav2.Adapter pointed at srv, the same seam rail 11's own test
// (write_pr_edit_test.go) and TestIssueFieldsNamesEveryFieldItLists use for a
// request that itself is the thing under test.
func notifIssueTestEnv(t *testing.T, srv *httptest.Server) *Env {
	t.Helper()
	host := strings.TrimPrefix(srv.URL, "http://")
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{
	  "targets": [{"name": "jira", "host": %q, "credentialKey": "svc", "kind": "jira"}]
	}`, host)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := cfg.Resolution.Source(config.RoleIssues); ok {
		s.Host, s.CredentialKey = host, "svc"
		cfg.Resolution.Roles[config.RoleIssues] = s
	}
	var out, errOut bytes.Buffer
	return &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: &out, Stderr: &errOut,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
}

// #91, measured on a real pull request (reads C3, 2026-09-21): its
// updatedDate said 14:57:48 while its newest comment was posted at 16:34:52.
// The server does not bump updatedDate for a comment or a verdict, so a row
// commented on all afternoon still read as quiet since morning.
//
// For a row THEY owe, quiet runs from the newest activity by anyone: their
// silence started when the last thing happened. For a row I owe, quiet runs
// from the newest activity that is not mine: my own last move cannot make
// their question fresher.
func TestQuietBaselineIsTheNewestRelevantActivity(t *testing.T) {
	now := int64(2_000_000)
	seen := map[string]int64{"k": 1_500_000}
	stale := map[string]int64{"them": 100, "me": 100}
	mk := func(ball string, updated, newest, newestNotMine int64) *notifRow {
		return &notifRow{key: "k", kind: "pr", ball: ball, updated: updated,
			newest: newest, newestNotMine: newestNotMine, doc: newOrdered()}
	}
	// updated says quiet for 1,000,000 ms; a comment 200 ms ago says not quiet.
	them := mk("them", 1_000_000, now-200, now-200)
	if got := notifWaiting([]*notifRow{them}, seen, nil, now, stale); len(got) != 0 {
		t.Fatalf("a PR commented on 200ms ago is reported as waiting: quiet=%d", got[0].quiet)
	}
	// I owe: my own comment does not reset the clock; theirs does. Both
	// stamps sit BELOW the mark here, because a row whose activity outruns
	// the mark has moved and belongs in the change list -- which is the skip
	// the first case exercises. What is under test here is which of the two
	// stamps the quiet is measured from, so the row has to be one the skip
	// leaves alone.
	me := mk("me", 1_000_000, 1_400_000, 1_200_000)
	got := notifWaiting([]*notifRow{me}, seen, nil, now, stale)
	if len(got) != 1 || got[0].quiet != 800_000 {
		t.Fatalf("want quiet=800000 from their last move, got %+v", got)
	}
	// A forge with no activity stream leaves both at zero, and the row is
	// measured from updatedDate exactly as it always was.
	none := mk("them", 1_000_000, 0, 0)
	got = notifWaiting([]*notifRow{none}, seen, nil, now, stale)
	if len(got) != 1 || got[0].quiet != 1_000_000 {
		t.Fatalf("without an activity stream quiet must still come off updated, got %+v", got)
	}
}

// The skip that keeps a moved row out of the waiting report reads the same
// clock the quiet does. Without it a pull request whose only news is a comment
// is judged against a stamp the server never bumped: it is not in the change
// list because updated did not move, and it is not waiting either -- so it
// would be reported nowhere at all.
func TestARowWhoseOnlyNewsIsAnActivityIsNotWaiting(t *testing.T) {
	now := int64(2_000_000)
	seen := map[string]int64{"k": 1_500_000}
	stale := map[string]int64{"them": 100, "me": 100}
	r := &notifRow{key: "k", kind: "pr", ball: "them", updated: 1_000_000,
		newest: 1_900_000, newestNotMine: 1_900_000, doc: newOrdered()}
	if got := notifWaiting([]*notifRow{r}, seen, nil, now, stale); len(got) != 0 {
		t.Fatalf("a row whose activity is newer than the mark is reported as waiting: %+v", got)
	}
}

// The whole command over a replayed corpus, because the unit above grades the
// rule and not the wiring: the fetch, the ball, the document key and the
// threads all have to line up for a real report to change.
//
// tests/fixtures/replay/notif-wait-quietclock/ is tests/fixtures/replay/notif-wait/
// with one COMMENTED activity added to each of two pull requests, each stamped
// AFTER the listing's own updatedDate for that pull request -- which is
// precisely what Bitbucket does and what #91 is about. Nothing else differs.
func TestTheQuietClockFollowsTheActivityFeedEndToEnd(t *testing.T) {
	// The same far-future marks notif_golden_test.go seeds, so every row is
	// already seen and the waiting half of the report is what is graded.
	const allSeen = `{"version":2,"seen":{` +
		`"example-code:OTHER/repo-one#932":9999999999999,` +
		`"example-code:OTHER/repo-two#112":9999999999999,` +
		`"example-code:OTHER/repo-one#936":9999999999999},"watch":[],"ping":{}}`
	path := filepath.Join(t.TempDir(), "seen.json")
	if err := os.WriteFile(path, []byte(allSeen), 0o600); err != nil {
		t.Fatal(err)
	}
	before := time.Now().UnixMilli()
	out, code := listRun(t, "notif-wait-quietclock", path, "log", "-n", "5", "--json")
	after := time.Now().UnixMilli()
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var doc struct {
		Waiting []struct {
			Key      string   `json:"key"`
			Updated  string   `json:"updated"`
			Activity string   `json:"activity"`
			QuietMS  int64    `json:"quiet_ms"`
			Notes    []string `json:"notes"`
		} `json:"waiting"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	rows := map[string]int{}
	for i, r := range doc.Waiting {
		rows[r.Key] = i
	}
	// The stamps the fixture carries, named here so a failure says which one
	// the report reached for.
	const (
		pr932Comment = 1789045781102 // mine, and the newest thing on it
		pr936Comment = 1789045999999 // mine, newer than anything else on it
		pr936Theirs  = 1788948865450 // the newest activity that is not mine
	)
	them, ok := rows["example-code:OTHER/repo-one#932"]
	if !ok {
		t.Fatalf("the pull request others owe is missing from the waiting report:\n%s", out)
	}
	r := doc.Waiting[them]
	// The document carries ISO 8601; the clock below is epoch milliseconds.
	updated := parseISOMillis(r.Updated)
	if got := parseISOMillis(r.Activity); got != pr932Comment {
		t.Fatalf("932 activity = %s, want the comment's own stamp %d", r.Activity, pr932Comment)
	}
	assertQuietFrom(t, "932", r.QuietMS, pr932Comment, before, after)
	if r.QuietMS >= after-updated {
		t.Fatalf("932 quiet %d is still measured from updatedDate %d", r.QuietMS, updated)
	}
	// The threads come out of the activities notifBaselines already fetched,
	// so a note that could only have been read from them proves the reuse.
	if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "thread") {
		t.Fatalf("932 notes = %v, want the unanswered thread read out of the same fetch", r.Notes)
	}

	mine, ok := rows["example-code:OTHER/repo-one#936"]
	if !ok {
		t.Fatalf("the pull request I owe is missing from the waiting report:\n%s", out)
	}
	r = doc.Waiting[mine]
	if got := parseISOMillis(r.Activity); got != pr936Comment {
		t.Fatalf("936 activity = %s, want the newest stamp of any actor %d", r.Activity, pr936Comment)
	}
	// My own comment is the newest thing on it and must not shorten how long
	// they have been waiting on me.
	assertQuietFrom(t, "936", r.QuietMS, pr936Theirs, before, after)
}

// assertQuietFrom checks a quiet reading was measured from one stamp, allowing
// only for the wall clock moving during the run.
func assertQuietFrom(t *testing.T, label string, quiet, baseline, before, after int64) {
	t.Helper()
	if quiet < before-baseline || quiet > after-baseline {
		t.Fatalf("%s quiet = %d, want it measured from %d (between %d and %d)",
			label, quiet, baseline, before-baseline, after-baseline)
	}
}

// A row the change list claims on its ACTIVITY has to be markable on the same
// clock, or --seen cannot discharge it: the mark would be written from the
// server's own stamp, the next run would read the activity again, and the row
// would be reported as UPD for ever with nothing the user could do about it
// short of somebody pushing to the pull request.
//
// Driven through the command twice over the same corpus rather than by
// asserting on the state file alone, because what is being pinned is that the
// second run agrees with what the first one wrote.
func TestSeenDischargesARowTheActivityClockClaimed(t *testing.T) {
	// The mark is seeded at each pull request's own updatedDate, which is
	// where a --seen run before this change would have left it.
	const marks = `{"version":2,"seen":{` +
		`"example-code:OTHER/repo-one#932":1788945781102,` +
		`"example-code:OTHER/repo-two#112":1788876361110,` +
		`"example-code:OTHER/repo-one#936":1788787514853},"watch":[],"ping":{}}`
	path := filepath.Join(t.TempDir(), "seen.json")
	if err := os.WriteFile(path, []byte(marks), 0o600); err != nil {
		t.Fatal(err)
	}
	const key = "example-code:OTHER/repo-one#932"

	// It is UPD to begin with: the fixture's comment is newer than the stamp
	// the mark was seeded from. Without this the test would pass on a report
	// that never claimed the row at all.
	if got := notifChangedKeys(t, path, "log", "-n", "5", "--json"); !got[key] {
		t.Fatalf("the row is not in the change list to begin with; this test proves nothing: %v", got)
	}
	if _, code := listRun(t, "notif-wait-quietclock", path, "log", "-n", "5", "--seen"); code != 0 {
		t.Fatalf("--seen exited %d", code)
	}
	if got := notifChangedKeys(t, path, "log", "-n", "5", "--json"); got[key] {
		t.Fatalf("--seen did not discharge a row the activity clock claimed: %v", got)
	}
}

// notifChangedKeys runs the report over the quiet-clock corpus and returns the
// keys in its change list.
func notifChangedKeys(t *testing.T, statePath string, argv ...string) map[string]bool {
	t.Helper()
	out, code := listRun(t, "notif-wait-quietclock", statePath, argv...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var doc struct {
		Changed []struct {
			Key string `json:"key"`
		} `json:"changed"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	keys := map[string]bool{}
	for _, r := range doc.Changed {
		keys[r.Key] = true
	}
	return keys
}

// TestAnIssueRowIsLabelledByItsOwnTrackersKind pins what a worklist row's
// "kind" says. The builder was written when Jira was the only tracker and
// hard-coded "jira", so a GitLab or GitHub issue read through `log --json`
// announced itself as Jira's. The label is the source's own kind -- the word
// the profile and every settings section already use -- which leaves Jira's
// bytes as they were. The row's internal kind is the same word: nothing reads
// it but a comparison against "pr".
func TestAnIssueRowIsLabelledByItsOwnTrackersKind(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	env := notifIssueTestEnv(t, srv)
	for _, kind := range []string{"jira", "gitlab", "github"} {
		src := config.Source{Name: "src-" + kind, Kind: kind}
		row := env.notifIssueRow(src, tracker.Issue{Key: "ABC-1", Summary: "s"})
		raw, err := json.Marshal(row.doc)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["kind"] != kind || row.kind != kind {
			t.Errorf("%s: json kind = %v, row kind = %q", kind, got["kind"], row.kind)
		}
	}
}
