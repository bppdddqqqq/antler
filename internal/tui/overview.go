package tui

import (
	"context"
	"fmt"
	"sort"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

// The Overview (Plan 3): tab 0, what needs the person now, across every
// organisation the project binds. This file is its data -- the role, the two
// per-organisation seams' reports, their keys and their loads. The widgets
// that draw it are pure functions of the cache.
//
// The role is declared HERE and not in pkg/config, as RoleCI's reasoning
// would suggest, so that a hand-written tui.sections cannot name it:
// config.ValidateSections refuses "overview" with its unknown-role sentence,
// and the only way to get the section is OverviewSection().
//
// Each organisation has two keys, one per seam, rather than one: Needs is
// `antler log`'s scan, the costlier read, and its failure must not blank My
// PRs. A failure INSIDE Work (issues, PRs or CI) is a field of the report, so
// it costs that widget only, as `antler status`'s per-section errors do.

const roleOverview config.Role = "overview"

// OverviewSection is the Overview tab, for internal/cli to put first on the
// board. It is the only way to mint the role.
func OverviewSection() config.Section {
	return config.Section{Title: "Overview", Role: roleOverview}
}

// OverviewWork is one organisation's My PRs, My issues and CI, judged in
// internal/cli. Each part carries its own error, so one failing read costs one
// widget.
type OverviewWork struct {
	PRs       []OverviewPR
	PRsErr    string
	Issues    []tracker.Issue // in the order internal/cli chose
	IssuesErr string
	Builds    []OverviewBuild
	BuildsErr string
}

// OverviewPR is one of the person's open pull requests, with its approvals and
// CI state already worded by internal/cli.
type OverviewPR struct {
	Repo      forge.RepoRef
	PR        forge.PullRequest
	Approvals string // "2/3 ✓"; "" with no reviewers
	NeedsWork bool
	CI        string // "passed" | "failed" | "running" | ""
}

// OverviewBuild is a build the CI widget lists, and what it was built for.
type OverviewBuild struct {
	CIBuild
	Subject string // "PR #812", or the main branch's name
}

// overviewNeedsKey and overviewWorkKey are where an organisation's two
// Overview reads are cached. Scoped like every other key, so two
// organisations' answers never share an entry.
func overviewNeedsKey(org string) cacheKey { return scopedKey(org, "overview", "needs") }
func overviewWorkKey(org string) cacheKey  { return scopedKey(org, "overview", "work") }

// overviewOrgs is every organisation the Overview reads: the acting one first,
// then the bound ones by name, so rows of another organisation always follow
// the acting one's in the same order.
func overviewOrgs(root Options) []string {
	names := make([]string, 0, len(root.Orgs))
	for name := range root.Orgs {
		names = append(names, name)
	}
	sort.Strings(names)
	return append([]string{""}, names...)
}

// overviewLoads is one load per seam an organisation fills. A nil seam adds
// nothing: that organisation has no part in that widget, which is not an error.
//
// Each run closes over that organisation's Options, never over the model: it
// runs on a model bubbletea is about to copy.
func overviewLoads(root Options) detailFetch {
	var out detailFetch
	for _, org := range overviewOrgs(root) {
		opts, ok := root.forOrg(org)
		if !ok {
			continue
		}
		if needs := opts.OverviewNeeds; needs != nil {
			k := overviewNeedsKey(org)
			out = append(out, detailLoad{key: k, run: func(ctx context.Context) tea.Msg {
				rep, err := needs(ctx)
				if err != nil {
					return loadedMsg{key: k, err: err, org: org}
				}
				return loadedMsg{key: k, value: rep, org: org}
			}})
		}
		if work := opts.OverviewWork; work != nil {
			k := overviewWorkKey(org)
			out = append(out, detailLoad{key: k, run: func(ctx context.Context) tea.Msg {
				w, err := work(ctx)
				if err != nil {
					return loadedMsg{key: k, err: err, org: org}
				}
				// Each PR's overview, from the answer that listed it, as a
				// code section's load seeds them (see prSeeds).
				var seed []seeded
				for _, p := range w.PRs {
					seed = append(seed, prSeeds(org, p.Repo, []forge.PullRequest{p.PR})...)
				}
				return loadedMsg{key: k, value: w, seed: seed, org: org}
			}})
		}
	}
	return out
}

// overviewScreen is the Overview tab's bottom screen. It has no Key and no
// rows of its own: what it shows is read from its loads, and its org is ""
// because each row carries its own.
func overviewScreen(_ *cache, root Options) Screen {
	return Screen{
		// The root's, which is "": the Overview is the board's, and each row
		// it draws carries its own organisation.
		org:   root.Org,
		Name:  "overview",
		Title: "Overview",
		loads: overviewLoads(root),
	}
}

// onOverview reports whether the Overview is the screen on show.
func (m *model) onOverview() bool {
	s := m.current()
	return s != nil && s.Name == "overview"
}

// isOverviewKey reports whether k is one of the Overview's own keys. Matched
// by key rather than through overviewLoad: it is asked of every message that
// lands, and building the loads' closures for each would be work for nothing.
func (m *model) isOverviewKey(k cacheKey) bool {
	for _, org := range overviewOrgs(m.opts) {
		opts, ok := m.opts.forOrg(org)
		if !ok {
			continue
		}
		if (opts.OverviewNeeds != nil && k == overviewNeedsKey(org)) || (opts.OverviewWork != nil && k == overviewWorkKey(org)) {
			return true
		}
	}
	return false
}

// overviewLoad is the Overview's load for k, if k is one of its keys.
func (m *model) overviewLoad(k cacheKey) (detailLoad, bool) {
	for _, l := range overviewLoads(m.opts) {
		if l.key == k {
			return l, true
		}
	}
	return detailLoad{}, false
}

// overviewCount is the Overview tab's count: what needs the person, across
// every organisation. The three answers mean what a section's do -- "…" not
// fetched, "(!)" failed -- except that one organisation failing while another
// landed still counts the landed rows: the widget says which one failed. With
// no organisation reading Needs you there is nothing to count and nothing on
// its way, so there is no count at all rather than a "…" that never lands.
func overviewCount(c *cache, root Options) string {
	landed, failed, n, reads := 0, 0, 0, 0
	for _, org := range overviewOrgs(root) {
		if o, ok := root.forOrg(org); !ok || o.OverviewNeeds == nil {
			continue
		}
		reads++
		v, _, ok := c.get(overviewNeedsKey(org))
		if !ok {
			continue
		}
		landed++
		rep, isRep := v.(NotificationReport)
		if !isRep {
			failed++
			continue
		}
		for _, r := range rep.Rows {
			if r.Needs != "" {
				n++
			}
		}
	}
	switch {
	case reads == 0:
		return ""
	case landed == 0:
		return notFetched
	case failed == landed:
		return "(!)"
	}
	return fmt.Sprintf("(%d)", n)
}

// tabCount is what tab s says about itself on the tab row.
func (m *model) tabCount(s config.Section) string {
	if s.Role == roleOverview {
		return overviewCount(m.cache, m.opts)
	}
	return sectionCount(m.cache, s)
}

// describeOverview keeps the status line in step with the Overview, or a
// widget's full-screen list, while it is on show and k -- the key that just
// landed -- is one of theirs. Their keys land through the background-section
// arm, which leaves the status line alone because a background key is not
// what a person is looking at -- but the Overview's keys are exactly that
// when it is on show. Any other key landing is not, and must not replace
// what the status line is saying: a refusal ("the overview is for looking")
// would vanish under an unrelated tab's answer.
func (m *model) describeOverview(k cacheKey) {
	if !m.isOverviewKey(k) {
		return
	}
	if s := m.current(); s != nil && (s.Name == "overview" || s.Name == "widget") {
		m.status = m.describe()
	}
}

// ciBuilds is the report's builds without what they were built for, for the
// freshness rules a CI tab's list already goes through.
func (w OverviewWork) ciBuilds() []CIBuild {
	out := make([]CIBuild, len(w.Builds))
	for i, b := range w.Builds {
		out[i] = b.CIBuild
	}
	return out
}
