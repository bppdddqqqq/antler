package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

type board struct {
	Sections []config.Section `json:"sections"`
	Orgs     []string         `json:"orgs"`
}

func readBoard(t *testing.T, name string) board {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "tui", "boards", name+".json"))
	if err != nil {
		t.Fatalf("%v -- run internal/cli's TestExitTwoProjectRootsHandTheTUITwoBoards with -update first", err)
	}
	var b board
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// foreignDemoOptions is an organisation's entry with its own adapters, every
// title prefixed with the organisation, so its rows cannot pass for the root's.
func foreignDemoOptions(t *testing.T, org string) Options {
	t.Helper()
	o := demoOptions(t)
	o.Org = org
	o.Code = &fakeCode{me: org + "bot", prs: []forge.PullRequest{{ID: 7, Title: org + ": their pull request", State: "open"}}}
	// The issue's own read answers too: a one-repository GitHub
	// organisation's derived issue tab is the first list tab on a board
	// binding one (P6-E), and its detail pane is drawn.
	o.Issues = &fakeIssues{issues: []tracker.Issue{{Key: "#7", Summary: org + ": their issue", Status: "open"}},
		issue: &tracker.Issue{Key: "#7", Summary: org + ": their issue", Status: "open", Type: "Task"}}
	o.SectionIssues = sectionQueryStub
	o.Repos = []forge.RepoRef{forge.ParseRepoRef(org + "/antler")}
	o.Repo = o.Repos[0]
	o.RepoFor = func(name string) (forge.RepoRef, error) { return forge.ParseRepoRef(org + "/" + name), nil }
	return o
}

// Phase 6's exit, the drawing half: each board internal/cli handed over for
// its project root, drawn by the frame harness. The boards are read from the
// corpus TestExitTwoProjectRootsHandTheTUITwoBoards writes, so a change to
// what a root hands over fails here as a frame, and a change to how a board
// draws fails here against its golden.
func TestExitTwoProjectRootsDrawTwoBoards(t *testing.T) {
	frames := map[string]string{}
	for _, name := range []string{"mainline", "site"} {
		b := readBoard(t, name)
		opts := dashOptions(t, b.Sections...)
		if len(b.Orgs) > 0 {
			opts.Orgs = map[string]Options{}
			for _, org := range b.Orgs {
				opts.Orgs[org] = foreignDemoOptions(t, org)
			}
		}
		// The Overview's header carries the wall-clock minute, so the cache's
		// clock is held at the Overview tests' instant from before init.
		s := ovSession(t, opts, 100, 24)
		s.assertFrame(t)
		sc := s.screen()
		sc.assertMatchesGolden(t, "board-"+name)
		frames[name] = sc.String()
		// The first list tab, which draws what the board drew before the
		// Overview led it: a list screen, so a section is still exercised.
		s.press("l")
		s.assertFrame(t)
		s.screen().assertMatchesGolden(t, "board-"+name+"-tab")
	}
	if frames["mainline"] == frames["site"] {
		t.Fatal("two boards drew the same frame")
	}
	if !strings.Contains(frames["mainline"], "Public reports @public") || strings.Contains(frames["site"], "@public") {
		t.Fatal("the from section is not named on mainline's tab row, or site has one")
	}
}
