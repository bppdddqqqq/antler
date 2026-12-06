package cli

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Ruling 15: a watched ref is read from the source it names, and one whose
// source this run binds nowhere -- a watch kept from a project that bound
// it, which unwatch can still remove -- is skipped by name. It used to be
// read from the acting source, which is another server's entity wearing the
// same number. The skip costs no credential read and no request.
func TestAWatchedRefOnAnUnboundSourceIsSkippedNotReadFromTheActingOne(t *testing.T) {
	noCredentialRead(t)
	e := envHere(t) // house only
	var errb bytes.Buffer
	e.Stderr = &errb
	for _, key := range []string{"public-github:#42", "public-github:public/antler#42", "gone-jira:ABC-1"} {
		errb.Reset()
		if row := e.notifFetchOneAs(context.Background(), key, e.notifLogins("me")); row != nil {
			t.Fatalf("%s: read a row: %+v", key, row)
		}
		src := key[:strings.Index(key, ":")]
		if want := "antler: skipping watched " + key + " (source " + src + " is not bound here)\n"; errb.String() != want {
			t.Fatalf("got %q, want %q", errb.String(), want)
		}
	}
}

// And a ref naming another BOUND organisation's source is read through that
// organisation's adapters: under mainline, a watched public-github issue
// reaches GitHub, never the primary's GitLab.
func TestAWatchedRefIsReadFromTheBoundOrganisationItNames(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, srv, out := multiorgEnv(t, "")
	row := env.notifFetchOneAs(context.Background(), "public-github:#42", env.notifLogins("me"))
	if row == nil {
		t.Fatalf("no row: %s", out)
	}
	if !strings.HasPrefix(row.key, "public-github:") {
		t.Fatalf("row key %q", row.key)
	}
	if srv.requestsTo("api.github.public.example") != len(srv.hosts) || len(srv.hosts) == 0 {
		t.Fatalf("read went elsewhere: %v", srv.hosts)
	}
}

// A watched pull request on another bound organisation's code host is judged
// by that host's account. The acting host's login names somebody else there
// -- or nobody -- so judging by it puts the ball in the wrong court. The
// foreign login is asked once per organisation per scan, not once per row,
// and the row's activity is asked of its own host too.
func TestAWatchedPullRequestElsewhereIsJudgedByThatHostsLogin(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	pr := func(n string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"number":` + n + `,"title":"t","state":"open","user":{"login":"author.x"},` +
				`"requested_reviewers":[{"login":"pub.me"}],"html_url":"https://example.invalid/` + n + `",` +
				`"updated_at":"2026-10-01T00:00:00Z","head":{"ref":"f"},"base":{"ref":"main"}}`))
		}
	}
	const gh = "api.github.public.example"
	env, srv, out := multiorgEnvWith(t, "", map[string]http.HandlerFunc{
		gh + " GET /user":                         func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"login":"pub.me"}`)) },
		"gitlab.inhouse.example GET /api/v4/user": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"username":"house.me"}`)) },
		gh + " GET /repos/public/antler/pulls/7":  pr("7"),
		gh + " GET /repos/public/antler/pulls/8":  pr("8"),
		// One open thread is pub.me's own and one somebody else's. Judged
		// by pub.me, one is "from others"; judged by house.me, both are.
		gh + " GET /repos/public/antler/issues/7/comments": func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`[{"id":1,"body":"mine","user":{"login":"pub.me"},"created_at":"2026-10-01T00:00:00Z"},` +
				`{"id":2,"body":"theirs","user":{"login":"other.x"},"created_at":"2026-10-01T00:00:00Z"}]`))
		},
		gh + " GET /repos/public/antler/pulls/7/comments": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`[]`)) },
	})
	logins := env.notifLogins("house.me") // the acting login, as notifRead asks it
	var rows []*notifRow
	for _, key := range []string{"public-github:public/antler#7", "public-github:public/antler#8"} {
		row := env.notifFetchOneAs(context.Background(), key, logins)
		if row == nil {
			t.Fatalf("%s: no row: %s", key, out)
		}
		// pub.me is a reviewer who has said nothing: the move is mine. Under
		// house.me it would read as theirs, owed by the author.
		if row.ball != "me" {
			t.Fatalf("%s: ball %q -- judged by the acting host's login, not the foreign host's", key, row.ball)
		}
		rows = append(rows, row)
	}
	users := 0
	for i, p := range srv.paths {
		if p == "GET /user" && srv.hosts[i] == gh {
			users++
		}
		if srv.hosts[i] != gh {
			t.Fatalf("a request about another organisation's pull request reached %s: %s", srv.hosts[i], p)
		}
	}
	if users != 1 {
		t.Fatalf("the foreign login was asked %d times, want once per organisation: %v", users, srv.paths)
	}
	// The activity clock is asked of the row's own host as well.
	before := len(srv.hosts)
	env.notifBaselines(context.Background(), rows, map[string]int64{rows[0].key: 1 << 62, rows[1].key: 1 << 62}, "house.me")
	env.notifEnrich(context.Background(), rows, "house.me")
	for _, h := range srv.hosts[before:] {
		if h != gh {
			t.Fatalf("a baseline or enrichment for another organisation's pull request reached %s: %v", h, srv.paths[before:])
		}
	}
	if len(srv.hosts) == before {
		t.Fatal("no baseline or enrichment request was made, so this checked nothing")
	}
	// The comments were measured against the foreign host's login: pub.me's
	// own thread is not one "from others".
	if got := rows[0].notes; len(got) != 1 || got[0] != "1 open thread from others" {
		t.Fatalf("notes %q -- the activity was judged by the acting host's login", got)
	}
}

// One code adapter per ORGANISATION, as notifCodes says: two rows of one
// foreign organisation carry two *Env copies -- bound() makes one per call --
// and share one adapter all the same.
func TestTwoRowsOfOneOrganisationShareOneCodeAdapter(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, _, _ := multiorgEnv(t, "")
	a, err := env.bound("public")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := env.bound("public")
	if a == b {
		t.Fatal("bound() returned one pointer twice, so this proves nothing")
	}
	codes := notifCodes{}
	first := codes.of(env, &notifRow{org: a})
	if first == nil || codes.of(env, &notifRow{org: b}) != first || len(codes) != 1 {
		t.Fatalf("one organisation opened %d code adapters", len(codes))
	}
	if codes.of(env, &notifRow{}) == first || len(codes) != 2 {
		t.Fatal("the acting organisation's rows were handed another organisation's adapter")
	}
}

// When the pull request was read and only its host's "who am I" failed, the
// skip says so: "cannot read it" sends a person to check a pull request that
// is fine.
func TestAForeignLoginFailureSaysWhoCannotBeTold(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	const gh = "api.github.public.example"
	env, _, out := multiorgEnvWith(t, "", map[string]http.HandlerFunc{
		// GET /user is left to 404.
		gh + " GET /repos/public/antler/pulls/7": func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"number":7,"title":"t","state":"open","user":{"login":"a"},"html_url":"https://example.invalid/7",` +
				`"updated_at":"2026-10-01T00:00:00Z","head":{"ref":"f"},"base":{"ref":"main"}}`))
		},
	})
	if row := env.notifFetchOneAs(context.Background(), "public-github:public/antler#7", env.notifLogins("house.me")); row != nil {
		t.Fatalf("a row whose ball cannot be decided was kept: %+v", row)
	}
	want := "antler: skipping watched public-github:public/antler#7 (cannot tell who you are on " + gh + ")\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
	// A pull request that cannot be read at all is still "cannot read it".
	out.Reset()
	env.notifFetchOneAs(context.Background(), "public-github:public/antler#9", env.notifLogins("house.me"))
	if !strings.HasSuffix(out.String(), "(cannot read it)\n") {
		t.Fatalf("got %q", out.String())
	}
}

// A single-organisation GitLab: <path>#<n> is an issue there (a merge request
// is <path>!<n>), so a watched one is read as issue n and no merge-request
// endpoint is asked.
func TestAWatchedGitLabIssueIsReadAsTheIssue(t *testing.T) {
	installMultiorg(t)
	t.Chdir(t.TempDir())
	env, srv, out := multiorgEnvWith(t, "inhouse", map[string]http.HandlerFunc{
		"gitlab.inhouse.example GET /api/v4/projects/grp/proj/issues/5": func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"iid":5,"title":"the issue","state":"opened","updated_at":"2026-10-01T00:00:00Z",` +
				`"web_url":"https://example.invalid/5","references":{"full":"grp/proj#5"}}`))
		},
	})
	if r := env.Cfg.Resolution; len(r.Bound) != 1 || r.Org != "inhouse" {
		t.Fatalf("want a single-organisation run, got %v", r.Bound)
	}
	row := env.notifFetchOneAs(context.Background(), "inhouse-gitlab:grp/proj#5", env.notifLogins("me"))
	if row == nil || row.title != "the issue" {
		t.Fatalf("row %+v: %s %v", row, out, srv.paths)
	}
	for _, p := range srv.paths {
		if strings.Contains(p, "merge_requests") {
			t.Fatalf("a watched GitLab issue asked a merge-request endpoint: %v", srv.paths)
		}
	}
}

// End to end: `antler log` over a v1 ledger whose watch list holds a pre-ref
// key. loadState migrates it to the primary's tracker before the scan, so
// the watch is refreshed from that tracker -- not skipped as naming a
// source called "jira", which nothing binds.
func TestALogRunMigratesAndRefreshesAV1Watch(t *testing.T) {
	replay := t.TempDir()
	src := filepath.Join("..", "..", "tests", "fixtures", "replay", "notif")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		copyFixture(t, filepath.Join(src, e.Name()), filepath.Join(replay, e.Name()))
	}
	writeTestFile(t, filepath.Join(replay, "GET_rest_api_2_issue_ABC-1_fields=summary%2Cstatus%2Cupdated.json"),
		`{"request":{"method":"GET","path":"/rest/api/2/issue/ABC-1","params":{"fields":"summary,status,updated"},"body":null},`+
			`"status":200,"headers":{"Content-Type":"application/json"},`+
			`"body":{"key":"ABC-1","fields":{"summary":"the watched one","status":{"name":"Open"},"updated":"2026-09-19T10:00:00.000+0000"}}}`)
	env, statePath, _ := notifSectionEnv(t, "", `{"version":1,"watch":["jira:ABC-1"]}`)
	t.Setenv("ANTLER_HTTP_REPLAY", replay)
	var stdout, stderr bytes.Buffer
	env.Stdout, env.Stderr = &stdout, &stderr
	if err := runRegistered(t, env, notifRegistration(), "--json", "-n", "5"); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"example-issues:ABC-1"`) || !strings.Contains(stdout.String(), "the watched one") {
		t.Fatalf("the v1 watch was not refreshed under its migrated ref:\n%s\nstderr: %s", stdout.String(), stderr.String())
	}
	if strings.Contains(stderr.String(), "skipping watched") {
		t.Fatalf("the v1 watch was skipped: %s", stderr.String())
	}
	if w := env.loadState(statePath).Watch(); len(w) != 1 || w[0] != "example-issues:ABC-1" {
		t.Fatalf("watch did not migrate to the primary's tracker: %v", w)
	}
}
