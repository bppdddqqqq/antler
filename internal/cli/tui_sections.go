package cli

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/bppdddqqqq/antler/internal/tui"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// sectionFeatures is what this organisation's own adapters declare, in the
// shape the section check needs it.
//
// A role with no adapter is ABSENT rather than featureless, and those are two
// different refusals: "this organisation fills no wiki role" sends a person to
// their profile, "this wiki has no structured query" sends them to their
// section. Nil pointers rather than a bool beside a value, so the two cannot be
// confused at the call site.
//
// code became a *forge.Capabilities when the reviewer filters gained declared
// capabilities. It was a bare bool while no code field needed one, which is the
// same gap config.Section.RawQuery had on the other side of the seam.
//
// issuesNoProject is the issues adapter's own refusal of a search naming no
// project -- tracker.ProjectDefaulter's answer, asked once at load -- or nil
// when such a search is answerable. It is an error rather than a bool so the
// refusal a person reads at load is the sentence the adapter would give at
// fetch, not a second spelling of it (#151).
//
// notifications is what a notifications section needs and this organisation
// lacks, as a phrase that completes "it needs ...", or nil when one can be
// answered (#127). An error rather than a capability for the reason
// issuesNoProject is one: it is not a feature any single adapter declares, but
// a fact about two of them together -- see notificationsNeed.
type sectionFeatures struct {
	issues          *tracker.Capabilities
	wiki            *wiki.Capabilities
	code            *forge.Capabilities
	issuesNoProject error
	notifications   error
	// unopened is each filled role whose source could not be opened, with
	// why (tuiAdapterSet). A section reading one is dropped with that
	// reason, written or derived: the board is not wrong, the source is, and
	// one source nothing serves must not stop the program (parked from P3-B).
	unopened map[config.Role]string
}

// unopenedOf is the first of roles that could not be opened, and why.
func (f sectionFeatures) unopenedOf(roles ...config.Role) (string, config.Role) {
	for _, r := range roles {
		if why := f.unopened[r]; why != "" {
			return why, r
		}
	}
	return "", ""
}

// unopenedNote is the `?` line for a section dropped because the role it
// reads could not be opened: which section, and the command line's own words
// for why.
func unopenedNote(s config.Section, why string) string {
	return fmt.Sprintf("note: the %q tab is not on this board: the %s role's source cannot be opened: %s\n"+
		"  It comes back once that source opens -- check it with: antler context", s.Title, s.Role, why)
}

// fills reports whether an adapter fills role: the three a section of that
// role reads from. Any other role -- notifications, composed from two of
// them -- has its own check.
func (f sectionFeatures) fills(role config.Role) bool {
	switch role {
	case config.RoleIssues:
		return f.issues != nil
	case config.RoleCode:
		return f.code != nil
	case config.RoleWiki:
		return f.wiki != nil
	}
	return true
}

// can reports whether the adapter filling role declares feature.
//
// A nil capability answers FALSE rather than being dereferenced. Can has a
// value receiver in all three packages, so a nil pointer here is a panic, and
// the one function whose job is to refuse cleanly must not be the one that
// crashes. It is written as a nil test rather than as three extra refusal
// branches because a refusal nothing can trigger is worse than no refusal --
// an absent role falls through to the ordinary feature message, and
// planSectionsAs's own better-worded refusal of an unfilled role (fills)
// runs first.
func (f sectionFeatures) can(role config.Role, feature string) bool {
	switch role {
	case config.RoleIssues:
		// A section's raw query is its `jql` key, and JQL is what it is sent
		// as -- so it needs a tracker speaking JQL, not merely one with a
		// language of its own (#162).
		if feature == tracker.FeatureRawQuery {
			return f.issues != nil && f.issues.Speaks(tracker.LanguageJQL)
		}
		return f.issues != nil && f.issues.Can(feature)
	case config.RoleCode:
		return f.code != nil && f.code.Can(feature)
	case config.RoleWiki:
		return f.wiki != nil && f.wiki.Can(feature)
	}
	return false
}

// planSections decides what the dashboard is actually made of, before the
// program starts.
//
// It answers two questions that used to be one.
//
// **Can this section be expressed at all** is D5, and it is answered here for
// every capability-bearing descriptor field rather than for the two raw
// queries alone. That widening is the gap this closes: code.reviewerMine was
// accepted at load and refused by all three adapters at fetch, which is the
// exact shape D5 argues against, reached by a field added after D5 was
// written.
//
// **What to do about one that cannot** depends on where it came from:
//
//   - A section the USER wrote down is refused, by its own title, and antler tui
//     does not start. They asked for something this organisation cannot answer
//     and are told which section and which field.
//   - A DERIVED tab (planSectionsAs, originDerived) is dropped, with a note,
//     and the program starts. Refusing there would make antler tui unusable
//     for a tab nobody asked for. The empty tab D5 was written against is a
//     bad outcome; a tool that will not start is a worse one.
//
// The refusal names the title because a title is the only handle a person has
// on one entry of a list.
//
// One check is not a capability and is applied the same two ways: an issues
// section naming no project, on a tracker that searches one project and
// cannot pick it (sectionFeatures.issuesNoProject, #151). Its drop note
// differs, because naming a project is a remedy the person has.
//
// Every role is checked for "is this role filled at all", before any feature
// is: a section for an unfilled role is refused by its title -- or, derived,
// dropped -- rather than kept. Only the wiki role was checked once, because
// runTUI refused an acting organisation with no code or no issues role before
// planning; since E4 it starts with the roles it fills, and a code section
// stating no capability-bearing field would otherwise pass every check below
// and reach the program as a tab that fails on its first load. A `from`
// section's role is refused earlier, by planBoard, naming that organisation,
// and such a section never reaches this function.
//
// A dropped section comes back as its title beside its note, because the TUI
// draws both: the title on the tab row, where there is room for nothing more,
// and the note under `?`.
func planSections(sections []config.Section, f sectionFeatures) ([]config.Section, []tui.DroppedSection, error) {
	return planSectionsAs(sections, originDeclared, f)
}

// sectionOrigin is where a section on the board came from, which decides
// what happens to one this organisation cannot answer: a declared one is
// refused by title, and a derived one is dropped with a note.
type sectionOrigin int

const (
	// originDeclared is a section somebody wrote into tui.sections.
	originDeclared sectionOrigin = iota
	// originDerived is a tab antler derives from the project itself (see
	// deriveSections). Nobody asked for it by name, so it is dropped with a
	// note, never refused.
	originDerived
)

// planSectionsAs is planSections with the origin stated rather than read
// from a bool, so a derived tab can be dropped with its own note.
//
// A derived CI section is kept without planning: ValidateSections refuses
// role ci because tui.sections cannot ask for it, and deriveSections only
// builds one once tuiCISeams has already answered every question this
// function would ask.
func planSectionsAs(sections []config.Section, origin sectionOrigin, f sectionFeatures) ([]config.Section, []tui.DroppedSection, error) {
	if origin == originDerived && len(sections) > 1 {
		// One at a time, so a CI section keeps its place without passing
		// through ValidateSections below.
		var keep []config.Section
		var notes []tui.DroppedSection
		for _, s := range sections {
			k, d, err := planSectionsAs([]config.Section{s}, origin, f)
			if err != nil {
				return nil, nil, err
			}
			keep, notes = append(keep, k...), append(notes, d...)
		}
		return keep, notes, nil
	}
	// A derived board tab likewise: ValidateSections refuses its role (only
	// tui.JiraBoardSection mints one), and deriveSections builds one only
	// from a board the organisation's own board seam already listed.
	if origin == originDerived && len(sections) == 1 && (sections[0].Role == config.RoleCI || sections[0].Role == tui.RoleJiraBoard) {
		return sections, nil, nil
	}
	defaulted := origin == originDerived
	drop := func(s config.Section, why string) tui.DroppedSection {
		return dropped(s, derivedDroppedNote(s, why))
	}
	if err := config.ValidateSections(sections); err != nil {
		return nil, nil, err
	}
	keep := make([]config.Section, 0, len(sections))
	var notes []tui.DroppedSection
	for _, s := range sections {
		// A notifications section states no field, so nothing below has
		// anything to check on it; what it needs is the two roles antler log
		// reads, able to answer antler log's own questions. Checked here, at
		// load, for the reason every other capability is: a tab that launches
		// and then refuses is the shape planSections exists to prevent.
		if s.Role == config.RoleNotifications {
			// It reads the code and issues roles, so one of those that could
			// not be opened costs it as it costs their own sections.
			if f.notifications != nil {
				if why, role := f.unopenedOf(config.RoleCode, config.RoleIssues); why != "" {
					ns := s
					ns.Role = role
					notes = append(notes, dropped(s, unopenedNote(ns, why)))
					continue
				}
			}
			if f.notifications != nil {
				if defaulted {
					notes = append(notes, drop(s, f.notifications.Error()))
					continue
				}
				return nil, nil, fmt.Errorf("tui section %q is a notifications section, which needs %v.\n"+
					"  Drop the section", s.Title, f.notifications)
			}
			keep = append(keep, s)
			continue
		}
		if why := f.unopened[s.Role]; why != "" {
			notes = append(notes, dropped(s, unopenedNote(s, why)))
			continue
		}
		if !f.fills(s.Role) {
			if defaulted {
				notes = append(notes, drop(s, fmt.Sprintf("the %s role, which this organisation does not fill", s.Role)))
				continue
			}
			return nil, nil, unfilledSectionRoleErr(s)
		}
		missing := ""
		for _, rf := range s.RequiredFeatures() {
			if !f.can(s.Role, rf.Feature) {
				missing = rf.Field
				break
			}
		}
		if missing == "" {
			// #151: an issues section naming no project, on a tracker that
			// searches one project and cannot pick it. Not a capability --
			// the same tracker answers the same section once it names a
			// project -- so the drop note says that instead of the generic
			// "refused by title", which here would be untrue.
			if s.Role == config.RoleIssues && s.Issues.Project == "" && f.issuesNoProject != nil {
				if defaulted {
					notes = append(notes, dropped(s, noProjectDerivedNote(s, f.issuesNoProject)))
					continue
				}
				return nil, nil, fmt.Errorf("tui section %q states no %q, and this organisation's issues source "+
					"cannot choose one: %v.\n  Name one of its projects in the section", s.Title, "issues.project", f.issuesNoProject)
			}
			// Last, so a section the source cannot answer at all is told
			// that first, rather than to drop an ORDER BY and then be
			// refused for the field it sat in.
			if err := sectionOrderByErr(s); err != nil {
				return nil, nil, err
			}
			keep = append(keep, s)
			continue
		}
		if defaulted {
			notes = append(notes, drop(s, fmt.Sprintf("%q, which this organisation's %s source does not support", missing, s.Role)))
			continue
		}
		return nil, nil, fmt.Errorf("tui section %q states %q, which this organisation's %s source does not support.\n"+
			"  Express the section with fields this source has, or drop the section",
			s.Title, missing, s.Role)
	}
	return keep, notes, nil
}

// sectionOrderByErr refuses, by title, a raw query that carries its own ORDER
// BY where the section combines it with other fields (#164).
//
// Combined, the raw query is wrapped rather than sent: an issues section's jql
// becomes `(<jql>) AND <the mirrored command's query> ORDER BY updated DESC`,
// and a wiki section's cql becomes `space = "X" AND (<cql>)`. An ORDER BY
// inside those parentheses is invalid JQL and CQL alike, so the section used
// to start and then fail its own tab with the server's parse error -- the
// accepted-at-load, refused-at-fetch shape planSections exists to prevent.
// Refused rather than split off and re-appended: a section's sort would then
// quietly replace the one its tab is built on, and a raw query stated alone
// is still sent verbatim with its ORDER BY, which is where one belongs.
//
// Structural, so it applies to a shipped section as to one the user wrote;
// TestNoShippedSectionCarriesACombinedOrderBy keeps the first case empty. It
// runs after the capability checks, so a section is told first about a field
// its source cannot answer at all. The
// cql is read AFTER pkgclient.CQLQuery, the rule sectionCQL sends it through: bare words
// become a quoted text search, which cannot carry a clause at all.
func sectionOrderByErr(s config.Section) error {
	var field, q string
	switch {
	case s.Role == config.RoleIssues && s.Issues.JQL != "" && jqlIsNarrowed(s.Issues):
		field, q = "issues.jql", s.Issues.JQL
	case s.Role == config.RoleWiki && s.Wiki.CQL != "" && s.Wiki.Space != "":
		field, q = "wiki.cql", pkgclient.CQLQuery(s.Wiki.CQL)
	default:
		return nil
	}
	if !hasOrderBy(q) {
		return nil
	}
	return fmt.Errorf("tui section %q states %q with its own ORDER BY beside other fields, which narrow it "+
		"as a parenthesised clause that cannot hold one.\n  Drop the ORDER BY, or state %q on its own",
		s.Title, field, field)
}

// jqlIsNarrowed reports whether an issues section states any field beside its
// jql, which is when sectionIssueQuery wraps the jql rather than sending it.
// One predicate for both, so the builder and sectionOrderByErr cannot come to
// disagree about when that happens.
func jqlIsNarrowed(is config.IssuesSection) bool {
	return is.Mine || is.Project != "" || is.Sprint || is.Assignee != ""
}

// orderByClause is JQL's and CQL's sort clause; both are case-insensitive.
var orderByClause = regexp.MustCompile(`(?i)\border\s+by\b`)

// hasOrderBy reports whether a JQL or CQL query carries an ORDER BY outside
// its quoted strings -- `text ~ "order by"` searches for the words and sorts
// nothing.
func hasOrderBy(q string) bool {
	var b strings.Builder
	var quote rune
	escaped := false
	for _, r := range q {
		switch {
		case quote == 0 && (r == '"' || r == '\''):
			quote = r
			b.WriteRune(' ')
		case quote == 0:
			b.WriteRune(r)
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case r == quote:
			quote = 0
		}
	}
	return orderByClause.MatchString(b.String())
}

// notificationsNeed is what a notifications section needs and this
// organisation's adapters lack, phrased to complete "it needs ...", or nil when
// the section can be answered.
//
// Two needs, each measured against what antler log itself does:
//
//   - A code host implementing forge.ActivityReader. Here the section is
//     STRICTER than the command, deliberately: without a feed antler log falls
//     back to each pull request's own updated stamp, and Bitbucket's -- the one
//     code host measured -- is not bumped by a comment or a verdict (#91). A
//     host nobody has measured might be wrong the same way, and a
//     notifications tab that quietly misses a comment is the silently wrong
//     list this section must not be. Refused by name instead; it comes back
//     on its own the day that adapter reads a feed.
//   - An issues role. antler log finds your issues in each tracker's own
//     terms (pkg/client's MineFilter), so any tracker will do -- but one must be there.
//
// Both are local -- a type assertion and a nil check -- so the check costs
// no request.
func notificationsNeed(code forge.Code, issues tracker.Issues) error {
	if code == nil {
		return fmt.Errorf("the %s role, which this organisation does not fill", config.RoleCode)
	}
	if !hasActivityFeed(code) {
		return fmt.Errorf("a code host whose activity feed antler can read, and this organisation's has none -- " +
			"without one, a comment or a verdict on a pull request cannot be told from silence")
	}
	if issues == nil {
		return fmt.Errorf("the %s role, which this organisation does not fill", config.RoleIssues)
	}
	return nil
}

// dropped is s beside its note, titled by the label the tab bar would have
// drawn it under -- "Title @org" for another organisation's -- so the tab
// row and tui.hide name a dropped tab as they would a kept one. Only a
// derived tab can be dropped with a from: a declared one is refused.
func dropped(s config.Section, note string) tui.DroppedSection {
	return tui.DroppedSection{Title: sectionLabel(s), Note: note}
}

// sectionLabel is a section's tab label without its count: its title, and
// " @org" after it when it reads another organisation (internal/tui's
// tabLabels draws the same).
func sectionLabel(s config.Section) string {
	if s.From == "" {
		return s.Title
	}
	return s.Title + " @" + s.From
}

func unfilledSectionRoleErr(s config.Section) error {
	return fmt.Errorf("tui section %q needs the %s role, which this organisation does not fill", s.Title, s.Role)
}

// sectionIssueQuery is what an issues section on the dashboard sends: the
// query the antler command it mirrors would send, built by that command's own
// builders and put in the form this tracker reads by the same
// chooseIssueQuery antler issues and antler mine go through.
//
// It is here rather than in internal/tui for the reason IssuesJQL is handed in
// rather than written there: turning a filter into JQL is this package's
// policy, and a second copy drifts with a failure mode nobody sees. The sharp
// edge is jirav2.Search, which sends Query.Raw and nothing else -- a section
// turned into structured fields alone would list every issue on a Jira server,
// under a title claiming a filter. The structured form reaches only a tracker
// with no query language, which is exactly the one that reads it.
//
// Which command a section mirrors:
//
//   - mine, with or without a project: `antler mine [--project P]`. A worklist,
//     so it leaves Done issues out, and like antler mine it needs no project.
//   - anything else with structured fields: `antler issues --project P
//     [--sprint] [--assignee A]`, ordered by updated as that command's own
//     default is. The project falls back to the configured one, as antler issues'
//     does, and is refused by name when there is none.
//   - jql alone: `antler jql "<jql>"`, sent verbatim.
//
// jql beside structured fields narrows that command's query further, as
// `(<jql>) AND <the command's query>`; and sprint beside mine narrows antler
// mine's the same way, since antler mine has no --sprint. Both are only
// reachable on a tracker declaring a raw query and sprints, which planSections
// has already required at load -- the checks below exist so a caller that
// skipped it is refused rather than handed a structured query that silently
// answers with everything.
func sectionIssueQuery(caps tracker.Capabilities, defaultProject string, s config.Section) (tracker.Query, error) {
	is := s.Issues
	// "raw" here is JQL, the one language this package builds in: a section's
	// `jql` key, and the sprint clause, are JQL whatever else the tracker
	// speaks.
	raw := caps.Speaks(tracker.LanguageJQL)
	if is.JQL != "" && !raw {
		return tracker.Query{}, fmt.Errorf("tui section %q states %q, and this tracker has no query language to send it in",
			s.Title, "issues.jql")
	}
	// chooseIssueQuery refuses this as well, naming --assignee and --mine,
	// which a section does not have. Same refusal, in the section's keys.
	if is.Assignee != "" && !caps.Can(tracker.FeatureAssigneeByLogin) {
		return tracker.Query{}, fmt.Errorf("tui section %q states %q, and this tracker identifies accounts by id "+
			"rather than by login, so %q cannot be matched; use %q for your own issues", s.Title,
			"issues.assignee", is.Assignee, "issues.mine")
	}
	if is.JQL != "" && !jqlIsNarrowed(is) {
		return tracker.Query{Raw: is.JQL}, nil
	}
	var iq pkgclient.IssueQuery
	if is.Mine {
		iq = pkgclient.MineFilter(false, "", is.Project)
		if is.Sprint {
			if !raw {
				return tracker.Query{}, fmt.Errorf("tui section %q states %q beside %q, which only a tracker "+
					"with a query language can combine", s.Title, "issues.sprint", "issues.mine")
			}
			iq.JQL = pkgclient.SprintClause + " AND " + iq.JQL
			iq.Query.Sprint = true
		}
	} else {
		project := is.Project
		if project == "" {
			project = defaultProject
		}
		// chooseIssueQuery would refuse this too, in antler issues' words --
		// "pass --project" -- and antler tui has no such flag. The remedy a
		// person reading a tab has is the section's own key. Only a tracker
		// with a query language needs one: the others pick their own
		// repository, or were refused at load when they cannot (#151).
		if project == "" && raw {
			return tracker.Query{}, fmt.Errorf("tui section %q names no %q, and none is configured for the "+
				"issues role; name the project in the section", s.Title, "issues.project")
		}
		var err error
		var projects []string
		if project != "" {
			projects = []string{project}
		}
		if iq, err = issuesFilter(projects, is.Sprint, is.Assignee, false, "updated"); err != nil {
			return tracker.Query{}, err
		}
	}
	if is.JQL != "" {
		iq.JQL = "(" + is.JQL + ") AND " + iq.JQL
	}
	q, _, err := chooseIssueQuery(caps, iq)
	return q, err
}

// noProjectDerivedNote is the note for a derived issues tab that names no
// project on a tracker that cannot pick one (#151). Unreachable today --
// deriveSections only builds an issues tab from a project, and says so in
// noIssuesProjectNote otherwise -- but kept truthful: nothing about the
// organisation brings this tab back, so it says only what is missing.
func noProjectDerivedNote(s config.Section, why error) string {
	return fmt.Sprintf("note: the %q tab antler derives is not on this board: it names no issues.project, and %v.", s.Title, why)
}
