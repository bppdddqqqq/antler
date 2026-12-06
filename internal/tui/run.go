// Package tui is the terminal browser over Jira, Bitbucket and Confluence.
//
// It calls pkg/transport for reads and internal/render for formatting rather
// than reimplementing either. That is the rail CLAUDE.md calls non-negotiable,
// and folding the TUI into this binary is what turns it from a rule a reviewer
// has to check into something the compiler can enforce: a helper this package
// needs is added to internal/render or pkg/transport and called, never copied
// here. render.Fit is the first of those; markup.WikiToLines is the one
// waiting for the screen that shows a description.
package tui

import (
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Run starts the terminal program and blocks until it exits.
func Run(opts Options) error {
	m := newModel(opts)
	// A renderer of the program's own, on the terminal it actually draws to,
	// so that NO_COLOR can drop colour without dropping emphasis -- see
	// terminalPalette. Only here: a test's model keeps lipgloss's default.
	m.pal = terminalPalette(lipgloss.NewRenderer(opts.Stdout), opts.Theme, os.Getenv)
	progOpts := []tea.ProgramOption{
		tea.WithAltScreen(),
		tea.WithInput(opts.Stdin),
		tea.WithOutput(opts.Stdout),
	}
	// Mouse reporting is what lets the wheel scroll the pane under the
	// pointer (#233). Without it a terminal either drops the wheel or turns
	// it into arrow keys, which moved the LIST cursor wherever the pointer
	// was. The price is that a plain drag no longer selects text -- a
	// modifier-drag does, in the terminals that have one -- and the wheel was
	// all it bought, so it is off unless asked for (G-P1): tui.mouse: true,
	// or --mouse.
	if opts.Mouse {
		progOpts = append(progOpts, tea.WithMouseCellMotion())
	}
	p := tea.NewProgram(m, progOpts...)
	_, err := p.Run()
	return err
}
