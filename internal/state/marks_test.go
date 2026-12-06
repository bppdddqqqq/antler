package state

import (
	"os"
	"path/filepath"
	"testing"
)

func tmpState(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "seen.json")
}

// seedSeen writes one mark directly through Load/SetSeen/Save, the same
// primitives (*Env).markSeen now calls in internal/cli -- MarkSeen itself
// moved there (with the isatty gate) because every mark writer has to go
// through the migrating loader, which only internal/cli can build. This
// package still owns the comparison and the persistence; it no longer owns
// the gate.
func seedSeen(t *testing.T, path, key string, when int64) {
	t.Helper()
	st := Load(path, nil)
	st.SetSeen(key, when)
	st.Save(path, nil)
}

// Rail 15: rendering a list badges from the marks and never writes them.
//
// Badges now takes an already-loaded *State rather than a path, so a caller
// that migrated it in memory (internal/cli's loadState) badges against the
// migrated keys without a second, unmigrated read racing it. See
// TestBadgesReadsAMigratedStateForMigratedKeys below.
func TestBadgesNeverWrite(t *testing.T) {
	p := tmpState(t)
	seedSeen(t, p, "seen-key", 500)
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	got := Badges(Load(p, nil), []Row{
		{Key: "never-opened", Updated: int64(100)},
		{Key: "seen-key", Updated: int64(900)},
		{Key: "seen-key", Updated: int64(500)},
	})
	want := []Badge{BadgeNew, BadgeUpd, BadgeNone}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("badge %d = %q, want %q", i, got[i], want[i])
		}
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("rendering a list wrote to the state file:\n before %s\n after  %s", before, after)
	}
}

// A list rendered against no state at all is every row NEW, and still no write.
func TestBadgesOnAnAbsentStateFileWriteNothing(t *testing.T) {
	p := tmpState(t)
	got := Badges(Load(p, nil), []Row{{Key: "a", Updated: int64(1)}})
	if got[0] != BadgeNew {
		t.Fatalf("badge = %q, want NEW", got[0])
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("badging must not create the state file")
	}
}

// Badges reads whatever *State it is handed, including one migrated in
// memory but never saved -- which is exactly loadState's case: a v1 mark
// Migrate rewrote to a v2 ref must badge the listing's v2-spelled row, not
// the v1 key still sitting on disk, and must still not save the migration
// as a side effect of rendering a list.
func TestBadgesReadsAMigratedStateForMigratedKeys(t *testing.T) {
	p := tmpState(t)
	before := `{"version":1,"seen":{"jira:X-1":500},"watch":[],"ping":{}}`
	if err := os.WriteFile(p, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	st := Load(p, nil)
	Migrate(st, "src-issues", "", "")
	got := Badges(st, []Row{{Key: "src-issues:X-1", Updated: int64(500)}})
	if got[0] != BadgeNone {
		t.Fatalf("badge = %q, want the migrated key recognised as already seen", got[0])
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Fatal("Badges must not persist an in-memory migration")
	}
}
