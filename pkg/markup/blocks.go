package markup

import (
	"encoding/xml"
	"strconv"
	"strings"
	"unicode"
)

// Block is one piece of a structured document: what HTMLToText flattens, kept
// apart for a client that can draw a table or a callout.
type Block struct {
	// Kind is one of the Block constants below.
	Kind string `json:"kind"`
	// Level is a heading's 1-6, or a list item's depth from 0.
	Level int `json:"level,omitempty"`
	// Number is an ordered list item's place, from 1. 0 is a bullet.
	Number int `json:"number,omitempty"`
	// Done is a task's state, nil for an item that is no task.
	Done *bool `json:"done,omitempty"`
	// Spans are the words of a heading, a paragraph or an item.
	Spans []Span `json:"spans,omitempty"`
	// Text is a code block's source, as written.
	Text string `json:"text,omitempty"`
	// Name is a code block's language, a callout's kind (info, note, warning,
	// tip, panel, expand), an image's file name or address, or a macro's name.
	Name string `json:"name,omitempty"`
	// Title is a callout's own title.
	Title string `json:"title,omitempty"`
	// Rows are a table's, each a list of cells.
	Rows [][]Cell `json:"rows,omitempty"`
	// Blocks are what a quote, a callout or an unknown macro holds.
	Blocks []Block `json:"blocks,omitempty"`
}

const (
	BlockHeading   = "heading"
	BlockParagraph = "paragraph"
	BlockItem      = "item"
	BlockCode      = "code"
	BlockQuote     = "quote"
	BlockCallout   = "callout"
	BlockTable     = "table"
	BlockImage     = "image"
	BlockRule      = "rule"
	// BlockMacro is a macro this package does not know. It carries the name,
	// so a reader sees that something is there rather than a page that reads
	// as complete.
	BlockMacro = "macro"
)

// Cell is one table cell. Its text is flat: a list inside one is lines.
type Cell struct {
	Header bool   `json:"header,omitempty"`
	Spans  []Span `json:"spans"`
}

// Span is a run of text in one style.
type Span struct {
	Text   string `json:"text"`
	Bold   bool   `json:"bold,omitempty"`
	Italic bool   `json:"italic,omitempty"`
	Strike bool   `json:"strike,omitempty"`
	Code   bool   `json:"code,omitempty"`
	// URL is a link's address, as written.
	URL string `json:"url,omitempty"`
	// PageTitle and PageSpace name another page of the same wiki. An empty
	// space is the space of the page being read.
	PageTitle string `json:"pageTitle,omitempty"`
	PageSpace string `json:"pageSpace,omitempty"`
}

// htmlMaxDepth bounds nesting, so a hostile page cannot drive the recursion.
// What is deeper is kept, at this depth.
const htmlMaxDepth = 100

// HTMLToBlocks reads Confluence's storage format as structure. A document it
// cannot parse comes back as the paragraphs HTMLToText finds, never as nothing.
func HTMLToBlocks(s string) []Block {
	root, err := parseHTML(s)
	if err != nil {
		var out []Block
		for _, p := range strings.Split(HTMLToText(s), "\n\n") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, Block{Kind: BlockParagraph, Spans: []Span{{Text: p}}})
			}
		}
		return out
	}
	var b blockBuilder
	b.children(root, Span{})
	b.flush()
	return b.out
}

type htmlNode struct {
	name  string // "p", "ac:link"; "" is text
	attrs map[string]string
	text  string
	kids  []*htmlNode
}

func (n *htmlNode) child(name string) *htmlNode {
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

// content is every word below n, unstyled.
func (n *htmlNode) content() string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*htmlNode)
	walk = func(n *htmlNode) {
		b.WriteString(n.text)
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(n)
	return b.String()
}

// param is a macro's parameter by name; Confluence's default one is "".
func (n *htmlNode) param(name string) string {
	for _, k := range n.kids {
		if k.name == "ac:parameter" && k.attrs["ac:name"] == name {
			return strings.TrimSpace(k.content())
		}
	}
	return ""
}

func parseHTML(s string) (*htmlNode, error) {
	d := xml.NewDecoder(strings.NewReader("<root>" + s + "</root>"))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	name := func(n xml.Name) string {
		if n.Space != "" {
			return strings.ToLower(n.Space + ":" + n.Local)
		}
		return strings.ToLower(n.Local)
	}
	top := &htmlNode{}
	stack := []*htmlNode{top}
	over := 0 // elements open beyond htmlMaxDepth
	for {
		t, err := d.RawToken()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return nil, err
		}
		here := stack[len(stack)-1]
		switch t := t.(type) {
		case xml.StartElement:
			n := &htmlNode{name: name(t.Name), attrs: map[string]string{}}
			for _, a := range t.Attr {
				n.attrs[name(a.Name)] = a.Value
			}
			here.kids = append(here.kids, n)
			if len(stack) >= htmlMaxDepth {
				over++
			} else {
				stack = append(stack, n)
			}
		case xml.EndElement:
			if over > 0 {
				over--
				continue
			}
			// A stray close is ignored; one that skips open elements closes them.
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].name == name(t.Name) {
					stack = stack[:i]
					break
				}
			}
		case xml.CharData:
			here.kids = append(here.kids, &htmlNode{text: string(t)})
		}
	}
	return top, nil
}

type blockBuilder struct {
	out   []Block
	spans []Span
	// item is the list item the current words belong to, nil for a paragraph.
	item *Block
}

// flush ends the current paragraph or item.
func (b *blockBuilder) flush() {
	spans := trimSpans(b.spans)
	b.spans = nil
	if len(spans) == 0 {
		return
	}
	if b.item != nil {
		n := *b.item
		n.Spans = spans
		b.out = append(b.out, n)
		b.item = nil
		return
	}
	b.out = append(b.out, Block{Kind: BlockParagraph, Spans: spans})
}

func (b *blockBuilder) add(n Block) {
	b.flush()
	b.out = append(b.out, n)
}

func (b *blockBuilder) write(style Span, text string) {
	if text == "" {
		return
	}
	style.Text = text
	b.spans = append(b.spans, style)
}

// within runs f over a builder of its own and returns the blocks it made.
func within(f func(*blockBuilder)) []Block {
	var inner blockBuilder
	f(&inner)
	inner.flush()
	return inner.out
}

func (b *blockBuilder) children(n *htmlNode, style Span) {
	for _, k := range n.kids {
		b.node(k, style)
	}
}

func (b *blockBuilder) node(n *htmlNode, style Span) {
	switch n.name {
	case "":
		b.write(style, squeeze(n.text))
	case "script", "style", "ac:parameter", "ac:placeholder":
	case "strong", "b":
		style.Bold = true
		b.children(n, style)
	case "em", "i", "cite":
		style.Italic = true
		b.children(n, style)
	case "s", "del", "strike":
		style.Strike = true
		b.children(n, style)
	case "code", "kbd", "samp", "tt":
		style.Code = true
		b.children(n, style)
	case "a":
		style.URL = n.attrs["href"]
		b.children(n, style)
	case "br":
		b.write(style, "\n")
	case "hr":
		b.add(Block{Kind: BlockRule})
	case "time":
		b.write(style, n.attrs["datetime"])
	case "h1", "h2", "h3", "h4", "h5", "h6":
		b.flush()
		b.children(n, style)
		if spans := trimSpans(b.spans); len(spans) > 0 {
			b.out = append(b.out, Block{Kind: BlockHeading, Level: int(n.name[1] - '0'), Spans: spans})
		}
		b.spans, b.item = nil, nil
	case "ul", "ol":
		b.list(n, style, 0)
	case "ac:task-list":
		b.tasks(n, style)
	case "blockquote":
		b.add(Block{Kind: BlockQuote, Blocks: within(func(in *blockBuilder) { in.children(n, style) })})
	case "pre":
		b.add(Block{Kind: BlockCode, Text: strings.Trim(n.content(), "\n")})
	case "table":
		b.table(n, style)
	case "img":
		b.add(Block{Kind: BlockImage, Name: n.attrs["src"], Title: n.attrs["alt"]})
	case "ac:image":
		name := ""
		if at := n.child("ri:attachment"); at != nil {
			name = at.attrs["ri:filename"]
		} else if u := n.child("ri:url"); u != nil {
			name = u.attrs["ri:value"]
		}
		b.add(Block{Kind: BlockImage, Name: name, Title: n.attrs["ac:alt"]})
	case "ac:link":
		b.link(n, style)
	case "ac:emoticon":
		b.write(style, firstOf(n.attrs["ac:emoji-fallback"], n.attrs["ac:name"]))
	case "ac:structured-macro", "ac:macro":
		b.macro(n, style)
	case "p", "div", "section", "article", "ac:layout", "ac:layout-section", "ac:layout-cell":
		// The first paragraph inside a list item is the item's own words.
		if b.item == nil || len(trimSpans(b.spans)) > 0 {
			b.flush()
		}
		b.children(n, style)
		b.flush()
	default:
		b.children(n, style)
	}
}

func (b *blockBuilder) list(n *htmlNode, style Span, depth int) {
	b.flush()
	number := 0
	for _, li := range n.kids {
		switch li.name {
		case "ul", "ol": // nested without an li, which editors do write
			b.list(li, style, depth+1)
			continue
		case "li":
		default:
			continue
		}
		b.item = &Block{Kind: BlockItem, Level: depth}
		if n.name == "ol" {
			number++
			b.item.Number = number
		}
		for _, k := range li.kids {
			if k.name == "ul" || k.name == "ol" {
				b.list(k, style, depth+1)
			} else {
				b.node(k, style)
			}
		}
		b.flush()
		b.item = nil
	}
}

func (b *blockBuilder) tasks(n *htmlNode, style Span) {
	b.flush()
	for _, t := range n.kids {
		if t.name != "ac:task" {
			continue
		}
		done := strings.TrimSpace(t.child("ac:task-status").content()) == "complete"
		b.item = &Block{Kind: BlockItem, Done: &done}
		if body := t.child("ac:task-body"); body != nil {
			b.children(body, style)
		}
		b.flush()
		b.item = nil
	}
}

func (b *blockBuilder) table(n *htmlNode, style Span) {
	var rows [][]Cell
	var walk func(*htmlNode)
	walk = func(n *htmlNode) {
		for _, k := range n.kids {
			if k.name != "tr" {
				if k.name != "" {
					walk(k)
				}
				continue
			}
			row := []Cell{}
			for _, c := range k.kids {
				if c.name != "td" && c.name != "th" {
					continue
				}
				blocks := within(func(in *blockBuilder) { in.children(c, style) })
				row = append(row, Cell{Header: c.name == "th", Spans: flatten(blocks)})
			}
			rows = append(rows, row)
		}
	}
	walk(n)
	if len(rows) > 0 {
		b.add(Block{Kind: BlockTable, Rows: rows})
	}
}

// flatten puts the blocks of a cell on lines of one run of spans.
func flatten(blocks []Block) []Span {
	out := []Span{}
	for _, k := range blocks {
		spans := k.Spans
		switch k.Kind {
		case BlockItem:
			mark := "• "
			if k.Number > 0 {
				mark = strconv.Itoa(k.Number) + ". "
			}
			spans = append([]Span{{Text: mark}}, spans...)
		case BlockCode:
			spans = []Span{{Text: k.Text, Code: true}}
		case BlockImage, BlockMacro:
			spans = []Span{{Text: "[" + k.Name + "]"}}
			spans = append(spans, flatten(k.Blocks)...)
		case BlockQuote, BlockCallout:
			spans = flatten(k.Blocks)
		case BlockTable:
			for _, r := range k.Rows {
				for _, c := range r {
					spans = append(append(spans, c.Spans...), Span{Text: "  "})
				}
			}
		}
		if len(spans) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, Span{Text: "\n"})
		}
		out = append(out, spans...)
	}
	return out
}

func (b *blockBuilder) link(n *htmlNode, style Span) {
	words := ""
	for _, k := range []string{"ac:plain-text-link-body", "ac:link-body"} {
		if body := n.child(k); body != nil {
			words = strings.TrimSpace(squeeze(body.content()))
		}
	}
	switch {
	case n.child("ri:page") != nil:
		p := n.child("ri:page")
		style.PageTitle, style.PageSpace = p.attrs["ri:content-title"], p.attrs["ri:space-key"]
		b.write(style, firstOf(words, style.PageTitle))
	case n.child("ri:url") != nil:
		style.URL = n.child("ri:url").attrs["ri:value"]
		b.write(style, firstOf(words, style.URL))
	case n.child("ri:attachment") != nil:
		b.write(style, firstOf(words, n.child("ri:attachment").attrs["ri:filename"]))
	case n.child("ri:user") != nil:
		// Storage names a user by an opaque key, which is no use to a reader.
		b.write(style, firstOf(words, "@user"))
	default:
		b.write(style, firstOf(words, n.attrs["ac:anchor"]))
	}
}

func (b *blockBuilder) macro(n *htmlNode, style Span) {
	name := n.attrs["ac:name"]
	body := func() []Block {
		return within(func(in *blockBuilder) {
			if rich := n.child("ac:rich-text-body"); rich != nil {
				in.children(rich, style)
			}
		})
	}
	switch name {
	case "code", "noformat":
		b.add(Block{Kind: BlockCode, Name: n.param("language"),
			Text: strings.Trim(n.child("ac:plain-text-body").content(), "\n")})
	case "info", "note", "warning", "tip", "panel", "expand":
		title := n.param("title")
		if title == "" {
			title = n.param("")
		}
		b.add(Block{Kind: BlockCallout, Name: name, Title: title, Blocks: body()})
	case "status":
		style.Bold = true
		b.write(style, n.param("title"))
	case "jira":
		if key := n.param("key"); key != "" {
			b.write(style, key)
			return
		}
		b.add(Block{Kind: BlockMacro, Name: name})
	case "anchor":
	default:
		m := Block{Kind: BlockMacro, Name: name, Blocks: body()}
		if plain := n.child("ac:plain-text-body"); plain != nil {
			m.Blocks = append(m.Blocks, Block{Kind: BlockCode, Text: strings.Trim(plain.content(), "\n")})
		}
		b.add(m)
	}
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// squeeze is HTML's own rule for whitespace: any run of it is one space. A
// non-breaking space is text and stays.
func squeeze(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// trimSpans drops the whitespace a paragraph starts and ends with, one that
// doubles across two spans, and joins neighbours of one style.
func trimSpans(in []Span) []Span {
	var out []Span
	ended := true // the text so far ends in whitespace, or there is none
	for _, s := range in {
		if ended && s.Text != "\n" {
			s.Text = strings.TrimLeft(s.Text, " ")
		}
		if s.Text == "" {
			continue
		}
		last := s.Text[len(s.Text)-1]
		ended = last == ' ' || last == '\n'
		if n := len(out); n > 0 {
			same := s
			same.Text = out[n-1].Text
			if same == out[n-1] {
				out[n-1].Text += s.Text
				continue
			}
		}
		out = append(out, s)
	}
	for len(out) > 0 {
		out[0].Text = strings.TrimLeftFunc(out[0].Text, unicode.IsSpace)
		if out[0].Text != "" {
			break
		}
		out = out[1:]
	}
	for len(out) > 0 {
		n := len(out) - 1
		out[n].Text = strings.TrimRightFunc(out[n].Text, unicode.IsSpace)
		if out[n].Text != "" {
			break
		}
		out = out[:n]
	}
	return out
}
