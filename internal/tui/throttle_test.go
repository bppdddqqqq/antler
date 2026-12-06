package tui

import (
	"context"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// throttle429 is a 429 as the client hands one up, with the delay the host
// asked for. The host name is a placeholder: nothing about this test is about
// a real server, and the boundary scanner walks this file.
func throttle429(after time.Duration) error {
	return &transport.StatusError{Code: 429, Host: "host.invalid", Body: "slow down", RetryAfter: after}
}

// A 429 is the one status that means "ask again shortly", and it used to be
// recorded on the same terms as a 404.
func TestA429SelfHealsTwiceAndThenWaitsForAPerson(t *testing.T) {
	m := newModel(Options{})
	k := key("throttled")
	var heals int
	for i := 0; i < maxSelfHeals+1; i++ {
		next, cmd := m.Update(loadedMsg{key: k, err: throttle429(time.Millisecond)})
		m = next.(model)
		for _, msg := range runCmd(t, cmd) {
			if _, ok := msg.(throttleRetryMsg); ok {
				heals++
			}
		}
	}
	if heals != maxSelfHeals {
		t.Fatalf("%d self-heals were scheduled, want %d", heals, maxSelfHeals)
	}
	if m.status != "throttled -- r to retry" {
		t.Fatalf("status = %q, want the offer a person can act on", m.status)
	}
}

// It is still CACHED, which is the constraint that makes this non-trivial:
// reload refetches on a miss and a reload happens every time anything else
// lands, so leaving the entry out spins against a server already saying no.
func TestA429IsStillCachedSoNothingSpins(t *testing.T) {
	m := newModel(Options{})
	k := key("throttled")
	next, _ := m.Update(loadedMsg{key: k, err: throttle429(time.Minute)})
	m = next.(model)
	if _, _, ok := m.cache.get(k); !ok {
		t.Fatal("the 429 was not cached, so reload will re-issue it on every message")
	}
	if m.status != "throttled; retrying in 1m0s" {
		t.Fatalf("status = %q, want the delay the host asked for", m.status)
	}
	// And no red banner while the browser is about to ask again on its own:
	// showing a failure it is already handling tells the user twice.
	if m.err != nil {
		t.Fatalf("a self-healing 429 left the error banner up: %v", m.err)
	}
}

// A self-heal is per KEY, which is what lets it fire while another screen is
// on top. It must not take that screen's status line or its error banner with
// it.
func TestASelfHealForAnotherKeyLeavesThisScreensStatusAlone(t *testing.T) {
	m := newModel(Options{})
	m.status = "2 rows, just now"
	next, _ := m.Update(throttleRetryMsg{key: key("some", "other", "screen")})
	if got := next.(model).status; got != "2 rows, just now" {
		t.Fatalf("status = %q: a tick for another key overwrote this screen's", got)
	}
}

// The self-heal tick uses the host's own delay with NO ceiling, unlike the
// retry in pkg/transport. The ceiling there exists because a BLOCKING wait
// inside a 30s-timeout client looks like a hang; a tea.Tick blocks nothing.
func TestTheSelfHealHonoursADelayLongerThanTheClientWouldWait(t *testing.T) {
	m := newModel(Options{})
	next, _ := m.Update(loadedMsg{key: key("throttled"), err: throttle429(5 * time.Minute)})
	if got := next.(model).status; got != "throttled; retrying in 5m0s" {
		t.Fatalf("status = %q, want the full delay", got)
	}
}

// A 429 with no Retry-After at all is the case the design has to assume,
// because nothing here has ever measured one.
func TestA429WithNoRetryAfterUsesTheDefaultWait(t *testing.T) {
	m := newModel(Options{})
	next, _ := m.Update(loadedMsg{key: key("throttled"), err: throttle429(0)})
	if got := next.(model).status; got != "throttled; retrying in 5s" {
		t.Fatalf("status = %q, want the default wait", got)
	}
}

// Nothing spins: a key the server refuses forever is asked for a bounded
// number of times, and the model settles.
func TestAPersistently429KeyIsAskedForABoundedNumberOfTimes(t *testing.T) {
	src := &fakeIssues{err: throttle429(time.Millisecond)}
	opts := jiraOpts(src)
	m := newModel(opts)
	// Work every message back into the model until nothing is pending, which
	// is exactly the spin this test exists to bound.
	queue := runCmd(t, m.push(myIssuesScreen(m.cache, opts)))
	for i := 0; len(queue) > 0; i++ {
		if i > 64 {
			t.Fatal("the model never settled: a 429 is spinning")
		}
		msg := queue[0]
		queue = queue[1:]
		next, cmd := m.Update(msg)
		m = next.(model)
		queue = append(queue, runCmd(t, cmd)...)
	}
	// The literal 3 rather than maxSelfHeals+1: this is the assertion that
	// pins the actual bounded-fetch count a person sees, so a change to
	// maxSelfHeals that silently changed this too would fail nothing here --
	// TestTheSelfHealNumbersAreTheOnesTheDocsState is what catches maxSelfHeals
	// drifting from docs/antler-tui.md on its own.
	if n := len(src.gotQuery); n != 3 {
		t.Fatalf("the list was asked for %d times, want 3", n)
	}
}

// A successful read clears the budget, or a key that is throttled once an hour
// would exhaust its two self-heals over a session and never get them back.
func TestASuccessfulReadForgetsTheThrottleBudget(t *testing.T) {
	m := newModel(Options{})
	k := key("throttled")
	next, _ := m.Update(loadedMsg{key: k, err: throttle429(time.Millisecond)})
	m = next.(model)
	if m.throttleTries[k] != 1 {
		t.Fatalf("tries = %d after one 429, want 1", m.throttleTries[k])
	}
	next2, _ := m.Update(loadedMsg{key: k, value: []tracker.Issue(nil)})
	m = next2.(model)
	if _, ok := m.throttleTries[k]; ok {
		t.Fatal("a successful read left the throttle budget spent")
	}
}

// `r` is the human answering the status line's own offer, so the budget starts
// again -- otherwise "r to retry" offers a retry that self-heals no further.
func TestRefreshResetsTheThrottleBudget(t *testing.T) {
	m := newModel(Options{})
	k := m.listKey
	next, _ := m.Update(loadedMsg{key: k, err: throttle429(time.Millisecond)})
	m = next.(model)
	next2, _ := m.Update(rune1('r'))
	m = next2.(model)
	if _, ok := m.throttleTries[k]; ok {
		t.Fatal("r left the throttle budget spent")
	}
}

// The FRAME is the thing a person reads, and the status bar is where the
// difference between "read failed" and "throttled" is visible at all.
func TestTheStatusBarSaysThrottledRatherThanReadFailed(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	k := s.m.listKey
	// Both self-heals already spent, so nothing is scheduled and the frame is
	// the terminal one a person is being asked to act on.
	s.m.throttleTries[k] = maxSelfHeals
	s.send(loadedMsg{key: k, err: throttle429(90 * time.Second)})
	sc := s.screen()
	sc.assertWellFormed(t, 80, 24)
	if !sc.contains("throttled -- r to retry") {
		t.Fatalf("the frame does not offer the retry:\n%s", sc)
	}
	if sc.contains("read failed") {
		t.Fatalf("a 429 still reads as a terminal failure:\n%s", sc)
	}
	// Once the budget is spent the read really has failed, so the banner is
	// the right thing to show -- the opposite of the self-healing case above.
	if !sc.contains("HTTP 429") {
		t.Fatalf("a terminal throttle hides what the server said:\n%s", sc)
	}
}

// docs/antler-tui.md names these numbers to a reader who cannot run the code, so
// a change here must fail a test rather than only age the prose.
func TestTheSelfHealNumbersAreTheOnesTheDocsState(t *testing.T) {
	if maxSelfHeals != 2 || defaultThrottleWait != 5*time.Second {
		t.Fatalf("maxSelfHeals=%d defaultThrottleWait=%v; docs/antler-tui.md says twice, five seconds", maxSelfHeals, defaultThrottleWait)
	}
}

// A 429 on the comments fetch must be reported like a cancellation, not
// cached as "no comments" -- the same reasoning as
// TestACancelledCommentFetchIsReportedRatherThanCachedEmpty in cancel_test.go,
// mirrored for the status that means "ask again shortly" instead of "the user
// walked away". Caching it as an empty slice would answer the value arm of
// the loadedMsg switch, which never looks at transport.Throttled -- so the key
// would be marked read and its self-heal budget cleared instead of spent.
func TestA429OnCommentsIsReportedRatherThanCachedEmpty(t *testing.T) {
	src := &fakeIssues{err: throttle429(time.Millisecond)}
	opts := jiraOpts(src)
	k := key("jira", "comments", "PROJ-1")
	raw := loadIssueComments(context.Background(), k, opts, "PROJ-1")
	msg, ok := raw.(loadedMsg)
	if !ok {
		t.Fatalf("got %T, want a loadedMsg", raw)
	}
	if _, throttled := transport.Throttled(msg.err); !throttled {
		t.Fatalf("err = %v, value = %#v: a throttled comment fetch was cached as empty", msg.err, msg.value)
	}

	// Fed into the model, the key must land in the cache as the ERROR, not as
	// an empty comment list, and a self-heal tick must be scheduled for it --
	// which is the whole point of letting the error through in the first
	// place.
	m := newModel(Options{})
	next, cmd := m.Update(msg)
	m = next.(model)
	v, _, ok := m.cache.get(k)
	if !ok {
		t.Fatal("the comments key was not cached at all")
	}
	if _, isErr := v.(error); !isErr {
		t.Fatalf("cached value = %#v, want the error -- an empty list poisons the key `r` cannot clear", v)
	}
	var healed bool
	for _, out := range runCmd(t, cmd) {
		if tick, ok := out.(throttleRetryMsg); ok && tick.key.joined == k.joined {
			healed = true
		}
	}
	if !healed {
		t.Fatal("no self-heal tick was scheduled for the throttled comments key")
	}
}
