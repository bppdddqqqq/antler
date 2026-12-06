package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// jiraComments answers an issue's comment endpoint with `total` comments,
// ids 1001 upward, honouring startAt, maxResults and orderBy=-created.
func jiraComments(total int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, _ := strconv.Atoi(q.Get("startAt"))
		max, _ := strconv.Atoi(q.Get("maxResults"))
		var page []string
		for i := start; i < start+max && i < total; i++ {
			n := i + 1
			if q.Get("orderBy") == "-created" {
				n = total - i
			}
			page = append(page, fmt.Sprintf(`{"id": "%d", "author": {"name": "a", "displayName": "A"},
				"created": "2026-09-02T09:%02d:00.000+0000", "body": "comment %d"}`, 1000+n, n%60, n))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"startAt": %d, "maxResults": %d, "total": %d, "comments": [%s]}`, start, max, total, strings.Join(page, ","))
	}
}

// jiraCommentsHarness is modelHarness pointed at a Jira source rather than a
// Bitbucket one.
func jiraCommentsHarness(t *testing.T, total int) *modelHarness {
	t.Helper()
	h := &modelHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(jiraComments(total))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{
	  "jira": {"project": "PROJ"},
	  "targets": [{"name": "jira", "host": %q, "credentialKey": "svc", "kind": "jira"}]
	}`, host)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := cfg.Resolution.Source(config.RoleIssues); ok {
		s.Host, s.CredentialKey = host, "svc"
		cfg.Resolution.Roles[config.RoleIssues] = s
	}
	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

// D8: `issue comments` showed the OLDEST -n comments, the newest being the
// ones missing. It shows the newest, oldest first, and says how many older
// ones were not loaded; --json keeps its shape and its order.
func TestIssueCommentsShowTheNewestAndSayTheOlderWereNotLoaded(t *testing.T) {
	h := jiraCommentsHarness(t, 30)
	out := h.run(t, commentsRegistration(), "comments", "PROJ-1", "-n", "20")
	if !strings.Contains(out, "PROJ-1: 20 of 30 comments") || !strings.Contains(out, "10 older ones not loaded") {
		t.Fatalf("the header does not say what was left out:\n%s", out)
	}
	first, last := strings.Index(out, "comment 11\n"), strings.Index(out, "comment 30\n")
	if first < 0 || last < first || strings.Contains(out, "comment 10\n") {
		t.Fatalf("want comments 11 to 30, oldest first:\n%s", out)
	}

	h = jiraCommentsHarness(t, 30)
	raw := h.run(t, commentsRegistration(), "comments", "PROJ-1", "-n", "20", "--json")
	var cs []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(raw), &cs); err != nil {
		t.Fatalf("--json is no longer the array it was: %v\n%s", err, raw)
	}
	if len(cs) != 20 || cs[0].ID != "1011" || cs[19].ID != "1030" {
		t.Fatalf("--json holds %d comments from %v; want the newest 20, oldest first", len(cs), cs)
	}

	h = jiraCommentsHarness(t, 3)
	if out := h.run(t, commentsRegistration(), "comments", "PROJ-1"); strings.Contains(out, "not loaded") {
		t.Fatalf("every comment was loaded, and the output says otherwise:\n%s", out)
	}
}
