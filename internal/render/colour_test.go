package render

import "testing"

func TestPaintIsANoOpWhenPrettyIsOff(t *testing.T) {
	if got := (Painter{Pretty: false}).Paint("NEW ", "green"); got != "NEW " {
		t.Fatalf("got %q, want unpainted", got)
	}
}

func TestPaintMatchesThePythonEscape(t *testing.T) {
	if got := (Painter{Pretty: true}).Paint("NEW ", "green"); got != "\033[32mNEW \033[0m" {
		t.Fatalf("got %q", got)
	}
	if got := (Painter{Pretty: true}).Paint("x", "bold", "red"); got != "\033[1;31mx\033[0m" {
		t.Fatalf("got %q", got)
	}
}

func TestPrettyEnabledResolvesTheThreeModes(t *testing.T) {
	for _, c := range []struct {
		mode         string
		tty, noColor bool
		want         bool
	}{
		{"auto", true, false, true},
		{"auto", true, true, false}, // NO_COLOR wins on a terminal
		{"auto", false, false, false},
		{"always", false, false, true}, // colour survives a pipe
		{"always", false, true, true},  // and NO_COLOR does not override an explicit always
		{"never", true, false, false},
		{"", true, false, true}, // unset behaves as auto
	} {
		if got := PrettyEnabled(c.mode, c.tty, c.noColor); got != c.want {
			t.Errorf("PrettyEnabled(%q, tty=%v, noColor=%v) = %v, want %v",
				c.mode, c.tty, c.noColor, got, c.want)
		}
	}
}
