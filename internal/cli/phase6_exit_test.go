package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// cliTwoBoardClones installs the multiorg profiles ONCE -- each install
// resets XDG_CONFIG_HOME -- and writes two central project configs, each with
// its own root: mainline (the spec's own example board) and site.
func cliTwoBoardClones(t *testing.T) (mainline, site string) {
	t.Helper()
	installMultiorg(t)
	write := func(name, doc string) string {
		root := t.TempDir()
		var p map[string]any
		if err := json.Unmarshal([]byte(doc), &p); err != nil {
			t.Fatal(err)
		}
		p["roots"] = []string{root}
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(config.UserProjectDir(), name+".json"), string(raw))
		return root
	}
	// Each board hides the tabs antler derives from the project, so both
	// stay the boards their sections declare: the subject here is two roots
	// handing over two boards, and internal/tui draws these files.
	mainline = write("mainline", `{"schema":"3.7","name":"mainline","organisations":{"primary":"inhouse","also":["public"]},`+
		`"settings":{"gitlab":{"repos":["inhouse/app"]},"github":{"repos":["public/antler"]}},`+
		`"tui":{"sections":[{"title":"Mainline","role":"issues","issues":{"mine":true}},`+
		`{"title":"Public reports","role":"issues","from":"public","issues":{}}],"refetchMinutes":15,`+
		`"hide":["inhouse/app","app","antler @public"]}}`)
	site = write("site", `{"schema":"3.7","name":"site","organisations":{"primary":"inhouse"},`+
		`"settings":{"gitlab":{"repos":["inhouse/app"]}},`+
		`"tui":{"sections":[{"title":"Site PRs","role":"code","code":{"state":"open"}}],"hide":["inhouse/app","app"]}}`)
	return mainline, site
}

// boardDocument is the board a program was handed: its sections and the
// organisations it holds options for, sorted.
func boardDocument(t *testing.T, o tui.Options) string {
	t.Helper()
	orgs := []string{}
	for k := range o.Orgs {
		orgs = append(orgs, k)
	}
	sort.Strings(orgs)
	raw, err := json.MarshalIndent(struct {
		Sections []config.Section `json:"sections"`
		Orgs     []string         `json:"orgs"`
	}{o.Sections, orgs}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

// Phase 6's exit, the design's sentence: "the TUI frame harness shows
// different boards from two project roots". This half: two clones on one
// machine, two project configs, and the board each hands the program --
// written to tests/fixtures/tui/boards/, which internal/tui's
// TestExitTwoProjectRootsDrawTwoBoards draws through the frame harness.
func TestExitTwoProjectRootsHandTheTUITwoBoards(t *testing.T) {
	// Resolved before any t.Chdir (pre-flight F17): the corpus is the
	// repository's, not the clone's.
	boardsDir, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "tui", "boards"))
	if err != nil {
		t.Fatal(err)
	}
	mainline, site := cliTwoBoardClones(t)
	t.Setenv("ANTLER_PROJECT", "") // the subject is resolution
	boards := map[string]string{}
	for _, tc := range []struct {
		name, root string
		every      time.Duration
	}{{"mainline", mainline, 15 * time.Minute}, {"site", site, 0}} {
		t.Chdir(tc.root)
		b := stubbedTUI(t, "")
		if err := b.run(); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if b.opts.RefetchEvery != tc.every {
			t.Errorf("%s refetches every %v, want %v", tc.name, b.opts.RefetchEvery, tc.every)
		}
		got := boardDocument(t, b.opts)
		path := filepath.Join(boardsDir, tc.name+".json")
		if *update {
			writeTestFile(t, path, got)
		}
		want, err := os.ReadFile(path)
		if err != nil || string(want) != got {
			t.Fatalf("%s's board:\n got %s\nwant %s (%v)", tc.name, got, want, err)
		}
		boards[tc.name] = got
	}
	if boards["mainline"] == boards["site"] {
		t.Fatal("two project roots handed the program the same board")
	}
}
