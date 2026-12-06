package state

import (
	"os"
	"path/filepath"
	"testing"
)

// A v1 key names a KIND, so it cannot say which server it meant. Migration
// answers with the organisation being resolved at that moment, which is the
// only honest answer available -- and leaves the key alone when there is none,
// because a mark nobody can place is still readable by a later run.
func TestV1KeysBecomeRefs(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"jira:ACME-355", "acme-jira:ACME-355"},
		{"pr:PROJ/acme-web/823", "acme-bitbucket:PROJ/acme-web#823"},
		// Already a ref: left alone, which is what makes running migration
		// twice a no-op.
		{"acme-jira:ALREADY-1", "acme-jira:ALREADY-1"},
		{"acme-bitbucket:PROJ/acme-web#1", "acme-bitbucket:PROJ/acme-web#1"},
	} {
		if got := migrateKey(tc.in, "acme-jira", "acme-bitbucket", "bitbucket"); got != tc.want {
			t.Errorf("migrateKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A GitLab code source gets the merge-request sigil, because that is what its
// own users call the thing.
func TestAGitLabCodeSourceGetsTheMergeRequestSigil(t *testing.T) {
	if got := migrateKey("pr:g/s/p/42", "x-jira", "widget-gitlab", "gitlab"); got != "widget-gitlab:g/s/p!42" {
		t.Fatalf("got %q", got)
	}
}

// An unresolvable organisation leaves the key alone rather than guessing. The
// mark stays readable by a later run, and nothing is lost.
func TestAnUnknownSourceLeavesTheKeyAlone(t *testing.T) {
	for _, in := range []string{"jira:ABC-1", "pr:P/r/1"} {
		if got := migrateKey(in, "", "", ""); got != in {
			t.Errorf("migrateKey(%q) = %q, want it untouched", in, got)
		}
	}
}

// Migration is in memory. A read command that never saves must leave the file
// exactly as it found it, so `antler pr list` does not rewrite state as a side
// effect of being run.
func TestLoadingDoesNotRewriteTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seen.json")
	before := `{"version":1,"seen":{"jira:ACME-1":123},"watch":["pr:P/r/9"],"ping":{}}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	st := Load(path, nil)
	if st == nil {
		t.Fatal("Load returned nil")
	}
	Migrate(st, "acme-jira", "acme-bitbucket", "bitbucket")
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Fatalf("loading rewrote the file:\n before %s\n after  %s", before, after)
	}
}

// And migration reaches every section that holds a key, not just seen.
func TestMigrationCoversSeenWatchAndPing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seen.json")
	if err := os.WriteFile(path, []byte(
		`{"version":1,"seen":{"jira:ACME-1":123},"watch":["pr:P/r/9"],"ping":{"jira:ACME-2":7}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := Load(path, nil)
	if !Migrate(st, "acme-jira", "acme-bitbucket", "bitbucket") {
		t.Fatal("Migrate reported no change, but every section held a v1 key")
	}
	st.Save(path, nil)
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"version": 2`, `"acme-jira:ACME-1"`, `"acme-bitbucket:P/r#9"`, `"acme-jira:ACME-2"`,
	} {
		if !contains(string(out), want) {
			t.Errorf("the saved file does not carry %s:\n%s", want, out)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
