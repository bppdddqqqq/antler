package tui

import (
	"testing"
	"time"
)

// fakeClock advances only when a test says so, which is what lets the age
// assertions be exact rather than approximate.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time       { return c.t }
func (c *fakeClock) tick(d time.Duration) { c.t = c.t.Add(d) }

func newTestCache() (*cache, *fakeClock) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	return newCache(clk.now), clk
}

func TestCache(t *testing.T) {
	t.Run("miss reports not ok", func(t *testing.T) {
		c, _ := newTestCache()
		if _, _, ok := c.get(key("k")); ok {
			t.Fatal("a miss must report not ok")
		}
	})
	t.Run("hit returns the value with a zero age", func(t *testing.T) {
		c, _ := newTestCache()
		c.put(key("k"), 42)
		v, age, ok := c.get(key("k"))
		if !ok || v != 42 || age != 0 {
			t.Fatalf("got %v age %v ok %v", v, age, ok)
		}
	})
	t.Run("age grows with the clock", func(t *testing.T) {
		c, clk := newTestCache()
		c.put(key("k"), 1)
		clk.tick(30 * time.Second)
		if _, age, _ := c.get(key("k")); age != 30*time.Second {
			t.Fatalf("age = %v", age)
		}
	})
	t.Run("put refreshes the age", func(t *testing.T) {
		c, clk := newTestCache()
		c.put(key("k"), 1)
		clk.tick(90 * time.Second)
		c.put(key("k"), 2)
		v, age, _ := c.get(key("k"))
		if v != 2 || age != 0 {
			t.Fatalf("got %v age %v", v, age)
		}
	})
	t.Run("drop removes one key only", func(t *testing.T) {
		c, _ := newTestCache()
		c.put(key("a"), 1)
		c.put(key("b"), 2)
		c.drop(key("a"))
		if _, _, ok := c.get(key("a")); ok {
			t.Fatal("a survived its drop")
		}
		if _, _, ok := c.get(key("b")); !ok {
			t.Fatal("b was dropped too")
		}
	})
	t.Run("drop of a missing key is not an error", func(t *testing.T) {
		c, _ := newTestCache()
		c.drop(key("nope"))
	})
	t.Run("clear empties everything", func(t *testing.T) {
		c, _ := newTestCache()
		c.put(key("a"), 1)
		c.put(key("b"), 2)
		c.clear()
		if c.len() != 0 {
			t.Fatalf("len = %d after clear", c.len())
		}
	})
	// An empty pull-request list is a legitimate answer and must not refetch
	// forever, so a stored nil has to stay distinguishable from a miss.
	t.Run("a cached nil is still a hit", func(t *testing.T) {
		c, _ := newTestCache()
		c.put(key("k"), nil)
		v, _, ok := c.get(key("k"))
		if !ok {
			t.Fatal("a stored nil must report ok")
		}
		if v != nil {
			t.Fatalf("value = %v, want nil", v)
		}
	})
}

func TestFormatAge(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{0, "just now"},
		{44 * time.Second, "just now"},
		{60 * time.Second, "1m ago"},
		{125 * time.Second, "2m ago"},
		{3600 * time.Second, "1h ago"},
		{7300 * time.Second, "2h ago"},
		// Days past a day: hours for ever put "167h ago" on Needs you
		// beside a detail's "6d ago".
		{24 * time.Hour, "1d ago"},
		{167 * time.Hour, "6d ago"},
	}
	for _, tt := range tests {
		if got := formatAge(tt.in); got != tt.want {
			t.Errorf("formatAge(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDropPrefix(t *testing.T) {
	t.Run("it drops every key starting with the prefix", func(t *testing.T) {
		c, _ := newTestCache()
		c.put(key("bb", "prs", "repo-one", "open"), 1)
		c.put(key("bb", "prs", "repo-one", "merged"), 2)
		c.put(key("bb", "prs", "other", "open"), 3)
		if n := c.dropPrefix("bb", "prs", "repo-one"); n != 2 {
			t.Fatalf("dropped %d, want 2", n)
		}
		if _, _, ok := c.get(key("bb", "prs", "repo-one", "open")); ok {
			t.Fatal("the swept key survived")
		}
		if _, _, ok := c.get(key("bb", "prs", "other", "open")); !ok {
			t.Fatal("an unrelated repository's list was swept too")
		}
	})
	t.Run("an exact key is matched by its full prefix", func(t *testing.T) {
		c, _ := newTestCache()
		c.put(key("bb", "branches", "repo-one"), 1)
		if n := c.dropPrefix("bb", "branches", "repo-one"); n != 1 {
			t.Fatalf("dropped %d, want 1", n)
		}
	})
	// The Python guarded this by refusing to match a non-tuple key: plain
	// string keys existed alongside tuple ones, and a sweep must not take
	// them out by coincidence. Every key here is segmented, so that case
	// cannot arise -- but the hazard it guarded absolutely can, in a form the
	// Python never faced. Joining segments into one string makes
	// strings.HasPrefix wrong: "repo-one" is a string prefix of
	// "repo-one-two". Matching whole segments is what keeps them apart.
	t.Run("a longer sibling segment is never swept", func(t *testing.T) {
		c, _ := newTestCache()
		c.put(key("bb", "prs", "repo-one"), 1)
		c.put(key("bb", "prs", "repo-one-two"), 2)
		if n := c.dropPrefix("bb", "prs", "repo-one"); n != 1 {
			t.Fatalf("dropped %d, want 1 -- repo-one-two is a different repository", n)
		}
		if _, _, ok := c.get(key("bb", "prs", "repo-one-two")); !ok {
			t.Fatal("repo-one-two was swept by a prefix that only matches it as a raw string")
		}
	})
}

// G-S9: whichever way a key was dropped to be asked again -- one key, a
// prefix, everything -- a failure of the asking puts its last good answer
// back, with that answer's own stamp, marked with the failure. A key with no
// good answer behind it caches the failure, as it always did; and a key that
// lands again forgets what it kept.
func TestAFailedRefreshPutsTheLastGoodAnswerBack(t *testing.T) {
	boom := errTest
	for _, c := range []struct {
		name string
		drop func(*cache)
	}{
		{"drop", func(c *cache) { c.drop(key("bb", "prs", "r")) }},
		{"dropPrefix", func(c *cache) { c.dropPrefix("bb", "prs") }},
		{"clear", func(c *cache) { c.clear() }},
		{"in place, not dropped", func(*cache) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ca, clk := newTestCache()
			k := key("bb", "prs", "r")
			ca.put(k, []int{1, 2})
			clk.tick(5 * time.Minute)
			c.drop(ca)
			if !ca.fail(k, boom) {
				t.Fatal("fail kept nothing")
			}
			clk.tick(2 * time.Minute)
			v, age, ok := ca.get(k)
			if got, _ := v.([]int); !ok || len(got) != 2 || age != 7*time.Minute {
				t.Fatalf("got %v, age %v: want the good answer, as old as its success", v, age)
			}
			if err, ago, ok := ca.failure(k); !ok || err != boom || ago != 2*time.Minute {
				t.Fatalf("failure = %v, %v, %v", err, ago, ok)
			}
			ca.put(k, []int{3})
			if _, _, ok := ca.failure(k); ok {
				t.Fatal("an answer that landed is still marked")
			}
			ca.drop(k)
			ca.put(k, []int{4})
			ca.drop(k)
			ca.drop(k)
			if !ca.fail(k, boom) {
				t.Fatal("dropping twice lost the kept answer")
			}
			if v, _, _ := ca.get(k); v.([]int)[0] != 4 {
				t.Fatalf("kept %v, want the latest answer", v)
			}
		})
	}
	t.Run("nothing to keep", func(t *testing.T) {
		ca, _ := newTestCache()
		k := key("bb", "prs", "r")
		if ca.fail(k, boom) {
			t.Fatal("fail claims to keep an answer that never landed")
		}
		if v, _, ok := ca.get(k); !ok || v != boom {
			t.Fatalf("the failure was not cached: %v", v)
		}
		// A cached failure dropped and failing again keeps nothing either.
		ca.drop(k)
		if ca.fail(k, boom) {
			t.Fatal("a dropped failure was kept as an answer")
		}
	})
}
