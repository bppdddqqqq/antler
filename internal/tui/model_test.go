package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
	bbforge "github.com/bppdddqqqq/antler/pkg/forge/bitbucketv1"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// runCmd runs a command and flattens any batch, returning every message it
// produced. A screen's load is a batch now -- the list and the identity
// lookup go out together -- so a test that called cmd() and type-asserted
// would see tea.BatchMsg and learn nothing.
func runCmd(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	var out []tea.Msg
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			out = append(out, runCmd(t, c)...)
		}
	case nil:
	default:
		out = append(out, msg)
	}
	return out
}

// loadedFor picks the message for one cache key out of what a command
// produced.
func loadedFor(t *testing.T, msgs []tea.Msg, k cacheKey) loadedMsg {
	t.Helper()
	for _, msg := range msgs {
		if l, ok := msg.(loadedMsg); ok && l.key.joined == k.joined {
			return l
		}
	}
	t.Fatalf("no result for %s in %v", k, msgs)
	return loadedMsg{}
}

// onPRs is a model sitting on a pull-request list, which is what most of
// these tests are about.
//
// The landing screen is the root menu now -- three systems are reachable and
// the menu is what names all three -- so a test whose subject is the
// pull-request list walks to it rather than assuming it is where a session
// starts. It returns the push's own command, which is the fetch the screen
// owes.
func onPRs(t *testing.T, opts Options, state string) (model, tea.Cmd) {
	t.Helper()
	m := newModel(opts)
	cmd := m.push(prsScreen(m.cache, opts, opts.Repo, state))
	return m, cmd
}

func TestQuitsOnQ(t *testing.T) {
	m := newModel(Options{})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if cmd == nil {
		t.Fatal("q returned no command; it must quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("q must produce tea.QuitMsg, got %T", cmd())
	}
}

// The window size arrives as a message, not a property that can be read at
// construction -- the Python TUI got it from curses at startup instead, and
// rendering before it arrives is the shape of bug this pins.
func TestWindowSizeIsRecorded(t *testing.T) {
	m := newModel(Options{})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	got := next.(model)
	if got.width != 120 || got.height != 40 {
		t.Fatalf("size = %dx%d, want 120x40", got.width, got.height)
	}
}

func TestViewRendersSomethingBeforeAnySizeArrives(t *testing.T) {
	m := newModel(Options{})
	if s := m.View(); strings.TrimSpace(s) == "" {
		t.Fatal("View returned nothing before a WindowSizeMsg; it must not render blank")
	}
}

// fakeCode answers one canned list, or one canned failure, without a directory
// or a server. It embeds forge.Code so the compiler fills in the methods no
// test here calls; a hand-written stub of all nine would go stale the moment
// the interface grows, and it is the interface, not this fake, that the
// screens are written against.
type fakeCode struct {
	forge.Code
	prs        []forge.PullRequest
	repos      []forge.Repo
	pr         *forge.PullRequest
	diff       *forge.Diff
	comments   []forge.Comment
	branches   []forge.Branch
	err        error
	me         string
	meErr      error
	calls      int
	sawRef     forge.RepoRef
	sawFil     forge.PRFilter
	sawProject string
	// sawRefs is every repository PRs was asked about, in order, for the
	// dashboard tests: sawRef keeps only the last, and a section covering
	// two repositories makes two calls.
	sawRefs []forge.RepoRef
	sawFils []forge.PRFilter
	// prCalls, meCalls and branchCalls count requests the request-budget
	// tests care about; PRs already has calls.
	prCalls, meCalls, branchCalls, repoCalls int
	// words and caps are what the host says of itself. nil is Bitbucket's --
	// every verdict, drafts editable, "decline" -- the vocabulary every
	// golden was drawn in; a test of another host sets its own.
	words *forge.Words
	caps  *forge.Capabilities
	// merge is what PR answers for a merge check, nil for none asked or a
	// pull request that is not open; mergeCalls counts those reads.
	merge      *forge.MergeCheck
	mergeCalls int
	// diffCalls counts diff reads: a preview and the screen it previews
	// share one.
	diffCalls int
}

func (f *fakeCode) Words() forge.Words {
	if f.words != nil {
		return *f.words
	}
	return forge.Words{Product: "Bitbucket", Decline: "decline"}
}

func (f *fakeCode) Capabilities() forge.Capabilities {
	if f.caps != nil {
		return *f.caps
	}
	return forge.Capabilities{Verdicts: []string{"approved", "needs-work", "unapproved"},
		Features: []string{forge.FeatureDraftEdit}}
}

// githubLike and gitlabLike are a fake host saying what those two say of
// themselves: GitHub withdraws no review and marks no draft ready over REST,
// GitLab records no needs-work, and both close rather than decline.
func githubLike(f *fakeCode) *fakeCode {
	f.words = &forge.Words{Product: "GitHub", Decline: "close"}
	f.caps = &forge.Capabilities{Verdicts: []string{"approved", "needs-work"}}
	return f
}

func gitlabLike(f *fakeCode) *fakeCode {
	f.words = &forge.Words{Product: "GitLab", Decline: "close"}
	f.caps = &forge.Capabilities{Verdicts: []string{"approved", "unapproved"}, Features: []string{forge.FeatureDraftEdit}}
	return f
}

func (f *fakeCode) Repos(_ context.Context, project string, _ int) ([]forge.Repo, error) {
	f.repoCalls++
	f.sawProject = project
	return f.repos, f.err
}

// PR counts a read of the pull request in prCalls and one asking its merge
// check in mergeCalls: the first is what seeding saves, the second the one
// read the pull request's own screen makes on purpose (G-P4).
func (f *fakeCode) PR(_ context.Context, _ forge.RepoRef, _ string, withMergeCheck bool) (*forge.PullRequest, *forge.MergeCheck, error) {
	if !withMergeCheck {
		f.prCalls++
		return f.pr, nil, f.err
	}
	f.mergeCalls++
	return f.pr, f.merge, f.err
}

func (f *fakeCode) Diff(_ context.Context, _ forge.RepoRef, _ string, _ string, _ int, _ int64) (*forge.Diff, error) {
	f.diffCalls++
	return f.diff, f.err
}

func (f *fakeCode) Comments(_ context.Context, _ forge.RepoRef, _ string, _ int) ([]forge.Comment, error) {
	return f.comments, f.err
}

func (f *fakeCode) Branches(_ context.Context, _ forge.RepoRef, _ forge.BranchQuery) ([]forge.Branch, error) {
	f.branchCalls++
	return f.branches, f.err
}

// Me is implemented rather than left to the embedded nil interface, which
// would panic. The badges ask for it on every list.
func (f *fakeCode) Me(_ context.Context) (forge.User, error) {
	f.meCalls++
	if f.meErr != nil {
		return forge.User{}, f.meErr
	}
	return forge.User{Name: f.me}, nil
}

func (f *fakeCode) PRs(_ context.Context, ref forge.RepoRef, fil forge.PRFilter) ([]forge.PullRequest, error) {
	f.calls++
	f.sawRef, f.sawFil = ref, fil
	f.sawRefs = append(f.sawRefs, ref)
	f.sawFils = append(f.sawFils, fil)
	return f.prs, f.err
}

// The screen is only a screen if something feeds it. The first push's command
// is that something: a model whose Init returns nil renders "loading" forever.
//
// What it asks for is now an INTENT -- a repo ref and a filter naming the
// user-facing state "open" -- rather than a path and a query string. Mapping
// that onto a server's vocabulary is the adapter's, which is the whole of
// amendment A1: this assertion would read the same against a GitLab source.
func TestTheListReadsThroughTheCodeHostAndReturnsTheRows(t *testing.T) {
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "Fix the thing", State: "OPEN"}}}
	m, cmd := onPRs(t, Options{Code: code, Repo: forge.ParseRepoRef("PROJ/repo-one")}, "open")
	if cmd == nil {
		t.Fatal("the screen owed no fetch; nothing would ever load")
	}
	msg := loadedFor(t, runCmd(t, cmd), m.listKey)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	prs, _ := msg.value.([]forge.PullRequest)
	if len(prs) != 1 || prs[0].ID != 823 {
		t.Fatalf("rows = %+v", prs)
	}
	if code.sawRef.String() != "PROJ/repo-one" {
		t.Fatalf("read ref = %q", code.sawRef.String())
	}
	if code.sawFil.State != "open" {
		t.Fatalf("filter state = %q, want the user-facing name the adapter maps", code.sawFil.State)
	}
	if code.sawFil.Limit != prFetchLimit {
		t.Fatalf("filter limit = %d, want %d", code.sawFil.Limit, prFetchLimit)
	}
}

// Init must build the stack, not merely plan to. bubbletea's Init has a VALUE
// receiver, so a push performed inside it mutates a copy and is discarded --
// leaving a TUI with no screens, no rows and no explanation.
func TestTheStackExistsBeforeTheFirstMessage(t *testing.T) {
	m := newModel(Options{Code: &fakeCode{}, Repo: forge.ParseRepoRef("PROJ/repo-one")})
	if len(m.stack) != 1 {
		t.Fatalf("stack has %d screens before any message, want 1", len(m.stack))
	}
	if m.current() == nil || m.current().Name != "root" {
		t.Fatalf("top screen = %+v", m.current())
	}
	if len(m.list.Rows) == 0 {
		t.Fatal("the list has no rows at all, not even a placeholder")
	}
}

func TestALoadedListReachesTheScreen(t *testing.T) {
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "Fix the thing", State: "OPEN"}}}
	m, _ := onPRs(t, Options{Code: code, Repo: forge.ParseRepoRef("PROJ/repo-one")}, "open")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	next, _ = next.(model).Update(loadedMsg{key: m.listKey, value: code.prs})
	got := next.(model)
	if !strings.Contains(got.View(), "Fix the thing") {
		t.Fatalf("View does not show the list:\n%s", got.View())
	}
	if got.status == "loading" {
		t.Fatal("status still says loading after the read landed")
	}
}

// A failed read must say so. Leaving "loading" up with the error swallowed is
// indistinguishable from a read still in flight, and that silence is the
// defect the error path exists to prevent.
func TestAFailedReadSaysSoInsteadOfLoadingForever(t *testing.T) {
	m, _ := onPRs(t, Options{}, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, err: errors.New("Is the VPN up?")})
	got := next.(model)
	if got.status == "loading" {
		t.Fatal("status still says loading after the read failed")
	}
	if !strings.Contains(got.View(), "Is the VPN up?") {
		t.Fatalf("View does not show the error:\n%s", got.View())
	}
}

// Every outcome resolves the permanent "loading" status, including the one
// where the caller wired no code host at all.
func TestAMissingCodeHostIsAnErrorRatherThanSilence(t *testing.T) {
	m, cmd := onPRs(t, Options{}, "open")
	loaded := loadedFor(t, runCmd(t, cmd), m.listKey)
	if loaded.err == nil {
		t.Fatal("a model with no code host must report an error, not an empty list")
	}
}

// The offline demo the verification record asks a person to run reads testdata
// through the real model, so the committed fixture has to be named for the
// call the model actually makes. Nothing else notices when it stops being: a
// stale name just puts an error on the screen, and the person running it has
// no way to tell that from a bug in the screen itself.
//
// Since amendment A2 the name is transport.replayKey's and the fixture is a
// recorded response, so this also pins that the demo directory is readable by
// the same seam antler itself replays through.
func TestTheCommittedFixtureAnswersTheReadTheModelMakes(t *testing.T) {
	m, cmd := onPRs(t, Options{
		Code: bbforge.New(replayClient(t, "testdata"), "example.invalid", "test-code"),
		Repo: forge.ParseRepoRef("PROJ/repo-one"),
	}, "open")
	loaded := loadedFor(t, runCmd(t, cmd), m.listKey)
	if loaded.err != nil {
		t.Fatal(loaded.err)
	}
	prs, _ := loaded.value.([]forge.PullRequest)
	if len(prs) < 2 {
		t.Fatalf("the demo fixture must hold more than one row, got %d", len(prs))
	}
}

// Rows are re-fitted when the size changes, because the width they were drawn
// at is part of the drawing.
func TestAResizeRefitsTheRowsThatWereAlreadyRead(t *testing.T) {
	long := strings.Repeat("x", 200)
	code := &fakeCode{prs: []forge.PullRequest{{ID: 1, Title: long, State: "OPEN"}}}
	m := newModel(Options{Code: code, Repo: forge.ParseRepoRef("PROJ/repo-one")})
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	next, _ = next.(model).Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	got := next.(model)
	for _, line := range strings.Split(got.View(), "\n") {
		if n := len([]rune(line)); n > 40 {
			t.Fatalf("a row is %d runes wide after a resize to 40: %q", n, line)
		}
	}
}

// Rail 3, as a test. A screen constructed before its fetch landed must fill in
// when the fetch lands; a []listRow captured at construction leaves the list
// permanently empty on first visit, because the fetch always lands afterwards.
func TestRowsAreRecomputedOnEveryReload(t *testing.T) {
	var calls int
	c := newCache(nil)
	k := key("synthetic")
	s := Screen{
		Name:  "synthetic",
		Title: "Synthetic",
		Key:   k,
		rowsFn: func() []listRow {
			calls++
			if _, _, ok := c.get(k); !ok {
				return []listRow{{Cells: []string{"loading..."}}}
			}
			return []listRow{{Cells: []string{"landed"}}}
		},
	}
	m := newModel(Options{})
	m.cache = c
	m.stack, m.marks = nil, nil
	m.push(s)
	if calls != 1 {
		t.Fatalf("rowsFn called %d times on push", calls)
	}
	if m.list.Rows[0].text() != "loading..." {
		t.Fatalf("row = %q before the fetch", m.list.Rows[0].text())
	}
	c.put(k, "anything")
	m.reload()
	if calls != 2 {
		t.Fatalf("rowsFn called %d times after reload; rows were captured at construction", calls)
	}
	if m.list.Rows[0].text() != "landed" {
		t.Fatalf("row = %q after the fetch landed; the screen never filled in", m.list.Rows[0].text())
	}
}

// push stashes the parent's cursor and pop restores it -- coming back to a
// list where you left it is the whole point of a two-pane browser. The child
// starts at row 0 regardless, because carrying the parent's index in only ever
// landed the cursor somewhere arbitrary.
func TestPushStartsAtTheTopAndPopComesBackWhereYouLeftOff(t *testing.T) {
	c := newCache(nil)
	rows := func(labels ...string) func() []listRow {
		return func() []listRow {
			out := make([]listRow, 0, len(labels))
			for _, l := range labels {
				out = append(out, listRow{Cells: []string{l}})
			}
			return out
		}
	}
	m := newModel(Options{})
	m.cache, m.stack, m.marks = c, nil, nil
	m.push(Screen{Name: "parent", rowsFn: rows("a", "b", "c", "d", "e")})
	m.list.move(3, 10)
	if m.list.Selected != 3 {
		t.Fatalf("selected = %d", m.list.Selected)
	}
	m.push(Screen{Name: "child", rowsFn: rows("x", "y")})
	if m.list.Selected != 0 {
		t.Fatalf("child started at row %d, want 0", m.list.Selected)
	}
	m.pop()
	if m.current().Name != "parent" {
		t.Fatalf("top screen = %q", m.current().Name)
	}
	if m.list.Selected != 3 {
		t.Fatalf("selected = %d after pop, want the parent's 3", m.list.Selected)
	}
}

// The root screen cannot be popped: there is nothing behind it, and popping it
// would leave the model with no screen at all.
func TestPopAtTheRootIsANoOp(t *testing.T) {
	m := newModel(Options{})
	before := len(m.stack)
	m.pop()
	if len(m.stack) != before {
		t.Fatalf("stack went from %d to %d", before, len(m.stack))
	}
}

// replace is not pop-then-push. pop would restore the parent's stashed cursor
// and push would stash a bogus one back, leaving marks describing a screen the
// user never visited.
func TestReplaceDoesNotDisturbTheParentsMark(t *testing.T) {
	c := newCache(nil)
	one := func() []listRow {
		return []listRow{{Cells: []string{"a"}}, {Cells: []string{"b"}}, {Cells: []string{"c"}}}
	}
	m := newModel(Options{})
	m.cache, m.stack, m.marks = c, nil, nil
	m.push(Screen{Name: "parent", rowsFn: one})
	m.list.move(2, 10)
	m.push(Screen{Name: "child", rowsFn: one})
	marksAfterPush := len(m.marks)
	m.replace(Screen{Name: "child-other", rowsFn: one})
	if len(m.marks) != marksAfterPush {
		t.Fatalf("replace changed the mark stack from %d to %d", marksAfterPush, len(m.marks))
	}
	if m.current().Name != "child-other" {
		t.Fatalf("top screen = %q", m.current().Name)
	}
	m.pop()
	if m.list.Selected != 2 {
		t.Fatalf("selected = %d after popping past a replace, want the parent's 2", m.list.Selected)
	}
}

// r drops this screen's entry so reload's own cache check re-issues the load.
// Anything that instead set a flag would have to be read somewhere else too.
func TestRefreshRefetchesThisScreenOnly(t *testing.T) {
	code := &fakeCode{prs: []forge.PullRequest{{ID: 1, Title: "one", State: "OPEN"}}}
	m, _ := onPRs(t, Options{Code: code, Repo: forge.ParseRepoRef("PROJ/repo-one")}, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := next.(model)
	before := code.calls
	next2, cmd := got.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil {
		t.Fatal("r issued no fetch")
	}
	runCmd(t, cmd)
	if code.calls != before+1 {
		t.Fatalf("PRs called %d times, want one more than %d", code.calls, before)
	}
	if _, _, ok := next2.(model).cache.get(next2.(model).listKey); ok {
		t.Fatal("r left the stale entry in the cache, so reload would not re-issue")
	}
}

// Moving through a list must not fetch a detail per row passed over. A
// fifty-row list scrolled end to end would otherwise issue fifty requests for
// forty-nine details nobody looked at; the Python TUI debounced for the same
// reason, at the same 150ms.
func TestScrollingAListDoesNotFetchADetailPerRowPassedOver(t *testing.T) {
	src := &fakeIssues{issues: []tracker.Issue{issueFor("PROJ-1", "one", "Open", "", ""), issueFor("PROJ-2", "two", "Open", "", ""), issueFor("PROJ-3", "three", "Open", "", "")}}
	opts := jiraOpts(src)
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))
	before := len(src.gotPaths)

	var last tea.Cmd
	for i := 0; i < 2; i++ {
		next, cmd := m.Update(rune1('j'))
		m, last = next.(model), cmd
	}
	if got := len(src.gotPaths) - before; got != 0 {
		t.Fatalf("%d requests were issued while the cursor was still moving", got)
	}
	// Only the row the cursor came to rest on fetches, and only when its
	// tick comes back.
	settled := runCmd(t, last)
	if len(settled) != 1 {
		t.Fatalf("the rest produced %d messages, want one tick", len(settled))
	}
	tick, ok := settled[0].(selectSettledMsg)
	if !ok {
		t.Fatalf("the wait produced %T, want a settle", settled[0])
	}
	next, cmd := m.Update(tick)
	runCmd(t, cmd)
	if got := len(src.gotPaths) - before; got == 0 {
		t.Fatal("the cursor settled and nothing was fetched")
	}
	if !strings.Contains(strings.Join(src.gotPaths, " "), "PROJ-3") {
		t.Fatalf("fetched %v, want the row the cursor rests on", src.gotPaths)
	}
	_ = next
}

// A tick for a row the cursor has already left lands nowhere. Without the
// generation check, a fast scroll would fire every debounced fetch it queued
// as soon as the ticks caught up -- the debounce would delay the requests
// rather than prevent them.
func TestASettleForARowAlreadyLeftFetchesNothing(t *testing.T) {
	src := &fakeIssues{issues: []tracker.Issue{issueFor("PROJ-1", "one", "Open", "", ""), issueFor("PROJ-2", "two", "Open", "", "")}}
	opts := jiraOpts(src)
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))
	next, _ := m.Update(rune1('j'))
	m = next.(model)
	stale := selectSettledMsg{gen: m.selectGen - 1}
	before := len(src.gotPaths)
	next2, cmd := m.Update(stale)
	runCmd(t, cmd)
	if len(src.gotPaths) != before {
		t.Fatalf("a stale settle fetched %d times", len(src.gotPaths)-before)
	}
	_ = next2
}

// While a prompt is open every keystroke belongs to it -- including q, which
// would otherwise quit in the middle of typing a query with a q in it.
func TestAPromptTakesEveryKeystrokeIncludingTheQuitKey(t *testing.T) {
	m := newModel(Options{})
	next, _ := m.Update(promptMsg{label: "jql: ", then: func(s string) tea.Cmd {
		return say("ran: " + s)
	}})
	m = next.(model)
	for _, r := range "quick" {
		n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = n.(model)
		if cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Fatalf("%q quit while a prompt was open", r)
			}
		}
	}
	if m.prompt == nil || m.prompt.typed != "quick" {
		t.Fatalf("the prompt holds %+v", m.prompt)
	}
	if !strings.Contains(m.View(), "quick") {
		t.Fatalf("the prompt is not on screen:\n%s", m.View())
	}
	n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if n.(model).prompt != nil {
		t.Fatal("Enter left the prompt open")
	}
	msgs := runCmd(t, cmd)
	if len(msgs) != 1 || msgs[0].(statusMsg).text != "ran: quick" {
		t.Fatalf("Enter produced %v", msgs)
	}
}

// Esc abandons a prompt and says so rather than leaving the user wondering
// whether it ran.
func TestEscapeCancelsAPromptWithoutRunningIt(t *testing.T) {
	var ran bool
	m := newModel(Options{})
	next, _ := m.Update(promptMsg{label: "/", then: func(string) tea.Cmd { ran = true; return nil }})
	n, _ := next.(model).Update(tea.KeyMsg{Type: tea.KeyEsc})
	if ran {
		t.Fatal("Esc ran the prompt's action")
	}
	if n.(model).prompt != nil {
		t.Fatal("Esc left the prompt open")
	}
	if !strings.Contains(n.(model).status, "cancel") {
		t.Fatalf("status = %q", n.(model).status)
	}
}
