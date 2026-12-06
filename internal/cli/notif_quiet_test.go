package cli

import (
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// prQuietSince is the one rule log and status share: what a pull request's
// quiet is measured from, and how long it has lasted.
func TestPrQuietSince(t *testing.T) {
	const now = int64(10_000)
	for _, c := range []struct {
		name                                   string
		on                                     string
		updated, newest, newestNotMine, pinged int64
		since, quiet                           int64
	}{
		{"them, no activity: updated", "them", 1_000, 0, 0, 0, 1_000, 9_000},
		{"them, newer activity wins", "them", 1_000, 3_000, 2_000, 0, 3_000, 7_000},
		{"them, older activity loses to updated", "them", 5_000, 3_000, 3_000, 0, 5_000, 5_000},
		{"me, measured from newestNotMine", "me", 1_000, 4_000, 2_000, 0, 2_000, 8_000},
		{"me, only my own activity: updated", "me", 1_000, 4_000, 0, 0, 1_000, 9_000},
		{"them, ping after since moves it", "them", 1_000, 3_000, 3_000, 6_000, 6_000, 4_000},
		{"them, ping before since does nothing", "them", 1_000, 3_000, 3_000, 2_000, 3_000, 7_000},
		{"me, ping never moves it", "me", 1_000, 3_000, 2_000, 6_000, 2_000, 8_000},
	} {
		t.Run(c.name, func(t *testing.T) {
			since, quiet := prQuietSince(c.on, c.updated, c.newest, c.newestNotMine, c.pinged, now)
			if since != c.since || quiet != c.quiet {
				t.Fatalf("prQuietSince = (%d, %d), want (%d, %d)", since, quiet, c.since, c.quiet)
			}
		})
	}
}

func TestPrLastActivity(t *testing.T) {
	at := func(ms int64) time.Time { return time.UnixMilli(ms) }
	act := func(ms int64, who string) forge.Activity {
		a := forge.Activity{Actor: forge.User{Name: who}}
		if ms != 0 {
			a.When = at(ms)
		}
		return a
	}
	for _, c := range []struct {
		name                  string
		acts                  []forge.Activity
		newest, newestNotMine int64
	}{
		{"nothing", nil, 0, 0},
		{"mine counts in newest only", []forge.Activity{act(5_000, "me"), act(3_000, "them")}, 5_000, 3_000},
		{"zero When is skipped", []forge.Activity{act(0, "them"), act(2_000, "them")}, 2_000, 2_000},
		{"nameless actor is not somebody else", []forge.Activity{act(7_000, ""), act(1_000, "them")}, 7_000, 1_000},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, nm := prLastActivity(c.acts, "me")
			if n != c.newest || nm != c.newestNotMine {
				t.Fatalf("prLastActivity = (%d, %d), want (%d, %d)", n, nm, c.newest, c.newestNotMine)
			}
		})
	}
}
