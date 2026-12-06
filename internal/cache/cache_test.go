package cache

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDirHonoursTheOverrideChain(t *testing.T) {
	t.Setenv("ANTLER_CACHE", "/tmp/explicit")
	t.Setenv("XDG_CACHE_HOME", "/tmp/xdg")
	if got := Dir("jira-fields.json"); got != filepath.Join("/tmp/explicit", "antler", "jira-fields.json") {
		t.Fatalf("ANTLER_CACHE must win: %s", got)
	}
	t.Setenv("ANTLER_CACHE", "")
	if got := Dir("x"); got != filepath.Join("/tmp/xdg", "antler", "x") {
		t.Fatalf("XDG_CACHE_HOME must be next: %s", got)
	}
	t.Setenv("XDG_CACHE_HOME", "")
	if got := Dir("x"); !strings.HasSuffix(got, filepath.Join(".cache", "antler", "x")) {
		t.Fatalf("~/.cache must be the fallback: %s", got)
	}
}

// Asking for a path must not create anything: `antler issue` on a read-only home
// still has to work.
func TestDirCreatesNothing(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("ANTLER_CACHE", filepath.Join(tmp, "nope"))
	_ = Dir("a", "b")
	if entries, _ := filepath.Glob(filepath.Join(tmp, "*")); len(entries) != 0 {
		t.Fatalf("Dir created %v", entries)
	}
}
