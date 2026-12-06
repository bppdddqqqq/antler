package tui

import tea "github.com/charmbracelet/bubbletea"

// wheelLines is how far one wheel notch scrolls the detail pane. The list
// moves one row per notch instead: there the wheel moves the cursor, as j and
// k do, and a three-row jump skips rows a person was reading.
const wheelLines = 3

// wheel routes a wheel event to the pane UNDER THE POINTER (#233), whichever
// one has focus: scrolling over the detail must not change which row is
// selected, which is what a terminal turning the wheel into arrow keys did.
// Everything else the mouse sends is ignored, and so is a wheel over the
// status bar or banner, or while a modal or prompt is open -- the wheel is
// for reading, and none of those is a pane.
func (m *model) wheel(e tea.MouseEvent) tea.Cmd {
	// Nor on the Overview: its widgets are moved through with j/k, and a
	// wheel over one would have to guess which widget the pointer means.
	// Nor on a board drawn as Columns, for the same reason: the cursor moves
	// within a column and across them, and one wheel has one direction.
	if !e.IsWheel() || m.modal != nil || m.prompt != nil || m.onOverview() || m.onBoardColumns() {
		return nil
	}
	dir := 0
	switch e.Button {
	case tea.MouseButtonWheelDown:
		dir = 1
	case tea.MouseButtonWheelUp:
		dir = -1
	default:
		return nil
	}
	top := m.tabRows() + m.headerRows()
	// The panes' title row, then listHeight rows: anything below is the
	// banner, a modal or the status bar. A header row sits above the panes.
	bottom := top + m.listHeight()
	if e.Y < top || e.Y > bottom {
		return nil
	}
	if !m.previewHidden && e.X >= m.frameWidth()/2 {
		m.text.scroll(dir*wheelLines, m.listHeight())
		return nil
	}
	m.list.move(dir, m.listHeight())
	return m.selectCurrent()
}
