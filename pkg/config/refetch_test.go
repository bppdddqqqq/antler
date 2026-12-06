package config

import (
	"strings"
	"testing"
	"time"
)

// tui.refetchMinutes (#124) is off unless a person turns it on: absent and 0
// are the same answer, and neither starts a timer.
func TestNoRefetchMinutesMeansNoTimer(t *testing.T) {
	for name, doc := range map[string]string{
		"no tui block":   `{}`,
		"absent":         `{"tui": {"sections": []}}`,
		"zero, declared": `{"tui": {"refetchMinutes": 0}}`,
	} {
		c, err := Load(writeTemp(t, doc))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		every, err := c.RefetchInterval()
		if err != nil || every != 0 {
			t.Errorf("%s: RefetchInterval() = %v, %v; want no timer and no error", name, every, err)
		}
	}
	var nilCfg *Config
	if every, err := nilCfg.RefetchInterval(); err != nil || every != 0 {
		t.Errorf("a nil config answered %v, %v", every, err)
	}
}

func TestARefetchIntervalInBoundsIsThatManyMinutes(t *testing.T) {
	for _, n := range []int{MinRefetchMinutes, 30, MaxRefetchMinutes} {
		c := &Config{TUI: TUI{RefetchMinutes: n}}
		every, err := c.RefetchInterval()
		if err != nil || every != time.Duration(n)*time.Minute {
			t.Errorf("%d: RefetchInterval() = %v, %v", n, every, err)
		}
	}
}

// Outside the bounds is refused by the key's own name, never clamped -- and a
// value large enough to overflow a Duration is the case the ceiling exists for:
// overflowed, it is negative, and a negative tick is a spin.
func TestARefetchIntervalOutOfBoundsIsRefusedByName(t *testing.T) {
	for _, n := range []int{-1, 1, MinRefetchMinutes - 1, MaxRefetchMinutes + 1, 1 << 40} {
		c := &Config{TUI: TUI{RefetchMinutes: n}}
		every, err := c.RefetchInterval()
		if err == nil {
			t.Errorf("%d: accepted as %v", n, every)
			continue
		}
		if every != 0 {
			t.Errorf("%d: refused but still handed back %v", n, every)
		}
		for _, want := range []string{"tui.refetchMinutes", "0 (the default)"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%d: %q does not name %s", n, err, want)
			}
		}
	}
}

// The key loads beside sections, and the refusal for a misspelled tui key now
// names both keys the block takes.
func TestRefetchMinutesLoadsAndAMisspellingNamesIt(t *testing.T) {
	c, err := Load(writeTemp(t, `{"tui": {"refetchMinutes": 30, "sections": []}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.TUI.RefetchMinutes != 30 {
		t.Fatalf("refetchMinutes loaded as %d", c.TUI.RefetchMinutes)
	}
	_, err = Load(writeTemp(t, `{"tui": {"refetchMinute": 30}}`))
	if err == nil || !strings.Contains(err.Error(), `"refetchMinute"`) || !strings.Contains(err.Error(), `"refetchMinutes"`) {
		t.Errorf("a misspelled refetchMinutes was not refused naming both spellings: %v", err)
	}
}
