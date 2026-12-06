package tui

import (
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func envOf(pairs map[string]string) func(string) string {
	return func(k string) string { return pairs[k] }
}

// NO_COLOR wins over everything: it is a user saying "not on this terminal",
// and honouring it is cheaper than explaining why we did not.
func TestColourEnabled(t *testing.T) {
	tests := []struct {
		name   string
		pretty bool
		env    map[string]string
		want   bool
	}{
		{"a colour terminal with nothing set", true, nil, true},
		{"NO_COLOR beats a colour terminal", true, map[string]string{"NO_COLOR": "1"}, false},
		{"NO_COLOR set to anything at all still counts", true, map[string]string{"NO_COLOR": "0"}, false},
		{"TERM=dumb is the terminal saying so itself", true, map[string]string{"TERM": "dumb"}, false},
		{"a terminal with no colour", false, nil, false},
		{"TERM=xterm does not enable colour on its own", false, map[string]string{"TERM": "xterm"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := colourEnabled(tt.pretty, envOf(tt.env)); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// The mono fallback needs no second table: dropping the colour from every
// entry leaves exactly the right thing behind. This pins that -- an emphasis
// style must survive, a purely chromatic one must not claim to.
//
// It reads the style's own properties rather than its rendered output.
// lipgloss strips colour when it cannot see a terminal, which a test process
// cannot, so comparing rendered strings would report every colour style as
// plain and the test would pass for the wrong reason.
func TestTheMonoFallbackKeepsEmphasisAndDropsColour(t *testing.T) {
	mono := palette{colour: false}
	colour := palette{colour: true}

	for _, name := range []string{"heading", "muted", "match", "attention", "error", "warn"} {
		st := mono.attr(name)
		if !st.GetBold() && !st.GetFaint() {
			t.Errorf("%q carries no emphasis in mono; it would render as plain text", name)
		}
	}
	// The chromatic-only styles genuinely have nothing left in mono, and that
	// is the documented cost rather than a bug.
	for _, name := range []string{"add", "del", "meta", "ok"} {
		st := mono.attr(name)
		if st.GetBold() || st.GetFaint() || st.GetForeground() != noColour {
			t.Errorf("%q kept something in mono; the table says it is colour only", name)
		}
		if colour.attr(name).GetForeground() == noColour {
			t.Errorf("%q has no colour even in colour mode", name)
		}
	}
}

// noColour is what lipgloss reports for a style with no foreground set.
var noColour = lipgloss.NewStyle().GetForeground()

// An unknown name degrades to plain rather than failing. This is called from
// inside the draw loop, where an error would take the whole screen down over a
// typo in a style name -- which is also why the badge test checks that every
// style a badge returns is one the table defines.
func TestAnUnknownStyleDegradesToPlain(t *testing.T) {
	got := (palette{colour: true}).attr("definitely-not-a-style")
	if got.GetBold() || got.GetFaint() || got.GetForeground() != noColour {
		t.Fatal("an unknown style rendered as something other than plain")
	}
	if knownStyle("definitely-not-a-style") {
		t.Fatal("knownStyle said yes to a name with no entry")
	}
	for _, name := range []string{"heading", "attention", "warn", "muted", "ok", "match", "accent", "frame"} {
		if !knownStyle(name) {
			t.Errorf("knownStyle said no to %q, which the table defines", name)
		}
	}
}

// accent and frame are the two slots the framed panes added, and they are
// ordinary styles: a tui.theme restyles them like any other, and both keep an
// emphasis under NO_COLOR, since the focused pane's accent is otherwise only a
// hue.
func TestTheFrameSlotsAreRestylableAndKeepEmphasisInMono(t *testing.T) {
	th, err := ResolveTheme(config.Theme{"accent": {Colour: strp("2")}})
	if err != nil {
		t.Fatalf("a theme restyling accent was refused: %v", err)
	}
	if got := th.styles["accent"]; got.colour != "2" || !got.bold {
		t.Errorf("accent resolved to %+v, want colour 2 and still bold", got)
	}
	mono := palette{colour: false}
	if !mono.attr("accent").GetBold() {
		t.Error("accent carries no emphasis in mono")
	}
	if !mono.attr("frame").GetFaint() {
		t.Error("frame carries no emphasis in mono")
	}
}
