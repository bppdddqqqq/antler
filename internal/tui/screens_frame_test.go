package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/markup"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// The frame tests. Every one of these drives the model to a screen and then
// looks at what a person would see, rather than at what a renderer returned.

// demoOptions is a whole session's worth of canned answers: a code host, a
// Jira source and a Confluence source, with nothing real in any of them. It is
// what the walk below drives.
func demoOptions(t *testing.T) Options {
	t.Helper()
	code := &fakeCode{
		me: "psample",
		prs: []forge.PullRequest{
			{ID: 823, Title: "Fix the thing", State: "open",
				Author: forge.User{DisplayName: "Pat Sample"},
				Source: forge.Ref{Display: "feature/x"}, Target: forge.Ref{Display: "master"},
				URL: "https://code.invalid/PROJ/repo-one/pull-requests/823",
				Reviewers: []forge.Reviewer{
					{User: forge.User{Name: "psample", DisplayName: "Pat Sample"}, Status: "unapproved"},
				}},
			{ID: 812, Title: "Tidy the other thing", State: "open", Draft: true,
				Author: forge.User{DisplayName: "Someone Else"}},
		},
		repos: []forge.Repo{
			{Ref: forge.ParseRepoRef("PROJ/repo-one"), Name: "Repo One", Slug: "repo-one"},
			{Ref: forge.ParseRepoRef("PROJ/repo-two"), Name: "Repo Two", Slug: "repo-two"},
		},
		branches: []forge.Branch{
			{Ref: forge.Ref{Display: "feature/x"}},
			{Ref: forge.Ref{Display: "feature/y"}},
		},
		diff: &forge.Diff{Files: []forge.FileDiff{{
			Path: "src/app.go",
			Hunks: []forge.Hunk{{Header: "@@ -10,3 +20,3 @@", Lines: []forge.Line{
				{Type: "context", Text: "func main() {", SourceLine: 10, DestLine: 20},
				{Type: "removed", Text: "\tfmt.Println(\"old\")", SourceLine: 11, DestLine: 21},
				{Type: "added", Text: "\tfmt.Println(\"new\")", SourceLine: 12, DestLine: 21},
			}},
			}}}},
		comments: []forge.Comment{
			{ID: 501, Text: "Is this the right spelling?",
				Author:  forge.User{DisplayName: "Reviewer One"},
				Anchor:  &forge.Anchor{File: "src/app.go", Line: anchorLineOf(21)},
				Replies: []forge.Comment{{ID: 502, Text: "Fixed.", Author: forge.User{DisplayName: "Pat Sample"}}}},
		},
	}
	// The detail pane's issue is supplied as well as the list's rows: the
	// golden frames show a list AND the detail beside it, so a fake that
	// answers only the search renders half a screen and the goldens would
	// record that half as correct.
	detail := issueFor("PROJ-100", "The first ticket", "In Progress", "High", "Ann")
	detail.Type = "Bug"
	detail.Reporter = &tracker.User{DisplayName: "Bo"}
	detail.Description = tracker.Doc{Rows: markup.WikiToLines("h2. What happened\n* it broke\n* twice")}
	opts := jiraOpts(&fakeIssues{
		issues: []tracker.Issue{
			issueFor("PROJ-100", "The first ticket", "In Progress", "High", "Ann"),
			issueFor("PROJ-101", "The second ticket", "Open", "Low", "Bo"),
		},
		issue: &detail,
		comments: []tracker.Comment{
			{ID: "9001", Author: tracker.User{DisplayName: "Ann"}, Created: "2026-09-14T10:00:00.000+0200",
				Body: tracker.Doc{Rows: markup.WikiToLines("Reproduced on the second run.")}},
			{ID: "9002", Author: tracker.User{DisplayName: "Bo"}, Created: "2026-09-15T09:30:00.000+0200",
				Body: tracker.Doc{Rows: markup.WikiToLines("Fixed on the branch.\nNeeds a review.")}},
		},
	})
	opts.Code = code
	opts.Repo = forge.ParseRepoRef("PROJ/repo-one")
	opts.Repos = []forge.RepoRef{forge.ParseRepoRef("PROJ/repo-one"), forge.ParseRepoRef("PROJ/repo-two")}
	opts.Project = "PROJ"
	opts.Wiki = &fakeWiki{
		spaces: []wiki.Space{{Key: "ENG", Name: "Engineering"}},
		pages:  []wiki.Page{{ID: "12345", Title: "Release notes", Space: wiki.Space{Key: "ENG"}}},
		page: &wiki.Page{
			ID: "12345", Title: "Release notes",
			Space: wiki.Space{Key: "ENG"}, Version: 7,
			Body: "What changed",
		},
	}
	opts.CQL = func(q string) string { return q }
	opts.QuoteContext = true
	return opts
}

// The frame is the terminal's shape at every size, on every screen.
//
// This is the check a unit test structurally cannot make. A renderer returning
// correct rows still produces a broken screen if one of them is a rune too
// wide -- the row wraps and pushes everything below it down a line -- or if
// the frame is short, which leaves the status bar floating in the middle
// instead of pinned to the bottom. Both were live: the help line was uncapped
// until a 40-column window rendered 80 runes of it, and the frame was as tall
// as its content until this test asked.
func TestTheFrameIsTheTerminalsShapeAtEverySize(t *testing.T) {
	sizes := []struct{ w, h int }{
		{80, 24}, {40, 12}, {200, 60}, {60, 15}, {120, 30},
	}
	walks := []struct {
		name string
		keys []string
	}{
		{"the root menu", nil},
		{"a pull-request list", []string{"2", "j", "enter"}},
		{"one pull request", []string{"2", "j", "enter", "enter"}},
		{"a diff", []string{"2", "j", "enter", "enter", "j", "enter"}},
		{"a diff, in the pane", []string{"2", "j", "enter", "enter", "j", "enter", "tab"}},
		{"the comment threads", []string{"2", "j", "enter", "enter", "j", "j", "enter"}},
		{"the branches", []string{"2", "j", "j", "enter"}},
		{"the repositories", []string{"2", "enter"}},
		{"my issues", []string{"1", "enter"}},
		{"one issue", []string{"1", "enter", "enter"}},
		{"one issue's comments row", []string{"1", "enter", "enter", "j"}},
		{"one issue's comments", []string{"1", "enter", "enter", "j", "enter"}},
		{"the spaces", []string{"3", "enter"}},
		{"the help", []string{"?"}},
	}
	for _, size := range sizes {
		for _, walk := range walks {
			name := fmt.Sprintf("%dx%d %s", size.w, size.h, walk.name)
			t.Run(name, func(t *testing.T) {
				s := newSession(t, demoOptions(t), size.w, size.h)
				s.press(walk.keys...)
				s.screen().assertWellFormed(t, size.w, size.h)
			})
		}
	}
}

// The frames on record. One per screen at one size, so a change to any of
// them has to be looked at and accepted rather than noticed later -- which is
// the only defence there is against a layout that drifts a column at a time.
//
// Regenerate with: go test ./internal/tui/ -run TestTheScreensLookLikeThis -update
func TestTheScreensLookLikeThis(t *testing.T) {
	for _, walk := range []struct {
		golden string
		keys   []string
	}{
		{"root", nil},
		{"prs", []string{"2", "j", "enter"}},
		{"pr", []string{"2", "j", "enter", "enter"}},
		{"diff", []string{"2", "j", "enter", "enter", "j", "enter", "tab"}},
		{"threads", []string{"2", "j", "enter", "enter", "j", "j", "enter", "tab"}},
		{"branches", []string{"2", "j", "j", "enter"}},
		{"repos", []string{"2", "enter"}},
		{"issues", []string{"1", "enter"}},
		{"issue", []string{"1", "enter", "enter"}},
		{"issue-comments", []string{"1", "enter", "enter", "j", "enter"}},
		{"spaces", []string{"3", "enter"}},
		{"page", []string{"3", "enter", "enter", "enter"}},
		{"help", []string{"?"}},
	} {
		t.Run(walk.golden, func(t *testing.T) {
			s := newSession(t, demoOptions(t), 80, 24)
			s.press(walk.keys...)
			sc := s.screen()
			sc.assertWellFormed(t, 80, 24)
			sc.assertMatchesGolden(t, walk.golden)
		})
	}
}

// The root menu as dev/tui-walk.py's terminal shows it: under --fixtures, so
// the status row leads with the replay marker. The walk compares a real
// terminal with this frame, row for row; it used to rebuild the marker's row
// from root.txt by cutting it at 80 columns, which stopped being what the
// program draws once the row's keys were dropped whole rather than cut
// (G-S5).
//
// The walk's other corpora each have one too (root-replay-<corpus>), drawn
// over fakes that fill the roles the corpus's profile fills and name
// themselves as its hosts do: the menu's rows are those names, so the Data
// Center golden says nothing about a GitHub terminal.
//
// Regenerate with: go test ./internal/tui/ -run TestTheRootMenuUnderReplayLooksLikeThis -update
func TestTheRootMenuUnderReplayLooksLikeThis(t *testing.T) {
	for _, c := range []struct {
		golden string
		shape  func(*Options)
	}{
		{"root-replay", func(*Options) {}},
		// tests/fixtures/replay-github: issues and code, no wiki. Its two
		// repositories leave the issues role no one project, so no issue
		// tab is derived and the board says so in a note, which the status
		// row counts.
		{"root-replay-github", func(o *Options) {
			githubLike(o.Code.(*fakeCode))
			o.Wiki = nil
			o.BoardNotes = []string{"antler derives no issue-list tab: the issues role names no project here, " +
				"so there is no project's issue list to show."}
		}},
		// tests/fixtures/replay-gitlab: all three roles from one source, and
		// the same note for the same reason. Its wiki cannot be searched.
		{"root-replay-gitlab", func(o *Options) {
			gitlabLike(o.Code.(*fakeCode))
			o.Wiki = namedWiki{fakeWiki: o.Wiki.(*fakeWiki), product: "GitLab wiki", unsearchable: true}
			o.BoardNotes = []string{"antler derives no issue-list tab: the issues role names no project here, " +
				"so there is no project's issue list to show."}
		}},
		// tests/fixtures/replay-jira-cloud: issues and Confluence, no code
		// host; its one project derives its issue tab, so no note.
		{"root-replay-jira-cloud", func(o *Options) {
			o.Code = nil
		}},
	} {
		t.Run(c.golden, func(t *testing.T) {
			opts := demoOptions(t)
			opts.Replaying = "fixtures"
			c.shape(&opts)
			s := newSession(t, opts, 80, 24)
			sc := s.screen()
			sc.assertWellFormed(t, 80, 24)
			if !strings.HasPrefix(sc.row(23), "  "+replayMarker+"   ") {
				t.Fatalf("the status row does not lead with the marker: %q", sc.row(23))
			}
			sc.assertMatchesGolden(t, c.golden)
		})
	}
}

// A capped Bitbucket diff lists files whose hunks were never sent
// (forge.FileDiff.HunksMissing). On screen they must say so, in the list and
// in the pane, rather than read "+0 -0" as a file that changed nothing.
//
// Regenerate with: go test ./internal/tui/ -run TestACappedDiffSaysWhichFilesHaveNoHunks -update
func TestACappedDiffSaysWhichFilesHaveNoHunks(t *testing.T) {
	opts := demoOptions(t)
	code := opts.Code.(*fakeCode)
	capped := *code.diff
	capped.Truncated, capped.FilesListed = true, true
	capped.Files = append(append([]forge.FileDiff{}, capped.Files...),
		forge.FileDiff{Path: "src/big.go", SrcPath: "src/big.go", Hunks: []forge.Hunk{}, HunksMissing: true})
	code.diff = &capped
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "enter", "j", "enter", "j", "tab")
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	sc.assertMatchesGolden(t, "diff-capped")
	frame := strings.Join(sc, "\n")
	if strings.Contains(frame, "+0 -0") {
		t.Errorf("a file with no hunks is drawn as an empty change:\n%s", frame)
	}
}

// A SEQUENCE of sizes, not one size, and back to where it started.
//
// Every other size check above builds a session at one size and looks at it,
// so nothing here has ever asked what a model that has been through several
// sizes draws -- and "shrink it cruelly, then grow it back" is where a
// terminal defect shows up that no single size produces. The sizes are
// dev/tui-walk.py's own, so the two harnesses ask the same question of the
// two halves they can each see.
//
// BE CLEAR ABOUT WHAT THIS DOES NOT COVER. It was written while diagnosing a
// resize failure the pty walk reported, and it PASSED BEFORE THAT FIX as well
// as after: the defect was in the walk's terminal emulator, which mis-parsed
// an escape sequence a pty read boundary had cut in half, and a Go test that
// reads View()'s string can see neither a read boundary nor an escape
// sequence. What this pins is the other half -- that the model itself is not
// where such a failure comes from -- which is exactly what made the diagnosis
// land on the harness. Anyone reading this after a later resize report should
// expect it to stay green and go and read the walk.
func TestAResizeSequenceLeavesTheFrameTheTerminalsShape(t *testing.T) {
	sizes := []struct{ w, h int }{
		{132, 40}, {72, 20}, {61, 16}, {40, 12}, {24, 8}, {100, 30},
	}
	s := newSession(t, demoOptions(t), 100, 30)
	s.press("2", "j", "enter")
	for _, size := range sizes {
		s.send(tea.WindowSizeMsg{Width: size.w, Height: size.h})
		s.screen().assertWellFormed(t, size.w, size.h)
	}
	// Back at the size it started from, it must draw what a run that started
	// there draws: anything of an older width left behind fails this.
	fresh := newSession(t, demoOptions(t), 100, 30)
	fresh.press("2", "j", "enter")
	want, got := fresh.screen(), s.screen()
	if len(want) != len(got) {
		t.Fatalf("%d rows fresh, %d after the sequence", len(want), len(got))
	}
	for i := range want {
		if want[i] != got[i] {
			t.Errorf("row %d\n  fresh: %q\n  after: %q", i, want[i], got[i])
		}
	}
}

// The status bar is the LAST row, whatever is above it. It is where the cache
// age, the search feedback and every write hint are said, and a bar that moves
// up and down as a list grows is one a reader has to hunt for.
func TestTheStatusBarIsPinnedToTheBottom(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	for _, keys := range [][]string{nil, {"2", "j", "enter"}, {"1", "enter"}} {
		s = newSession(t, demoOptions(t), 80, 24)
		s.press(keys...)
		last := s.screen().row(23)
		// `? help` is the one key every screen's row keeps (G-S5).
		if !strings.Contains(last, "? help") {
			t.Errorf("after %v the last row is %q, want the status bar", keys, last)
		}
	}
}

// An error is said on the screen, not only in the model. A read that failed
// and left "loading" up is indistinguishable from one still in flight.
func TestAFailedReadReachesTheFrame(t *testing.T) {
	opts := demoOptions(t)
	opts.Code = &fakeCode{err: errTest}
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter")
	sc := s.screen()
	if !sc.contains("Is the VPN up?") {
		t.Fatalf("the failure is not on screen:\n%s", sc)
	}
	sc.assertWellFormed(t, 80, 24)
}

// The modal draws over the screen and still leaves it the terminal's shape --
// which is the case a row-level test would never reach, because the modal is
// drawn by View and by nothing else.
func TestTheWriteModalKeepsTheFrameWellFormed(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	demo := demoOptions(t)
	demo.NewWriter = opts.NewWriter
	s := newSession(t, demo, 80, 24)
	s.press("2", "j", "enter", "v")
	sc := s.screen()
	if !sc.contains("Approve pull request #823") || !sc.contains("Preview — nothing sent yet.") {
		t.Fatalf("the modal does not say what it would send:\n%s", sc)
	}
	sc.assertWellFormed(t, 80, 24)
	// And the gate's own request, one key away.
	s.press("r")
	if sc := s.screen(); !sc.contains("[dry-run]") {
		t.Fatalf("r does not show the dry-run:\n%s", sc)
	}
	s.screen().assertWellFormed(t, 80, 24)
}

// The create modal on record: what it does in words, the reviewer warning,
// antler pr create's own summary under it, and the title and description
// that will be sent, drawn over the Branches screen it was started from. The
// spec asks for a golden per create modal, because the order of those is
// what a person reads before typing yes; the gate's request is behind r.
//
// Regenerate with: go test ./internal/tui/ -run TestTheCreateModalLooksLikeThis -update
func TestTheCreateModalLooksLikeThis(t *testing.T) {
	writer, _ := writerOpts(t, nil)
	opts := demoOptions(t)
	opts.NewWriter = writer.NewWriter
	opts.PRCreateDefaults = func(context.Context, forge.RepoRef, string) create.PRDefaults {
		return create.PRDefaults{Target: "develop", Reviewers: []string{"c.dev"}, ReviewersKnown: true}
	}
	opts.PlanPRCreate = func(ctx context.Context, r create.PRRequest) (create.PRPlan, error) {
		p, err := stubPlanPRCreate(nil, nil)(ctx, r)
		p.Warning = "\n  warning: 1 reviewer login(s) the directory does not confirm\n"
		return p, err
	}
	opts.editorFn = func(tpl string) (string, error) { return fill(t, tpl, "Add it", "why"), nil }
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "j", "enter", "C")
	sc := s.screen()
	for _, want := range []string{"Create a pull request from feature/x", "warning: 1 reviewer",
		"CREATE a pull request", "Add it", "Preview — nothing sent yet."} {
		if !sc.contains(want) {
			t.Fatalf("the create modal lacks %q:\n%s", want, sc)
		}
	}
	sc.assertWellFormed(t, 80, 24)
	sc.assertMatchesGolden(t, "create-modal")
}

// The issue create's confirm modal, the counterpart of the pull request's
// above: antler issue create's summary line over the gate's own dry-run, and the
// typed yes it asks for. Driven from my issues, where I starts a plain issue.
//
// Regenerate with: go test ./internal/tui/ -run TestTheIssueCreateModalLooksLikeThis -update
func TestTheIssueCreateModalLooksLikeThis(t *testing.T) {
	issues, _ := issueCreateOpts(t, nil)
	opts := demoOptions(t)
	opts.NewIssueWriter = issues.NewIssueWriter
	opts.PlanIssueCreate = issues.PlanIssueCreate
	opts.IssueCreateDefaults = issues.IssueCreateDefaults
	opts.editorFn = func(tpl string) (string, error) { return fill(t, tpl, "It broke", "why"), nil }
	s := newSession(t, opts, 80, 24)
	s.press("1", "enter", "I")
	sc := s.screen()
	for _, want := range []string{"Create an issue in PROJ", "CREATE a Task in Jira project PROJ?",
		"Preview — nothing sent yet.", "type yes and press Enter to send"} {
		if !sc.contains(want) {
			t.Fatalf("the issue create modal lacks %q:\n%s", want, sc)
		}
	}
	sc.assertWellFormed(t, 80, 24)
	sc.assertMatchesGolden(t, "create-issue-modal")
}

// Y is one of the two keys this change adds (#125), and nothing else in the
// suite presses it: TestNavKeysAndTheirAliases only checks that navFor
// returns "yank-url" for the string "Y", never that the key actually copies
// anything. This drives it end to end -- onto a pull-request row, through
// handleKey's "yank-url" arm, into yankURL and urlForCurrentRow -- and checks
// both that the real copy happened and that the status line says so, the way
// a person watching the screen would judge it.
func TestYCopiesTheSelectedRowsURL(t *testing.T) {
	opts := demoOptions(t)
	var copied string
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "Y")
	const want = "https://code.invalid/PROJ/repo-one/pull-requests/823"
	if copied != want {
		t.Fatalf("Y copied %q, want %q", copied, want)
	}
	sc := s.screen()
	if !sc.contains("copied " + want) {
		t.Fatalf("the status line does not report what Y copied:\n%s", sc)
	}
	sc.assertWellFormed(t, 80, 24)
}

// i copies the bare id rather than the URL, end to end the way Y's test drives
// Y: on a pull-request row, on that pull request's own menu, and on an issue
// row. Each is a different branch of idForCurrentRow.
func TestICopiesTheSelectedRowsID(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []string
		want string
	}{
		{"a pull-request row", []string{"2", "j", "enter", "i"}, "823"},
		{"a pull request's own menu", []string{"2", "j", "enter", "enter", "i"}, "823"},
		{"an issue row", []string{"1", "enter", "i"}, "PROJ-100"},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts := demoOptions(t)
			var copied string
			opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
			s := newSession(t, opts, 80, 24)
			s.press(c.keys...)
			if copied != c.want {
				t.Fatalf("i copied %q, want %q", copied, c.want)
			}
			sc := s.screen()
			if !sc.contains("copied " + c.want) {
				t.Fatalf("the status line does not report what i copied:\n%s", sc)
			}
			sc.assertWellFormed(t, 80, 24)
		})
	}
}

// d is the other of the two keys this change adds, and is exercised on a pull
// request's own menu -- the one screen Q2 of the plan says it opens the Diff
// from, by handing that row's payload to the screen's own onEnter, the same
// path Enter takes. Nothing before this pressed it either.
func TestDOpensTheDiffFromAPullRequestsOwnMenu(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("2", "j", "enter", "enter", "d")
	sc := s.screen()
	if !sc.contains("Diff #823") {
		t.Fatalf("d did not open the Diff from the pull request's own menu:\n%s", sc)
	}
	sc.assertWellFormed(t, 80, 24)
}

// A prompt is drawn too, and a long query does not push the layout around.
func TestAPromptKeepsTheFrameWellFormed(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("/")
	s.typeIn(strings.Repeat("long query ", 12))
	s.screen().assertWellFormed(t, 80, 24)
}

// A title holding a line break used to end its row early and start one the
// frame never counted, so the frame was a line too tall and bubbletea dropped
// the TOP row to fit -- the dashboard lost its tab bar (found 2026-09-25 by the
// pty walk). An ESC in the same title could restyle the terminal. The row must
// stay one line, the heading must stay on row 0, and no escape may survive.
func TestAMultiLineTitleStaysOnItsOwnRow(t *testing.T) {
	opts := demoOptions(t)
	code := opts.Code.(*fakeCode)
	code.prs = append([]forge.PullRequest{{ID: 900, State: "open",
		Title:  "First line of the title.\r\nSecond line\nthird\rfourth \x1b[2Jafter",
		Author: forge.User{DisplayName: "Someone Else"}}}, code.prs...)
	for _, size := range []struct{ w, h int }{{80, 24}, {200, 30}} {
		s := newSession(t, opts, size.w, size.h)
		s.press("2", "j", "enter")
		sc := s.screen()
		sc.assertWellFormed(t, size.w, size.h)
		if !strings.Contains(sc.row(0), "PROJ/repo-one") {
			t.Errorf("%dx%d: row 0 is %q, want the list's heading -- a row split in two pushes it off", size.w, size.h, sc.row(0))
		}
		// At 80 the title is cut with an ellipsis, which is correct; at 200
		// it fits, so its breaks must read as spaces.
		if size.w >= 200 && !sc.contains("First line of the title. Second line third fourth") {
			t.Errorf("%dx%d: the title is not on one row, its breaks as spaces:\n%s", size.w, size.h, sc)
		}
		if strings.Contains(s.m.View(), "\x1b[2J") {
			t.Errorf("%dx%d: a server's escape sequence reached the terminal", size.w, size.h)
		}
	}
}

// The list's last column takes every cell its pane has left, so a long or cut
// cell ends on the pane's last cell -- and the detail pane's first cell has to
// be blank, or the two run together (#236). At 100 columns the Mine section's
// title filled its pane exactly and its detail heading started in the next
// cell. Every width here cuts at least one list cell, which is the same
// exact fill, so a frame passes only if the gutter is something the list
// cannot reach.
func TestTheListAndDetailPanesNeverTouch(t *testing.T) {
	for _, width := range []int{50, 80, 100, 120} {
		for _, walk := range []struct {
			name string
			opts func(*testing.T) Options
			keys []string
		}{
			{"issues", demoOptions, []string{"1", "enter"}},
			{"prs", demoOptions, []string{"2", "j", "enter"}},
			{"dashboard", func(t *testing.T) Options {
				return dashOptions(t, mineSection, reviewSection, assignedSection)
			}, nil},
		} {
			t.Run(fmt.Sprintf("%s-%d", walk.name, width), func(t *testing.T) {
				s := newSession(t, walk.opts(t), width, 20)
				s.press(walk.keys...)
				s.assertFrame(t)
				assertPanesGuttered(t, s.screen(), width, s.m.tabRows())
			})
		}
	}
}

// assertPanesGuttered requires the detail pane's first cell to be blank on
// every row the two panes share: everything below the tab row and above the
// status bar. At framedMinWidth and over that cell is the detail frame's left
// edge instead, which separates the panes as well as a blank does and is
// something no list cell can reach either.
func assertPanesGuttered(t *testing.T, sc screenshot, width, tabRows int) {
	t.Helper()
	listW := width / 2
	sep := " "
	if width >= framedMinWidth {
		sep = "│┃╭┏╰┗"
	}
	for i := tabRows; i < len(sc)-1; i++ {
		row := []rune(sc[i])
		if listW < len(row) && !strings.ContainsRune(sep, row[listW]) {
			t.Errorf("row %d has no gutter at column %d:\n%q\n%s", i, listW, sc[i], sc)
		}
	}
}
