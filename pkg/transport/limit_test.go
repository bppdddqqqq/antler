package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// maxConcurrent runs n acquires against l at once and reports the highest
// number that were ever held at the same time.
//
// It measures the limiter rather than a server, because the limiter is what
// has the invariant: a request-level count through Do can only confirm what
// this already says, and it would say it with a test that has to sleep.
func maxConcurrent(t *testing.T, l *hostLimiter, n int) int {
	t.Helper()
	var mu sync.Mutex
	cur, high := 0, 0
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := l.acquire(context.Background()); err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			cur++
			if cur > high {
				high = cur
			}
			mu.Unlock()
			// Long enough that every slot the cap allows is genuinely held
			// at once, so the high-water mark is the cap and not a
			// scheduling artefact.
			time.Sleep(2 * time.Millisecond)
			mu.Lock()
			cur--
			mu.Unlock()
			l.release()
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	return high
}

func TestTheLimiterCapsConcurrencyPerHost(t *testing.T) {
	l := newHostLimiter()
	if got := maxConcurrent(t, l, 20); got > fullCap {
		t.Fatalf("%d requests were in flight at once, want at most %d", got, fullCap)
	}
}

// TestTheConcurrencyCapActuallyBites plants the defect the cap exists for --
// a limiter that does not limit -- and requires the measurement to report it.
//
// The precedent is TestTheFrameCheckActuallyBites: an assertion nobody has
// watched fail might be checking nothing, and a concurrency assertion is
// exactly the shape that passes for the wrong reason when the goroutines
// happen not to overlap.
func TestTheConcurrencyCapActuallyBites(t *testing.T) {
	wide := &hostLimiter{limit: 20, ready: make(chan struct{})}
	if got := maxConcurrent(t, wide, 20); got <= fullCap {
		t.Fatalf("an uncapped limiter measured %d at once; the measurement cannot see a cap violation", got)
	}
}

func TestA429NarrowsThatHostToOne(t *testing.T) {
	l := newHostLimiter()
	l.observe(http.StatusTooManyRequests, 0)
	if got := maxConcurrent(t, l, 20); got != narrowedCap {
		t.Fatalf("after a 429 the host ran %d at once, want %d", got, narrowedCap)
	}
}

func TestTenCleanResponsesRestoreTheFullCap(t *testing.T) {
	l := newHostLimiter()
	l.observe(http.StatusTooManyRequests, 0)
	for i := 0; i < cleanToWiden-1; i++ {
		l.observe(http.StatusOK, 0)
	}
	if got := maxConcurrent(t, l, 20); got != narrowedCap {
		t.Fatalf("%d clean responses already widened the cap to %d", cleanToWiden-1, got)
	}
	l.observe(http.StatusOK, 0)
	// A lower bound as well as the upper: got is a high-water mark from
	// racing goroutines, so a widened cap that only asserted "not more than
	// fullCap" would pass just as well with the cap still narrowed -- a
	// vacuous pass. 2 is the floor because narrowedCap is 1, so anything
	// above it is evidence the cap actually widened; fullCap is still the
	// ceiling it must not exceed.
	if got := maxConcurrent(t, l, 20); got > fullCap || got < 2 {
		t.Fatalf("after %d clean responses the cap measured %d, want >1 and <=%d", cleanToWiden, got, fullCap)
	}
}

// A 429 in the middle of a clean run starts the count again, or a host that
// throttles every eleventh request would keep being handed four at a time.
func TestA429RestartsTheCleanCount(t *testing.T) {
	l := newHostLimiter()
	l.observe(http.StatusTooManyRequests, 0)
	for i := 0; i < cleanToWiden-1; i++ {
		l.observe(http.StatusOK, 0)
	}
	l.observe(http.StatusTooManyRequests, 0)
	l.observe(http.StatusOK, 0)
	if got := maxConcurrent(t, l, 8); got != narrowedCap {
		t.Fatalf("the cap widened to %d after a second 429", got)
	}
}

// A context cancelled while the request is still QUEUED costs no request at
// all. This is what makes the limiter and the TUI's cancellation compose
// rather than overlap.
func TestAContextCancelledWhileQueuedNeverAcquires(t *testing.T) {
	l := newHostLimiter()
	for i := 0; i < fullCap; i++ {
		if err := l.acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.acquire(ctx) }()
	// It must still be waiting: nothing has been released.
	select {
	case err := <-done:
		t.Fatalf("acquire returned %v while the host was at its cap", err)
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("acquire returned %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a cancelled acquire never returned")
	}
	l.mu.Lock()
	held := l.held
	l.mu.Unlock()
	if held != fullCap {
		t.Fatalf("%d slots are held, want %d -- the cancelled acquire took one", held, fullCap)
	}
}

// Two hosts are two limiters: one host's 429 must not slow another's reads.
func TestTwoHostsGetIndependentLimiters(t *testing.T) {
	resetLimitersForTest()
	a, b := limiterFor("127.0.0.1:1", 0, ""), limiterFor("127.0.0.1:2", 0, "")
	if a == b {
		t.Fatal("two hosts share one limiter")
	}
	a.observe(http.StatusTooManyRequests, 0)
	// Same lower-bound reasoning as TestTenCleanResponsesRestoreTheFullCap: a
	// bare upper bound would pass even if b had been narrowed to narrowedCap
	// by a's 429, which is exactly the bleed-through this test exists to
	// catch.
	if got := maxConcurrent(t, b, 20); got > fullCap || got < 2 {
		t.Fatalf("the other host measured %d after a 429 it never saw, want >1 and <=%d", got, fullCap)
	}
	if same := limiterFor("127.0.0.1:1", 0, ""); same != a {
		t.Fatal("the same host got a second limiter")
	}
}

// A body closed twice must hand back one slot, not two. Releasing twice lets
// more through than the cap allows, and the failure carries no error.
func TestClosingABodyTwiceReleasesOneSlot(t *testing.T) {
	l := newHostLimiter()
	if err := l.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	body := &releaseOnce{ReadCloser: io.NopCloser(strings.NewReader("x")), release: l.release}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	held := l.held
	l.mu.Unlock()
	if held != 0 {
		t.Fatalf("held = %d after one acquire and two closes, want 0", held)
	}
}

// The package-level map needs a reset seam, or one test's 429 narrows a cap
// another test measures.
func TestResetForgetsEveryHost(t *testing.T) {
	resetLimitersForTest()
	l := limiterFor("127.0.0.1:3", 0, "")
	l.observe(http.StatusTooManyRequests, 0)
	resetLimitersForTest()
	if got := limiterFor("127.0.0.1:3", 0, ""); got == l {
		t.Fatal("the reset handed back the same limiter")
	} else if got.limit != fullCap {
		t.Fatalf("a fresh limiter starts at %d, want %d", got.limit, fullCap)
	}
}

// The cap is observed on the WIRE, not only in the limiter: this is the test
// that would notice the acquire being put somewhere Do does not reach.
func TestDoNeverPutsMoreThanTheCapOnTheWire(t *testing.T) {
	resetLimitersForTest()
	var mu sync.Mutex
	cur, high := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cur++
		if cur > high {
			high = cur
		}
		mu.Unlock()
		time.Sleep(2 * time.Millisecond)
		mu.Lock()
		cur--
		mu.Unlock()
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if high > fullCap {
		t.Fatalf("%d requests were on the wire at once, want at most %d", high, fullCap)
	}
	if high < 2 {
		t.Fatalf("only %d overlapped; the test never measured anything", high)
	}
}

// A request cancelled while it is QUEUED never reaches the server. Without
// this the cancellation in internal/tui would save a wait and not a request.
func TestACancelledQueuedRequestNeverReachesTheServer(t *testing.T) {
	resetLimitersForTest()
	release := make(chan struct{})
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		<-release
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	var wg sync.WaitGroup
	// Registered in this order so a t.Fatalf below -- which unwinds via
	// Goexit and runs every defer in this function on the way out -- releases
	// the blocked handlers and waits for the fullCap goroutines BEFORE
	// srv.Close() runs. Close() blocks until every connection it is tracking
	// is idle, so on the failure path (not only the success path) the
	// unblock has to happen first or Close() hangs forever and the package
	// times out instead of reporting FAIL.
	defer wg.Wait()
	defer close(release)
	for i := 0; i < fullCap; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	// Bounded rather than an unconditional busy-wait: if a release regressed
	// and fewer than fullCap requests ever reach the handler, this must FAIL
	// the test rather than spin until the package's own timeout kills it,
	// which reports as a hang with no indication of which assertion did not
	// hold.
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(&n) < int32(fullCap) {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d requests reached the handler", atomic.LoadInt32(&n), fullCap)
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithCancel(context.Background())
	queued := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, "GET", "/queued", nil, nil, "application/json")
		queued <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-queued; !errors.Is(err, context.Canceled) {
		t.Fatalf("the queued request returned %v, want context.Canceled", err)
	}
	if got := atomic.LoadInt32(&n); got != int32(fullCap) {
		t.Fatalf("%d requests reached the server, want %d -- the cancelled one was sent", got, fullCap)
	}
}

// A request cancelled AFTER it was sent runs to completion and returns its
// answer. Cancelling it saves nothing: the server has done the work and the
// host's budget has been spent, and abandoning the answer means a cursor that
// comes back to the row pays for it twice. Only a request still queued is
// worth cancelling -- see TestACancelledQueuedRequestNeverReachesTheServer.
func TestARequestCancelledAfterItWasSentStillReturnsItsAnswer(t *testing.T) {
	resetLimitersForTest()
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Write([]byte(`{"answered": true}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv)
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		body string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := c.Do(ctx, "GET", "/x", nil, nil, "application/json")
		if err != nil {
			done <- result{err: err}
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		done <- result{body: string(b)}
	}()
	<-started
	cancel()
	close(release)
	got := <-done
	if got.err != nil {
		t.Fatalf("a request already on the wire was abandoned when cancelled: %v", got.err)
	}
	if !strings.Contains(got.body, "answered") {
		t.Fatalf("body = %q, want the server's answer", got.body)
	}
}

// A cancelled request is not an unreachable host. If the connection fails
// after the caller has already stopped waiting, that is reported as the
// cancellation rather than as "Is the VPN up?" -- which would put a network
// banner on the TUI every time a cursor moved, and cache it.
func TestACancelledRequestIsNotReportedAsAnUnreachableHost(t *testing.T) {
	resetLimitersForTest()
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		// Drop the connection without answering: a transport failure.
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer srv.Close()

	// Built here rather than inside the goroutine: newTestClient calls
	// t.Fatal, which is undefined from a non-test goroutine.
	c := newTestClient(t, srv)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, "GET", "/x", nil, nil, "application/json")
		done <- err
	}()
	<-started
	cancel()
	close(release)
	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if errors.Is(err, ErrUnreachable) {
		t.Fatal("a cancelled request reads as a dead VPN")
	}
}

// Every hand-rolled lim.release() in attempt has to run, or a leaked slot
// shrinks that host's cap for the rest of the process with no error anywhere
// -- the same "worst failure shape" limit.go's own comment names for
// releaseOnce. Nothing else in this file would notice one going missing:
// every OTHER error-shaped test builds its own httptest server, so each gets
// its own host:port limiter and none of them drives fullCap+1 failing calls
// against a single one.
//
// This drives fullCap+1 SEQUENTIAL 404s against one server -- sequential
// rather than concurrent, because this is not testing the cap, it is testing
// that every one of them hands its slot back -- and then one transport
// failure against that same host, to reach the other hand-rolled release.
func TestEveryErrorPathReleasesItsSlot(t *testing.T) {
	resetLimitersForTest()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	// httptest.Server.Close is idempotent, so this stands beside the explicit
	// srv.Close() below rather than replacing it: without it, a t.Fatalf on
	// any of the calls above unwinds via Goexit and skips straight past that
	// explicit Close, leaking the server for the rest of the test binary.
	defer srv.Close()
	c := newTestClient(t, srv)

	// A bounded context rather than context.Background(): if the 4xx release
	// were missing, held would climb by one every call and the
	// (fullCap+1)th acquire would block forever. This makes that call RETURN
	// instead, with context.DeadlineExceeded rather than the ErrNotFound
	// every earlier call got -- which is what the assertion below catches.
	for i := 0; i < fullCap+1; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		_, err := c.Do(ctx, "GET", "/x", nil, nil, "application/json")
		cancel()
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("call %d of %d: got %v, want ErrNotFound -- a leaked slot from an earlier call is starving this one", i+1, fullCap+1, err)
		}
	}

	// Closing the server first means the request cannot complete, which
	// reaches the OTHER hand-rolled release: the one on c.http.Do's error
	// path, not the one on the 4xx/5xx path exercised above.
	srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_, err := c.Do(ctx, "GET", "/x", nil, nil, "application/json")
	cancel()
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("got %v, want ErrUnreachable", err)
	}

	lim := limiterFor(c.Host(), 0, "")
	lim.mu.Lock()
	held := lim.held
	lim.mu.Unlock()
	if held != 0 {
		t.Fatalf("held = %d after every call errored, want 0 -- a release was skipped and this host's cap is now shrunk for the rest of the process", held)
	}
}

// Narrowing while every slot is held must not deadlock: held is legitimately
// allowed to exceed limit for as long as the in-flight requests take to
// drain, per hostLimiter's own doc comment, and this is the test that would
// catch release or acquire blocking on that being untrue.
func TestNarrowingWhileSlotsAreHeldDrainsWithoutDeadlock(t *testing.T) {
	l := newHostLimiter()
	for i := 0; i < fullCap; i++ {
		if err := l.acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	l.observe(http.StatusTooManyRequests, 0)
	l.mu.Lock()
	limit, held := l.limit, l.held
	l.mu.Unlock()
	if limit != narrowedCap {
		t.Fatalf("limit = %d after a 429 with slots held, want %d", limit, narrowedCap)
	}
	if held != fullCap {
		t.Fatalf("held = %d immediately after narrowing, want %d -- the in-flight slots must still be held, not dropped", held, fullCap)
	}
	for i := 0; i < fullCap; i++ {
		l.release()
	}
	l.mu.Lock()
	held = l.held
	l.mu.Unlock()
	if held != 0 {
		t.Fatalf("held = %d after releasing every slot, want 0", held)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := l.acquire(ctx); err != nil {
		t.Fatalf("acquire after a full drain returned %v, want nil -- narrowing left the limiter deadlocked", err)
	}
	l.release()
}

// CLAUDE.md names these numbers to a reader who cannot run the code, so a
// change here must fail a test rather than only age the prose.
func TestTheLimiterNumbersAreTheOnesTheDocsState(t *testing.T) {
	if fullCap != 4 || narrowedCap != 1 || cleanToWiden != 10 {
		t.Fatalf("fullCap=%d narrowedCap=%d cleanToWiden=%d; CLAUDE.md says 4, 1, 10", fullCap, narrowedCap, cleanToWiden)
	}
}
