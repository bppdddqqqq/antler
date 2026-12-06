package cli

import (
	"context"
	"fmt"
	"slices"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// deriveSections is the tabs antler tui builds from what an organisation
// already knows, with no tui.sections needed: its issues project's issue
// list, one tab of open pull requests per remembered repository, and a CI
// tab. from is the organisation they read, "" for the acting one.
//
// They are ordinary sections, so they go through planBoardAs like any other
// and are dropped there, never refused, when the organisation cannot answer
// one. A role the organisation does not fill derives no tab and says
// nothing: that is a configuration without it, not a fault.
//
// slot is the organisation's Jira boards, already read (jiraBoardSlotFor):
// with tabs, one board tab each, in rank order, takes the issue list's place;
// without, the issue list stays. Its note, if any, goes under `?`.
//
// Every other value here is configuration -- a project key, a repository
// name -- so deriving costs no request.
func deriveSections(ot orgTUI, from string, slot jiraBoardSlot) ([]config.Section, []tui.DroppedSection) {
	var out []config.Section
	var notes []tui.DroppedSection
	if ot.issues != nil {
		if p := ot.opts.JiraProject; p != "" {
			if len(slot.Tabs) > 0 {
				for _, ref := range slot.Tabs {
					out = append(out, tui.JiraBoardSection(ref, from))
				}
			} else {
				out = append(out, config.Section{Title: p, Role: config.RoleIssues, From: from,
					Issues: config.IssuesSection{Project: p}})
			}
			if slot.Note != "" {
				// Titleless: it is about the slot, not a tab that is missing.
				notes = append(notes, tui.DroppedSection{Note: slot.Note})
			}
		} else {
			// No title, because there is no tab: runTUI puts a titleless
			// note under `?` rather than on the tab row, which would
			// announce a tab that never existed.
			notes = append(notes, tui.DroppedSection{Note: noIssuesProjectNote(from)})
		}
	}
	// A repo tab is titled by the repo's slug, which is what a person calls
	// it -- unless two remembered repos share one, when neither slug says
	// which is which and both take their full names.
	slugs := make([]string, len(ot.repoNames))
	for i := range ot.repoNames {
		if i < len(ot.opts.Repos) {
			slugs[i] = ot.opts.Repos[i].Slug()
		}
	}
	for i, name := range ot.repoNames {
		title := slugs[i]
		if title == "" || countOf(slugs, title) > 1 {
			title = name
		}
		if title == "" {
			continue
		}
		out = append(out, config.Section{Title: title, Role: config.RoleCode, From: from,
			Code: config.CodeSection{Repos: []string{name}, State: "open"}})
	}
	ciTab := config.Section{Title: "CI", Role: config.RoleCI, From: from}
	switch {
	case ot.opts.CIBuilds != nil:
		out = append(out, ciTab)
	case ot.ciNote != "":
		// The note can carry an error's text, and an error can carry a
		// server's: one line of it, so it cannot forge a line of `?`.
		notes = append(notes, dropped(ciTab, derivedDroppedNote(ciTab, render.Line(ot.ciNote))))
	}
	return out, notes
}

func countOf(ss []string, s string) int {
	n := 0
	for _, x := range ss {
		if x == s {
			n++
		}
	}
	return n
}

// derivedDroppedNote is what a person is told about a derived tab that is
// not on the board. It says nothing about writing
// the tab down: nobody wrote it, and a hand-written section never replaces
// a derived tab.
//
// Another organisation's tab names that organisation: on a board binding
// several, "this organisation" reads as the acting one, which is not the one
// that cannot answer.
func derivedDroppedNote(s config.Section, why string) string {
	org := "this organisation"
	if s.From != "" {
		org = "organisation " + config.ShowValue(s.From)
	}
	return fmt.Sprintf("note: the %q tab antler derives from this project is not on this board: it needs %s.\n"+
		"  It comes back on its own once %s can answer it -- see docs/configuration.md.", s.Title, why, org)
}

// noIssuesProjectNote is why an organisation whose issues role names no
// project derives no issue-list tab: without one, the tab would list every
// issue the server holds under a title claiming a project.
func noIssuesProjectNote(from string) string {
	role := "the issues role"
	if from != "" {
		role = "organisation " + config.ShowValue(from) + "'s issues role"
	}
	return fmt.Sprintf("note: antler derives no issue-list tab: %s names no project here, "+
		"so there is no project's issue list to show.", role)
}

// applyHide is sections without every tab tui.hide names, by the label the
// tab bar draws: its title, or "Title @org" for another organisation's. One
// entry leaves out every tab with that label -- a hand-written section and a
// derived tab sharing a title both go.
//
// A dropped tab is a tab here too: an entry naming one leaves it off the tab
// row and out of `?`, since "not shown: X" about a tab the person asked not to
// see would only repeat their own choice back to them. A titleless note is
// no tab and no entry can name it.
//
// An entry naming no tab, kept or dropped, is a note rather than a refusal,
// because derived titles come from the configuration and change under the
// person; it goes under `?`, not on the tab row, which would announce a tab
// that never existed.
func applyHide(sections []config.Section, dropped []tui.DroppedSection, hide []string) (
	kept []config.Section, keptDropped []tui.DroppedSection, notes []string) {
	for _, s := range sections {
		if !slices.Contains(hide, sectionLabel(s)) {
			kept = append(kept, s)
		}
	}
	for _, d := range dropped {
		if d.Title == "" || !slices.Contains(hide, d.Title) {
			keptDropped = append(keptDropped, d)
		}
	}
	for _, h := range hide {
		named := slices.ContainsFunc(sections, func(s config.Section) bool { return sectionLabel(s) == h }) ||
			slices.ContainsFunc(dropped, func(d tui.DroppedSection) bool { return d.Title != "" && d.Title == h })
		if !named {
			notes = append(notes, fmt.Sprintf("note: tui.hide names %q, which is no tab on this board.", h))
		}
	}
	return kept, keptDropped, notes
}

// boardSlot asks the organisation's board slot, or answers none.
func (ot orgTUI) boardSlot(ctx context.Context) jiraBoardSlot {
	if ot.jiraBoardSlot == nil {
		return jiraBoardSlot{}
	}
	return ot.jiraBoardSlot(ctx)
}

// tuiDerivedBoard is the whole board: the declared one planBoard has already
// accepted, with the derived tabs of the acting organisation and of every
// other bound one put where they go, and tui.hide applied last.
//
// It runs only after planBoard has accepted the declared board, so a
// refusal there still comes before any other organisation is opened for its
// derived tabs -- and before any credential of one is read, or any board
// request is sent for the slot. The slot is read here, before the alt
// screen, because tui.hide names a board tab by its server name, so the
// names must be known when applyHide runs. Another bound
// organisation that cannot be opened costs its derived tabs and a note,
// never the program: nobody asked for those tabs by name.
//
// The Overview is first and is never planned: it is not a section anybody can
// declare (ValidateSections refuses its role), and tui.OverviewSection mints it.
// The derived tabs follow it and the declared sections come last, so an empty
// declared list is the Overview and the derived tabs.
//
// Derivation notes for a tab go to dropped, for the tab row to name; one
// naming no tab, and every tui.hide entry naming none, goes to the board
// notes under `?`.
func (e *Env) tuiDerivedBoard(acting orgTUI, bo *boardOrgs, planned []config.Section, dropped []tui.DroppedSection) ([]config.Section, []tui.DroppedSection, []string, error) {
	// One deadline for every organisation's board slot, so the program
	// starts within it however many organisations the project binds and
	// however slowly their boards answer.
	ctx, cancel := context.WithTimeout(context.Background(), jiraBoardSlotDeadline)
	defer cancel()
	derived, derivedNotes := deriveSections(acting, "", acting.boardSlot(ctx))
	var boardNotes []string
	if r := e.Cfg.Resolution; r != nil {
		for _, o := range r.Bound {
			if o == r.Org {
				continue
			}
			ot, err := bo.open(o)
			if err != nil {
				boardNotes = append(boardNotes, render.Line(fmt.Sprintf("antler tui cannot open organisation %s's tabs: %v",
					config.ShowValue(o), err)))
				continue
			}
			d, n := deriveSections(ot, o, ot.boardSlot(ctx))
			derived, derivedNotes = append(derived, d...), append(derivedNotes, n...)
		}
	}
	orgs, byOrg := bo.maps()
	plannedDerived, derivedDropped, err := planBoardAs(derived, originDerived, acting.feat, byOrg, orgs)
	if err != nil {
		// Unreachable by construction -- a derived tab is dropped, never
		// refused -- and refused rather than started if it ever is not.
		return nil, nil, nil, err
	}
	sections := append([]config.Section{tui.OverviewSection()}, plannedDerived...)
	sections = append(sections, planned...)
	dropped = append(slices.Clone(dropped), derivedDropped...)
	for _, n := range derivedNotes {
		if n.Title == "" {
			boardNotes = append(boardNotes, n.Note)
			continue
		}
		dropped = append(dropped, n)
	}
	sections, dropped, hideNotes := applyHide(sections, dropped, e.Cfg.Hide())
	return sections, dropped, append(boardNotes, hideNotes...), nil
}
