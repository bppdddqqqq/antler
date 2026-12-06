package tui

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The waste the issue describes is a cursor pausing on twenty rows and leaving
// twenty uncancellable requests behind it. This is the fix, at the seam where
// it happens.
func TestMovingOffARowCancelsItsDetailFetch(t *testing.T) {
	src := &fakeIssues{
		issues: []tracker.Issue{
			issueFor("PROJ-1", "one", "Open", "", ""),
			issueFor("PROJ-2", "two", "Open", "", ""),
		},
	}
	opts := jiraOpts(src)
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))

	// The cursor is on row 0 and its fetch is waiting on the debounce; drive
	// the settle by hand, the way the debounce tests already do.
	next, cmd := m.Update(selectSettledMsg{gen: m.selectGen})
	m = next.(model)
	runCmd(t, cmd)
	if len(src.gotCtx) != 1 {
		t.Fatalf("the settled row fetched %d times, want 1", len(src.gotCtx))
	}
	ctx := src.gotCtx[0]
	if ctx.Err() != nil {
		t.Fatalf("the fetch was cancelled before the cursor moved: %v", ctx.Err())
	}

	next2, _ := m.Update(rune1('j'))
	m = next2.(model)
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("the cursor left the row and its fetch is still live (%v)", ctx.Err())
	}
}

// The cancel is for the cursor LEAVING a row, and selectCurrent also runs from
// reload() on every result that lands. Cancelling on those too would cost a
// request rather than save one: issueDetail asks for an issue and its comments
// under one context, so the comments landing would kill the issue fetch still
// in flight and re-arm it -- three requests where there are two today, on the
// busiest detail pane in the tool. The pull-request and branch lists amplify
// it, because their loads batch an identity lookup whose result lands as an
// unrelated message.
func TestAnUnrelatedResultLeavesTheDetailFetchInFlight(t *testing.T) {
	src := &fakeIssues{issues: []tracker.Issue{issueFor("PROJ-1", "one", "Open", "", "")}}
	opts := jiraOpts(src)
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))

	next, cmd := m.Update(selectSettledMsg{gen: m.selectGen})
	m = next.(model)
	runCmd(t, cmd)
	if len(src.gotCtx) != 1 {
		t.Fatalf("the settled row fetched %d times, want 1", len(src.gotCtx))
	}
	ctx := src.gotCtx[0]

	// The sibling comment fetch landing is exactly this shape: a result for
	// another key, which reloads, which calls selectCurrent. The cursor has
	// not moved, so the issue fetch must still be live.
	next2, _ := m.Update(loadedMsg{key: issueCommentsKey("", "PROJ-1"), value: []tracker.Comment(nil)})
	m = next2.(model)
	if ctx.Err() != nil {
		t.Fatalf("an unrelated result cancelled a fetch the cursor never left: %v", ctx.Err())
	}
	if len(src.gotCtx) != 1 {
		t.Fatalf("the row was fetched %d times, want 1", len(src.gotCtx))
	}
}

// A cancellation is not a server failure, and all three halves of that matter.
//
// Caching it poisons the key the user is walking back to, because reload
// refetches on a MISS and a cached error is a hit. Putting it on m.err paints
// a failure banner for something the user did on purpose. And RELOADING on it
// is a loop: a reload calls selectCurrent, which cancels the fetch that
// replaced this one, whose cancellation reloads, and round again. Dropping the
// message whole is what breaks the chain, and is the reason cancelling can be
// unconditional at all.
func TestACancelledFetchIsNotCachedDoesNotErrAndDoesNotReload(t *testing.T) {
	m := newModel(Options{})
	k := key("some", "row")
	next, cmd := m.Update(loadedMsg{key: k, err: context.Canceled})
	m = next.(model)
	if _, _, ok := m.cache.get(k); ok {
		t.Fatal("a cancellation was cached, which poisons the key the user is returning to")
	}
	if m.err != nil {
		t.Fatalf("a cancellation set m.err to %v", m.err)
	}
	if cmd != nil {
		t.Fatal("a cancellation reloaded, which cancels the fetch that replaced it")
	}
}

// One row's detail costs one request per key it needs, however many other
// results land while those requests are out.
//
// This used to be the opposite test. issueDetail's two halves land
// separately, and the first one reloading re-armed the debounce for the half
// still out; the settle that followed cancelled that request -- already on the
// wire, already paid for -- and sent it again. So a row the cursor never left
// cost three requests, and every unrelated result landing meanwhile (a
// dashboard tab, the identity lookup, a slow reply under throttling) cost one
// more. Under a request budget that is the difference between a browser that
// keeps up and one that spends its budget asking twice.
func TestARowsDetailIsAskedForOncePerKeyWhateverLandsMeanwhile(t *testing.T) {
	src := &fakeIssues{
		issues: []tracker.Issue{
			issueFor("PROJ-1", "one", "Open", "", ""),
			issueFor("PROJ-2", "two", "Open", "", ""),
		},
		issue: &tracker.Issue{Key: "PROJ-1", Summary: "one"},
	}
	opts := jiraOpts(src)
	opts.selectDebounce = time.Nanosecond
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))

	next, cmd := m.Update(selectSettledMsg{gen: m.selectGen})
	m = next.(model)
	out := runCmd(t, cmd)
	if len(src.gotCtx) != 1 || src.commentCalls != 1 {
		t.Fatalf("the settle asked for the issue %d times and its comments %d, want 1 and 1",
			len(src.gotCtx), src.commentCalls)
	}
	ctxA := src.gotCtx[0]
	issueMsg := loadedFor(t, out, issueKeyFor("", "PROJ-1"))

	// The comments land first, with the issue still out. Then things that
	// have nothing to do with this row land too, each of which reloads.
	for _, msg := range []tea.Msg{
		loadedFor(t, out, issueCommentsKey("", "PROJ-1")),
		loadedMsg{key: key("some", "other", "list"), value: []string{}},
		loadedMsg{key: meKeyFor(""), value: "someone"},
	} {
		next, cmd = m.Update(msg)
		m = next.(model)
		runCmd(t, cmd)
		// And any settle that could have been armed, fires.
		next, cmd = m.Update(selectSettledMsg{gen: m.selectGen})
		m = next.(model)
		runCmd(t, cmd)
	}
	if len(src.gotCtx) != 1 || src.commentCalls != 1 {
		t.Fatalf("with the issue still out, the row asked for it %d times and its comments %d; want 1 and 1",
			len(src.gotCtx), src.commentCalls)
	}
	if ctxA.Err() != nil {
		t.Fatalf("a request for the row the cursor is still on was cancelled: %v", ctxA.Err())
	}

	next, cmd = m.Update(issueMsg)
	m = next.(model)
	runCmd(t, cmd)
	if len(src.gotCtx) != 1 {
		t.Fatalf("the issue was asked for %d times in all, want 1", len(src.gotCtx))
	}

	// Moving off still cancels -- the cancel is for leaving, and leaving is
	// unchanged.
	next, cmd = m.Update(selectSettledMsg{gen: m.selectGen})
	m = next.(model)
	runCmd(t, cmd)
	next, _ = m.Update(rune1('j'))
	m = next.(model)
	next, cmd = m.Update(selectSettledMsg{gen: m.selectGen})
	m = next.(model)
	runCmd(t, cmd)
	ctxB := src.gotCtx[len(src.gotCtx)-1]
	next, _ = m.Update(rune1('k'))
	m = next.(model)
	if !errors.Is(ctxB.Err(), context.Canceled) {
		t.Fatalf("the cursor left row 2 and its fetch is still live: %v", ctxB.Err())
	}
}

// Skipping a key that is in flight has one way to strand a row: the cursor
// leaves (cancelling a read still queued), comes back before that read's
// cancellation has landed, and finds the key in flight -- so asks for nothing.
// The cancellation then lands and is dropped whole. Without the re-select on
// that landing, the row the cursor is on would say "loading..." forever.
func TestReturningToARowBeforeItsCancelledReadLandsStillFetchesIt(t *testing.T) {
	src := &fakeIssues{
		issues: []tracker.Issue{
			issueFor("PROJ-1", "one", "Open", "", ""),
			issueFor("PROJ-2", "two", "Open", "", ""),
		},
		issue: &tracker.Issue{Key: "PROJ-1", Summary: "one"},
	}
	opts := jiraOpts(src)
	opts.selectDebounce = time.Nanosecond
	m := newModel(opts)
	screenRows(t, &m, myIssuesScreen(m.cache, opts))

	next, cmd := m.Update(selectSettledMsg{gen: m.selectGen})
	m = next.(model)
	runCmd(t, cmd) // held: neither half has landed
	next, _ = m.Update(rune1('j'))
	m = next.(model)
	next, cmd = m.Update(rune1('k'))
	m = next.(model)
	if m.pendingSelect != nil {
		t.Fatal("back on row 1 with its reads in flight, a second fetch was armed")
	}
	before := len(src.gotCtx)

	// The cancelled reads land.
	for _, k := range []cacheKey{issueCommentsKey("", "PROJ-1"), issueKeyFor("", "PROJ-1")} {
		next, cmd = m.Update(loadedMsg{key: k, err: context.Canceled})
		m = next.(model)
		runCmd(t, cmd)
	}
	next, cmd = m.Update(selectSettledMsg{gen: m.selectGen})
	m = next.(model)
	runCmd(t, cmd)
	if len(src.gotCtx) != before+1 {
		t.Fatalf("the row the cursor is on was asked for %d more times after its cancelled read landed, want 1",
			len(src.gotCtx)-before)
	}
}

// loadIssueComments swallows every error and caches an empty list on purpose:
// the comments are an extra, and a banner about them over a description that
// arrived fine would be noise. Under cancellation that becomes a poisoning --
// "this issue has no comments", cached, for the row being walked back to.
func TestACancelledCommentFetchIsReportedRatherThanCachedEmpty(t *testing.T) {
	src := &fakeIssues{err: context.Canceled}
	opts := jiraOpts(src)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	raw := loadIssueComments(ctx, key("jira", "comments", "PROJ-1"), opts, "PROJ-1")
	msg, ok := raw.(loadedMsg)
	if !ok {
		t.Fatalf("got %T, want a loadedMsg", raw)
	}
	if !errors.Is(msg.err, context.Canceled) {
		t.Fatalf("err = %v, value = %#v: a cancelled comment fetch was cached as empty", msg.err, msg.value)
	}
}
