package tui

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	xansi "github.com/charmbracelet/x/ansi"
)

// Where a copy goes (G-S10). It used to be pbcopy on a Mac and xclip
// everywhere else, so a Wayland session, a machine with only xsel, and anyone
// at the far end of an SSH connection -- where xclip, had it existed, would
// have filled the REMOTE machine's clipboard -- could not copy at all.
//
// Now: on a Mac, pbcopy; elsewhere the first of wl-copy, xclip and xsel that
// is on PATH and takes the text; and when none does, or the session is
// remote, the terminal itself, by OSC 52 -- the escape sequence that asks the
// terminal the person is looking at to set its clipboard, which reaches their
// own machine through any number of SSH hops. The status line says which
// carried it, because OSC 52 is a request a terminal may refuse, and a
// person whose paste comes up empty needs to know which one to blame.

// viaTerminal is the route with no program behind it: the text handed to the
// terminal as OSC 52, which the model writes into its own frame (see osc52).
const viaTerminal = "the terminal, OSC 52"

// clipTool is one program that takes a copy on stdin.
type clipTool struct {
	name string
	args []string
}

// clipboardTools are tried in this order where there is no pbcopy: Wayland's
// own first, since under XWayland xclip and xsel also exist and reach only
// the X clipboard, then the two X11 ones.
var clipboardTools = []clipTool{
	{"wl-copy", nil},
	{"xclip", []string{"-selection", "clipboard"}},
	{"xsel", []string{"--clipboard", "--input"}},
}

// clipboardEnv is what choosing a route reads: the platform, the
// environment, PATH and a way to run a program. A test hands in its own, so
// no test ever runs a real clipboard program.
type clipboardEnv struct {
	goos     string
	getenv   func(string) string
	lookPath func(string) (string, error)
	run      func(name string, args []string, stdin string) error
}

// systemClipboard is the machine's own.
func systemClipboard() clipboardEnv {
	return clipboardEnv{
		goos:     runtime.GOOS,
		getenv:   os.Getenv,
		lookPath: exec.LookPath,
		run: func(name string, args []string, stdin string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdin = strings.NewReader(stdin)
			return cmd.Run()
		},
	}
}

// remote reports a session reached over SSH, whose clipboard programs, if it
// has any, fill a clipboard nobody is looking at.
func (c clipboardEnv) remote() bool {
	return c.getenv("SSH_TTY") != "" || c.getenv("SSH_CONNECTION") != ""
}

// copy puts text on the clipboard and says what carried it: a program's name,
// or viaTerminal, in which case the caller writes the OSC 52 sequence -- the
// one route this cannot take itself, since only the program's own output
// reaches the terminal without tearing a frame. A program that is on PATH
// and fails -- wl-copy outside a Wayland session, xclip with no display -- is
// passed over for the next, and the terminal is the last resort, so a copy
// always goes somewhere.
func (c clipboardEnv) copy(text string) (via string, err error) {
	if c.remote() {
		return viaTerminal, nil
	}
	tools := clipboardTools
	if c.goos == "darwin" {
		tools = []clipTool{{"pbcopy", nil}}
	}
	for _, t := range tools {
		if _, err := c.lookPath(t.name); err != nil {
			continue
		}
		if err := c.run(t.name, t.args, text); err == nil {
			return t.name, nil
		}
	}
	return viaTerminal, nil
}

// osc52Hold is how long the OSC 52 sequence stays in the frame. The renderer
// draws the latest frame on a ticker, so a sequence dropped by the very next
// update could be painted over before it was ever written; this outlasts
// several of its frames. While it is held an unchanged row is not written
// again, so the terminal is asked once, or -- if the row changes meanwhile --
// again for the same text, which sets the clipboard to what it already is.
const osc52Hold = 300 * time.Millisecond

// osc52DoneMsg ends one copy's hold on the frame. gen is the copy it is for,
// so the end of an earlier copy's hold cannot cut a later one's short.
type osc52DoneMsg struct{ gen int }

// sendOSC52 holds text's OSC 52 sequence in the frame (View writes it ahead
// of the first row) and returns the tick that lets it go. Through the
// program's own output and nowhere else: a write straight to the terminal
// from beside the renderer could land in the middle of a frame it is
// drawing, and a torn escape sequence is a corrupted screen.
func (m *model) sendOSC52(text string) tea.Cmd {
	m.osc52Gen++
	m.osc52 = xansi.SetSystemClipboard(text)
	gen := m.osc52Gen
	return tea.Tick(osc52Hold, func(time.Time) tea.Msg { return osc52DoneMsg{gen: gen} })
}
