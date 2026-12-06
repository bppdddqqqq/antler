package render

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Guard is the writer antler's text output goes through, so that text a SERVER
// supplied -- a pull-request title, a ticket description, a comment, a wiki
// page, an error body -- cannot drive the terminal it is printed on.
//
// Every one of those reached stdout verbatim. An ESC in a title is a live
// escape sequence: it can recolour or clear the screen, move the cursor over
// what antler printed, retitle the window, or, on some emulators, write the
// clipboard (OSC 52). The content comes from shared servers anybody on the
// team can write to, which makes it terminal injection rather than a
// cosmetic bug (found 2026-09-25, after the TUI got the same fix).
//
// Why a writer, when antler writes escapes of its own into the same stream: the
// Painter's are a CLOSED set -- SGR only, one code per name in the sgr table,
// or the reset -- so the guard can let exactly that vocabulary through and
// neutralise everything else. A filter per print site was the alternative,
// and it would have been several hundred call sites, each one a place a new
// field could be printed without it and nothing would say so. This covers
// every text path at once, the write confirmations and error messages
// included.
//
// What it cannot close: while colour is on, a server string could emit one of
// the Painter's own SGR sequences, and change the colour or weight of what
// follows. It can do nothing else -- no cursor, no erase, no OSC, no conceal.
// With colour off (a pipe, NO_COLOR, output.pretty=never) nothing passes at
// all, because antler itself then writes no escape.
//
// What it does, rune by rune:
//   - newline and tab pass, because descriptions and comments are multi-line
//     by nature and a diff is full of tabs;
//   - a CRLF passes, being a line ending that prints as one; a lone CR
//     becomes LF, because a bare carriage return would let text overprint
//     the line antler just wrote ("approved\rREJECTED");
//   - every other control character, C0, DEL and C1 alike, becomes U+FFFD,
//     visible and one cell wide, so the output never silently differs from
//     what the server holds;
//   - so does a byte that is not UTF-8, since a lone 0x9B is CSI to a
//     terminal in eight-bit mode.
//
// --json and --json-raw bypass it entirely (see bypass): those are documents,
// byte-faithful by contract, and a JSON encoder already escapes every control
// character inside a string.
//
// It holds back a partial sequence -- a split UTF-8 rune, a CR whose LF may be
// next, the start of an SGR -- until the next Write or Flush, so the answer
// never depends on where the caller's writes happened to break.
type Guard struct {
	w        io.Writer
	allowSGR bool
	bypass   func() bool
	pending  []byte
}

// NewGuard wraps w. allowSGR is whether the Painter is colouring -- the one
// case in which antler writes escapes of its own. bypass, when it answers true,
// passes bytes through untouched; it is asked on every Write because whether
// the output is JSON is only known once the flags have been parsed.
func NewGuard(w io.Writer, allowSGR bool, bypass func() bool) *Guard {
	return &Guard{w: w, allowSGR: allowSGR, bypass: bypass}
}

// Underlying is the writer the guard wraps, for the two consumers that must
// have the terminal itself: the TUI, which draws with escapes and needs the
// real file to put it in raw mode, and completion scripts, which are code.
func (g *Guard) Underlying() io.Writer { return g.w }

// Unwrap returns w's underlying writer when w is a Guard, and w otherwise.
func Unwrap(w io.Writer) io.Writer {
	if g, ok := w.(*Guard); ok {
		return g.w
	}
	return w
}

func (g *Guard) Write(p []byte) (int, error) {
	if g.bypass != nil && g.bypass() {
		if err := g.Flush(); err != nil {
			return 0, err
		}
		return g.w.Write(p)
	}
	buf := append(g.pending, p...)
	out, rest := g.clean(buf, false)
	g.pending = append([]byte(nil), rest...)
	if len(out) > 0 {
		if _, err := g.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Flush writes whatever was held back, judged as the end of the stream.
func (g *Guard) Flush() error {
	if len(g.pending) == 0 {
		return nil
	}
	out, _ := g.clean(g.pending, true)
	g.pending = nil
	if len(out) == 0 {
		return nil
	}
	_, err := g.w.Write(out)
	return err
}

// maxSGR bounds how long a held-back escape may grow: the Painter's longest
// is well under it, so anything longer is not one of its sequences.
const maxSGR = 32

// clean returns the safe form of buf, and the tail it could not decide yet.
// final means no more bytes are coming, so nothing may be held back.
func (g *Guard) clean(buf []byte, final bool) (out, rest []byte) {
	out = make([]byte, 0, len(buf))
	for i := 0; i < len(buf); {
		b := buf[i]
		switch {
		case b == '\n' || b == '\t':
			out = append(out, b)
			i++
			continue
		case b == '\r':
			if i+1 == len(buf) && !final {
				return out, buf[i:]
			}
			if i+1 < len(buf) && buf[i+1] == '\n' {
				// A CRLF is a line ending, and prints as one: passed as it
				// came, so a body stored with CRLF reads exactly as before.
				out = append(out, '\r', '\n')
				i += 2
				continue
			}
			out = append(out, '\n')
			i++
			continue
		case b == 0x1b && g.allowSGR:
			n, ok, complete := painterSGR(buf[i:])
			if !complete && !final {
				return out, buf[i:]
			}
			if ok {
				out = append(out, buf[i:i+n]...)
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRune(buf[i:])
		if r == utf8.RuneError && size <= 1 {
			if !final && !utf8.FullRune(buf[i:]) {
				return out, buf[i:]
			}
			out = utf8.AppendRune(out, utf8.RuneError)
			i++
			continue
		}
		if unicode.IsControl(r) || Spoofing(r) {
			out = utf8.AppendRune(out, utf8.RuneError)
		} else {
			out = append(out, buf[i:i+size]...)
		}
		i += size
	}
	return out, nil
}

// painterSGR reports whether b opens with an escape the Painter itself
// writes: ESC [ then codes from the sgr table joined by ';', or the reset
// "0", then 'm'. complete is false when b ends before that could be decided.
func painterSGR(b []byte) (n int, ok, complete bool) {
	if len(b) < 2 {
		return 0, false, false
	}
	if b[1] != '[' {
		return 0, false, true
	}
	for j := 2; j < len(b) && j < maxSGR; j++ {
		c := b[j]
		switch {
		case c == 'm':
			return j + 1, painterCodes(string(b[2:j])), true
		case c == ';' || (c >= '0' && c <= '9'):
			continue
		default:
			return 0, false, true
		}
	}
	if len(b) >= maxSGR {
		return 0, false, true
	}
	return 0, false, false
}

func painterCodes(params string) bool {
	if params == "0" {
		return true
	}
	if params == "" {
		return false
	}
	for _, p := range strings.Split(params, ";") {
		known := false
		for _, c := range sgr {
			if p == c {
				known = true
				break
			}
		}
		if !known {
			return false
		}
	}
	return true
}

// Line is s as ONE line: a CR, an LF, a CRLF, or a Unicode line or
// paragraph separator (U+2028, U+2029 -- the whole of Zl and Zp) becomes a
// space, so a single-line field -- a title, a summary, a name -- cannot
// print a line of its own. That matters beyond looks: an agent reads this
// output, and a title ending "\n  approvals=2/2 approved" would otherwise
// forge a line of antler's own format. The separators are here rather than
// left to Guard because they are not control characters, so Guard passes
// them, and some renderers start a line at them. Other control characters
// are left to Guard, which sees every byte of text output; Line decides only
// where a line ends.
func Line(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = lineBreaks.Replace(s)
	return strings.Map(func(r rune) rune {
		if Spoofing(r) {
			return utf8.RuneError
		}
		return r
	}, s)
}

// Spoofing reports whether r is a Unicode format character (category Cf)
// that changes what a terminal shows without showing anything itself, and so
// is turned into U+FFFD -- visible, one cell wide, the same stand-in a control
// character gets -- by Guard, Line and the TUI.
//
// The bidi controls (embeddings and overrides U+202A-U+202E, isolates
// U+2066-U+2069, the marks U+200E, U+200F and U+061C) reorder text on screen,
// so a title or branch name can read differently from the bytes a person
// approves and merges (the "Trojan Source" attack), and they misalign borders
// in terminals that apply bidi. U+200B (zero width space), U+2060 (word
// joiner) and U+FEFF (BOM / zero width no-break space) are invisible and only
// serve to make two different strings look equal, or to hide text, so they go
// too. The rest of Cf stays on purpose: U+200D (zero width joiner) glues emoji
// sequences, U+200C (non-joiner) is needed to spell Persian and Indic words,
// and variation selectors (category Mn, not Cf) select emoji presentation --
// dropping any of them would break text the TUI measures in cells.
func Spoofing(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	switch r {
	case 0x200E, 0x200F, 0x061C, 0x200B, 0x2060, 0xFEFF:
		return true
	}
	return false
}

// lineBreaks is every single rune Line folds to a space.
var lineBreaks = strings.NewReplacer("\r", " ", "\n", " ", "\u2028", " ", "\u2029", " ")
