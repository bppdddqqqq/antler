package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rowFor decodes out as the --json shape ([]statusSection) and returns the
// JSON of the row whose key matches, so a test can assert on one row's badge
// without hand-parsing the whole report.
func rowFor(t *testing.T, out, key string) string {
	t.Helper()
	var sections []statusSection
	if err := json.Unmarshal([]byte(out), &sections); err != nil {
		t.Fatalf("status --json did not decode: %v\noutput: %s", err, out)
	}
	for _, s := range sections {
		for _, r := range s.Rows {
			if r.Key == key {
				b, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
		}
	}
	t.Fatalf("no row with key %q in:\n%s", key, out)
	return ""
}

func statusRun(t *testing.T, replay, statePath string, argv ...string) (string, int) {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", statePath)
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "log"))
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))
	var out, errOut bytes.Buffer
	code := Execute(argv, &out, &errOut)
	return out.String() + dropSeamNotice(errOut.String()), code
}

// status is a list of lists, so it badges and NEVER marks: a list says a thing
// moved, opening it says you read it. If it marked what it printed, one run
// would empty `antler log` for good.
//
// Asserted on the bytes of the file rather than on the absence of a call,
// because the absence of a call is exactly what a later edit adds back.
//
// Driven through listRun, which says isTTY TRUE. That is not incidental:
// MarkSeen is a no-op without a terminal, so under statusRun this assertion
// passed with a stray MarkSeen planted in runStatus -- it could not observe
// the property it names. See list_marks_test.go.
func TestStatusNeverWritesState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seen.json")
	before := `{"version":2,"seen":{"example-code:OTHER/repo-one#932":1},"watch":[],"ping":{}}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := listRun(t, "notif", path, "status", "-n", "5")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Fatalf("status rewrote the state file:\n before %s\n after  %s", before, after)
	}
}

// C1: status badged every row NEW against a v1 ledger because badgeAll read
// the file itself instead of through loadState, the one place migration
// happens. A v1 mark for a PR the fixture lists must badge that row as read.
func TestStatusHonoursAV1Ledger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	v1 := `{"version":1,"seen":{"pr:OTHER/repo-one/932":9999999999999},"watch":[],"ping":{}}`
	if err := os.WriteFile(path, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	// -n 5 matches the limit the "notif" fixture was recorded against
	// (maxResults=5, limit=5) -- the default of 20 asks for a request this
	// replay directory has no recording for, and status now exits non-zero
	// for a section it could not read.
	out, code := statusRun(t, "notif", path, "status", "-n", "5", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if strings.Contains(rowFor(t, out, "example-code:OTHER/repo-one#932"), `"badge":"NEW"`) {
		t.Fatalf("a PR marked seen in the v1 ledger badges NEW:\n%s", out)
	}
	after, _ := os.ReadFile(path)
	if string(after) != v1 {
		t.Fatal("status rewrote the ledger; a read never saves")
	}
}

// status reports something real off the corpus, so the no-write assertion above
// is not passing because status did nothing at all.
func TestStatusReportsTheRolesThisOrganisationFills(t *testing.T) {
	out, code := statusRun(t, "notif", filepath.Join(t.TempDir(), "seen.json"), "status", "-n", "5")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{"my open issues", "my open pull requests", "antler log"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not carry %q:\n%s", want, out)
		}
	}
}

// C2: statusWatched printed a raw state key as its own label and repeated a
// row a section above had already shown. A watched PR the "my open pull
// requests" listing already carries must not print a second time under
// "watched", and a watched issue that listing never touched must -- labeled
// the way a person reads it, not as the ref that names it on disk.
func TestStatusWatchedLabelsAndDeduplicates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	ledger := `{"version":2,"seen":{},"watch":["example-code:OTHER/repo-one#932","example-issues:OTHER-9"],"ping":{}}`
	if err := os.WriteFile(path, []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := statusRun(t, "notif", path, "status", "-n", "5", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var sections []statusSection
	if err := json.Unmarshal([]byte(out), &sections); err != nil {
		t.Fatalf("status --json did not decode: %v\noutput: %s", err, out)
	}
	var watched *statusSection
	occurrences := 0
	for i := range sections {
		if sections[i].Title == "watched" {
			watched = &sections[i]
		}
		for _, r := range sections[i].Rows {
			if r.Key == "example-code:OTHER/repo-one#932" {
				occurrences++
			}
		}
	}
	if occurrences != 1 {
		t.Fatalf("example-code:OTHER/repo-one#932 appears %d times across sections, want 1:\n%s", occurrences, out)
	}
	if watched == nil {
		t.Fatalf("no watched section:\n%s", out)
	}
	if len(watched.Rows) != 1 {
		t.Fatalf("watched section has %d rows, want 1 (the PR is already shown above):\n%s", len(watched.Rows), out)
	}
	row := watched.Rows[0]
	if row.Key != "example-issues:OTHER-9" {
		t.Fatalf("watched row key = %q, want the issue ref", row.Key)
	}
	if row.Label != "OTHER-9" {
		t.Fatalf("watched row label = %q, want the issue key, not the raw state key", row.Label)
	}
	if row.Detail != "watched" {
		t.Fatalf("watched row detail = %q, want %q", row.Detail, "watched")
	}
}

// A GitLab issue key wears the same "#" a change request does everywhere
// else, and ref.Parse alone cannot tell them apart -- only the source can
// (see issueRefOnGitLab, and show.go's identical guard). A watched GitLab
// issue must label as the issue it is, not as a pull request wearing the
// same number: labeling `acme/widgets#42` "PR #42 · acme/widgets" would name
// a change request that does not exist.
func TestWatchedLabelKnowsAGitLabIssueFromAPullRequest(t *testing.T) {
	env, _ := gitlabExampleEnv(t)
	src, err := env.issuesSource()
	if err != nil {
		t.Fatal(err)
	}
	key := issueRefKey(src, "acme/widgets#42")
	if got, want := env.watchedLabel(key), "acme/widgets#42"; got != want {
		t.Errorf("watchedLabel(%q) = %q, want %q -- a GitLab issue, not a PR", key, got, want)
	}
}

// C2, minor: when everything pinned was already shown by an earlier section,
// "watched" must not appear at all. A present-but-empty section reads as
// "you watch nothing", which is false -- the ledger is not empty, every row
// in it was just shown above.
func TestStatusOmitsTheWatchedSectionWhenNothingIsLeftToShow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	ledger := `{"version":2,"seen":{},"watch":["example-code:OTHER/repo-one#932"],"ping":{}}`
	if err := os.WriteFile(path, []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := statusRun(t, "notif", path, "status", "-n", "5", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var sections []statusSection
	if err := json.Unmarshal([]byte(out), &sections); err != nil {
		t.Fatalf("status --json did not decode: %v\noutput: %s", err, out)
	}
	for _, s := range sections {
		if s.Title == "watched" {
			t.Fatalf("a watched section is present with everything in it deduped away:\n%s", out)
		}
	}
}

// status and log answer different questions, and a reader who wants one and is
// handed the other is reading a report that cannot answer them. The clearest
// evidence is that they disagree about a corpus where nothing is new.
func TestStatusAndLogDifferInWhatTheyReport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seen.json")
	// Everything already seen: log has nothing to report, status still does.
	if err := os.WriteFile(path, []byte(`{"version":2,"seen":{},"watch":[],"ping":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	statusOut, _ := statusRun(t, "notif", path, "status", "-n", "5")
	logOut, _ := statusRun(t, "notif", path, "log", "-n", "5")
	if statusOut == logOut {
		t.Fatal("status and log printed the same thing; one of them is redundant")
	}
	if !strings.Contains(logOut, "since last seen") {
		t.Errorf("log stopped reporting what changed:\n%s", logOut)
	}
	if strings.Contains(statusOut, "since last seen") {
		t.Errorf("status is reporting change rather than state:\n%s", statusOut)
	}
}

// An empty section's rows are `[]`, never `null`, for the reason
// runPRComments gives: an agent's `.rows[]` errors on null (#208). The notif
// corpus under --waiting leaves "reviewed, waiting on them" empty, which is
// the case that printed null.
func TestAnEmptyStatusSectionEmitsAnEmptyArray(t *testing.T) {
	out, code := statusRun(t, "notif-wait", filepath.Join(t.TempDir(), "seen.json"),
		"status", "-n", "5", "--waiting", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var sections []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &sections); err != nil {
		t.Fatalf("status --json did not decode: %v\noutput: %s", err, out)
	}
	empty := 0
	for _, s := range sections {
		if string(s["rows"]) == "null" {
			t.Fatalf("section %s has rows: null:\n%s", s["title"], out)
		}
		if string(s["rows"]) == "[]" {
			empty++
		}
	}
	if empty == 0 {
		t.Fatalf("no empty section in this corpus, so the test checks nothing:\n%s", out)
	}
}

// #207: status asked for "open", which every host answers without drafts, so a
// draft was never in any section -- my own draft missing from "my open pull
// requests". It is listed now, and marked: the detail says so and --json
// carries "draft".
func TestStatusListsMyDraftAndSaysItIsOne(t *testing.T) {
	routes := map[string]http.HandlerFunc{}
	h := newWriteHarness(t, routes)
	answerIssues(t, h, routes)
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	pr := func(id int, draft bool) string {
		return fmt.Sprintf(`{"id":%d,"title":"PR %d","state":"OPEN","draft":%v,"updatedDate":1700000000000,
		  "author":{"user":{"name":%q}},"reviewers":[],
		  "fromRef":{"displayId":"feature/%d"},"toRef":{"displayId":"master"},
		  "links":{"self":[{"href":"https://code.example.invalid/pr/%d"}]}}`, id, id, draft, h.me, id, id)
	}
	routes["GET /rest/api/1.0/projects"] = func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"values":[]}`)) }
	routes["GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests"] = func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(fmt.Sprintf(`{"values":[%s,%s],"isLastPage":true}`, pr(1, true), pr(2, false))))
	}
	if err := h.run(t, statusRegistration(), "status", "--json"); err != nil {
		t.Fatalf("status: %v\n%s", err, h.stderr)
	}
	var sections []statusSection
	if err := json.Unmarshal(h.stdout.Bytes(), &sections); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, h.stdout)
	}
	got := map[string]statusRow{}
	for _, s := range sections {
		if s.Title != "my open pull requests" {
			continue
		}
		for _, r := range s.Rows {
			got[r.Label] = r
		}
	}
	if d, ok := got["PR #1"]; !ok || !d.Draft || !strings.HasPrefix(d.Detail, "draft · ") {
		t.Fatalf("my draft #1 is missing or unmarked: %+v (rows %v)", d, got)
	}
	if n, ok := got["PR #2"]; !ok || n.Draft || strings.HasPrefix(n.Detail, "draft") {
		t.Fatalf("#2 is not a draft: %+v", n)
	}
}
