package cli

import (
	"strings"
	"testing"
	"time"
)

// tui.refetchMinutes reaches the program as a Duration, and its absence
// reaches it as zero -- the timer is off unless a person turns it on (#124).
func TestTheRefetchIntervalReachesTheProgram(t *testing.T) {
	for _, tc := range []struct {
		block string
		want  time.Duration
	}{
		{"", 0},
		{`, "tui": {"refetchMinutes": 30}`, 30 * time.Minute},
	} {
		w := newTUIWiring(t, tc.block)
		if err := w.run(t); err != nil {
			t.Fatalf("%q: %v", tc.block, err)
		}
		if w.opts.RefetchEvery != tc.want {
			t.Errorf("%q: the program was handed RefetchEvery=%v, want %v", tc.block, w.opts.RefetchEvery, tc.want)
		}
	}
}

// A value out of bounds stops the program before it starts, by the key's own
// name -- and only the program: the same file must still serve every other
// command, which is why the check is not made where the file is decoded.
func TestABadRefetchIntervalStopsTheProgramByName(t *testing.T) {
	w := newTUIWiring(t, `, "tui": {"refetchMinutes": 1}`)
	err := w.run(t)
	if err == nil || !strings.Contains(err.Error(), "tui.refetchMinutes") {
		t.Fatalf("antler tui started on refetchMinutes 1, or refused without naming the key: %v", err)
	}
	if w.ran {
		t.Error("the program was started despite the refusal")
	}
	if got := w.env.Cfg.TUI.RefetchMinutes; got != 1 {
		t.Errorf("the config loaded refetchMinutes as %d; the file was not what this test meant", got)
	}
}
