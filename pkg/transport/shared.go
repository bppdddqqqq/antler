package transport

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This file makes a host's budget one budget across every antler process on the
// machine, rather than one per process.
//
// Why it exists: a host's budget is spent by everything that talks to it, and
// on a working day that is several processes at once -- antler tui, an `antler mcp`
// server per Claude session, and whatever CLI command an agent runs. A bucket
// per process would let three sessions and a browser spend four times the
// budget between them, against a server that counts them as one person.
//
// The bucket lives in a small file in the caller's rate directory
// (Options.RateDir; the CLI's is its cache directory's "rate"), read and
// rewritten under an exclusive lock for each token. That is a file open and a
// lock per request, which is nothing beside the request it gates.
//
// It is BOOKKEEPING, and degrades the way the seen file does: anything that
// goes wrong -- no cache directory, a lock that cannot be taken promptly, a
// platform with no flock, a file somebody corrupted -- falls back to the
// process's own bucket. Losing the file costs a fresh burst and nothing else,
// which is why it belongs in the cache and not beside the state file.

// sharedState is the file's content. Times are Unix nanoseconds, because
// every process reading it has its own monotonic clock and only the wall
// clock is common to them.
type sharedState struct {
	Tokens float64 `json:"tokens"`
	Last   int64   `json:"last"`
	Paused int64   `json:"paused,omitempty"`
}

// lockWait is how long a process waits for another to finish with the file
// before giving up on it for this token. The lock is held for microseconds,
// so a wait this long means something is wrong, and a request is not the
// thing to spend it on.
const lockWait = 50 * time.Millisecond

// sharedPath is host's file in dir. The CLI passes cache.Dir("rate"), so the
// path is the one this function built from the cache directory itself before
// the transport stopped reading the environment.
func sharedPath(dir, host string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			return r
		}
		return '_'
	}, host)
	return filepath.Join(dir, safe+".json")
}

// withShared runs fn over host's shared bucket, under the file lock, and
// writes back what fn left. It reports false when the file could not be used
// at all, in which case fn has not run and the caller uses its own bucket.
func withShared(dir, host string, rate float64, at time.Time, fn func(b *bucket)) bool {
	path := sharedPath(dir, host)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := lockFile(f, lockWait); err != nil {
		return false
	}
	defer unlockFile(f)

	b := newBucket(rate, at)
	if raw, err := io.ReadAll(f); err == nil && len(raw) > 0 {
		var st sharedState
		// A file that does not decode is a fresh bucket, not a failure: the
		// worst it costs is one burst.
		if json.Unmarshal(raw, &st) == nil {
			b.tokens = st.Tokens
			if b.tokens > b.burst {
				b.tokens = b.burst
			}
			b.last = time.Unix(0, st.Last)
			if st.Paused != 0 {
				b.paused = time.Unix(0, st.Paused)
				// No pause outlives the ceiling pause itself enforces, so a
				// wall clock stepped backwards cannot hold every process
				// for longer than a host could have asked.
				if max := at.Add(retryAfterCeiling); b.paused.After(max) {
					b.paused = max
				}
			}
			// A "last" in the future is either a pause -- pause() sets last
			// to its end, so the bucket refills from there, EMPTY -- or a
			// clock that went backwards. Only the second is reset to now:
			// resetting the first would count the whole pause as refill and
			// end it with a full burst, into the host that refused.
			if b.last.After(at) {
				if b.paused.After(at) {
					b.last = b.paused
				} else {
					b.last = at
				}
			}
		}
	}
	fn(&b)
	st := sharedState{Tokens: b.tokens, Last: b.last.UnixNano()}
	if !b.paused.IsZero() {
		st.Paused = b.paused.UnixNano()
	}
	out, err := json.Marshal(st)
	if err != nil {
		return true
	}
	// Failing to write back after fn ran is still an answer: this token was
	// decided under the lock, and the next one will read what is there.
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt(out, 0)
	}
	return true
}
