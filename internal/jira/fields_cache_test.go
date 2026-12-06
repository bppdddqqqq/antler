package jira

import "testing"

// TestTwoSourcesDoNotShareOneFieldCache pins the bug this task fixes: before
// CacheKey existed, cachePath() always returned the same "jira-fields.json"
// regardless of which Jira deployment asked, so a second source's custom
// fields would resolve against the first source's cached ids -- silently,
// because a wrong id produces a 400 naming an internal field, not a cache
// error. The two keys here are arbitrary; the test only asserts they diverge.
func TestTwoSourcesDoNotShareOneFieldCache(t *testing.T) {
	dir := t.TempDir()
	a := &Fields{CachePath: "", CacheKey: "src-a"}
	b := &Fields{CachePath: "", CacheKey: "src-b"}
	t.Setenv("ANTLER_CACHE", dir)
	if a.cachePath() == b.cachePath() {
		t.Fatalf("both sources cache to %s; a DC field map would answer a Cloud lookup", a.cachePath())
	}
}
