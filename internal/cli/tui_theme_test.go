package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// A theme naming a style antler tui does not draw stops the program before it
// starts, by the entry's name -- the refusal half of #128, through the command
// rather than through ResolveTheme, so that forgetting to call it is caught.
func TestAnUnknownThemeStyleStopsTheProgram(t *testing.T) {
	for _, block := range []string{
		`, "tui": {"theme": {"warning": {"bold": true}}}`,
		`, "tui": {"theme": {"warn": {"colour": "red"}}}`,
	} {
		w := newTUIWiring(t, block)
		err := w.run(t)
		if err == nil {
			t.Errorf("%s: antler tui started", block)
			continue
		}
		t.Log(err)
		if !strings.Contains(err.Error(), "tui.theme") {
			t.Errorf("%s: the refusal %q does not say it is about tui.theme", block, err)
		}
		if w.ran {
			t.Errorf("%s: the program was started despite the refusal", block)
		}
	}
}

// And a good one reaches the program as the same resolution ResolveTheme
// gives, rather than being dropped on the way.
func TestAConfiguredThemeReachesTheProgram(t *testing.T) {
	w := newTUIWiring(t, `, "tui": {"theme": {"warn": {"colour": "1"}}}`)
	runSilently(t, w)
	one := "1"
	want, err := tui.ResolveTheme(config.Theme{"warn": {Colour: &one}})
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(w.opts.Theme, tui.Theme{}) {
		t.Fatal("the program was handed the built-in palette; the configured theme was dropped")
	}
	if !reflect.DeepEqual(w.opts.Theme, want) {
		t.Fatalf("the program was handed %+v, want %+v", w.opts.Theme, want)
	}
}
