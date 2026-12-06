package tui

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
)

// The one-line prompt: what curses read with its own getstr, and what `/`, the
// JQL row and the Confluence search row all need.
//
// It is a MODE rather than a widget. While one is open every keystroke belongs
// to it, which is what stops `q` quitting in the middle of typing a query with
// a q in it -- the trap a prompt that merely echoed keys would fall into.

// promptMsg asks the model to open a prompt.
//
// then is a closure, and it is allowed to be one for the same reason a screen
// is: it closes over the cache POINTER and a copy of Options, never over
// *model. It runs on the main loop, so what it returns is an ordinary Cmd.
type promptMsg struct {
	label string
	then  func(string) tea.Cmd
}

// ask is what a screen returns to open a prompt.
func ask(label string, then func(string) tea.Cmd) tea.Cmd {
	return func() tea.Msg { return promptMsg{label: label, then: then} }
}

type promptState struct {
	label string
	typed string
	// cursor is where the next rune goes, in runes from the start of typed;
	// len(typed's runes) is the end, where typing appends.
	cursor int
	// off is the first rune of typed the row shows (G-P3). It is kept rather
	// than worked out afresh each frame so that moving the cursor back
	// through a long query scrolls only when the cursor would leave the row,
	// as an editor's line does, instead of dragging the text with every key.
	off  int
	then func(string) tea.Cmd
}

// promptKey handles one keystroke while a prompt is open, and reports whether
// the prompt is still open afterwards.
//
// Esc cancels and says so, and so does Ctrl+C: the prompt takes every key,
// and it used to take that one as nothing at all. Enter hands over whatever
// was typed, INCLUDING the
// empty string: what "nothing" means is the caller's question -- a search
// cancels on it, and a JQL row simply does not push -- and answering it here
// would make the prompt the second place that decides.
//
// The rest edit the line where the cursor is (G-P3), with the keys a shell's
// own line editing taught everyone: ← and →, Home and End or Ctrl+A and
// Ctrl+E, Backspace and Delete, Ctrl+W for the word before the cursor and
// Ctrl+U for the whole line.
func (m *model) promptKey(msg tea.KeyMsg) tea.Cmd {
	p := m.prompt
	r := []rune(p.typed)
	p.cursor = clampInt(p.cursor, 0, len(r))
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.prompt = nil
		m.status = "cancelled"
		return nil
	case tea.KeyEnter:
		m.prompt = nil
		if p.then == nil {
			return nil
		}
		return p.then(strings.TrimSpace(p.typed))
	case tea.KeyBackspace, tea.KeyCtrlH:
		if p.cursor > 0 {
			r = append(r[:p.cursor-1], r[p.cursor:]...)
			p.cursor--
		}
	case tea.KeyDelete:
		if p.cursor < len(r) {
			r = append(r[:p.cursor], r[p.cursor+1:]...)
		}
	case tea.KeyLeft:
		p.cursor = maxInt(0, p.cursor-1)
	case tea.KeyRight:
		p.cursor = min(len(r), p.cursor+1)
	case tea.KeyHome, tea.KeyCtrlA:
		p.cursor = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		p.cursor = len(r)
	case tea.KeyCtrlW:
		// The word before the cursor and the blanks after it, as a shell
		// takes it: "ORDER BY |updated" loses "BY ".
		at := p.cursor
		for at > 0 && unicode.IsSpace(r[at-1]) {
			at--
		}
		for at > 0 && !unicode.IsSpace(r[at-1]) {
			at--
		}
		r = append(r[:at], r[p.cursor:]...)
		p.cursor = at
	case tea.KeyCtrlU:
		// The whole line, wherever the cursor is: a query started over.
		r, p.cursor = nil, 0
	case tea.KeyRunes, tea.KeySpace:
		in := msg.Runes
		if msg.Type == tea.KeySpace {
			// Spelled out because bubbletea reports a space as its own key
			// type rather than as a rune, and a JQL query without spaces is
			// not a query.
			in = []rune{' '}
		}
		// A paste arrives as one message, and a line break in it would make
		// the one-line prompt two: each control character becomes a blank.
		ins := make([]rune, 0, len(in))
		for _, c := range in {
			if unicode.IsControl(c) {
				c = ' '
			}
			ins = append(ins, c)
		}
		r = append(r[:p.cursor], append(ins, r[p.cursor:]...)...)
		p.cursor += len(ins)
	default:
		return nil
	}
	p.typed = string(r)
	p.off = promptScroll(r, p.cursor, p.off, m.promptRoom(m.frameWidth()))
	return nil
}

// promptRoom is how many cells the typed text and its cursor have on a row
// width wide: the row's indent and the label take the rest.
func (m *model) promptRoom(width int) int {
	return width - 2 - render.Width(m.prompt.label)
}

// promptEllipsis marks where the row hides some of what was typed.
const promptEllipsis = "…"

// runeCells is how many cells rs takes on screen.
func runeCells(rs []rune) int { return render.Width(string(rs)) }

// promptScroll is the first rune the row shows, given the one it showed
// before: the same, unless the cursor would then be off the row -- before it,
// or past its right edge -- in which case the least change that brings it
// back. A line that fits whole starts at 0.
func promptScroll(r []rune, cursor, off, room int) int {
	cursorCells := 1
	if cursor < len(r) {
		cursorCells = runeCells(r[cursor : cursor+1])
	}
	if runeCells(r)+boolInt(cursor == len(r)) <= room {
		return 0
	}
	off = clampInt(off, 0, cursor)
	for off < cursor {
		left := boolInt(off > 0)
		right := boolInt(cursor+1 < len(r))
		if left+runeCells(r[off:cursor])+cursorCells+right <= room {
			break
		}
		off++
	}
	return off
}

// promptView is the typed text as the row draws it in room cells, from rune
// off: what is before the cursor, the cursor's own cell -- the rune under it,
// or "_" past the end -- and what is after it, with "…" at either end where
// text is hidden. Before and after include their marks.
func promptView(r []rune, cursor, off, room int) (before, at, after string) {
	off = promptScroll(r, cursor, off, room)
	at = "_"
	atCells := 1
	if cursor < len(r) {
		at, atCells = string(r[cursor]), runeCells(r[cursor:cursor+1])
	}
	lead := string(r[off:cursor])
	if off > 0 {
		lead = promptEllipsis + lead
	}
	left := room - render.Width(lead) - atCells
	tail := []rune{}
	if cursor < len(r) {
		tail = r[cursor+1:]
	}
	if runeCells(tail) <= left {
		return lead, at, string(tail)
	}
	shown := 0
	for shown < len(tail) && runeCells(tail[:shown+1]) <= left-1 {
		shown++
	}
	return lead, at, string(tail[:shown]) + promptEllipsis
}

// promptRow is the prompt's own row, drawn above the status bar: the label,
// then a window on what is typed that holds the cursor (G-P3). The cursor is
// "_" past the end, as it always was, and the cell it is on in reverse
// anywhere else, which a person sees and a golden -- styling stripped --
// reads as the text itself.
func (m *model) promptRow(width int) string {
	p := m.prompt
	r := []rune(p.typed)
	cursor := clampInt(p.cursor, 0, len(r))
	before, at, after := promptView(r, cursor, p.off, m.promptRoom(width))
	head := "  " + p.label + before
	style := m.style("heading")
	if cursor == len(r) {
		return style.Render(padTo(head+at+after, width))
	}
	used := render.Width(head) + render.Width(at)
	return style.Render(head) + style.Reverse(true).Render(at) +
		style.Render(padTo(after, maxInt(0, width-used)))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
