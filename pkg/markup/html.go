package markup

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

// blockTags start a new line in the text rendering; li starts a bullet.
var htmlBlockTags = map[string]bool{
	"p": true, "br": true, "div": true, "tr": true,
	"h1": true, "h2": true, "h3": true, "h4": true,
}

var manyNewlines = regexp.MustCompile(`\n{3,}`)

// HTMLToText renders Confluence's storage format as plain text.
//
// A hand-written scanner rather than a parser dependency: the job is to drop
// tags, turn a handful of them into line breaks, and skip script and style
// wholesale. Python's HTMLParser converts character references as it goes, so
// the text is unescaped here too.
func HTMLToText(s string) string {
	var b strings.Builder
	// skip is retained only so an unbalanced close cannot leave text hidden.
	skip := 0
	i := 0
	for i < len(s) {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			if skip == 0 {
				b.WriteString(html.UnescapeString(s[i:]))
			}
			break
		}
		if skip == 0 {
			b.WriteString(html.UnescapeString(s[i : i+lt]))
		}
		i += lt
		// A comment and a marked section end on their own terminator, not on
		// the first ">". Confluence wraps code blocks in <![CDATA[...]]>, and
		// a shell prompt inside one ("...\vcm>vcm.bat") ended the "tag" early
		// and leaked the remainder as text. Python's HTMLParser emits nothing
		// for either.
		if skipped, ok := skipDelimited(s, i, "<!--", "-->"); ok {
			i = skipped
			continue
		}
		if skipped, ok := skipDelimited(s, i, "<![", "]]>"); ok {
			i = skipped
			continue
		}
		end := tagEnd(s, i)
		if end < 0 {
			// An unterminated "<" is data, which is what a lenient parser does.
			if skip == 0 {
				b.WriteString(html.UnescapeString(s[i:]))
			}
			break
		}
		inner := s[i+1 : end]
		i = end + 1
		if inner == "" || strings.HasPrefix(inner, "!") || strings.HasPrefix(inner, "?") {
			continue // a comment, doctype or processing instruction emits nothing
		}
		closing := strings.HasPrefix(inner, "/")
		name := strings.ToLower(tagName(strings.TrimPrefix(inner, "/")))
		switch {
		case closing:
			// Nothing: a stray close is ignored, and script and style are
			// consumed whole by the CDATA scan below.
		case name == "script" || name == "style":
			// CDATA, as Python's HTMLParser treats it: the body is raw text, so
			// scan for the literal closing tag rather than tokenising. A script
			// containing "1 < 2" otherwise looks like it opens another tag, and
			// everything after it is swallowed.
			if close := findClose(s, i, name); close >= 0 {
				i = close
			} else {
				i = len(s)
			}
		case name == "li":
			b.WriteString("\n- ")
		case htmlBlockTags[name]:
			b.WriteString("\n")
		}
	}
	text := manyNewlines.ReplaceAllString(b.String(), "\n\n")
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		// unicode.IsSpace, not a literal cut set: Python's rstrip() treats a
		// non-breaking space as whitespace, and Confluence pages are full of
		// them. A literal " \t\r" left one on the end of every such line.
		lines[i] = strings.TrimRightFunc(l, unicode.IsSpace)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// tagEnd finds the ">" closing a tag, ignoring one inside a quoted attribute.
func tagEnd(s string, start int) int {
	var quote byte
	for i := start + 1; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i
		}
	}
	return -1
}

func tagName(inner string) string {
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case ' ', '\t', '\n', '\r', '\f', '/', '>':
			return inner[:i]
		}
	}
	return inner
}

// findClose returns the offset just past "</name ...>", or -1.
func findClose(s string, from int, name string) int {
	want := "</" + name
	for i := from; i+len(want) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(want)], want) {
			if end := tagEnd(s, i); end >= 0 {
				return end + 1
			}
			return -1
		}
	}
	return -1
}

// skipDelimited consumes a region that runs from open to close, reporting where
// it ended. An unterminated one swallows the rest, as a lenient parser does.
func skipDelimited(s string, i int, open, close string) (int, bool) {
	if !strings.HasPrefix(s[i:], open) {
		return i, false
	}
	if end := strings.Index(s[i+len(open):], close); end >= 0 {
		return i + len(open) + end + len(close), true
	}
	return len(s), true
}
