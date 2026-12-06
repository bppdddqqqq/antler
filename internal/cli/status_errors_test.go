package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// statusSplit runs status against a profile directory and a replay directory
// and returns stdout and stderr apart, because the --json document is stdout
// alone and the exit code is half of what is graded.
func statusSplit(t *testing.T, profiles, replay string, argv ...string) (stdout, stderr string, code int) {
	t.Helper()
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_REPLAY", replay)
	var out, errOut bytes.Buffer
	code = Execute(argv, &out, &errOut)
	return out.String(), dropSeamNotice(errOut.String()), code
}

// replayWithout copies a replay corpus minus the recordings whose name starts
// with a prefix, so one role's reads fail the way an unreachable or refusing
// host's do while the other's still answer.
func replayWithout(t *testing.T, corpus string, prefixes ...string) string {
	t.Helper()
	src := filepath.Join("..", "..", "tests", "fixtures", "replay", corpus)
	dst := t.TempDir()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
next:
	for _, e := range entries {
		for _, p := range prefixes {
			if strings.HasPrefix(e.Name(), p) {
				continue next
			}
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

var logProfiles = filepath.Join("..", "..", "tests", "fixtures", "profiles", "log")

// A section whose read was attempted and failed is REPORTED, not dropped: a
// report reading "nothing for you" when the truth is "could not ask" is the
// worst answer status can give, and the rest of the report still prints. The
// exit code is non-zero, as --all-orgs makes it when one organisation fails,
// because SKILL.md tells an agent the exit code is what it reads.
func TestStatusReportsASectionItCouldNotRead(t *testing.T) {
	replay := replayWithout(t, "notif", "POST_rest_api_2_search")
	out, errOut, code := statusSplit(t, logProfiles, replay, "status", "-n", "5", "--json")
	if code == 0 {
		t.Fatalf("exit 0 with a section that could not be read:\n%s", out)
	}
	if !strings.Contains(errOut, "my open issues") {
		t.Errorf("stderr does not name the failed section: %q", errOut)
	}
	var sections []statusSection
	if err := json.Unmarshal([]byte(out), &sections); err != nil {
		t.Fatalf("status --json did not decode: %v\n%s", err, out)
	}
	var failed, served bool
	for _, s := range sections {
		if s.Title == "my open issues" && s.Error != "" && len(s.Rows) == 0 {
			failed = true
		}
		if s.Title == "my open pull requests" && s.Error == "" && len(s.Rows) > 0 {
			served = true
		}
	}
	if !failed || !served {
		t.Fatalf("want the issues section carrying an error and the pull requests still listed (failed=%v served=%v):\n%s", failed, served, out)
	}

	text, _, tcode := statusSplit(t, logProfiles, replay, "status", "-n", "5")
	if tcode == 0 || !strings.Contains(text, "could not be read") || !strings.Contains(text, "my open pull requests") {
		t.Fatalf("text report (exit %d) lacks the failure line or the surviving section:\n%s", tcode, text)
	}
}

// The code half fails the same way, and its three sections collapse to one
// that says what could not be asked.
func TestStatusReportsTheCodeRoleItCouldNotRead(t *testing.T) {
	replay := replayWithout(t, "notif", "GET_rest_api_1.0")
	out, _, code := statusSplit(t, logProfiles, replay, "status", "-n", "5", "--json")
	if code == 0 {
		t.Fatalf("exit 0 with the code role unreadable:\n%s", out)
	}
	var sections []statusSection
	if err := json.Unmarshal([]byte(out), &sections); err != nil {
		t.Fatalf("status --json did not decode: %v\n%s", err, out)
	}
	var codeErr, issues bool
	for _, s := range sections {
		if s.Title == statusCodeTitle && s.Error != "" {
			codeErr = true
		}
		if s.Title == "my open issues" && s.Error == "" {
			issues = true
		}
	}
	if !codeErr || !issues {
		t.Fatalf("codeErr=%v issues=%v:\n%s", codeErr, issues, out)
	}
}

// A role this organisation does not fill is not a failure. It stays silent and
// the exit code stays 0, as before: only a read that was attempted can fail.
func TestStatusStaysSilentAboutARoleThatIsNotConfigured(t *testing.T) {
	dir := t.TempDir()
	profile := `{"schema": 2, "name": "log-example",
	  "sources": {"example-issues": {"kind": "jira", "host": "jira.example", "credentialKey": "example-jira-pat"}},
	  "organisations": {"example": {"roles": {"issues": "example-issues"},
	    "defaults": {"jira": {"project": "OTHER", "fields": {}}}}},
	  "projects": {"log-example": {"organisation": "example", "roots": ["/nowhere/log-example"]}}}`
	if err := os.WriteFile(filepath.Join(dir, "p.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := statusSplit(t, dir, filepath.Join("..", "..", "tests", "fixtures", "replay", "notif"), "status", "-n", "5", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q:\n%s", code, errOut, out)
	}
	var sections []statusSection
	if err := json.Unmarshal([]byte(out), &sections); err != nil {
		t.Fatalf("did not decode: %v\n%s", err, out)
	}
	for _, s := range sections {
		if s.Error != "" || s.Title != "my open issues" {
			t.Fatalf("unexpected section %+v", s)
		}
	}
	if len(sections) != 1 {
		t.Fatalf("want only the issues section, got %d:\n%s", len(sections), out)
	}
}

// answerIssues points the harness's issues role at its own server and gives
// it an empty search, for a status test about the code role. Those tests used
// to leave the issues role unserved and pass anyway, because status swallowed
// the failed read -- which is the defect, so the role is answered now rather
// than the failure ignored.
func answerIssues(t *testing.T, h *writeHarness, routes map[string]http.HandlerFunc) {
	t.Helper()
	code, ok := h.env.Cfg.Resolution.Source(config.RoleCode)
	if !ok {
		t.Fatal("the harness has no code source to borrow a host from")
	}
	if s, ok := h.env.Cfg.Resolution.Source(config.RoleIssues); ok {
		s.Host, s.CredentialKey = code.Host, "svc"
		h.env.Cfg.Resolution.Roles[config.RoleIssues] = s
	}
	routes["POST /rest/api/2/search"] = serve([]byte(`{"issues":[],"total":0}`))
}
