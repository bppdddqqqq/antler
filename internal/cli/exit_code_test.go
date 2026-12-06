package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
)

// An unreachable host exits 3, and the test runs real commands rather than
// the mapping alone (#220). The Python build exited 0 with the VPN down, so a
// consumer's `|| ...` guard never fired; that was a command swallowing the
// failure, which a test of the mapping function could never see. 3 rather
// than 1 so a script can tell "the host is not there" from every other
// failure, and from 127, a dangling binary.
func TestAnUnreachableHostExitsThree(t *testing.T) {
	dir := t.TempDir()
	// Port 1 on loopback: refused at once, so nothing waits on a timeout, and
	// a loopback host is never paced.
	profile := `{
  "schema": 2, "name": "unreachable",
  "description": "Placeholder profile whose hosts refuse every connection.",
  "sources": {
    "down-issues": { "kind": "jira", "host": "127.0.0.1:1", "credentialKey": "down-jira" },
    "down-code": { "kind": "bitbucket", "host": "127.0.0.1:1", "credentialKey": "down-code" }
  },
  "organisations": {
    "down": {
      "roles": { "issues": "down-issues", "code": "down-code" },
      "defaults": {
        "jira": { "project": "DOWN", "fields": {} },
        "bitbucket": { "project": "DOWN", "repos": ["repo-one"] }
      }
    }
  },
  "projects": { "down-project": { "organisation": "down", "roots": ["/nowhere/down"] } }
}`
	if err := os.WriteFile(filepath.Join(dir, "unreachable.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	t.Setenv("ANTLER_PROJECT", "down-project")
	t.Setenv("ANTLER_CACHE", t.TempDir())
	old := openStore
	openStore = func() secret.Store {
		return secret.Fake{"down-jira": "NOTAREALTOKEN", "down-code": "NOTAREALTOKEN"}
	}
	t.Cleanup(func() { openStore = old })

	for _, argv := range [][]string{
		{"issue", "DOWN-1"},
		{"jql", "project = DOWN"},
		{"pr", "list"},
	} {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			_, errb, code := runAntler(t, argv...)
			if code != 3 {
				t.Fatalf("exit %d, want 3; stderr: %s", code, errb)
			}
			if !strings.Contains(errb, "Is the VPN up?") {
				t.Fatalf("stderr does not say what failed: %q", errb)
			}
		})
	}
}
