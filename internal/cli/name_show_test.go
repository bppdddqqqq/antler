package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// Phase 3 Task 2, fix round 4. Names are refused at parse and a marker's
// selection at read, so these printers no longer meet a name that cannot
// print -- but each one is a single-line field of a listing's own format,
// and it shows what it prints through config.ShowValue regardless, so a
// path that reaches it some other way still cannot forge a row.

var lineBreakers = map[string]string{"newline": "\n", "U+2028": "\u2028", "U+2029": "\u2029"}

func assertOneRow(t *testing.T, what, row string) {
	t.Helper()
	if strings.ContainsAny(row, "\n\r\u2028\u2029") {
		t.Errorf("%s: a raw line break reached the row: %q", what, row)
	}
	if !strings.Contains(row, "FORGED") {
		t.Errorf("%s: the value is not shown at all: %q", what, row)
	}
}

func TestAListOfNamesIsShownOneNameAtATime(t *testing.T) {
	if got := shownList([]string{"acme", "acme-core"}); got != "acme, acme-core" {
		t.Errorf("ordinary names: %q", got)
	}
	for name, r := range lineBreakers {
		assertOneRow(t, name, shownList([]string{"acme", "x" + r + "FORGED"}))
	}
}

func TestAPinnedCloneRowIsOneRow(t *testing.T) {
	ordinary := markerJSON{Dir: "/c/one", For: "org:acme", Organisation: "acme"}
	if got, want := pinnedRow(ordinary), "    /c/one  org:acme  acme"; got != want {
		t.Errorf("ordinary row: %q, want %q", got, want)
	}
	for name, r := range lineBreakers {
		for what, p := range map[string]markerJSON{
			"dir": {Dir: "/c/x" + r + "FORGED", For: "org:acme", Organisation: "acme"},
			"sel": {Dir: "/c/one", For: "acme" + r + "FORGED", Error: "unknown"},
			"why": {Dir: "/c/one", For: "acme", Error: "nope" + r + "FORGED"},
		} {
			assertOneRow(t, name+" "+what, pinnedRow(p))
		}
	}
}

func TestFirstLineEndsAtAnyLineBreak(t *testing.T) {
	for name, r := range lineBreakers {
		if got := firstLine("first" + r + "FORGED"); got != "first" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := firstLine("one line"); got != "one line" {
		t.Errorf("an ordinary line: %q", got)
	}
}

// End to end: a pinned clone whose directory is named with a breaker, and
// one whose marker's selection holds one.
func TestAPinnedCloneCannotForgeARowOfTheListing(t *testing.T) {
	for name, r := range lineBreakers {
		record := pinsFixture(t)
		_ = record("org:acme")
		dir := filepath.Join(t.TempDir(), "c"+r+"FORGED")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, config.MarkerName), []byte(`{"for":"org:acme"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		pinDir(t, dir)
		bad := t.TempDir()
		esc := map[string]string{"\n": `\n`, "\u2028": `\u2028`, "\u2029": `\u2029`}[r]
		if err := os.WriteFile(filepath.Join(bad, config.MarkerName), []byte(`{"for":"acme`+esc+`FORGED"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		pinDir(t, bad)
		out, errb, code := runAntler(t, "context", "--list")
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", name, code, errb)
		}
		if strings.ContainsAny(out, "\u2028\u2029") {
			t.Errorf("%s: a raw separator was printed:\n%q", name, out)
		}
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "FORGED") {
				t.Errorf("%s: a pinned clone printed a row of its own:\n%s", name, out)
			}
		}
		if !strings.Contains(out, "not printable") {
			t.Errorf("%s: the refused marker does not say why:\n%s", name, out)
		}
	}
}

func pinDir(t *testing.T, dir string) {
	t.Helper()
	if err := state.RecordPin(state.PinsPath(), dir); err != nil {
		t.Fatal(err)
	}
}
