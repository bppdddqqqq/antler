package markup

import "testing"

// The inputs where the two markups disagree, asserted against BOTH functions.
//
// The point is not that Markdown renders, it is that the two disagree -- an
// alias, or one shared parser that guessed which markup it was reading, would
// pass a test that only checked the Markdown side.
//
// Choosing these cases took three attempts, which is worth recording: the
// first set asserted that "*emphasis*" became a bullet and that two
// exclamation marks became an image macro, and NEITHER does -- wikiBullet
// needs whitespace after the asterisk, and wikiImage's filename was bounded
// against whitespace precisely to fix that second one. A divergence the wiki
// parser does not actually have is a no-op plant, and the assertion on the
// wiki side is what said so instead of letting the Markdown side pass alone.
func TestMarkdownIsNotJiraWikiMarkup(t *testing.T) {
	for _, c := range []struct {
		name, in, md, wiki string
	}{
		{
			name: "a hash is a heading here and prose there",
			in:   "## Steps to reproduce",
			md:   "Steps to reproduce",
			wiki: "## Steps to reproduce",
		},
		{
			name: "h1. is a heading there and prose here",
			in:   "h1. Release notes",
			md:   "h1. Release notes",
			wiki: "Release notes",
		},
		{
			name: "an image macro is markup there and text here",
			in:   "!diagram.png!",
			md:   "!diagram.png!",
			wiki: "[image: diagram.png]",
		},
		{
			name: "a code macro is a fence there and text here",
			in:   "{code}",
			md:   "{code}",
			wiki: "```",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := MarkdownToText(c.in); got != c.md {
				t.Errorf("MarkdownToText(%q) = %q, want %q", c.in, got, c.md)
			}
			if got := WikiToText(c.in); got != c.wiki {
				t.Errorf("WikiToText(%q) = %q, want %q -- the premise of this case moved", c.in, got, c.wiki)
			}
		})
	}
}

func TestMarkdownHeadingsAndBulletsAndFences(t *testing.T) {
	rows := MarkdownToLines("# Title\n\n- one\n  - nested\n\n```\n- not a bullet\n```\n# after the fence")
	want := []Row{
		{Text: "Title", Style: "heading"},
		{Text: ""},
		{Text: "- one"},
		{Text: "  - nested"},
		{Text: ""},
		{Text: "```"},
		{Text: "- not a bullet"},
		{Text: "```"},
		{Text: "after the fence", Style: "heading"},
	}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d: %+v", len(rows), len(want), rows)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, rows[i], want[i])
		}
	}
}

// An empty description is no rows, not one empty one: tracker.Doc.Text() joins
// with newlines, so a single empty row would print a blank line where the
// server said nothing at all.
func TestMarkdownEmptyIsNoRows(t *testing.T) {
	if rows := MarkdownToLines(""); rows != nil {
		t.Errorf("got %+v, want nil", rows)
	}
}
