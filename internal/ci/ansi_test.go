package ci

import (
	"strings"
	"testing"
)

func TestStripANSIKeepsPlainTextOfColouredLines(t *testing.T) {
	in := "\x1b[90m12:00\x1b[0m \x1b[2mdim\x1b[22m \x1b[41mfail\x1b[49m \x1b[38;5;196mx\x1b[m\n"
	if got, want := StripANSI(in), "12:00 dim fail x\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestStripANSIDropsOSCWithItsPayload(t *testing.T) {
	for name, in := range map[string]string{
		"osc52 bel":  "a\x1b]52;c;SGVsbG8=\x07b",
		"osc52 st":   "a\x1b]52;c;SGVsbG8=\x1b\\b",
		"osc8 link":  "a\x1b]8;;http://evil.example/\x1b\\click\x1b]8;;\x1b\\b",
		"lone esc":   "a\x1bb",
		"trailing":   "ab\x1b",
		"csi cursor": "a\x1b[2J\x1b[Hb",
	} {
		got := StripANSI(in)
		if strings.ContainsAny(got, "\x1b\x07") || strings.Contains(got, "SGVs") || strings.Contains(got, "evil") {
			t.Errorf("%s: payload survived: %q", name, got)
		}
	}
	if got := StripANSI("a\x1b]8;;http://evil.example/\x1b\\click\x1b]8;;\x1b\\b"); got != "aclickb" {
		t.Errorf("osc8 visible text = %q", got)
	}
	if got := StripANSI("a\x1b]52;c;SGVsbG8=\x07b"); got != "ab" {
		t.Errorf("osc52 = %q", got)
	}
}

func TestStripANSILeavesOtherControlCharactersForGuard(t *testing.T) {
	in := "a\x07b\x00c\rd\n"
	if got := StripANSI(in); got != in {
		t.Errorf("got %q want %q", got, in)
	}
}

func TestStripANSIUnterminatedOSCEndsAtTheNewline(t *testing.T) {
	got := StripANSI("ok\n\x1b]52;c;SGVsbG8=\nFAILURE: build failed\n")
	if got != "ok\n\nFAILURE: build failed\n" {
		t.Errorf("got %q", got)
	}
	if got := StripANSI("a\x1b]8;;http://evil.example/"); got != "a" {
		t.Errorf("osc at end of text = %q", got)
	}
}

func TestStripANSIOddSequences(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"esc esc":       {"a\x1b\x1b[31mb", "ab"},
		"esc esc osc":   {"a\x1b\x1b]52;c;x\x07b", "ab"},
		"c1 csi":        {"a\u009b31mb\u009b2Jc", "abc"},
		"c1 osc bel":    {"a\u009d52;c;SGVs\x07b", "ab"},
		"c1 osc st":     {"a\u009d8;;http://evil.example/\x1b\\b", "ab"},
		"c1 osc unterm": {"a\u009d52;c;x\nfail", "a\nfail"},
		"designation":   {"a\x1b(Bb\x1b)0c", "abc"},
	} {
		if got := StripANSI(c.in); got != c.want {
			t.Errorf("%s: got %q want %q", name, got, c.want)
		}
	}
}
