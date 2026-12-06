package tui

import (
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// noOrgOptions is the refusal for a row whose organisation this antler tui
// holds no Options for. It is said rather than answered for the root,
// because the root's answer would name another organisation's entity
// (ruling 19).
//
// It and its two siblings below are one sentence about three subjects, and
// share their middle with planBoard's refusal of the same condition in
// internal/cli ("and antler tui holds no adapters for it"), which is said
// before the program starts and so offers no restart. Each is defence while
// internal/cli builds Orgs: none is reachable through it.
const noOrgOptions = "this row is organisation %s's, and antler tui holds no adapters for it; restart antler tui with --for %s to reach it"

// noOrgSection refuses a whole section's load, which is not a row: the
// sentence planBoard says for the same section, with the way out.
const noOrgSection = "tui section %q reads from organisation %s, and antler tui holds no adapters for it; restart antler tui with --for %s to reach it"

// noOrgWrite refuses a write spec stamped with an organisation that has no
// Options, before a modal opens or after it confirmed: a spec, not a row.
const noOrgWrite = "this write is for organisation %s, and antler tui holds no adapters for it; restart antler tui with --for %s to reach it"

// scopedKey is the only way a key below the dashboard is minted. The acting
// organisation's keys are exactly what they were before organisations could
// be more than one -- org is "" for it -- so a single-organisation session
// caches byte-identically; another organisation's keys lead with ("org", name),
// because two organisations can each have a PROJ/repo-one#823 and they are not
// the same pull request (#45's rule for a login, applied to every entity).
func scopedKey(org string, parts ...string) cacheKey { return key(scopedParts(org, parts...)...) }

// scopedParts is scopedKey's parts, for dropPrefix: an invalidation prefix
// that is not scoped would drop the acting organisation's lists for a write
// on another organisation's row, and leave that organisation's stale.
func scopedParts(org string, parts ...string) []string {
	if org == "" {
		return parts
	}
	return append([]string{"org", org}, parts...)
}

// meKeyFor is where an organisation's own login for the viewer is cached. A
// login is never a key on its own (#45): the same person is a different
// account on each organisation's code host, so a foreign section's badges
// must read that organisation's login and not the acting one's.
func meKeyFor(org string) cacheKey { return scopedKey(org, "me") }

// forOrg is the Options a screen, row or write of organisation org runs
// with. It is answered on the ROOT (Org "") only: "" is the root, and
// another name is its entry in Orgs, which internal/cli built once before the
// program started. Every SESSION field is taken from the root: --read-only,
// the editor and the theme belong to the person at the keyboard, never to
// whichever organisation's row is under the cursor.
// TestForOrgTakesEachFieldFromTheSideItsScopeNames walks every field.
//
// On an entry, forOrg answers for that entry's own name and nothing else --
// "" included -- so a foreign closure can never be handed itself in the
// root's place (ruling 20).
func (o Options) forOrg(org string) (Options, bool) {
	if o.Org != "" {
		return o, org == o.Org
	}
	if org == "" {
		return o, true
	}
	f, ok := o.Orgs[org]
	if !ok {
		return Options{}, false
	}
	f.Org = org
	f.Stdout, f.Stdin, f.HistoryLines, f.ActivityLine = o.Stdout, o.Stdin, o.HistoryLines, o.ActivityLine
	f.ReadOnly, f.QuoteContext, f.Drafts = o.ReadOnly, o.QuoteContext, o.Drafts
	f.editorFn, f.copyFn, f.openFn, f.selectDebounce = o.editorFn, o.copyFn, o.openFn, o.selectDebounce
	f.ciRedrawEvery = o.ciRedrawEvery
	f.JiraSorts, f.CQL, f.Sections, f.Notifications, f.Dropped = o.JiraSorts, o.CQL, o.Sections, o.Notifications, o.Dropped
	f.BoardNotes = o.BoardNotes
	f.RefetchEvery, f.Mouse, f.Theme, f.Open, f.Orgs = o.RefetchEvery, o.Mouse, o.Theme, o.Open, o.Orgs
	f.Narrowed, f.ProjectName = o.Narrowed, o.ProjectName
	f.Replaying, f.Recording = o.Replaying, o.Recording
	return f, true
}

// rowOrg is whose row is under the cursor: its payload's own organisation (a
// notifications row), else the screen's.
func (m *model) rowOrg() string {
	if org := orgOfPayload(m.list.current()); org != "" {
		return org
	}
	if s := m.current(); s != nil {
		return s.org
	}
	return ""
}

// rowOptions is the Options the row under the cursor belongs to. It never
// falls back to the root for a row that is another organisation's: a read
// answered by the wrong organisation names the wrong entity as surely as a
// write does (ruling 19). On false, the caller says noOrgOptions and does
// nothing.
func (m *model) rowOptions() (Options, bool) { return m.opts.forOrg(m.rowOrg()) }

// refuseRow sets the status to the noOrgOptions refusal for the row under the
// cursor -- the one sentence every caller of rowOptions says on false.
func (m *model) refuseRow() {
	org := m.rowOrg()
	m.status = fmt.Sprintf(noOrgOptions, shownOrg(org), shownOrg(org))
}

// orgOfPayload is a payload's own organisation, "" when it carries none.
// Only a row on a list where several organisations' rows share a screen sets
// one: a notifications row, and an Overview widget's.
func orgOfPayload(p any) string {
	switch v := p.(type) {
	case sectionPR:
		return v.Org
	case issuePick:
		return v.Org
	case CIBuild:
		return v.Org
	}
	return ""
}

// withFor is the command handed over for a row: unchanged for the acting
// organisation, and narrowed to the row's organisation otherwise, so pasting
// it reaches the entity the row shows (ruling 18).
func withFor(cmd, org string) string {
	if cmd == "" || org == "" {
		return cmd
	}
	return cmd + " --for " + org
}

// handOverFor is the organisation a command handed over from a row of o must
// name: the row's own when it is another organisation's, and the narrowed one
// when it is the root's in a run --for narrowed, since a shell in the same
// clone acts as the primary and would reach the primary's entity of the same
// number. It is "" only for the acting organisation's rows in an unnarrowed
// run, whose bytes therefore never move.
func handOverFor(o Options) string {
	if o.Org != "" {
		return o.Org
	}
	return o.Narrowed
}

// shownOrg is an organisation as every refusal here names it: the way
// planBoard names it before the program starts (config.ShowValue), so a
// name holding a character that could disguise the line is quoted, and the
// same organisation reads the same in both places.
func shownOrg(org string) string { return config.ShowValue(org) }
