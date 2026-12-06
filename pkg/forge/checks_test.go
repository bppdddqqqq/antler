package forge

import "testing"

func TestCheckSummaryCountsInStateOrderAndNamesAnEmptyList(t *testing.T) {
	if got := CheckSummary([]Check{}); got != "none reported" {
		t.Errorf("empty = %q", got)
	}
	got := CheckSummary([]Check{
		{State: CheckRunning}, {State: CheckFailure}, {State: CheckSuccess},
		{State: CheckSuccess}, {State: "something new"},
	})
	if want := "2 passed, 1 failed, 1 running, 1 unknown"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
}
