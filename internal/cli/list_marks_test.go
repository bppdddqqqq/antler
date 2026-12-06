package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// listRun drives a command the way statusRun does, but takes the terminal
// answer explicitly. That is the whole point of this file: MarkSeen is a no-op
// when stdout is not a terminal, so a run with isTTY false cannot tell a
// command that marks from one that does not, and a "did not mark" assertion
// made under it would pass whatever the command did.
func listRun(t *testing.T, replay, statePath string, argv ...string) (string, int) {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", statePath)
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "log"))
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))
	var out, errOut bytes.Buffer
	code := ExecuteTTY(argv, &out, &errOut, true)
	return out.String() + dropSeamNotice(errOut.String()), code
}

// A list badges its rows from the marks and must never advance one. A list
// says a thing moved; opening it says you read it. If `antler prs` marked what it
// printed, one scroll would empty `antler log` for good.
//
// Asserted on the bytes of the state file rather than on the absence of a
// call, because the absence of a call is exactly what a later edit adds back.
// Run with isTTY TRUE, because that is the only condition under which a stray
// MarkSeen would actually write -- see listRun.
func TestRenderingAListDoesNotAdvanceAnyMark(t *testing.T) {
	const before = `{"version":2,"seen":{"example-code:OTHER/repo-one#932":1},"watch":[],"ping":{}}`
	for _, c := range []struct {
		name   string
		replay string
		argv   []string
	}{
		{"prs", "prs", []string{"prs", "-n", "3"}},
		{"branches", "branches", []string{"branches", "-n", "3"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "seen.json")
			if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			out, code := listRun(t, c.replay, path, c.argv...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
			// The listing has to have rendered something, or the no-write
			// assertion below is passing because nothing happened at all.
			if !strings.Contains(out, "OTHER") {
				t.Fatalf("the fixture served no rows; this proves nothing:\n%s", out)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != before {
				t.Fatalf("%s advanced a mark:\n before %s\n after  %s", c.name, before, after)
			}
		})
	}
}

// C1/found-in-planning: prs badged from state.Load(state.Path()) directly,
// bypassing loadState -- the one place a v1 key becomes the v2 ref a listing
// mints. So a mark recorded before the v1->v2 cutover never matched, and
// every previously-seen PR badged NEW again.
func TestPRListHonoursAV1Ledger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	v1 := `{"version":1,"seen":{"pr:OTHER/repo-one/932":9999999999999},"watch":[],"ping":{}}`
	if err := os.WriteFile(path, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := listRun(t, "prs", path, "prs", "-n", "3")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out, "#932") {
		t.Fatalf("the fixture served no rows; this proves nothing:\n%s", out)
	}
	if strings.Contains(out, "NEW #932") {
		t.Fatalf("a PR marked seen in the v1 ledger badges NEW:\n%s", out)
	}
}

// C1/found-in-planning: issueBadges spelled every row "jira:"+KEY -- the
// pre-migration key -- regardless of what loaded the state, so it happened
// to still match a v1 ledger by accident and would have missed a v2 one on
// the next commit that fixed the row spelling. Both directions are checked:
// a v1 ledger must badge through migration, and a v2 ledger (the row's own
// v2 spelling) must keep matching once the row spelling changes to match it.
func TestIssuesListHonoursAV1AndV2Ledgers(t *testing.T) {
	for _, c := range []struct {
		name   string
		ledger string
	}{
		{"v1 ledger", `{"version":1,"seen":{"jira:PROJ-340":9999999999999},"watch":[],"ping":{}}`},
		{"v2 ledger", `{"version":2,"seen":{"example-issues:PROJ-340":9999999999999},"watch":[],"ping":{}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "seen.json")
			if err := os.WriteFile(path, []byte(c.ledger), 0o600); err != nil {
				t.Fatal(err)
			}
			out, code := listRun(t, "issues", path, "issues", "--project", "PROJ", "-n", "5")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
			if !strings.Contains(out, "PROJ-340") {
				t.Fatalf("the fixture served no rows; this proves nothing:\n%s", out)
			}
			if strings.Contains(out, "NEW PROJ-340") {
				t.Fatalf("an issue marked seen badges NEW:\n%s", out)
			}
		})
	}
}
