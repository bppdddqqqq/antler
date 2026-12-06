package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/markup"
)

// The CI tab: recent builds, newest first, and the build under the cursor in
// the detail pane; Enter opens the build on a screen of its own (buildScreen).
// It is read-only -- no write key -- and nothing here may become a second
// `antler ci`: the cells and the text are internal/cli's own, handed over
// through Options.CIBuilds and Options.CIBuild, and this file only draws them.
//
// A running build is the one detail that goes stale on its own, so it follows
// the refetch timer: each tick drops a shown tab's running builds' details (see
// refetchSections), and a list landing drops any detail whose running state
// its row contradicts (see dropStaleDetails). With the timer off, a running
// row says how old the list is instead, so "running" is never read as now --
// and a redraw tick keeps that age moving while such a row is on show (see
// armCIRedraw).

// CIBuild is one build on the CI tab: the build, and the cells `antler ci
// builds` prints for it, worded by internal/cli. Its time is not among them:
// the tab draws that from Build.Started itself (ciWhen), shorter than the
// command's, and one source for the cell leaves nothing to disagree.
type CIBuild struct {
	Build               ci.Build
	Status, Commit, Job string
	// Org is set only on a row that several organisations share a list
	// with (the Overview's CI widget), "" everywhere else: there the
	// screen's own org says whose the build is. See orgOfPayload.
	Org string
}

// CIBuildView is one build's detail: whether it was still running when read,
// and `antler ci build`'s text output for it.
type CIBuildView struct {
	Running bool
	Text    string
}

var errNoCI = errors.New("this organisation's CI cannot be read here")

// ciBuildKey is where a build's detail is cached. Scoped by organisation:
// two organisations' Jenkins may both have an app/main #42.
func ciBuildKey(org string, b ci.Build) cacheKey {
	return scopedKey(org, "ci-build", strings.Join(b.Job, "/"), strconv.Itoa(b.Number))
}

// ciColumns puts the build's id first: an identifier is never what a narrow
// pane fits away, and a row whose number is gone cannot be told from the row
// beside it. The time is at most a date's ten cells (ciWhen), so status, time
// and commit fit beside it in half a 100-column terminal.
var ciColumns = []column{
	{Name: "id", MinWidth: 6},
	{Name: "status"},
	{Name: "when", Width: 11},
	{Name: "commit", Width: 8},
	{Name: "job"},
}

// ciWhen is a build's start as every pane says a moment (when): "12m ago"
// within the week, the local date before it. It was MM-DD HH:MM in UTC, as
// `antler ci builds` states it, beside panes saying ages and local dates; the
// build's own text in the detail still carries the command's stamp.
func ciWhen(b ci.Build, now time.Time) string {
	return when(b.Started, now)
}

// ciRows draws the builds. k is the list's own key, whose age a running row
// states when the timer is off: nothing will refetch it, so "running" alone
// would claim a present it cannot vouch for.
func ciRows(c *cache, k cacheKey, builds []CIBuild, timerOff bool) []listRow {
	if len(builds) == 0 {
		return []listRow{{Cells: []string{"  no builds"}, Style: "dim"}}
	}
	_, age, _ := c.get(k)
	out := make([]listRow, 0, len(builds))
	for _, b := range builds {
		status, style := b.Status, ""
		switch {
		case b.Build.Running:
			style = "warn"
			if timerOff {
				// "fetched" is left to the detail title: in a narrow
				// status cell it is the word that pushes the rest out.
				status = "running · " + formatAge(age)
			}
		case b.Build.Result == "failure" || b.Build.Result == "unstable":
			style = "error"
		}
		out = append(out, listRow{
			Cells:   []string{"#" + strconv.Itoa(b.Build.Number), status, ciWhen(b.Build, c.clock()), b.Commit, b.Job},
			Payload: b,
			Style:   style,
		})
	}
	return out
}

// ciDetail is the build under the cursor, as `antler ci build` prints it. It
// never expires by age: a finished build does not change, and a running one
// is dropped by the timer and by its list, which know it is running.
func ciDetail(c *cache, opts Options) func(any, int) (detail, detailFetch) {
	return func(payload any, _ int) (detail, detailFetch) {
		p, ok := payload.(CIBuild)
		if !ok {
			return detail{}, nil
		}
		b := p.Build
		k := ciBuildKey(opts.Org, b)
		title := ciTitle(b)
		if v, _, ok := c.get(k); ok {
			if err, failed := v.(error); failed {
				return detail{Title: title, Text: "error: " + err.Error(), keys: []cacheKey{k}}, nil
			}
			view, _ := v.(CIBuildView)
			lines := strings.Split(strings.TrimRight(view.Text, "\n"), "\n")
			rows := make([]markup.Row, len(lines))
			for i, l := range lines {
				rows[i] = markup.Row{Text: render.Line(l)}
			}
			return detail{Title: title, Rows: rows, keys: []cacheKey{k}}, nil
		}
		return detail{Title: title, Text: "loading..."}, loadOne(k, func(ctx context.Context) tea.Msg {
			if opts.CIBuild == nil {
				return loadedMsg{key: k, err: errNoCI}
			}
			view, err := opts.CIBuild(ctx, b.Job, b.Number)
			if err != nil {
				return loadedMsg{key: k, err: err}
			}
			return loadedMsg{key: k, value: view}
		})
	}
}

// buildScreen is one build on a screen of its own, which Enter on a build
// row opens from the CI tab and the Overview's CI widget: the build's row,
// and the build beside it. It has no key or load of its own -- the row is
// the one it was opened from, and the detail is ciDetail's -- and no write.
//
// The row is a snapshot of the one Enter was pressed on: no list is read
// again here, so a refetch that moves the build on (running to finished)
// changes the list it came from and not this row. The detail beside it is
// read by key, and follows the build.
func buildScreen(c *cache, opts Options, b CIBuild) Screen {
	timerOff := opts.RefetchEvery <= 0
	k := ciBuildKey(opts.Org, b.Build)
	return Screen{
		org:      opts.Org,
		Name:     "build",
		Title:    ciTitle(b.Build),
		Columns:  ciColumns,
		rowsFn:   func() []listRow { return ciRows(c, k, []CIBuild{b}, timerOff) },
		onSelect: ciDetail(c, opts),
	}
}

// ciTitle is `<job> #<number>`, each segment of the job made one line, as
// internal/cli's ciPath spells it.
func ciTitle(b ci.Build) string {
	segs := make([]string, len(b.Job))
	for i, s := range b.Job {
		segs[i] = render.Line(s)
	}
	return fmt.Sprintf("%s #%d", strings.Join(segs, "/"), b.Number)
}

func loadCISection(opts Options, s config.Section, k cacheKey) tea.Msg {
	if opts.CIBuilds == nil {
		return loadedMsg{key: k, err: errNoCI}
	}
	builds, err := opts.CIBuilds(context.Background(), s.Limit)
	if err != nil {
		return loadedMsg{key: k, err: err}
	}
	return loadedMsg{key: k, value: builds, org: opts.Org}
}

// dropRunningBuilds is the refetch tick's half for a CI tab: the cached
// detail of every build its list says is running goes, so the tick's reload
// asks for it again if it is on show and the next selection does otherwise. A
// finished build's detail is never touched -- it cannot change. A key in
// flight is not cached, so dropping it is a no-op and its answer still lands.
func (m *model) dropRunningBuilds(org string, k cacheKey) {
	v, _, _ := m.cache.get(k)
	builds, _ := v.([]CIBuild)
	m.dropRunning(org, builds)
}

// dropRunning is dropRunningBuilds over the builds themselves, for a caller
// whose list is not a CI tab's -- the Overview's work report.
func (m *model) dropRunning(org string, builds []CIBuild) {
	for _, b := range builds {
		if b.Build.Running {
			m.cache.drop(ciBuildKey(org, b.Build))
		}
	}
}

// ciRedrawDefault is how often a running row's age is redrawn with the timer
// off: the age is in whole minutes, so a faster tick would draw the same row.
const ciRedrawDefault = time.Minute

// ciRedrawMsg asks for the CI tab on show to be drawn again from the cache.
type ciRedrawMsg struct{}

// armCIRedraw arms the redraw tick when the timer is off and the screen on
// show is a CI tab with a running row, or whenever the Overview or a widget's
// full-screen list is on show, and nothing otherwise. A running row's age is
// computed when its rows are built, which is only on reload, so without this
// "running · just now" would read as live for as long as nobody pressed a
// key; the Overview's clock, its "refreshed" age and its widgets' ages are
// computed when it is drawn, which is only when a message arrives. One chain
// at a time, as refetchTick's: a tick already out is the one that will
// redraw.
func (m *model) armCIRedraw() tea.Cmd {
	if m.ciRedrawArmed || !m.redrawOnShow() {
		return nil
	}
	m.ciRedrawArmed = true
	every := m.opts.ciRedrawEvery
	if every <= 0 {
		every = ciRedrawDefault
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return ciRedrawMsg{} })
}

// redrawCI is one redraw tick: the rows on show are built again from the
// cache, and nothing else -- no fetch, no detail, no throttle budget. That is
// why it does not call reload, whose miss checks may ask for something. The
// chain ends when the running rows are no longer on show; the next reload
// that puts one there arms it again.
func (m *model) redrawCI() tea.Cmd {
	m.ciRedrawArmed = false
	if !m.redrawOnShow() {
		return nil
	}
	if s := m.current(); s != nil && s.rowsFn != nil {
		m.list.Rows = s.rowsFn()
		if n := len(m.list.Rows); m.list.Selected >= n {
			m.list.Selected = maxInt(0, n-1)
		}
	}
	return m.armCIRedraw()
}

// redrawOnShow reports whether the screen on show has something drawn from
// the clock that nothing else would redraw: a CI tab's running rows with the
// timer off, or the Overview or a widget's full-screen list.
//
// The Overview whatever the timer says: its header carries the time of day,
// which a tick every few minutes would leave minutes wrong. The redraw is
// cache-only, so it costs nothing beside the timer's own reads.
func (m *model) redrawOnShow() bool {
	if s := m.current(); s != nil && (s.Name == "overview" || s.Name == "widget") {
		return true
	}
	return m.runningCIOnShow()
}

// runningCIOnShow reports whether the timer is off and the screen on show is
// a CI tab whose cached list has a running build.
func (m *model) runningCIOnShow() bool {
	if m.opts.RefetchEvery > 0 {
		return false
	}
	s := m.current()
	if s == nil || s.Name != "dashboard" {
		return false
	}
	for _, sec := range m.opts.Sections {
		if sec.Role != config.RoleCI || sectionKey(sec).joined != s.Key.joined {
			continue
		}
		v, _, _ := m.cache.get(s.Key)
		builds, _ := v.([]CIBuild)
		for _, b := range builds {
			if b.Build.Running {
				return true
			}
		}
	}
	return false
}
