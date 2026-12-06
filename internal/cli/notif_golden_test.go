package cli

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var updateLog = flag.Bool("update-log", false, "rewrite the log goldens")

// Two things in this report are measured from time.Now(), so a golden holding
// either is one that passes on the day it was captured and never again:
// quiet_ms counts milliseconds of silence, and the human column says "11d ago"
// about a recording with a fixed timestamp. Both are masked.
//
// Masking rather than freezing the clock, because what these goldens are for is
// the rendering, the bucketing and the URLs. That something is 11 days old is
// the corpus's fact, not this tool's, and the arithmetic over it has its own
// tests in internal/state.
var (
	quietMS  = regexp.MustCompile(`"quiet_ms": \d+`)
	relative = regexp.MustCompile(`\b\d+[smhd] ago\b`)
	quietFor = regexp.MustCompile(`quiet \d+[smhd]\b`)
)

func stabilise(s string) string {
	s = quietMS.ReplaceAllString(s, `"quiet_ms": <ELAPSED>`)
	s = quietFor.ReplaceAllString(s, "quiet <FOR>")
	return relative.ReplaceAllString(s, "<AGO>")
}

// What `notif` prints, pinned before it is renamed and before its reads move
// behind the code adapter.
//
// threadStats reads a resolution disjunction -- Bitbucket splits it across
// `state` and `threadResolved` and the two disagree in the wild -- which the
// adapter has already collapsed into forge.Comment.Resolved. If it collapsed it
// differently, chase lines change and nothing else in this repo would notice.
func runLogGolden(t *testing.T, name string, argv []string, replay, seedState string) {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	statePath := filepath.Join(t.TempDir(), "seen.json")
	if seedState != "" {
		// Seeded so the rows are already SEEN. Without it every row lands in
		// the change list, and a row still in the change list is by definition
		// not waiting on anybody -- so the waiting section, the chase notes and
		// threadStats with them, would be graded by nothing at all.
		if err := os.WriteFile(statePath, []byte(seedState), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ANTLER_STATE", statePath)
	// A fixture profile, so no real hostname reaches a golden: the boundary
	// scanner has caught three of the four things added to tests/ in the last
	// two phases, each time on the first capture.
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "log"))
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))

	var out, errOut bytes.Buffer
	code := Execute(argv, &out, &errOut)
	// --json echoes the state file's path, which is a per-run temp directory.
	// Baking one into a golden makes it pass exactly once; context_test.go
	// normalises the same way for the same reason.
	got := stabilise(strings.ReplaceAll(out.String()+dropSeamNotice(errOut.String()), statePath, "<STATE>"))
	if code != 0 {
		t.Fatalf("%v exited %d\n%s", argv, code, got)
	}

	path := filepath.Join("..", "..", "tests", "fixtures", "log", name+".txt")
	if *updateLog {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v -- capture with: go test ./internal/cli/ -run TestNotif -update-log", err)
	}
	if got != string(want) {
		t.Errorf("%v output differs\n--- want ---\n%s\n--- got ---\n%s", argv, want, got)
	}
}

func TestNotifPrintsWhatItAlwaysPrinted(t *testing.T) {
	// Every row marked seen far in the future, so nothing is NEW and the
	// waiting half of the report is what the golden captures.
	const allSeen = `{"version":2,"seen":{` +
		`"example-issues:OTHER-1783":9999999999999,` +
		`"example-code:OTHER/repo-one#932":9999999999999,` +
		`"example-code:OTHER/repo-two#112":9999999999999,` +
		`"example-issues:PROJ-432":9999999999999,` +
		`"example-issues:PROJ-455":9999999999999,` +
		`"example-code:OTHER/repo-one#936":9999999999999,` +
		`"example-issues:OTHER-1788":9999999999999,` +
		`"example-issues:PROJ-448":9999999999999},"watch":[],"ping":{}}`

	for _, tc := range []struct {
		name   string
		argv   []string
		replay string
		seed   string
	}{
		{"notif", []string{"log", "-n", "5"}, "notif", ""},
		{"notif-json", []string{"log", "-n", "5", "--json"}, "notif", ""},
		{"notif-waiting", []string{"log", "-n", "5"}, "notif-wait", allSeen},
		{"notif-waiting-json", []string{"log", "-n", "5", "--json"}, "notif-wait", allSeen},
	} {
		t.Run(tc.name, func(t *testing.T) { runLogGolden(t, tc.name, tc.argv, tc.replay, tc.seed) })
	}
}
