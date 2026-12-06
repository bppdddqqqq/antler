package tui

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Style DECISIONS live here and are pure: a style is a symbolic name plus a
// colour and an emphasis, never a terminal escape. Only palette.attr turns that
// into something lipgloss draws with. The split is what lets the whole policy
// be covered by tests that never open a terminal -- and what lets a configured
// theme (#128) be graded by the same tests, because it resolves to the same
// style values rather than to escapes of its own.

// style is one entry: a colour, and whether it also carries emphasis.
//
// A colour of "" means the style is not a colour at all but an emphasis, which
// is why the mono fallback needs no second table: dropping the colour from
// every entry leaves exactly the right thing behind -- muted still dims,
// attention, warn and match still bolden, and the purely chromatic styles fall
// back to plain text.
type style struct {
	colour string // an ANSI colour number, or "" for none
	bold   bool
	faint  bool
}

// styles is the whole palette, and its KEYS are the whole vocabulary: a theme
// can restyle an entry but never add or remove one, which is what keeps
// TestEveryStyleABadgeCanReturnIsAKnownOne meaningful under any config. The
// colour numbers are the ANSI 0-7 names curses spelled out: 1 red, 2 green,
// 3 yellow, 5 magenta, 6 cyan.
var styles = map[string]style{
	"add":  {colour: "2"},
	"del":  {colour: "1"},
	"meta": {colour: "6"},
	"ok":   {colour: "2"},
	// Bold as well as yellow, since #128. It used to be colour with no
	// attribute, so under NO_COLOR a High-priority issue row was
	// indistinguishable from every other row -- the one style whose whole job
	// is "look at this" conveyed nothing in mono. The argument for leaving it
	// was that priority is severity rather than structure; heading and error
	// below show the rule this package actually follows, which is that a style
	// that is only a colour disappears entirely without one.
	//
	// It is a global decision, so the PR badge "needs work" -- the other thing
	// that draws in warn -- is bold now too. That was accepted rather than
	// split into a second style: somebody asking for changes is also a thing
	// to look at, and a second name would be vocabulary nobody asked for.
	"warn":      {colour: "3", bold: true},
	"attention": {colour: "5", bold: true},
	"muted":     {faint: true},
	"match":     {bold: true},
	// Emphasis with no colour, deliberately. A heading is structure rather
	// than severity, and structure vanishing in mono makes a description
	// unreadable rather than merely unhelpful, so this one carries the
	// emphasis instead of a hue.
	"heading": {bold: true},
	// This package's own, not the Python's: the error banner. Bold as well as
	// red for the same reason as heading -- a style that is only a colour
	// disappears entirely under NO_COLOR, and this is the line that says the
	// VPN is down.
	"error": {colour: "1", bold: true},
	"dim":   {faint: true},
	// The framed panes' two slots. accent is the pane with focus -- its
	// frame, its title, and the bar on its selected row -- and is bold as
	// well as blue for the reason heading and error are: under NO_COLOR a
	// colour-only accent would leave focus visible only through the heavy
	// glyphs the mono frame draws. frame is every other frame, faint, so the
	// pane a person is not using recedes rather than competing.
	"accent": {colour: "4", bold: true},
	"frame":  {faint: true},
}

// knownStyle reports whether a name has an entry.
//
// An unknown name degrades to plain rather than failing, which is right inside
// a draw loop -- but it means a typo in a style name is a badge that never
// colours and never errors. That is what TestEveryStyleABadgeCanReturnIsAKnownOne
// uses this for. It asks the built-in table rather than a configured theme on
// purpose: ResolveTheme guarantees the two have the same keys, so there is one
// vocabulary to check against, not one per config file.
func knownStyle(name string) bool {
	_, ok := styles[name]
	return ok
}

// Theme is the palette antler tui draws with: every style name, resolved. The zero
// value is the built-in table, so a caller -- or a test -- that sets no theme
// gets exactly what the program drew before themes existed.
type Theme struct{ styles map[string]style }

// ResolveTheme lays the user's tui.theme over the built-in table (#128).
//
// It is the refusal the design asks for at load, called by internal/cli before
// the program starts, and it refuses by NAME:
//
//   - a style name the table does not have. The vocabulary is fixed; an entry
//     for "warning" would be a style no badge can ever return, and accepting it
//     silently is the typo-that-never-errors knownStyle already warns about.
//   - a colour that is not "" or an ANSI number 0-15 (see validColour).
//   - an entry that would leave a style drawing as nothing at all -- no
//     colour, no emphasis. That is dropping the style in all but name, and a
//     theme must not be able to drop one: a High-priority row would go back
//     to looking like every other row, which is the defect #128 fixed.
//   - bold and faint together. They are one SGR attribute, intensity, at two
//     settings; terminals disagree about drawing both, and no built-in style
//     asks for it, so a theme cannot be the first.
//
// The copy starts from every built-in entry and only ever overwrites keys that
// already exist, so a resolved theme has exactly the built-in's names -- it can
// neither introduce a style nor lose one, whatever the config says.
func ResolveTheme(overrides config.Theme) (Theme, error) {
	if len(overrides) == 0 {
		return Theme{}, nil
	}
	out := make(map[string]style, len(styles))
	for name, s := range styles {
		out[name] = s
	}
	// In name order, so a theme with two bad entries refuses the same one
	// every run rather than whichever the map yields first.
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		o := overrides[name]
		s, ok := styles[name]
		if !ok {
			return Theme{}, fmt.Errorf("tui.theme %q is not a style antler tui draws; the styles are %s",
				name, styleNames())
		}
		if o.Colour != nil {
			if !validColour(*o.Colour) {
				return Theme{}, fmt.Errorf("tui.theme %q has colour %q; a colour is an ANSI number from 0 to 15, "+
					"or \"\" for none", name, *o.Colour)
			}
			s.colour = *o.Colour
		}
		if o.Bold != nil {
			s.bold = *o.Bold
		}
		if o.Faint != nil {
			s.faint = *o.Faint
		}
		if s.colour == "" && !s.bold && !s.faint {
			return Theme{}, fmt.Errorf("tui.theme %q would have no colour, no bold and no faint, so it would draw "+
				"as plain text; give it one of the three", name)
		}
		if s.bold && s.faint {
			return Theme{}, fmt.Errorf("tui.theme %q is both bold and faint; a style may be one or the other", name)
		}
		out[name] = s
	}
	return Theme{styles: out}, nil
}

// validColour is the one rule for what a theme may name as a colour: "" for
// none, or an ANSI number 0-15 written plainly ("3", not "03" or " 3").
//
// Sixteen, and not 256 or a hex triple, because these are the colours a
// terminal's OWN theme defines -- a user's retheme stays inside their emulator's
// palette, so a light/dark switch keeps working, where a fixed RGB value would
// ignore it. It is also the conservative end: widening this later is additive,
// narrowing it would break somebody's config. The canonical spelling matters
// because what is checked here is exactly what lipgloss is handed.
func validColour(c string) bool {
	if c == "" {
		return true
	}
	n, err := strconv.Atoi(c)
	return err == nil && n >= 0 && n <= 15 && strconv.Itoa(n) == c
}

// styleNames lists the vocabulary for a refusal, in a stable order.
func styleNames() string {
	names := make([]string, 0, len(styles))
	for name := range styles {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// colourEnabled decides whether to draw in colour.
//
// NO_COLOR wins over everything: it is a user saying "not on this terminal",
// and honouring it is cheaper than explaining why we did not. TERM=dumb is the
// terminal saying the same thing about itself.
//
// The NO_COLOR question itself is render.PrettyEnabled's, and this does not
// ask it a second way -- it passes what that function decided. What is local
// here is TERM=dumb, which the CLI has no equivalent of.
func colourEnabled(pretty bool, env func(string) string) bool {
	if env == nil {
		env = os.Getenv
	}
	if env("NO_COLOR") != "" {
		return false
	}
	if env("TERM") == "dumb" {
		return false
	}
	return pretty
}

// palette turns a style name into a lipgloss style, honouring the colour mode.
//
// styles nil is the built-in table and r nil is lipgloss's default renderer,
// which is what every test that builds a model gets. Only Run supplies a
// renderer, from terminalPalette.
type palette struct {
	colour bool
	styles map[string]style
	r      *lipgloss.Renderer
}

// attr is a mechanical translation of what the table says, so no decision
// lives in code a test cannot reach.
func (p palette) attr(name string) lipgloss.Style {
	table := p.styles
	if table == nil {
		table = styles
	}
	s, ok := table[name]
	out := lipgloss.NewStyle()
	if p.r != nil {
		out = p.r.NewStyle()
	}
	if !ok {
		return out
	}
	if s.bold {
		out = out.Bold(true)
	}
	if s.faint {
		out = out.Faint(true)
	}
	if p.colour && s.colour != "" {
		out = out.Foreground(lipgloss.Color(s.colour))
	}
	return out
}

// defaultPalette is what a model draws with until Run hands it a terminal: the
// theme it was given, over lipgloss's default renderer.
func defaultPalette(theme Theme) palette {
	return palette{colour: colourEnabled(true, nil), styles: theme.styles}
}

// terminalPalette is the palette for the terminal a renderer writes to.
//
// It exists because NO_COLOR was dropping EMPHASIS as well as colour. lipgloss
// asks termenv for the environment's colour profile, and termenv answers
// NO_COLOR with its Ascii profile -- under which every attribute is
// discarded, bold and faint and reverse included. So heading, error and the
// selected row's reverse, all documented as surviving NO_COLOR, drew as plain
// text, and bolding warn alone would have fixed nothing. NO_COLOR is a request
// about colour (no-color.org says as much); this package already honours it by
// dropping Foreground in attr, so the renderer is told what the terminal can
// DRAW instead, and the palette decides what to ask of it.
//
// What the terminal can draw is termenv's own detection with the environment's
// veto left out: a non-terminal and TERM=dumb are still Ascii and still get no
// escape at all, because those are the terminal saying it cannot, not a person
// saying they would rather not. CLICOLOR=0 is termenv's other spelling of
// "no colour" and is read the same way as NO_COLOR.
func terminalPalette(r *lipgloss.Renderer, theme Theme, env func(string) string) palette {
	out := r.Output()
	r.SetColorProfile(out.ColorProfile())
	return palette{
		colour: colourEnabled(true, env) && !out.EnvNoColor(),
		styles: theme.styles,
		r:      r,
	}
}

// style is the model's palette applied to one name. Every frame draws through
// it, so a configured theme reaches every row without a screen knowing there is
// one.
func (m *model) style(name string) lipgloss.Style {
	return m.pal.attr(name)
}
