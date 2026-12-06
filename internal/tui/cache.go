package tui

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// The cache is in-memory and per-session by design: nothing about Jira,
// Bitbucket or Confluence content may reach disk. There is no TTL -- an entry
// lives until the user asks for a refresh, and its age is DISPLAYED rather
// than guessed at. That is the whole feature: the bottom row says how stale
// what you are looking at is, and r / R refresh one screen or everything.

// cacheKey is a path through the view tree, e.g. ("bb", "pr", repo, id).
//
// The segments are joined with a NUL rather than kept as a slice, because a
// Go map key must be comparable and a slice is not. Joining is also what makes
// dropPrefix safe: see its comment.
type cacheKey struct{ joined string }

const keySep = "\x00"

func key(parts ...string) cacheKey {
	return cacheKey{joined: strings.Join(parts, keySep)}
}

// String renders a key for a diagnostic, not for storage.
func (k cacheKey) String() string {
	return strings.ReplaceAll(k.joined, keySep, "/")
}

type entry struct {
	value   any
	stamped time.Time
	// bound is what the read that stored value knew about the rows it did
	// not fetch, or nil for a read that was not capped. It lives beside the
	// value rather than in it so every screen reading the value as it always
	// has -- a []tracker.Issue, a []forge.PullRequest -- reads it unchanged;
	// only the counts ask for it.
	bound *listBound
	// failed is the refresh that failed after value landed, and failedAt
	// when (G-S9): value is the last good answer, kept on show and marked
	// stale, and stamped stays the time of that success. nil for an entry
	// whose last read landed.
	failed   error
	failedAt time.Time
}

type cache struct {
	mu   sync.Mutex
	data map[cacheKey]entry
	// kept is the last good entry of every key dropped to be asked again --
	// by `r`, `R`, the refetch timer, a write's invalidation, an expiry, a
	// 429's self-heal -- for fail to put back if the asking fails (G-S9). It
	// is never read as an answer: a dropped key is a miss, and is fetched,
	// exactly as before. A key that lands again forgets it. It holds what
	// data held, so it is no more of the servers' content than the cache
	// already was, and it lives and dies with the session like the rest.
	kept  map[cacheKey]entry
	clock func() time.Time
}

func newCache(clock func() time.Time) *cache {
	if clock == nil {
		clock = time.Now
	}
	return &cache{data: map[cacheKey]entry{}, kept: map[cacheKey]entry{}, clock: clock}
}

// good reports whether e is an answer rather than a failure: the only kind
// worth keeping.
func (e entry) good() bool {
	_, failed := e.value.(error)
	return !failed
}

// keep files e as k's last good entry, unmarked, when it is one.
func (c *cache) keep(k cacheKey, e entry) {
	if !e.good() {
		return
	}
	e.failed, e.failedAt = nil, time.Time{}
	if c.kept == nil {
		c.kept = map[cacheKey]entry{}
	}
	c.kept[k] = e
}

// fail files err as k's answer, unless k has a good answer to keep (G-S9):
// the one on show -- the Overview's and a board's reports are asked for again
// in place -- or the one a refresh dropped. That answer goes back on show,
// with its own stamp, marked with err and now, and fail reports true. With
// nothing to keep -- a first read that failed -- err is the answer, as it
// always was: there is nothing else to show, and the failure must be said.
//
// A failure is cached either way, never left a miss: a miss is refetched on
// every reload, and a reload happens every time anything else lands.
func (c *cache) fail(k cacheKey, err error) (kept bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.data[k]
	if !ok || !e.good() {
		e, ok = c.kept[k]
	}
	if !ok {
		c.data[k] = entry{value: err, stamped: c.clock()}
		return false
	}
	e.failed, e.failedAt = err, c.clock()
	c.data[k] = e
	return true
}

// failure is the failed refresh k's kept answer is marked with, and how long
// ago it failed; ok is false for a key with no such mark.
func (c *cache) failure(k cacheKey) (err error, age time.Duration, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, found := c.data[k]
	if !found || e.failed == nil {
		return nil, 0, false
	}
	return e.failed, c.clock().Sub(e.failedAt), true
}

// get reports the value and how long ago it was stored. ok distinguishes a
// miss from a stored nil: a screen legitimately caches "this PR has no
// description", and treating that as a miss would refetch it forever.
func (c *cache) get(k cacheKey) (value any, age time.Duration, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.data[k]
	if !ok {
		return nil, 0, false
	}
	return e.value, c.clock().Sub(e.stamped), true
}

// storedAt reports when k was stored, for a caller that must compare it with
// when the server says the thing changed. The age get returns is the same fact
// the other way round, but a comparison against a server's timestamp wants the
// instant, not a duration that moves.
func (c *cache) storedAt(k cacheKey) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.data[k]
	return e.stamped, ok
}

func (c *cache) put(k cacheKey, v any) { c.putBounded(k, v, nil) }

// putBounded is put for a capped read, with what it knew about the rest. A put
// without one forgets any bound the key had: a value that replaced a capped
// one says nothing about what that one did not fetch.
func (c *cache) putBounded(k cacheKey, v any, b *listBound) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[k] = entry{value: v, stamped: c.clock(), bound: b}
	delete(c.kept, k)
}

// bound is the bound k's value was stored with, nil for none or a miss.
func (c *cache) bound(k cacheKey) *listBound {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data[k].bound
}

// drop forgets k, so the next reload asks for it again -- keeping its last
// good answer aside (kept) in case the asking fails.
func (c *cache) drop(k cacheKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.data[k]; ok {
		c.keep(k, e)
	}
	delete(c.data, k)
}

// clear is drop for every key: `R`.
func (c *cache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.data {
		c.keep(k, e)
	}
	c.data = map[cacheKey]entry{}
}

func (c *cache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.data)
}

// dropPrefix forgets every key starting with prefix, and reports how many.
//
// Pull-request lists are cached per state filter, so a write that changes a
// PR's standing has to sweep all of them rather than name one.
//
// The match is on whole segments, never on the raw string. A plain
// strings.HasPrefix would sweep ("bb", "prs", "repo-one-two") when asked to
// sweep ("bb", "prs", "repo-one"), because "repo-one" is a string prefix of
// "repo-one-two" -- a refresh of an unrelated repository's list, which reads
// as the TUI losing its place for no reason. Requiring the separator is what
// the Python tuple comparison gave for free.
func (c *cache) dropPrefix(parts ...string) int {
	p := key(parts...)
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for k, e := range c.data {
		if k.joined == p.joined || strings.HasPrefix(k.joined, p.joined+keySep) {
			c.keep(k, e)
			delete(c.data, k)
			n++
		}
	}
	return n
}

// formatAge is how long ago, as every pane says it: the status bar, a pane's
// "fetched" and "refresh failed", the Overview's header and footers, and --
// through when -- every moment a server reported. Coarse on purpose: the
// question it answers is "can I trust this", not "how many seconds". It
// counts days past a day, where it used to count hours for ever: Needs you
// said "167h ago" beside a detail pane's "6d ago" for the same kind of thing.
func formatAge(d time.Duration) string {
	seconds := int(d.Seconds())
	switch {
	case seconds < 45:
		return "just now"
	case seconds < 3600:
		return fmt.Sprintf("%dm ago", max(1, seconds/60))
	case seconds < 24*3600:
		return fmt.Sprintf("%dh ago", seconds/3600)
	}
	return fmt.Sprintf("%dd ago", seconds/(24*3600))
}
