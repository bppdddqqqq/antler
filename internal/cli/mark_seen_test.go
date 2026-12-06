package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// (*Env).markSeen replaces state.MarkSeen as the one place a mark is
// written: it wraps loadState (the migrating loader) rather than state.Load,
// so a write lands beside an already-migrated file instead of forking it.
// These three cases are state.MarkSeen's own former tests, moved here with
// it -- the isatty gate (rail 14) is unchanged, only where it lives.
func markSeenTestEnv(t *testing.T, path string, isTTY bool) *Env {
	t.Helper()
	t.Setenv("ANTLER_STATE", path)
	return &Env{Cfg: &config.Config{}, Stderr: &bytes.Buffer{}, IsTTY: isTTY}
}

func TestMarkSeenDoesNothingWithoutATTY(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	env := markSeenTestEnv(t, path, false)
	env.markSeen("jira:X-1", int64(500))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a non-tty read must not even create the state file")
	}
	env.IsTTY = true
	env.markSeen("jira:X-1", int64(500))
	if state.Load(path, nil).Seen()["jira:X-1"] != 500 {
		t.Fatal("a tty read must advance the mark")
	}
}

func TestMarkSeenNeverMovesAMarkBackwards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	env := markSeenTestEnv(t, path, true)
	env.markSeen("k", int64(500))
	env.markSeen("k", int64(200))
	if got := state.Load(path, nil).Seen()["k"]; got != 500 {
		t.Fatalf("mark = %d, want it to stay at 500", got)
	}
}

func TestMarkSeenIgnoresAnUnparseableTimestamp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	env := markSeenTestEnv(t, path, true)
	env.markSeen("k", "not a date")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("no usable timestamp means no mark and no write")
	}
}
