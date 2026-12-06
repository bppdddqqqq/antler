package ci

import "strings"

// StripANSI removes terminal escape sequences from CI log text: CSI (ESC [ or
// the 8-bit U+009B, then params, intermediates, a final byte), OSC (ESC ] or
// U+009D, to BEL, ESC \ or the end of the line) with its whole payload, and
// ESC plus the byte after it, or for a charset designation such as ESC ( B its
// intermediates and final byte (a lone ESC goes too). CI logs are full of colour, and render.Guard turns every ESC into
// U+FFFD, so unstripped they print as junk. This runs BEFORE the Guard and does
// not replace it: other control characters are left alone for the Guard to
// neutralise. An OSC goes with its payload, because an OSC 8 link or an OSC 52
// clipboard write must not leave anything behind; an unterminated one ends at
// the next newline so it cannot swallow the failure lines after it. DCS, APC,
// PM and SOS strings are not recognised: only their ESC and introducer go.
func StripANSI(s string) string {
	if !strings.ContainsAny(s, "\x1b\u009b\u009d") {
		return s
	}
	const csi, osc = '\u009b', '\u009d'
	rs := []rune(s)
	var b strings.Builder
	for i := 0; i < len(rs); {
		r := rs[i]
		if r != 0x1b && r != csi && r != osc {
			b.WriteRune(r)
			i++
			continue
		}
		i++
		kind := r
		if r == 0x1b {
			if i >= len(rs) {
				break
			}
			switch rs[i] {
			case '[':
				kind = csi
				i++
			case ']':
				kind = osc
				i++
			case 0x1b:
				// ESC ESC: the first is a lone ESC; the second starts afresh.
				continue
			default:
				// ESC, intermediates, one final byte (ESC ( B); else ESC and its byte.
				for i < len(rs) && rs[i] >= 0x20 && rs[i] <= 0x2F {
					i++
				}
				if i < len(rs) {
					i++
				}
				continue
			}
		}
		if kind == csi {
			for i < len(rs) && rs[i] >= 0x30 && rs[i] <= 0x3F { // parameters
				i++
			}
			for i < len(rs) && rs[i] >= 0x20 && rs[i] <= 0x2F { // intermediates
				i++
			}
			if i < len(rs) && rs[i] >= 0x40 && rs[i] <= 0x7E { // final
				i++
			}
			continue
		}
		for i < len(rs) { // OSC
			if rs[i] == '\n' { // unterminated: keep the line break and the rest
				break
			}
			if rs[i] == 0x07 {
				i++
				break
			}
			if rs[i] == 0x1b && i+1 < len(rs) && rs[i+1] == '\\' {
				i += 2
				break
			}
			i++
		}
	}
	return b.String()
}
