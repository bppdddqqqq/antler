package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// captureWaits replaces the retry's wait so the ladder is graded rather than
// spent. Without it a three-attempt test would take three seconds, and a test
// that sleeps for real is one nobody runs.
func captureWaits(t *testing.T) *[]time.Duration {
	t.Helper()
	var got []time.Duration
	prev := sleep
	sleep = func(ctx context.Context, d time.Duration) error {
		got = append(got, d)
		return ctx.Err()
	}
	t.Cleanup(func() { sleep = prev })
	return &got
}

func TestA429IsRetriedAndTheSecondAttemptSucceeds(t *testing.T) {
	resetLimitersForTest()
	waits := captureWaits(t)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	resp, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := atomic.LoadInt32(&n); got != 2 {
		t.Fatalf("%d requests arrived, want 2", got)
	}
	if len(*waits) != 1 || (*waits)[0] != 2*time.Second {
		t.Fatalf("waited %v, want one wait of 2s -- the header's own delay", *waits)
	}
	// Nothing else proves observe() is wired to a real response -- the wait
	// assertion above only shows the header was read, not that the 429 ever
	// reached the limiter. Reading the cap under the lock is the only way to
	// see that.
	lim := limiterFor(c.Host(), 0, "")
	lim.mu.Lock()
	got := lim.limit
	lim.mu.Unlock()
	if got != narrowedCap {
		t.Fatalf("host limit = %d after a real 429, want %d -- observe() is not wired to the response", got, narrowedCap)
	}
}

// The JQL search is a POST and is a READ, so it is retried. A GET-only rule
// would have left the busiest read path in the tool unretried, and said
// nothing about it.
func TestAPostThatIsAReadIsRetried(t *testing.T) {
	resetLimitersForTest()
	captureWaits(t)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"jql":"a"}` {
			t.Errorf("the retried body was %s", body)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	var out map[string]any
	if _, err := newTestClient(t, srv).PostJSON(context.Background(), "/x", map[string]any{"jql": "a"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&n); got != 2 {
		t.Fatalf("%d requests arrived, want 2", got)
	}
}

func TestARetryAfterAboveTheCeilingIsNotRetried(t *testing.T) {
	resetLimitersForTest()
	waits := captureWaits(t)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv).Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if err == nil {
		t.Fatal("no error")
	}
	if got := atomic.LoadInt32(&n); got != 1 {
		t.Fatalf("%d requests arrived, want 1", got)
	}
	if len(*waits) != 0 {
		t.Fatalf("it waited %v", *waits)
	}
	if !strings.Contains(err.Error(), "5m0s") {
		t.Fatalf("the error does not name the delay the host asked for: %q", err)
	}
	if StatusOf(err) != http.StatusTooManyRequests {
		t.Fatalf("StatusOf = %d, want 429 -- the wrap broke errors.As", StatusOf(err))
	}
}

func TestAThrottledReadStopsAfterThreeAttempts(t *testing.T) {
	resetLimitersForTest()
	waits := captureWaits(t)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv).Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if err == nil {
		t.Fatal("no error")
	}
	if got := atomic.LoadInt32(&n); got != maxAttempts {
		t.Fatalf("%d requests arrived, want %d", got, maxAttempts)
	}
	want := []time.Duration{time.Second, 2 * time.Second}
	if len(*waits) != len(want) {
		t.Fatalf("waits %v, want %v", *waits, want)
	}
	for i := range want {
		if (*waits)[i] != want[i] {
			t.Fatalf("waits %v, want %v", *waits, want)
		}
	}
	if !strings.Contains(err.Error(), "3 attempts") {
		t.Fatalf("the error does not say it gave up: %q", err)
	}
}

// D4. This is the assertion that stops a later refactor quietly making writes
// retryable: a proxy that 429s AFTER applying a write would double-write, and
// a retry is a second send that the write gate saw once.
func TestAMutationIsNeverRetried(t *testing.T) {
	resetLimitersForTest()
	captureWaits(t)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv).Send(context.Background(), "POST", "/x", nil, map[string]any{"a": 1})
	if err == nil {
		t.Fatal("no error")
	}
	if got := atomic.LoadInt32(&n); got != 1 {
		t.Fatalf("a write was sent %d times", got)
	}
	if !strings.Contains(err.Error(), "5s") {
		t.Fatalf("the error does not name the delay so a person can re-run it: %q", err)
	}
}

// D7: GitHub answers its secondary rate limit with 403 and a Retry-After,
// not 429. A read refused that way is throttled exactly as a 429 is -- the
// host's own delay, the same three attempts, the same ceiling, the host
// paused -- because the header is the host saying "ask again after this".
func TestA403CarryingRetryAfterIsRetriedLikeA429(t *testing.T) {
	resetLimitersForTest()
	waits := captureWaits(t)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"message":"You have exceeded a secondary rate limit."}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	var out map[string]any
	if err := c.JSON(context.Background(), "/x", nil, &out); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&n); got != 2 {
		t.Fatalf("%d requests arrived, want 2", got)
	}
	if len(*waits) != 1 || (*waits)[0] != 2*time.Second {
		t.Fatalf("waited %v, want one wait of 2s -- the header's own delay", *waits)
	}
	lim := limiterFor(c.Host(), 0, "")
	lim.mu.Lock()
	got := lim.limit
	lim.mu.Unlock()
	if got != narrowedCap {
		t.Fatalf("host limit = %d after a throttling 403, want %d -- the limiter did not hear it", got, narrowedCap)
	}
}

// The rest of a 429's rules come with it: above the ceiling it is refused at
// once, naming the delay, and a write is never retried.
func TestA403CarryingRetryAfterKeepsEveryOtherThrottleRule(t *testing.T) {
	for _, tc := range []struct {
		name, method, retryAfter, want string
	}{
		{"a read above the ceiling", "GET", "300", "5m0s"},
		{"a write", "POST", "5", "5s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetLimitersForTest()
			waits := captureWaits(t)
			var n int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&n, 1)
				w.Header().Set("Retry-After", tc.retryAfter)
				w.WriteHeader(http.StatusForbidden)
			}))
			defer srv.Close()
			c := newTestClient(t, srv)
			var err error
			if tc.method == "GET" {
				_, err = c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
			} else {
				_, err = c.Send(context.Background(), "POST", "/x", nil, map[string]any{"a": 1})
			}
			if got := atomic.LoadInt32(&n); got != 1 || len(*waits) != 0 {
				t.Fatalf("%d requests and waits %v, want one request and no wait", got, *waits)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the error does not name the delay the host asked for: %v", err)
			}
			if StatusOf(err) != http.StatusForbidden {
				t.Fatalf("StatusOf = %d, want 403", StatusOf(err))
			}
		})
	}
}

// A 403 with no Retry-After is a refusal -- a token that cannot see the
// thing -- and asking again would only be refused again.
func TestA403WithoutRetryAfterIsNotRetried(t *testing.T) {
	resetLimitersForTest()
	waits := captureWaits(t)
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv).Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if got := atomic.LoadInt32(&n); got != 1 || len(*waits) != 0 {
		t.Fatalf("%d requests and waits %v, want one request and no wait", got, *waits)
	}
	if _, ok := Throttled(err); ok {
		t.Fatalf("a plain 403 reads as throttled: %v", err)
	}
}

func TestRetryAfterIsReadInBothForms(t *testing.T) {
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		value string
		want  time.Duration
	}{
		{"absent", "", 0},
		{"delta seconds", "12", 12 * time.Second},
		{"zero", "0", 0},
		{"negative", "-5", 0},
		{"an HTTP date in the future", now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second},
		{"an HTTP date in the past", now.Add(-time.Hour).Format(http.TimeFormat), 0},
		{"nonsense", "soon", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			if tc.value != "" {
				h.Set("Retry-After", tc.value)
			}
			if got := parseRetryAfter(h, now); got != tc.want {
				t.Fatalf("parsed %v, want %v", got, tc.want)
			}
		})
	}
}

// Error() is byte-identical to the message that preceded the type, and adding
// a field must not change that -- the status seam was added for one adapter's
// benefit and must not reword every other command's failures.
func TestAddingRetryAfterDoesNotChangeTheErrorMessage(t *testing.T) {
	se := &StatusError{Code: 429, Host: "host.invalid", Body: "slow down", RetryAfter: 9 * time.Second}
	if got, want := se.Error(), "HTTP 429 from host.invalid: slow down"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}

// Throttled is what internal/tui asks, so the TUI needs no net/http of its own
// and no second opinion about which status means "ask again shortly" -- which
// is why a 403 carrying Retry-After answers yes here as it does in the retry.
func TestThrottledReportsTheDelayAndOnlyForAThrottle(t *testing.T) {
	se := &StatusError{Code: 429, Host: "host.invalid", Body: "x", RetryAfter: 7 * time.Second}
	if d, ok := Throttled(se); !ok || d != 7*time.Second {
		t.Fatalf("Throttled = (%v, %v), want (7s, true)", d, ok)
	}
	if d, ok := Throttled(&StatusError{Code: 403, RetryAfter: 60 * time.Second}); !ok || d != time.Minute {
		t.Fatalf("a 403 carrying Retry-After reads as (%v, %v), want (1m0s, true)", d, ok)
	}
	if _, ok := Throttled(&StatusError{Code: 403}); ok {
		t.Fatal("a 403 with no Retry-After reads as throttled")
	}
	if _, ok := Throttled(&StatusError{Code: 500}); ok {
		t.Fatal("a 500 reads as throttled")
	}
	if _, ok := Throttled(ErrNotFound); ok {
		t.Fatal("a 404 sentinel reads as throttled")
	}
	// The wrapped form is what a caller actually receives.
	if d, ok := Throttled(throttled(se, "why")); !ok || d != 7*time.Second {
		t.Fatalf("a wrapped 429 reads as (%v, %v)", d, ok)
	}
}

// skills/antler/references/troubleshooting.md names these numbers to a reader
// who cannot run the code, so a change here must fail a test rather than only
// age the prose.
func TestTheRetryNumbersAreTheOnesTheDocsState(t *testing.T) {
	if maxAttempts != 3 || retryAfterCeiling != 30*time.Second {
		t.Fatalf("maxAttempts=%d retryAfterCeiling=%v; the skill's troubleshooting reference says three attempts, 30 seconds", maxAttempts, retryAfterCeiling)
	}
}

// A cancellation during the backoff WAIT must stop the retry rather than
// carry on to a fourth attempt: sleep returns ctx.Err() and do's loop already
// treats any non-429 wait error as fatal, but nothing here had pinned that a
// cancellation specifically takes that path and stops at one request.
func TestACancellationDuringTheBackoffWaitStopsTheRetry(t *testing.T) {
	resetLimitersForTest()
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	prev := sleep
	sleep = func(ctx context.Context, d time.Duration) error { return context.Canceled }
	t.Cleanup(func() { sleep = prev })
	c := newTestClient(t, srv)
	_, err := c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if got := atomic.LoadInt32(&n); got != 1 {
		t.Fatalf("%d requests reached the server, want 1 -- the cancelled wait should have stopped the retry", got)
	}
}
