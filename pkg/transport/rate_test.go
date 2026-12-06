package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The bucket's arithmetic, graded against explicit times rather than sleeps:
// a limiter tested only by waiting is a limiter tested only on a quiet
// machine, and this package's tests run with no clock to inject.
func TestTheBucketPacesAtItsRate(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(3, t0)

	// A burst of three goes out at once...
	for i := 0; i < 3; i++ {
		if due := b.take(t0); due != 0 {
			t.Fatalf("request %d of the burst waited %s, want none", i+1, due)
		}
	}
	// ...and the fourth waits a third of a second, which is 3/s.
	due := b.take(t0)
	if want := time.Second / 3; due < want-time.Millisecond || due > want+time.Millisecond {
		t.Fatalf("the fourth request waits %s, want about %s", due, want)
	}
	// Asking again without the time moving spends nothing: a wait is not a
	// reservation, so a waiter that gives up leaves no debt behind.
	if again := b.take(t0); again != due {
		t.Fatalf("a second ask at the same instant waits %s, want %s again", again, due)
	}
	// Once that time has passed, exactly one more is allowed.
	t1 := t0.Add(due)
	if d := b.take(t1); d != 0 {
		t.Fatalf("after the wait the request still waits %s", d)
	}
	if d := b.take(t1); d == 0 {
		t.Fatal("one third of a second bought two requests")
	}
	// A long quiet spell refills to the burst and no further.
	t2 := t1.Add(time.Hour)
	for i := 0; i < 3; i++ {
		if d := b.take(t2); d != 0 {
			t.Fatalf("after an hour's quiet, request %d waited %s", i+1, d)
		}
	}
	if d := b.take(t2); d == 0 {
		t.Fatal("an hour's quiet saved up more than the burst")
	}
}

// Over any stretch of time the bucket hands out no more than burst + rate*t,
// which is the promise the whole file makes. Stepped in small increments so a
// rounding error that let one extra through per step would add up and show.
func TestTheBucketNeverExceedsItsBudget(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(3, t0)
	granted := 0
	at := t0
	for at.Before(t0.Add(10 * time.Second)) {
		if b.take(at) == 0 {
			granted++
			continue
		}
		at = at.Add(7 * time.Millisecond)
	}
	// 3 of burst plus 3/s for 10s.
	if max := 3 + 30; granted > max {
		t.Fatalf("%d requests in 10s, want at most %d", granted, max)
	}
	if granted < 30 {
		t.Fatalf("only %d requests in 10s; the bucket is slower than its rate", granted)
	}
}

func TestA429PausesTheBucketForWhatTheHostAsked(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(3, t0)
	b.pause(t0, 5*time.Second)
	if d := b.take(t0.Add(4 * time.Second)); d != time.Second {
		t.Fatalf("four seconds into a five-second pause the wait is %s, want 1s", d)
	}
	// After the pause the bucket is EMPTY, not full: the first request waits
	// a token's worth rather than a burst going straight back in.
	after := t0.Add(5 * time.Second)
	if d := b.take(after); d == 0 {
		t.Fatal("the pause ended with a full burst ready for the host that just refused")
	}
	if d := b.take(after.Add(time.Second / 3)); d != 0 {
		t.Fatalf("a token's worth after the pause still waits %s", d)
	}
}

func TestA429WithNoRetryAfterStillPauses(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(3, t0)
	b.pause(t0, 0)
	if d := b.take(t0); d != throttlePause {
		t.Fatalf("a 429 with no Retry-After paused for %s, want %s", d, throttlePause)
	}
}

// A shorter pause arriving during a longer one does not cut it short.
func TestALaterShorterPauseDoesNotShortenAnEarlierOne(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(3, t0)
	b.pause(t0, 10*time.Second)
	b.pause(t0.Add(time.Second), time.Second)
	if d := b.take(t0.Add(2 * time.Second)); d != 8*time.Second {
		t.Fatalf("wait is %s, want the first pause's remaining 8s", d)
	}
}

func TestTheSlowerOfTwoBudgetsForOneHostWins(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(3, t0)
	b.slowTo(10, t0)
	if b.rate != 3 {
		t.Fatalf("a faster second budget raised the rate to %v", b.rate)
	}
	b.slowTo(1, t0)
	if b.rate != 1 || b.burst != 1 || b.tokens > 1 {
		t.Fatalf("slowing to 1/s left rate=%v burst=%v tokens=%v", b.rate, b.burst, b.tokens)
	}
}

func TestAnUnpacedBucketNeverWaits(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(0, t0)
	b.pause(t0, time.Hour)
	for i := 0; i < 100; i++ {
		if d := b.take(t0); d != 0 {
			t.Fatalf("an unpaced bucket waited %s", d)
		}
	}
}

func TestOnlyALoopbackHostGoesUnpaced(t *testing.T) {
	for host, want := range map[string]float64{
		"127.0.0.1:4242":          0,
		"[::1]:4242":              0,
		"localhost:8080":          0,
		"jira.example.invalid":    DefaultRequestsPerSecond,
		"10.0.0.7:443":            DefaultRequestsPerSecond,
		"code.example.invalid:80": DefaultRequestsPerSecond,
	} {
		if got := paceFor(host, 0); got != want {
			t.Errorf("paceFor(%q) = %v, want %v", host, got, want)
		}
	}
	if got := paceFor("jira.example.invalid", 1.5); got != 1.5 {
		t.Errorf("a declared budget was replaced by %v", got)
	}
}

// End to end through a real Client: the limiter the request path takes is
// paced at the Target's declared rate. Everything above grades the bucket;
// this is what fails if attempt stops handing the rate over.
func TestDoPacesAHostAtItsDeclaredRate(t *testing.T) {
	resetLimitersForTest()
	paceLoopback = true
	t.Cleanup(func() { paceLoopback = false; resetLimitersForTest() })

	var served atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClientWith(t, srv, Options{RateDir: t.TempDir()})
	// Fast enough to keep the test short, slow enough to measure: a burst of
	// 20, then 20/s, so the 30th request cannot land before half a second.
	c.target.RequestsPerSecond = 20

	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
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
	if n := served.Load(); n != 30 {
		t.Fatalf("served %d, want 30", n)
	}
	took := time.Since(start)
	if took < 450*time.Millisecond {
		t.Fatalf("30 requests at 20/s with a burst of 20 took %s, want at least ~500ms", took)
	}
	// And not the DEFAULT budget either, which is what a dropped
	// RequestsPerSecond would fall back to: at 3/s these take nine seconds.
	// The bound is generous because CI's machines are slow, not because the
	// pacing is loose.
	if took > 6*time.Second {
		t.Fatalf("30 requests took %s; the declared 20/s did not reach the limiter", took)
	}
}

// A request waiting for a TOKEN is as cancellable as one waiting for a slot.
// Under a budget that is where most waiting happens, so a cancel that only
// reached the slot queue would save almost nothing.
func TestARequestWaitingForATokenIsCancellable(t *testing.T) {
	l := newPacedLimiter(1)
	if err := l.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.release()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.acquire(ctx) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled waiter acquired anyway")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("a cancelled waiter is still waiting for its token")
	}
}

// observe is what connects a real 429 to the pause. Nothing above would
// notice it being dropped from attempt.
func TestARealThrottleResponsePausesTheHost(t *testing.T) {
	resetLimitersForTest()
	paceLoopback = true
	t.Cleanup(func() { paceLoopback = false; resetLimitersForTest() })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := newTestClientWith(t, srv, Options{RateDir: t.TempDir()})
	// Above the retry ceiling, so the call returns at once rather than
	// retrying -- this is about the pause, not the retry.
	if _, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json"); err == nil {
		t.Fatal("a 429 succeeded")
	}
	lim := limiterFor(c.Host(), 0, "")
	lim.mu.Lock()
	due := lim.bucket.take(now())
	lim.mu.Unlock()
	// Sixty asked, thirty honoured: the pause is capped at the retry
	// ceiling -- see TestAPauseNeverOutlastsTheRetryCeiling.
	if due < 25*time.Second || due > retryAfterCeiling {
		t.Fatalf("after a 429 asking for 60s the host is paced %s, want the %s ceiling", due, retryAfterCeiling)
	}
}

// A host asking for an hour does not get this tool to hang for one. The
// retry already refuses to wait past the ceiling; a pause that did not stop
// there too left every later request -- in every process, the pause being
// shared -- queued for the hour with no error at all.
func TestAPauseNeverOutlastsTheRetryCeiling(t *testing.T) {
	t0 := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	b := newBucket(3, t0)
	b.pause(t0, time.Hour)
	if d := b.take(t0); d > retryAfterCeiling {
		t.Fatalf("a 429 asking for an hour pauses the host for %s, want at most %s", d, retryAfterCeiling)
	}
}

// A source's declared budget is the host's. A call site that builds a Target
// without one -- a credential check, a profile's target list -- must not pace
// the host at the default for the rest of the process, whichever order they
// arrive in; between two declarations the slower still wins.
func TestAnUndeclaredCallerNeverSlowsADeclaredHost(t *testing.T) {
	resetLimitersForTest()
	t.Cleanup(resetLimitersForTest)
	const host = "jira.example.invalid"
	limiterFor(host, 0, "")
	l := limiterFor(host, 10, "")
	if l.bucket.rate != 10 {
		t.Fatalf("a declared 10/s after an undeclared caller left the host at %v", l.bucket.rate)
	}
	limiterFor(host, 0, "")
	if l.bucket.rate != 10 {
		t.Fatalf("an undeclared caller after the declaration moved the host to %v", l.bucket.rate)
	}
	limiterFor(host, 5, "")
	if l.bucket.rate != 5 {
		t.Fatalf("a slower second declaration left the host at %v", l.bucket.rate)
	}
	limiterFor(host, 20, "")
	if l.bucket.rate != 5 {
		t.Fatalf("a faster second declaration raised the host to %v", l.bucket.rate)
	}
}
