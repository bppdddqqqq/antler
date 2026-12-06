//go:build (darwin && !ios) || linux

package transport

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Two limiters for one host stand in for two processes: each is what a
// separate antler would build, and the file is the only thing they share.
func twoProcesses(t *testing.T, host string, rate float64) (*hostLimiter, *hostLimiter) {
	t.Helper()
	dir := t.TempDir()
	mk := func() *hostLimiter {
		l := newPacedLimiter(rate)
		l.host, l.shared, l.rateDir = host, true, dir
		return l
	}
	return mk(), mk()
}

// The budget is the machine's, not each process's: three sessions and a
// browser must not spend four budgets against a server that counts them as
// one person.
func TestTwoProcessesShareOneHostsBudget(t *testing.T) {
	a, b := twoProcesses(t, "jira.example.invalid", 3)
	t0 := time.Now()
	for i := 0; i < 3; i++ {
		if d := a.takeToken(t0); d != 0 {
			t.Fatalf("process A's request %d waited %s; the burst is three", i+1, d)
		}
	}
	if d := b.takeToken(t0); d == 0 {
		t.Fatal("process B was handed a token after A spent the whole burst; the budget is per process")
	}
	// And time refills it for whichever asks next.
	if d := b.takeToken(t0.Add(time.Second / 3)); d != 0 {
		t.Fatalf("a third of a second later B still waits %s", d)
	}
}

// A 429 one process earns pauses every process, or the others walk straight
// into the host that just refused.
func TestAThrottleInOneProcessPausesTheOthers(t *testing.T) {
	a, b := twoProcesses(t, "jira.example.invalid", 3)
	t0 := time.Now()
	a.pauseFor(t0, 10*time.Second)
	if d := b.takeToken(t0.Add(time.Second)); d < 8*time.Second {
		t.Fatalf("B waits %s one second into A's ten-second pause", d)
	}
}

// The file is bookkeeping: a corrupt one is a fresh bucket, and a directory
// that cannot hold it leaves each process its own bucket. Neither is a
// failed request.
func TestACorruptSharedFileIsAFreshBucket(t *testing.T) {
	a, _ := twoProcesses(t, "jira.example.invalid", 3)
	path := sharedPath(a.rateDir, "jira.example.invalid")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := a.takeToken(time.Now()); d != 0 {
		t.Fatalf("a corrupt file made the first request wait %s", d)
	}
}

func TestAnUnusableCacheDirFallsBackToTheProcesssOwnBucket(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// A rate directory that is a FILE: nothing can be created beneath it.
	l := newPacedLimiter(3)
	l.host, l.shared, l.rateDir = "jira.example.invalid", true, blocker
	t0 := time.Now()
	for i := 0; i < 3; i++ {
		if d := l.takeToken(t0); d != 0 {
			t.Fatalf("request %d waited %s with no usable shared file", i+1, d)
		}
	}
	// The fallback still paces: it is the process's own bucket, not none.
	if d := l.takeToken(t0); d == 0 {
		t.Fatal("with no shared file the host went unpaced")
	}
}

// A clock that went backwards must not strand the bucket: a "last" in the
// future would otherwise refill nothing until the wall clock caught up.
func TestASharedStampInTheFutureDoesNotStrandTheBucket(t *testing.T) {
	a, b := twoProcesses(t, "jira.example.invalid", 3)
	t0 := time.Now()
	for i := 0; i < 3; i++ {
		a.takeToken(t0.Add(time.Hour))
	}
	if d := b.takeToken(t0.Add(time.Second)); d > time.Second {
		t.Fatalf("after a clock jump back the bucket waits %s", d)
	}
}

// A pause ends EMPTY in every process, however often the file is read during
// it. pause() leaves "last" at the pause's end; a reader treating that future
// stamp as a clock that went backwards reset it to now, which counted the
// whole pause as refill and ended it with a full burst into the host that
// had just refused -- the normal case under load, since a 429 always has
// waiters polling.
func TestAPauseEndsEmptyEvenWhenAnotherProcessLooksDuringIt(t *testing.T) {
	a, b := twoProcesses(t, "jira.example.invalid", 3)
	t0 := time.Now()
	a.pauseFor(t0, 10*time.Second)
	if d := b.takeToken(t0.Add(time.Second)); d == 0 {
		t.Fatal("B was handed a token during A's pause")
	}
	end := t0.Add(10 * time.Second)
	if d := a.takeToken(end); d == 0 {
		t.Fatal("the pause ended with a token ready; it should end empty")
	}
}

// A wall clock stepped back cannot hold every process past the ceiling: a
// pause read from the file is clamped to what a host could have asked.
func TestAPauseReadFromTheFileIsClampedToTheCeiling(t *testing.T) {
	a, b := twoProcesses(t, "jira.example.invalid", 3)
	t0 := time.Now()
	a.pauseFor(t0.Add(time.Hour), 10*time.Second) // a clock an hour ahead wrote it
	if d := b.takeToken(t0); d > retryAfterCeiling {
		t.Fatalf("a pause stamped an hour ahead holds this process for %s", d)
	}
}

// A waiter does not re-read the file before a token can possibly exist.
// Every release wakes every waiter, and each used to take the file lock and
// re-read the bucket to learn it still had to wait: hundreds of file
// operations for thirty requests, which a slow disk turned into seconds of
// pacing nobody declared (it failed CI that way). No other process can make
// a token appear sooner -- they only take them -- so the earliest moment one
// can exist is known locally.
func TestAWaiterDoesNotTouchTheFileBeforeATokenCanExist(t *testing.T) {
	a, _ := twoProcesses(t, "jira.example.invalid", 3)
	t0 := time.Now()
	for i := 0; i < 3; i++ {
		a.takeToken(t0)
	}
	if d := a.takeToken(t0); d == 0 {
		t.Fatal("the burst was not spent")
	}
	// Make the file unusable. A read now would fall back to this process's
	// own bucket, which is full, and hand out a token at once.
	blocker := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	a.rateDir = blocker
	if d := a.takeToken(t0.Add(time.Millisecond)); d == 0 {
		t.Fatal("a waiter re-read the bucket before any token could exist")
	}
}
