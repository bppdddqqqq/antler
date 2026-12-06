package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The create screen is the answer to "which fields does this workflow need",
// and it used to print the field id and nothing else -- so a required
// customfield_10804 named neither what it is nor what to put in it, while the
// same payload carried its name one key away.
//
// Nothing graded that rendering. dev/parity.py has three issue-fields cases,
// but the one passing --type never reaches a create screen: the replay corpus's
// issue-type ids are scrambled by dev/mkfixture.py without the recorded URL
// path being rewritten to match, so the fixture's own
// .../issuetypes/10006 recording is unreachable and the case grades the
// "no issue type" error instead. Both implementations rendering the same thing
// would not have caught it either, since they shared the defect.
//
// So this drives the command against an httptest server, the way rail 11's test
// does, and asserts what the screen says rather than that two implementations
// agree.
func TestIssueFieldsNamesEveryFieldItLists(t *testing.T) {
	const typeID = "10006"
	screen := []map[string]any{
		{"fieldId": "summary", "name": "Summary", "required": true,
			"schema": map[string]any{"type": "string"}},
		{"fieldId": "customfield_10804", "name": "Product", "required": true,
			"schema": map[string]any{"type": "string"}},
		{"fieldId": "priority", "name": "Priority", "required": false,
			"schema":        map[string]any{"type": "priority"},
			"allowedValues": []map[string]any{{"name": "High"}, {"name": "Low"}}},
		{"fieldId": "customfield_10099", "name": "Example Field", "required": false,
			"schema": map[string]any{"type": "string"}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/issuetypes/"+typeID):
			json.NewEncoder(w).Encode(map[string]any{"values": screen})
		case strings.HasSuffix(r.URL.Path, "/issuetypes"):
			json.NewEncoder(w).Encode(map[string]any{"values": []map[string]any{
				{"id": typeID, "name": "Defect", "subtask": false},
			}})
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	out, errOut := issueFieldsAgainst(t, srv, "--project", "PROJ", "--type", "Defect")
	if errOut != "" {
		t.Fatalf("stderr: %s", errOut)
	}
	for _, f := range screen {
		name, id := f["name"].(string), f["fieldId"].(string)
		line := lineContaining(out, id)
		if line == "" {
			t.Errorf("%s (%s) is not in the output at all\n%s", name, id, out)
			continue
		}
		if !strings.Contains(line, name) {
			t.Errorf("%s renders as %q, which never names it", id, line)
			continue
		}
		// The name leads and the id follows: the id is what --field takes, so
		// dropping it to make room for the name would trade one unusable
		// screen for another.
		if strings.Index(line, name) > strings.Index(line, id) {
			t.Errorf("%s renders as %q, with the id ahead of the name", id, line)
		}
	}
}

// issueFieldsAgainst runs `antler issue fields` against a local server, with the
// config assembled the way the tool assembles it so the command reaches its
// source through the resolution rather than a hand-built target list.
func issueFieldsAgainst(t *testing.T, srv *httptest.Server, args ...string) (string, string) {
	t.Helper()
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
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := cfg.Resolution.Source(config.RoleIssues); ok {
		s.Host, s.CredentialKey = host, "svc"
		cfg.Resolution.Roles[config.RoleIssues] = s
	}
	var out, errOut bytes.Buffer
	env := &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: &out, Stderr: &errOut,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	reg := issueFieldsRegistration()
	cmd := reg.build(env, reg.spec)
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("antler issue fields: %v\n%s", err, errOut.String())
	}
	return out.String(), errOut.String()
}

func lineContaining(s, want string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, want) {
			return line
		}
	}
	return ""
}
