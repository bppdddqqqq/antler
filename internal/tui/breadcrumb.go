package tui

import (
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
)

// crumbSep joins the screens of a breadcrumb.
const crumbSep = " › "

// crumbSegments are the titles of the stack, bottom first. On a tab the bottom
// screen is the tab's own dashboard, and the crumb names it as the tab bar
// does -- the tab's title, with its organisation when it reads another's -- so
// the two never disagree about where you are. Every title is server text or
// config text, so it goes through render.Line like any other single-line field.
func (m *model) crumbSegments() []string {
	segs := make([]string, 0, len(m.stack))
	for i, s := range m.stack {
		title := s.Title
		if i == 0 && m.hasTabs() && m.activeTab < len(m.opts.Sections) {
			sec := m.opts.Sections[m.activeTab]
			title = sec.Title
			if sec.From != "" {
				title += " @" + sec.From
			}
		}
		if title == "" {
			title = s.Name
		}
		segs = append(segs, render.Line(title))
	}
	return segs
}

// breadcrumb is where you are, as the screens drilled into joined with ›, from
// the tab down.
func (m *model) breadcrumb() string {
	return strings.Join(m.crumbSegments(), crumbSep)
}

// breadcrumbFit is the breadcrumb in at most width cells. See fitCrumb.
func (m *model) breadcrumbFit(width int) string { return fitCrumb(m.crumbSegments(), width) }

// fitCrumb is a breadcrumb of segs in at most width cells. When it does not
// fit it is cut from the LEFT, the cut segments replaced by "… › ", because
// the last segment is the one that says what is on screen; the tab can be
// read off the bar above. The last segment is kept even when it alone is too
// wide, cut on its right with "…", so a cut says so there too.
func fitCrumb(segs []string, width int) string {
	if len(segs) == 0 || width <= 0 {
		return ""
	}
	full := strings.Join(segs, crumbSep)
	if render.Width(full) <= width {
		return full
	}
	const lead = "… › "
	for i := 1; i < len(segs); i++ {
		if s := lead + strings.Join(segs[i:], crumbSep); render.Width(s) <= width {
			return s
		}
	}
	last := segs[len(segs)-1]
	if len(segs) > 1 {
		if room := width - render.Width(lead); room > 0 {
			return lead + render.Fit(last, room)
		}
	}
	return render.Fit(last, width)
}
