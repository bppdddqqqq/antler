package render

import (
	"bytes"
	"strings"
	"testing"
)

func guarded(in string, allowSGR bool) string {
	var b bytes.Buffer
	g := NewGuard(&b, allowSGR, nil)
	_, _ = g.Write([]byte(in))
	_ = g.Flush()
	return b.String()
}

// The table is the decision about what server text may put on a terminal.
func TestTheGuardNeutralisesEveryEscapeButThePainters(t *testing.T) {
	p := Painter{Pretty: true}
	bold := p.Paint("PR #1", "bold", "cyan")
	for _, tc := range []struct {
		name     string
		in       string
		allowSGR bool
		want     string
	}{
		{"plain text", "a title", false, "a title"},
		{"newline and tab pass", "a\n\tb\n", false, "a\n\tb\n"},
		{"CRLF passes as the line ending it is", "a\r\nb", false, "a\r\nb"},
		{"a lone CR cannot overprint", "approved\rREJECTED", false, "approved\nREJECTED"},
		{"clear screen", "x\x1b[2Jy", true, "x�[2Jy"},
		{"cursor home", "x\x1b[Hy", true, "x�[Hy"},
		{"OSC 52 clipboard", "x\x1b]52;c;aGk=\ay", true, "x�]52;c;aGk=�y"},
		{"conceal is not the painter's", "x\x1b[8my", true, "x�[8my"},
		{"C1 CSI", "x\u009b2Jy", true, "x�2Jy"},
		{"a raw 0x9b byte", "x\x9b2Jy", true, "x�2Jy"},
		{"bell and DEL", "a\ab\x7f", false, "a�b�"},
		{"the painter's own colour passes", bold + " title", true, bold + " title"},
		{"its reset passes", "\x1b[0m", true, "\x1b[0m"},
		{"with colour off even the painter's is neutralised", bold, false,
			"�[1;36mPR #1�[0m"},
		{"wide text is untouched", "日本 ✓", false, "日本 ✓"},
	} {
		if got := guarded(tc.in, tc.allowSGR); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Where a caller's writes break must not change the answer: every split of
// the same bytes gives the same output, including splits inside a CRLF, an
// escape sequence and a multi-byte rune.
func TestTheGuardDoesNotDependOnWhereWritesBreak(t *testing.T) {
	in := "x\r\ny\x1b[1;36mz\x1b[0m\x1b[2J日本\r"
	want := guarded(in, true)
	for i := 0; i <= len(in); i++ {
		for j := i; j <= len(in); j++ {
			var b bytes.Buffer
			g := NewGuard(&b, true, nil)
			for _, part := range []string{in[:i], in[i:j], in[j:]} {
				if n, err := g.Write([]byte(part)); err != nil || n != len(part) {
					t.Fatalf("Write returned %d, %v", n, err)
				}
			}
			_ = g.Flush()
			if b.String() != want {
				t.Fatalf("split at %d,%d gave %q, want %q", i, j, b.String(), want)
			}
		}
	}
}

// JSON is a document, byte-faithful by contract: the guard steps aside.
func TestTheGuardStepsAsideForJSON(t *testing.T) {
	var b bytes.Buffer
	json := true
	g := NewGuard(&b, false, func() bool { return json })
	raw := "{\"title\":\"a\\u001b[2Jb\u202e\"}\n\x1b"
	_, _ = g.Write([]byte(raw))
	if b.String() != raw {
		t.Fatalf("got %q, want the bytes untouched", b.String())
	}
}

func TestLineKeepsASingleLineFieldOnOneLine(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                           "plain",
		"Fix\r\n  approvals=2/2 approved": "Fix   approvals=2/2 approved",
		"a\nb\rc":                         "a b c",
		// A Unicode line or paragraph separator (Zl, Zp: U+2028 and U+2029
		// are the only two) starts a line in some renderers and passes the
		// Guard, which turns only control characters away.
		"Fix\u2028  approvals=2/2 approved": "Fix   approvals=2/2 approved",
		"a\u2029b":                          "a b",
	} {
		if got := Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
	if strings.Contains(Line("a\x1b[2J"), " ") {
		t.Error("Line should leave control characters to the Guard")
	}
}

// Bidi controls reorder what a terminal shows, so a title can read differently
// from the bytes someone approves (Trojan Source). Each becomes U+FFFD.
func TestGuardNeutralisesBidiControls(t *testing.T) {
	var cps []rune
	for r := rune(0x202A); r <= 0x202E; r++ {
		cps = append(cps, r)
	}
	for r := rune(0x2066); r <= 0x2069; r++ {
		cps = append(cps, r)
	}
	cps = append(cps, 0x200E, 0x200F, 0x061C, 0x200B, 0x2060, 0xFEFF)
	for _, r := range cps {
		in := "a" + string(r) + "b"
		if got := guarded(in, false); got != "a�b" {
			t.Errorf("Guard(U+%04X) = %q", r, got)
		}
		if got := Line(in); got != "a�b" {
			t.Errorf("Line(U+%04X) = %q", r, got)
		}
	}
	// Emoji glue and joiners that spell real words keep working.
	keep := "\U0001F468‍\U0001F469‍\U0001F467 ❤️ م‌ن"
	if got := guarded(keep, false); got != keep {
		t.Errorf("Guard changed %q to %q", keep, got)
	}
	if got := Line(keep); got != keep {
		t.Errorf("Line changed %q to %q", keep, got)
	}
}
