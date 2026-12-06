package tui

import (
	"bytes"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

func strp(s string) *string { return &s }
func boolp(b bool) *bool    { return &b }

// The built-in palette as it stood before #128, written out rather than read
// back from styles, so that a change to any entry has to be made here as well
// -- deliberately. The one difference the issue decided is warn's bold.
func TestTheDefaultThemeIsUnchangedApartFromWarnsBold(t *testing.T) {
	before := map[string]style{
		"add": {colour: "2"}, "del": {colour: "1"}, "meta": {colour: "6"}, "ok": {colour: "2"},
		"warn":      {colour: "3"},
		"attention": {colour: "5", bold: true},
		"muted":     {faint: true}, "match": {bold: true}, "heading": {bold: true},
		"error": {colour: "1", bold: true}, "dim": {faint: true},
	}
	want := map[string]style{}
	for k, v := range before {
		want[k] = v
	}
	want["warn"] = style{colour: "3", bold: true}
	// The framed panes added two slots and changed none of the eleven.
	want["accent"] = style{colour: "4", bold: true}
	want["frame"] = style{faint: true}
	if !reflect.DeepEqual(styles, want) {
		t.Fatalf("the built-in palette is\n  %v\nwant\n  %v\n-- #128 changed warn's bold, the frames added accent "+
			"and frame, and nothing else changed", styles, want)
	}
	// And no theme at all is the built-in palette, not a copy that could drift.
	for _, th := range []config.Theme{nil, {}} {
		got, err := ResolveTheme(th)
		if err != nil {
			t.Fatalf("ResolveTheme(%v): %v", th, err)
		}
		if got.styles != nil {
			t.Errorf("ResolveTheme(%v) built a table; an absent theme is the built-in one", th)
		}
	}
}

// The point of #128's second half: warn carries emphasis, so a High-priority
// row is still distinguishable under NO_COLOR.
func TestWarnIsBoldSoAHighPriorityRowShowsUnderNoColour(t *testing.T) {
	mono := palette{colour: false}.attr("warn")
	if !mono.GetBold() {
		t.Fatal("warn has no emphasis in mono; a High-priority row draws like every other row under NO_COLOR")
	}
	if mono.GetForeground() != noColour {
		t.Fatal("warn kept its colour with colour off")
	}
	if (palette{colour: true}).attr("warn").GetForeground() == noColour {
		t.Fatal("warn lost its colour in colour mode")
	}
	// The priority tint is what puts warn on an issue row; if that ever stops
	// saying warn, the bold above protects nothing.
	for _, p := range []string{"High", "Highest"} {
		if got := priorityStyle(tracker.Issue{Priority: p}); got != "warn" {
			t.Errorf("a %s issue draws in %q, not warn", p, got)
		}
	}
}

// sgrParams is every SGR parameter a rendered string carries.
var sgr = regexp.MustCompile("\x1b\\[([0-9;]*)m")

func sgrParams(s string) []string {
	var out []string
	for _, m := range sgr.FindAllStringSubmatch(s, -1) {
		out = append(out, strings.Split(m[1], ";")...)
	}
	return out
}

func isColourParam(p string) bool {
	switch {
	case len(p) == 2 && (p[0] == '3' || p[0] == '9') && p[1] >= '0' && p[1] <= '7':
		return true // 30-37, 90-97
	case p == "38" || p == "48":
		return true // 256 and true colour
	case len(p) == 2 && p[0] == '4' && p[1] >= '0' && p[1] <= '7':
		return true // backgrounds
	}
	return false
}

// fakeEnv is a termenv environment a test controls, so the renderer below can
// believe it is on a real terminal with NO_COLOR set.
type fakeEnv map[string]string

func (e fakeEnv) Getenv(k string) string { return e[k] }
func (e fakeEnv) Environ() []string {
	var out []string
	for k, v := range e {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func renderedBy(env fakeEnv, name string) string {
	r := lipgloss.NewRenderer(&bytes.Buffer{}, termenv.WithEnvironment(env), termenv.WithTTY(true))
	return terminalPalette(r, Theme{}, env.Getenv).attr(name).Render("x")
}

// The half of #128 no property test could see. palette.attr set bold under
// NO_COLOR all along, and it still drew nothing: lipgloss asks termenv for the
// environment's profile, and termenv answers NO_COLOR with Ascii, which
// discards every attribute. So heading and error were plain under NO_COLOR
// despite their comments, and bolding warn alone would have fixed nothing.
// This renders through a real renderer on a terminal that asks for no colour,
// and reads the escapes.
func TestNoColourDropsColourButKeepsEmphasisOnARealRenderer(t *testing.T) {
	term := "xterm-256color"

	for _, env := range []fakeEnv{{"TERM": term, "NO_COLOR": "1"}, {"TERM": term, "CLICOLOR": "0"}} {
		for _, name := range []string{"warn", "heading", "error", "attention"} {
			got := renderedBy(env, name)
			params := sgrParams(got)
			if !contains(params, "1") {
				t.Errorf("%v: %q rendered as %q, with no bold -- emphasis did not survive", env, name, got)
			}
			for _, p := range params {
				if isColourParam(p) {
					t.Errorf("%v: %q rendered as %q, which carries colour parameter %s", env, name, got, p)
				}
			}
		}
		if got := sgrParams(renderedBy(env, "muted")); !contains(got, "2") {
			t.Errorf("%v: muted is not faint: %v", env, got)
		}
	}

	// The control: the same renderer with colour allowed does draw colour, so
	// the absence above is NO_COLOR's doing and not a renderer drawing nothing.
	if got := sgrParams(renderedBy(fakeEnv{"TERM": term}, "warn")); !contains(got, "33") || !contains(got, "1") {
		t.Errorf("warn with colour on rendered SGR %v, want bold and yellow (1, 33)", got)
	}
	// A terminal that says it cannot draw attributes gets none at all:
	// TERM=dumb is the terminal's answer, not a preference.
	if got := renderedBy(fakeEnv{"TERM": "dumb"}, "warn"); strings.Contains(got, "\x1b") {
		t.Errorf("TERM=dumb rendered warn as %q; a dumb terminal gets no escape at all", got)
	}
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func TestAThemeNamingAStyleThatDoesNotExistIsRefusedByName(t *testing.T) {
	_, err := ResolveTheme(config.Theme{"warning": {Bold: boolp(true)}})
	if err == nil {
		t.Fatal("a theme entry for a style antler tui does not draw was accepted")
	}
	for _, want := range []string{`"warning"`, "warn", "heading"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %s", err, want)
		}
	}
}

// The first bad entry in NAME order, every run -- a map would otherwise pick.
func TestAThemeWithTwoBadEntriesRefusesTheSameOneEveryRun(t *testing.T) {
	th := config.Theme{"zzz": {}, "aaa": {}, "warn": {Colour: strp("red")}}
	for i := 0; i < 20; i++ {
		_, err := ResolveTheme(th)
		if err == nil || !strings.Contains(err.Error(), `"aaa"`) {
			t.Fatalf("run %d refused %v, want the first name in order, aaa", i, err)
		}
	}
}

func TestAColourOutsideTheSixteenIsRefused(t *testing.T) {
	for _, c := range []string{"red", "16", "255", "-1", "03", " 3", "3 ", "+3", "#ffcc00", "0x3"} {
		_, err := ResolveTheme(config.Theme{"warn": {Colour: strp(c)}})
		if err == nil {
			t.Errorf("colour %q was accepted", c)
			continue
		}
		if !strings.Contains(err.Error(), `"warn"`) || !strings.Contains(err.Error(), `"`+c+`"`) {
			t.Errorf("the refusal %q does not name the style and the colour %q", err, c)
		}
	}
	for _, c := range []string{"0", "7", "8", "15"} {
		if _, err := ResolveTheme(config.Theme{"warn": {Colour: strp(c)}}); err != nil {
			t.Errorf("colour %q was refused: %v", c, err)
		}
	}
}

// An entry states only what it changes, and a resolved theme is graded by the
// same style values the built-in one is.
func TestAnOverrideIsAppliedAndOnlyWhatItStates(t *testing.T) {
	th, err := ResolveTheme(config.Theme{
		"warn":    {Colour: strp("1")},                     // recolour, keep bold
		"heading": {Colour: strp("4"), Bold: boolp(false)}, // swap emphasis for a hue
		"meta":    {Colour: strp("")},                      // ... needs emphasis, below
	})
	if err == nil {
		t.Fatal("meta with no colour and no emphasis was accepted; it would draw as plain text")
	}
	th, err = ResolveTheme(config.Theme{
		"warn":    {Colour: strp("1")},
		"heading": {Colour: strp("4"), Bold: boolp(false)},
		"meta":    {Colour: strp(""), Faint: boolp(true)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]style{
		"warn":    {colour: "1", bold: true},
		"heading": {colour: "4"},
		"meta":    {faint: true},
	} {
		if got := th.styles[name]; got != want {
			t.Errorf("%s resolved to %+v, want %+v", name, got, want)
		}
	}
	for name, s := range styles {
		if name == "warn" || name == "heading" || name == "meta" {
			continue
		}
		if th.styles[name] != s {
			t.Errorf("%s changed to %+v though the theme did not mention it", name, th.styles[name])
		}
	}

	// And it reaches the frame: the model draws through the theme it was handed.
	m := newModel(Options{Theme: th})
	if got := m.pal.attr("heading"); got.GetBold() {
		t.Error("the model drew heading bold; the theme it was handed says not")
	}
	colour := palette{colour: true, styles: th.styles}
	if got := colour.attr("warn").GetForeground(); got != lipgloss.Color("1") {
		t.Errorf("warn drew in %v, want the theme's 1", got)
	}
}

// A theme can neither introduce a style nor drop one. Every name overridden at
// once still resolves to exactly the built-in vocabulary; a theme that would
// leave a style as plain text -- dropped in all but name -- is refused, and so
// is one asking for both intensities at once.
func TestAThemeCanNeitherInventNorDropAStyle(t *testing.T) {
	all := config.Theme{}
	for name := range styles {
		all[name] = config.ThemeStyle{Colour: strp("7")}
	}
	th, err := ResolveTheme(all)
	if err != nil {
		t.Fatal(err)
	}
	if len(th.styles) != len(styles) {
		t.Fatalf("a theme naming every style resolved to %d styles, want %d", len(th.styles), len(styles))
	}
	for name := range styles {
		if _, ok := th.styles[name]; !ok {
			t.Errorf("%s is missing from the resolved theme", name)
		}
	}
	for name, entry := range map[string]config.ThemeStyle{
		"heading": {Bold: boolp(false)},
		"muted":   {Faint: boolp(false)},
		"error":   {Colour: strp(""), Bold: boolp(false)},
	} {
		if _, err := ResolveTheme(config.Theme{name: entry}); err == nil ||
			!strings.Contains(err.Error(), `"`+name+`"`) || !strings.Contains(err.Error(), "plain text") {
			t.Errorf("a theme leaving %s with nothing to draw was not refused by name: %v", name, err)
		}
	}
	if _, err := ResolveTheme(config.Theme{"match": {Faint: boolp(true)}}); err == nil ||
		!strings.Contains(err.Error(), "bold and faint") {
		t.Errorf("match both bold and faint was not refused: %v", err)
	}
}

// The two documents a person writes a theme from both name every style, so a
// style added to the table cannot be one nobody is told they can restyle.
func TestTheDocsNameEveryStyleAThemeCanRestyle(t *testing.T) {
	browser, err := os.ReadFile("../../docs/antler-tui.md")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	for name := range styles {
		if !strings.Contains(string(browser), "| `"+name+"` |") {
			t.Errorf("docs/antler-tui.md's theme table has no row for %q", name)
		}
		if !strings.Contains(string(conf), "`"+name+"`") {
			t.Errorf("docs/configuration.md's theme section does not name %q", name)
		}
	}
}
