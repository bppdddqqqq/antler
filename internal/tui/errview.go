package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// The error view (G-S3). Every error this program shows is shown in a place
// that has a row or two to give it -- the banner, the status line, a failed
// modal, a panel -- and a server's refusal, a merge check's reasons or a
// replay seam's missing recording does not fit one. `!` opens the last error
// raised in a detail pane of its own, in full, from any screen; `y` there,
// and wherever an error is what is on show, copies all of it.

// errorView is the error screen's one row: the error it shows, which `y`
// copies whole.
type errorView struct{ err error }

// errorScreen is `!`: one row saying how to leave, and the error in the
// detail pane beside it, wrapped like any detail and never cut. A screen of
// its own, as `?` is on the Overview, so Esc comes back to where it was
// opened and a read landing meanwhile cannot replace what the pane shows.
// org is the screen it is opened from's, so a Rowless write pressed on it
// acts as it would have there.
func errorScreen(org string, err error) Screen {
	text := err.Error()
	return Screen{
		org:   org,
		Name:  "error",
		Title: "Error",
		hint:  "y copies it, Esc goes back",
		rowsFn: func() []listRow {
			return []listRow{{Cells: []string{"  ! -- the last error"}, Style: "dim", Payload: errorView{err}}}
		},
		onSelect: func(any, int) (detail, detailFetch) {
			return detail{Title: "Error", Text: text}, nil
		},
	}
}

// showError opens the error view on err, or says there is nothing to show.
// A second `!` on the view replaces it rather than stacking another.
func (m *model) showError(err error) tea.Cmd {
	if err == nil {
		m.status = "no error to show"
		return nil
	}
	// The view IS the detail pane, so a hidden one comes back, as for `?`.
	m.previewHidden = false
	org := ""
	if s := m.current(); s != nil {
		org = s.org
		if s.Name == "error" {
			return m.replace(errorScreen(org, err))
		}
	}
	return m.push(errorScreen(org, err))
}

// noteErr records an error as the last one shown, for `!`.
func (m *model) noteErr(err error) {
	if err != nil {
		m.lastErr = err
	}
}

// errorOnShow is the error a person is looking at, or nil: a failed modal's,
// the error view's, the banner's, or a detached write's failure while the
// status line still says it. It is what the status line names `!` for and
// what `y` copies.
//
// In that order: a modal or the status line saying so is the most recent
// thing said, a row the cursor is on is what the person is pointing at, and
// the Overview's panels are the only place its reads fail -- they never
// raise the banner.
func (m *model) errorOnShow() error {
	return m.errorShown(true)
}

// errorShown is errorOnShow, with the row under the cursor counted or not.
// withBangHint does not count it: that row IS the error, wrapped into its
// pane, and a widget's full screen shows it whole in the detail pane too, so
// naming `!` for it only costs the status line its breadcrumb.
func (m *model) errorShown(row bool) error {
	if m.modal != nil && m.modal.state == modalFailed {
		return m.modal.err
	}
	if m.outcome != "" && m.outcomeErr != nil {
		return m.outcomeErr
	}
	if v, ok := m.list.current().(errorView); ok && row && !m.onOverview() {
		return v.err
	}
	if m.onOverview() {
		if err := m.overviewErrorOnShow(); err != nil {
			return err
		}
	}
	return m.err
}

// overviewErrorOnShow is a widget's error: the row the focused widget's
// cursor is on when it is one, else the first that widget shows, else the
// first any widget shows, in grid order -- else the reasons behind the line
// saying which roles could not open (overviewUnopened).
func (m *model) overviewErrorOnShow() error {
	if err := m.overviewWidgetError(); err != nil {
		return err
	}
	if _, reasons := m.overviewUnopened(); reasons != nil {
		return reasons
	}
	return nil
}

// overviewWidgetError is overviewErrorOnShow's widget half.
func (m *model) overviewWidgetError() error {
	kinds := overviewKinds(m.opts)
	if len(kinds) == 0 {
		return nil
	}
	focus := m.overviewFocus(kinds)
	// The frame's own widgets while one is being drawn (M9): building them
	// again here, for the status row, was every widget twice per frame.
	built := m.ovFrame
	if built == nil {
		built = m.overviewWidgets()
	}
	order := []widget{}
	for _, wd := range built {
		if wd.kind == focus {
			order = append(order, wd)
		}
	}
	for _, wd := range built {
		if wd.kind != focus {
			order = append(order, wd)
		}
	}
	for i, wd := range order {
		if c := m.ovCursor(wd.kind, len(wd.rows)); i == 0 && c >= 0 {
			if v, ok := wd.rows[c].Payload.(errorView); ok {
				return v.err
			}
		}
		for _, r := range wd.rows {
			if v, ok := r.Payload.(errorView); ok {
				return v.err
			}
		}
	}
	return nil
}

// bangShown is whether the status row names `! error`: whenever `!` has
// something on show to open (bangWanted), unless the status already says how
// to see it or the error view is what is open. It is a key rather than words
// in the status: a hint in the status text took the breadcrumb's room -- "read
// failed — ! shows it" cut "› Needs you" at 60 columns -- where the keys are
// what a short row gives up. A status that does say it in words is checked
// against the row it was fitted into (statusRow): words the row cut say
// nothing, and the key is offered after all.
func (m *model) bangShown(status string) bool {
	return bangWordsIn(status) == "" && m.bangWanted()
}

// bangWanted is whether `!` has something on show to open: an error somewhere
// other than the row under the cursor (see errorShown), or rows or a detail
// kept from before a refresh that failed (staleOnShow) -- which the detail
// pane's title marks, and which, with nothing on the row naming `!`, left a
// kept detail no way to its failure but the help (P6-E) -- and the error view
// is not already what is open.
func (m *model) bangWanted() bool {
	if m.errorShown(false) == nil && m.staleOnShow() == nil {
		return false
	}
	if s := m.current(); s != nil && s.Name == "error" {
		return false
	}
	return true
}

// The two statuses that name `!` in words rather than leave it to the key: a
// late write's failure and rows kept past a failed refresh. They read better
// whole than a key, and where the row cuts them the key stands in.
const (
	bangToSee  = " — press ! to see it"
	bangForWhy = " — ! for why"
)

// bangWordsIn is status up to and including the words naming `!`, which is
// what the row must show for those words to say it, or "" when it names `!`
// in none.
func bangWordsIn(status string) string {
	for _, words := range []string{bangToSee, bangForWhy} {
		if i := strings.Index(status, words); i >= 0 {
			return status[:i+len(words)]
		}
	}
	return ""
}
