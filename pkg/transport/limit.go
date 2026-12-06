package transport

import (
	"context"
	"io"
	"math"
	"net"
	"sync"
	"time"
)

// This file bounds how many requests are in flight against one host at once,
// and narrows that bound when the host says it has had enough.
//
// Why it exists: every tea.Batch in the TUI is a fan-out rather than a queue,
// so a navigation burst puts several requests on the wire at the same instant,
// and nothing anywhere in this program said how many was too many.
//
// Why it is not only a semaphore: a concurrency cap does not bound a RATE. A
// 429 is almost always requests-per-second, and four concurrent fast requests
// can issue dozens per second. The cap fixes the burst; the BUCKET below is
// what bounds the rate, and the narrowing is what stops the tool re-earning
// the 429 it was just told about.
//
// The rate is a budget this tool keeps, not a reading of the server's own
// limit. The shared Data Center hosts this was written against advertise a
// far higher ceiling in their X-RateLimit-* headers than anybody wants one
// person's browser to spend, and one of them sends no such header at all, so
// pacing to what a host advertises would pace to the wrong number on one and
// to nothing on the other.
const (
	// fullCap is how many requests may be in flight against one host.
	fullCap = 4
	// narrowedCap is what a 429 drops it to: one at a time, which is the
	// slowest this tool can go while still going.
	narrowedCap = 1
	// cleanToWiden is how many consecutive non-429 responses restore the full
	// cap. Counted rather than timed deliberately: a quiet DURATION would need
	// a clock injected to be testable, and this package's tests run with no
	// network and no clock.
	cleanToWiden = 10

	// DefaultRequestsPerSecond is the budget for a source that declares none.
	// Three a second with a burst of three: a dashboard's launch goes out at
	// once, and nothing a person does in a browser outruns it for long.
	DefaultRequestsPerSecond = 3.0
	// throttlePause is how long a 429 without a Retry-After stops the bucket.
	// A header of 0 is indistinguishable from none, and a pause of nothing is
	// no pause.
	throttlePause = time.Second
)

// bucket is the rate half: a token bucket, refilled continuously at rate per
// second up to burst, and paused outright after a 429.
//
// Its methods take the time rather than reading a clock, which is what lets
// the arithmetic be graded against a table: this package's tests run with no
// clock to inject, and a limiter tested only through sleeps is a limiter
// tested only on a quiet machine.
//
// A zero rate is an UNPACED bucket, which is what a loopback host gets; see
// paceFor.
type bucket struct {
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	paused time.Time
}

func newBucket(rate float64, now time.Time) bucket {
	b := bucket{rate: rate, last: now}
	if rate > 0 {
		b.burst = math.Max(1, math.Ceil(rate))
		b.tokens = b.burst
	}
	return b
}

// take spends a token and answers 0, or spends nothing and answers how long
// until one is due. The caller holds the limiter's lock.
func (b *bucket) take(now time.Time) time.Duration {
	if b.rate <= 0 {
		return 0
	}
	if now.Before(b.paused) {
		return b.paused.Sub(now)
	}
	if now.After(b.last) {
		b.tokens = math.Min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.rate)
		b.last = now
	}
	// Within a billionth of a token counts as one: a third of a second at
	// three a second refills 0.99999... in floating point, and without the
	// slack the request that has waited exactly its turn is told to wait one
	// nanosecond more.
	if b.tokens >= 1-1e-9 {
		b.tokens = math.Max(0, b.tokens-1)
		return 0
	}
	// Rounded UP to the nanosecond, or a wait that truncates to a hair short
	// of the token wakes, finds 0.9999 of one, and asks again for a wait of
	// zero -- a spin rather than a pause.
	return time.Duration(math.Ceil((1 - b.tokens) / b.rate * float64(time.Second)))
}

// pause stops the bucket until now+d and empties it, so that what comes after
// the pause is paced from nothing rather than handed a full burst straight
// back into the host that just refused.
func (b *bucket) pause(now time.Time, d time.Duration) {
	if b.rate <= 0 {
		return
	}
	if d <= 0 {
		d = throttlePause
	}
	// Capped at the retry ceiling, for the ceiling's own reason: a host
	// asking for an hour is not asking this tool to hang for one. Uncapped,
	// every later request -- in every process, since the pause is shared --
	// queued for the whole hour with no error, which is the request that
	// never returns and never errors that releaseOnce's comment warns of.
	if d > retryAfterCeiling {
		d = retryAfterCeiling
	}
	if until := now.Add(d); until.After(b.paused) {
		b.paused = until
	}
	b.tokens = 0
	b.last = b.paused
}

// setRate replaces the rate outright, keeping whatever tokens fit the new
// burst. Only limiterFor calls it, to let a declared rate replace a default.
func (b *bucket) setRate(rate float64, now time.Time) {
	if rate <= 0 || b.rate <= 0 {
		if rate > 0 {
			*b = newBucket(rate, now)
		}
		return
	}
	b.rate = rate
	b.burst = math.Max(1, math.Ceil(rate))
	b.tokens = math.Min(b.tokens, b.burst)
}

// slowTo lowers the rate, never raises it. Two sources can name one host
// under different budgets -- a GitLab source answers three roles from one --
// and the host is the thing being protected, so the slower of the two wins.
func (b *bucket) slowTo(rate float64, now time.Time) {
	if rate <= 0 || (b.rate > 0 && b.rate <= rate) {
		return
	}
	if b.rate <= 0 {
		*b = newBucket(rate, now)
		return
	}
	b.rate = rate
	b.burst = math.Max(1, math.Ceil(rate))
	b.tokens = math.Min(b.tokens, b.burst)
}

// hostLimiter is one host's share of the wire.
//
// The mechanism is a counter under a mutex plus a broadcast channel, rather
// than a buffered channel of tokens. A channel's capacity is fixed at make
// time, so a variable cap would mean parking tokens somewhere on the way back
// -- a second bookkeeping quantity with its own invariant to get wrong. Here
// the cap is an int compared under the lock that already owns the counter, so
// narrowing is an assignment and the slots already in flight simply drain:
// held may legitimately exceed limit for as long as that takes, and no acquire
// succeeds until it does not.
//
// ready is closed and replaced on every release. A waiter captures it under
// the lock before it blocks, so a release that happens in between still wakes
// it -- there is no lost wakeup, and no waiter has to be tracked by name.
type hostLimiter struct {
	mu     sync.Mutex
	held   int
	limit  int
	clean  int
	ready  chan struct{}
	bucket bucket
	// host and shared say the bucket is the machine's rather than this
	// process's: set by limiterFor for a paced host, and read through
	// takeToken and pauseFor so that a limiter built directly -- every test
	// of the cap -- stays in memory. rateDir is the directory the shared
	// file lives in, fixed by whichever client created this limiter. See
	// shared.go.
	host    string
	shared  bool
	rateDir string
	// declared is whether the rate came from a source's declaration rather
	// than the default; see limiterFor.
	declared bool
	// notBefore is the earliest a token can exist, learned from the last
	// take that had to wait. Sound across processes because another process
	// can only take tokens, never add them: nothing makes one appear sooner.
	// It is what keeps a woken waiter off the shared file -- see takeToken.
	notBefore time.Time
}

// newHostLimiter is an UNPACED limiter: the concurrency cap alone, which is
// what every test that is about the cap wants. limiterFor is what gives a
// real host its rate.
func newHostLimiter() *hostLimiter {
	return newPacedLimiter(0)
}

func newPacedLimiter(rate float64) *hostLimiter {
	return &hostLimiter{limit: fullCap, ready: make(chan struct{}), bucket: newBucket(rate, now())}
}

// now is the limiter's clock. A variable only so that a test in this package
// can hold time still around a check; nothing else may reassign it.
var now = time.Now

// acquire takes a slot, waiting for one if the host is at its cap, and a
// token, waiting for one if the host is at its rate.
//
// It is a select on ctx.Done() and not a plain wait, which is the half that
// makes cancellation worth anything: a detail fetch the cursor has already
// moved off is dropped while it is still QUEUED, so it costs no request at all
// rather than one nobody reads. Under a rate budget that is most of them --
// queueing is where a request spends its time once the budget is spent.
//
// The token is taken only once a slot is free, and both under one lock, so a
// request never holds a token it cannot use while it waits for a slot, nor a
// slot while it waits for a token.
func (l *hostLimiter) acquire(ctx context.Context) error {
	for {
		l.mu.Lock()
		// Captured under the lock: a release between here and the select
		// closes THIS channel, so the wakeup cannot be missed.
		ready := l.ready
		var due time.Duration
		if l.held < l.limit {
			if due = l.takeToken(now()); due == 0 {
				l.held++
				l.mu.Unlock()
				return nil
			}
		}
		l.mu.Unlock()
		if due == 0 {
			select {
			case <-ready:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		t := time.NewTimer(due)
		select {
		case <-t.C:
		case <-ready:
			// A slot freed or the cap widened; neither brings a token
			// forward, but re-testing is cheap and keeps one loop.
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
		t.Stop()
	}
}

// release hands the slot back. It must be called exactly once per successful
// acquire -- see releaseOnce.
func (l *hostLimiter) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held > 0 {
		l.held--
	}
	l.wake()
}

// observe narrows or widens the cap from what the host answered, and pauses
// the bucket for as long as a throttle asked -- a second when it asked for
// nothing. A throttle is what client.go's throttles says it is: a 429, or a
// 403 carrying Retry-After.
//
// The pause is what makes the retry in client.go honest under a budget:
// without it the retry's own wait ends, the bucket has refilled meanwhile,
// and every queued request goes out at once into the host that just refused.
func (l *hostLimiter) observe(status int, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if throttles(status, retryAfter) {
		l.limit = narrowedCap
		l.clean = 0
		l.pauseFor(now(), retryAfter)
		return
	}
	if l.limit == fullCap {
		return
	}
	l.clean++
	if l.clean >= cleanToWiden {
		l.limit = fullCap
		l.clean = 0
		// Widening alone frees nobody: the waiters are blocked on a channel,
		// not on the value of limit.
		l.wake()
	}
}

// takeToken is bucket.take against the machine's bucket for this host when
// there is one, and this process's own when there is not or it cannot be
// read. The caller holds mu.
//
// Before notBefore it answers from memory. Every release wakes every waiter,
// and without this each one took the file lock and re-read the bucket only to
// learn it still had to wait -- hundreds of file operations for thirty
// requests, which a slow disk turned into seconds of pacing nobody declared.
func (l *hostLimiter) takeToken(at time.Time) time.Duration {
	if at.Before(l.notBefore) {
		return l.notBefore.Sub(at)
	}
	due := l.takeFromBucket(at)
	if due > 0 {
		// A nanosecond early, because take rounds its wait UP: the token is
		// due somewhere in the last nanosecond of it, and a bound that
		// overshot would make a request that waited exactly its turn wait
		// once more.
		l.notBefore = at.Add(due - time.Nanosecond)
	}
	return due
}

func (l *hostLimiter) takeFromBucket(at time.Time) time.Duration {
	if l.shared && l.bucket.rate > 0 {
		var due time.Duration
		if withShared(l.rateDir, l.host, l.bucket.rate, at, func(b *bucket) { due = b.take(at) }) {
			return due
		}
	}
	return l.bucket.take(at)
}

// pauseFor pauses both buckets: the machine's, so every process backs off the
// host that refused one of them, and this process's, so a fallback to it
// does not undo the pause. The caller holds mu.
func (l *hostLimiter) pauseFor(at time.Time, d time.Duration) {
	if l.shared && l.bucket.rate > 0 {
		withShared(l.rateDir, l.host, l.bucket.rate, at, func(b *bucket) { b.pause(at, d) })
	}
	l.bucket.pause(at, d)
}

// wake releases every waiter to re-test the cap. The caller holds mu.
func (l *hostLimiter) wake() {
	close(l.ready)
	l.ready = make(chan struct{})
}

// limiters is keyed on host:port, and is package-level rather than per-Client
// on purpose: internal/cli builds one transport.Client per ROLE, and a GitLab
// source answers all three roles from one host. A per-Client semaphore would
// bound each role separately and the host not at all.
var (
	limitersMu sync.Mutex
	limiters   = map[string]*hostLimiter{}
)

// limiterFor is host's limiter, paced at rate requests a second -- or at
// DefaultRequestsPerSecond when rate is zero, which is every source that
// declares no budget of its own. A second caller naming a lower rate for the
// same host slows it; a higher one does not speed it up.
//
// A caller that declares NO rate never slows one that did: a few call sites
// build a Target by hand from less than the whole source (a credential
// check, a profile's target list), and letting their default stand for the
// host would pace a source declared above it at the default for the rest of
// the process. Their zero adopts whatever the host already has; a limiter one
// of them created is replaced, up or down, by the first declared rate.
//
// rateDir is where the machine-wide bucket's file lives, and "" is none. The
// client that CREATES a host's limiter fixes it; a later one naming another
// directory, or none, does not move it, and a declared rate replacing an
// undeclared one changes the rate on this same limiter, never the directory.
// Per host and per process, like everything else here: in the CLI every
// client passes the same directory, so who came first never shows.
func limiterFor(host string, rate float64, rateDir string) *hostLimiter {
	declared := rate > 0
	rate = paceFor(host, rate)
	limitersMu.Lock()
	l, ok := limiters[host]
	if !ok {
		l = newPacedLimiter(rate)
		l.host, l.shared, l.declared = host, shareAcrossProcesses && sharedFile && rateDir != "", declared
		l.rateDir = rateDir
		limiters[host] = l
		limitersMu.Unlock()
		return l
	}
	// Released before taking l.mu, which may be held across a shared-file
	// lock: holding both would stall every host's lookup behind one host's
	// file.
	limitersMu.Unlock()
	if !declared {
		return l
	}
	l.mu.Lock()
	if l.declared {
		l.bucket.slowTo(rate, now())
	} else {
		l.bucket.setRate(rate, now())
		l.declared = true
		// A faster rate can bring the next token forward.
		l.notBefore = time.Time{}
	}
	l.mu.Unlock()
	return l
}

// shareAcrossProcesses turns the machine-wide bucket on for every limiter
// limiterFor builds. A variable rather than a constant so it can be switched
// off without a rebuild of the logic around it; nothing sets it today, and
// the tests that pace through limiterFor hand it a temporary rate directory
// instead. See shared.go.
var shareAcrossProcesses = true

// paceLoopback is false outside this package's own tests. See paceFor.
var paceLoopback = false

// paceFor is the rate a host is actually paced at.
//
// A loopback host is not paced at all. The budget exists to protect a server
// other people share, and a server on this machine is shared with nobody --
// which is also every httptest server in the suite. Pacing those would add a
// second of waiting to any test that sends four requests, across hundreds of
// tests in packages that cannot reset the limiter, for a protection nothing
// needs. The CONCURRENCY cap still applies to them, so every test of it
// through a real Client still grades the real path.
func paceFor(host string, rate float64) float64 {
	if rate <= 0 {
		rate = DefaultRequestsPerSecond
	}
	if !paceLoopback && isLoopback(host) {
		return 0
	}
	return rate
}

func isLoopback(host string) bool {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// resetLimitersForTest forgets every host's state.
//
// The state is package-level, so one test's 429 would otherwise narrow a cap
// another test reads. Tests in this package need it; nothing else may call it.
//
// It is unexported, so no other package can reset. That is safe only because
// every out-of-package harness puts an httptest server's own host:port in
// Target.Host, which gives each one its own limiter -- the isolation comes
// from the test server's port, not from anything this file does. A harness
// that left a profile's bare hostname there would share one limiter across a
// whole package, and a 429 or a leaked body in one test would narrow or starve
// every later one with no error and no way to reset.
func resetLimitersForTest() {
	limitersMu.Lock()
	defer limitersMu.Unlock()
	limiters = map[string]*hostLimiter{}
}

// releaseOnce hands the slot back when the caller closes the body, because for
// a streamed attachment the body read IS the occupancy.
//
// Once, because both failure shapes are silent: releasing twice lets more
// requests through than the cap allows, and never releasing shrinks that
// host's cap for the rest of the process with no error anywhere -- a slow
// degradation, which is the worst failure shape in this codebase's terms.
// acquire has no deadline of its own and a request's time limit does not cover
// queueing, so with fullCap slots leaked the failure is not a slower tool but
// a request that never returns and never errors -- which is why every release
// path has a test that fails when it is deleted.
type releaseOnce struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (r *releaseOnce) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.release)
	return err
}
