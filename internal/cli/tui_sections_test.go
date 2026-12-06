package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// The Atlassian shape, its code role Bitbucket's -- which declares
// FeatureAuthorMine, as bitbucketv1 does since #131.
func jiraLike() sectionFeatures {
	return sectionFeatures{
		code: &forge.Capabilities{
			Verdicts: []string{"approved", "needs-work", "unapproved"},
			Features: []string{forge.FeatureAuthorMine},
		},
		issues: &tracker.Capabilities{Features: []string{
			tracker.FeatureRawQuery, tracker.FeatureAssigneeByLogin, tracker.FeatureIssueLinks,
			tracker.FeatureSprint,
		}, Language: tracker.LanguageJQL},
		wiki: &wiki.Capabilities{Features: []string{wiki.FeatureStructuredQuery}},
	}
}

// GitLab fills all three roles and declares neither raw query: no JQL, because
// "an approximation of a query language is a filter that silently returns the
// wrong set", and no structured wiki query either.
func gitlabLike() sectionFeatures {
	return sectionFeatures{
		code:   &forge.Capabilities{Verdicts: []string{"approved", "unapproved"}},
		issues: &tracker.Capabilities{Features: []string{tracker.FeatureAssigneeByLogin}},
		wiki:   &wiki.Capabilities{},
	}
}

// A host that has been measured and can do both reviewer filters, as
// Bitbucket and GitLab can since #150. Written before either declared them,
// which is why it is a stand-in rather than a real adapter: requirement "a
// shipped default must not refuse on a host that CAN do it" is checked here
// independently of which shipped adapters declare what.
func reviewerCapableLike() sectionFeatures {
	f := jiraLike()
	f.code = &forge.Capabilities{
		Verdicts: []string{"approved", "needs-work", "unapproved"},
		Features: []string{forge.FeatureAuthorMine, forge.FeatureReviewerByLogin, forge.FeatureReviewerMine},
	}
	return f
}

// Exactly one of the two reviewer features, which is the asymmetry D2 exists
// for and the only arrangement that can tell the split from a single
// capability. gitlabLike declares neither and reviewerCapableLike declares
// both, so under either of those a collapse of sectionFeatures.can into "does
// this host do reviewer filtering at all" answers identically.
//
// The worked example is GitLab's own: if it turns out to identify a reviewer by
// numeric id only, Me() yields the id and reviewerMine is expressible, while a
// login is not without a directory lookup that can fail.
func reviewerMineOnlyLike() sectionFeatures {
	f := jiraLike()
	f.code = &forge.Capabilities{
		Verdicts: []string{"approved", "unapproved"},
		Features: []string{forge.FeatureAuthorMine, forge.FeatureReviewerMine},
	}
	return f
}

// The other half of the same asymmetry, so a collapse cannot survive by being
// wrong in only one direction.
func reviewerByLoginOnlyLike() sectionFeatures {
	f := jiraLike()
	f.code = &forge.Capabilities{
		Verdicts: []string{"approved", "unapproved"},
		Features: []string{forge.FeatureAuthorMine, forge.FeatureReviewerByLogin},
	}
	return f
}

// D2 is two capabilities rather than one, and this is what makes that a fact
// about the code rather than about the design doc: a host declaring exactly one
// of them must honour that one and refuse the other BY NAME.
//
// Collapsing sectionFeatures.can to "f.code.Can(ByLogin) || f.code.Can(Mine)"
// leaves every other test in this file green, and would hand a host that can
// only answer "my reviews" a section naming somebody else's login -- the false
// promise D2 says the split exists to prevent.
func TestOneReviewerCapabilityDoesNotAnswerForTheOther(t *testing.T) {
	mine := config.Section{Title: "Review", Role: config.RoleCode,
		Code: config.CodeSection{ReviewerMine: true, State: "open"}}
	byLogin := config.Section{Title: "Alice's PRs", Role: config.RoleCode,
		Code: config.CodeSection{Reviewer: "a.reviewer", State: "open"}}
	for _, tc := range []struct {
		name     string
		features sectionFeatures
		accepted config.Section
		refused  config.Section
		field    string
	}{
		{"reviewer-mine only", reviewerMineOnlyLike(), mine, byLogin, "code.reviewer"},
		{"reviewer-by-login only", reviewerByLoginOnlyLike(), byLogin, mine, "code.reviewerMine"},
	} {
		keep, notes, err := planSections([]config.Section{tc.accepted}, tc.features)
		if err != nil || len(keep) != 1 || len(notes) != 0 {
			t.Fatalf("%s: %q was not honoured by the host that declares it: keep=%d notes=%v err=%v",
				tc.name, tc.accepted.Title, len(keep), notes, err)
		}
		_, _, err = planSections([]config.Section{tc.refused}, tc.features)
		if err == nil {
			t.Fatalf("%s: %q was accepted by a host declaring only the OTHER reviewer feature; "+
				"one capability answering for both is the false promise D2 splits them to prevent",
				tc.name, tc.refused.Title)
		}
		for _, want := range []string{tc.refused.Title, tc.field} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the refusal %q does not name %q", tc.name, err.Error(), want)
			}
		}
	}
}

// F2: a derived tab's note must not send the reader into the one action that
// stops the tool starting. A person who writes down a section they were just
// told is missing gets a fatal refusal by title, so the note names no such
// remedy and says the tab returns on its own.
//
// Graded by an exact comparison rather than a substring blacklist: a
// blacklist for "not refused" is defeated by any inversion that avoids that
// exact phrase, while telling the reader the false thing. Only a full
// comparison against the true sentence rules every one of them out.
func TestTheDroppedNoteDoesNotTellThePersonToWriteTheSectionDown(t *testing.T) {
	review := config.Section{Title: "Review", Role: config.RoleCode, Code: config.CodeSection{ReviewerMine: true, State: "open"}}
	_, notes, err := planSectionsAs([]config.Section{review}, originDerived, jiraLike())
	if err != nil || len(notes) != 1 {
		t.Fatalf("notes=%v err=%v", notes, err)
	}
	want := "note: the \"Review\" tab antler derives from this project is not on this board: it needs " +
		"\"code.reviewerMine\", which this organisation's code source does not support.\n" +
		"  It comes back on its own once this organisation can answer it -- see docs/configuration.md."
	if notes[0].Note != want {
		t.Errorf("the dropped-section note does not match:\n got:  %q\n want: %q", notes[0].Note, want)
	}
}

// D5, in one test: a section naming jql against a tracker that does not declare
// FeatureRawQuery is refused at LOAD, by the section's own title.
func TestARawQueryIsRefusedAtLoadWhereTheAdapterDeclaresNone(t *testing.T) {
	for _, tc := range []struct {
		name     string
		section  config.Section
		features sectionFeatures
		refused  bool
		field    string
	}{
		{"jql on Jira", config.Section{Title: "Sprint bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{JQL: "type = Bug"}}, jiraLike(), false, "jql"},
		{"jql on GitLab", config.Section{Title: "Sprint bugs", Role: config.RoleIssues,
			Issues: config.IssuesSection{JQL: "type = Bug"}}, gitlabLike(), true, "jql"},
		{"cql on Confluence", config.Section{Title: "Runbooks", Role: config.RoleWiki,
			Wiki: config.WikiSection{CQL: "label = runbook"}}, jiraLike(), false, "cql"},
		{"cql on a GitLab wiki", config.Section{Title: "Runbooks", Role: config.RoleWiki,
			Wiki: config.WikiSection{CQL: "label = runbook"}}, gitlabLike(), true, "cql"},
		{"no raw query needs nothing", config.Section{Title: "Assigned to me", Role: config.RoleIssues,
			Issues: config.IssuesSection{Mine: true}}, gitlabLike(), false, ""},
		// code.state is NOT checked here and must not become so: the adapter
		// owns that vocabulary and refuses a word it cannot map, by name.
		{"a state nobody checks here", config.Section{Title: "Odd", Role: config.RoleCode,
			Code: config.CodeSection{State: "not-a-state"}}, gitlabLike(), false, ""},
	} {
		_, _, err := planSections([]config.Section{tc.section}, tc.features)
		if !tc.refused {
			if err != nil {
				t.Errorf("%s: refused with %v", tc.name, err)
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s: accepted; the refusal has to happen at load, not as an empty tab", tc.name)
		}
		msg := err.Error()
		if !strings.Contains(msg, tc.section.Title) {
			t.Errorf("%s: %q does not name the section, which is the only handle a person has on one", tc.name, msg)
		}
		if !strings.Contains(msg, tc.field) {
			t.Errorf("%s: %q does not name the field", tc.name, msg)
		}
	}
}

// #151 part 1: a sprint section is a capability question like a raw query.
// Jira declares tracker.FeatureSprint and keeps it; GitLab's and GitHub's
// trackers refuse a sprint by name at fetch, so on them a section of yours
// stating one is refused at load, by title.
func TestASprintSectionIsRefusedAtLoadWhereTheTrackerHasNoSprint(t *testing.T) {
	sprint := []config.Section{{Title: "Sprint bugs", Role: config.RoleIssues,
		Issues: config.IssuesSection{Project: "ABC", Sprint: true}}}
	if keep, _, err := planSections(sprint, jiraLike()); err != nil || len(keep) != 1 {
		t.Fatalf("a sprint section on Jira gave keep=%v err=%v, want it honoured", keep, err)
	}
	_, _, err := planSections(sprint, gitlabLike())
	if err == nil {
		t.Fatal("a sprint section was accepted at load against a tracker that refuses a sprint at fetch")
	}
	for _, want := range []string{"Sprint bugs", "issues.sprint"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}
	// A derived one would be dropped rather than refused, like any other.
	keep, notes, err := planSectionsAs(sprint, originDerived, gitlabLike())
	if err != nil || len(keep) != 0 || len(notes) != 1 || !strings.Contains(notes[0].Note, "issues.sprint") {
		t.Fatalf("a derived sprint section on GitLab gave keep=%v notes=%v err=%v, want it dropped with a note", keep, notes, err)
	}
}

// A GitLab organisation with two repositories: its tracker searches one
// project at a time, so a search naming none is refused.
func gitlabMultiRepoLike() sectionFeatures {
	f := gitlabLike()
	f.issuesNoProject = errors.New(`a GitLab issue search names one project, and source "src" has 2 configured`)
	return f
}

// #151 part 2: an issues section naming no project, on a tracker that cannot
// pick one, is decided at LOAD. A section of yours is refused by title, with
// the tracker's own reason; a derived one is dropped with a note.
func TestAnIssuesSectionWithNoProjectIsDecidedAtLoadWhereTheTrackerCannotPickOne(t *testing.T) {
	mine := config.Section{Title: "Assigned to me", Role: config.RoleIssues,
		Issues: config.IssuesSection{Mine: true}}
	_, _, err := planSections([]config.Section{mine}, gitlabMultiRepoLike())
	if err == nil {
		t.Fatal("an issues section with no project was accepted at load on a tracker that refuses it at fetch")
	}
	for _, want := range []string{"Assigned to me", "issues.project", "has 2 configured"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}

	named := mine
	named.Issues.Project = "acme/widgets"
	if keep, _, err := planSections([]config.Section{named}, gitlabMultiRepoLike()); err != nil || len(keep) != 1 {
		t.Fatalf("the same section naming a project gave keep=%v err=%v, want it honoured", keep, err)
	}
	for name, f := range map[string]sectionFeatures{"one repo": gitlabLike(), "jira": jiraLike()} {
		if keep, _, err := planSections([]config.Section{mine}, f); err != nil || len(keep) != 1 {
			t.Fatalf("%s: a no-project issues section gave keep=%v err=%v, want it honoured", name, keep, err)
		}
	}

	keep, notes, err := planSectionsAs([]config.Section{mine}, originDerived, gitlabMultiRepoLike())
	if err != nil || len(keep) != 0 || len(notes) != 1 {
		t.Fatalf("a derived no-project issues section gave keep=%v notes=%v err=%v, want it dropped with a note", keep, notes, err)
	}
	if note := notes[0].Note; !strings.Contains(note, "issues.project") || !strings.Contains(note, "has 2 configured") ||
		strings.Contains(note, "comes back on its own") {
		t.Errorf("the note %q should name issues.project and the tracker's own reason", note)
	}
}

func TestASectionForAnUnfilledRoleIsRefusedByTitle(t *testing.T) {
	noWiki := jiraLike()
	noWiki.wiki = nil
	_, _, err := planSections([]config.Section{
		{Title: "Runbooks", Role: config.RoleWiki, Wiki: config.WikiSection{Space: "OPS"}},
	}, noWiki)
	if err == nil {
		t.Fatal("a wiki section was accepted against an organisation with no wiki role")
	}
	for _, want := range []string{"Runbooks", "wiki"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}
}

// The structural refusals reach the gate too, rather than the gate having its
// own second, weaker idea of what a valid section is.
func TestTheGateAlsoAppliesTheStructuralRefusals(t *testing.T) {
	_, _, err := planSections([]config.Section{
		{Title: "Wrong block", Role: config.RoleIssues, Code: config.CodeSection{Mine: true}},
	}, jiraLike())
	if err == nil || !strings.Contains(err.Error(), "code.mine") {
		t.Fatalf("an issues section stating code.mine gave %v", err)
	}
	_, _, err = planSections([]config.Section{
		{Title: "Review", Role: config.RoleCode,
			Code: config.CodeSection{Reviewer: "a.reviewer", ReviewerMine: true}},
	}, jiraLike())
	if err == nil || !strings.Contains(err.Error(), "Review") {
		t.Fatalf("a section stating both reviewer filters gave %v", err)
	}
	// #175: a wiki section with nothing to search used to start and then fail
	// its tab. Refused here on Confluence too -- the host that CAN search --
	// because the gap is the section's, not the wiki's.
	_, _, err = planSections([]config.Section{
		{Title: "Docs", Role: config.RoleWiki},
	}, jiraLike())
	if err == nil || !strings.Contains(err.Error(), `"Docs"`) || !strings.Contains(err.Error(), "wiki.space") {
		t.Fatalf("a wiki section stating neither space nor cql gave %v", err)
	}
}

// The defect this design fixes, stated as a test: the reviewer fields were
// accepted at load and refused by all three adapters at fetch.
func TestAUserWrittenReviewerSectionIsRefusedAtLoadByTitle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		section config.Section
		field   string
	}{
		{"my own reviews", config.Section{Title: "Review", Role: config.RoleCode,
			Code: config.CodeSection{ReviewerMine: true, State: "open"}}, "code.reviewerMine"},
		{"a named reviewer", config.Section{Title: "Alice's PRs", Role: config.RoleCode,
			Code: config.CodeSection{Reviewer: "a.reviewer", State: "open"}}, "code.reviewer"},
	} {
		_, _, err := planSections([]config.Section{tc.section}, gitlabLike())
		if err == nil {
			t.Fatalf("%s: accepted at load; all three adapters refuse it at fetch, "+
				"which is the shape D5 exists to prevent", tc.name)
		}
		for _, want := range []string{tc.section.Title, tc.field} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the refusal %q does not name %q", tc.name, err.Error(), want)
			}
		}
	}
}

// Requirement 4: the same section on a host that CAN do it is kept, unchanged.
func TestAReviewerSectionIsAcceptedWhereTheAdapterDeclaresIt(t *testing.T) {
	for _, s := range []config.Section{
		{Title: "Review", Role: config.RoleCode, Code: config.CodeSection{ReviewerMine: true, State: "open"}},
		{Title: "Alice's PRs", Role: config.RoleCode, Code: config.CodeSection{Reviewer: "a.reviewer"}},
	} {
		keep, notes, err := planSections([]config.Section{s}, reviewerCapableLike())
		if err != nil {
			t.Fatalf("%q was refused against a host declaring both features: %v", s.Title, err)
		}
		if len(keep) != 1 || len(notes) != 0 {
			t.Fatalf("%q gave keep=%d notes=%v; a declared capability must cost neither", s.Title, len(keep), notes)
		}
	}
}

// Requirement 6, and the reason this design exists: a derived tab the host
// cannot answer is dropped, so the program starts, and the tab comes back with
// no edit here the day an adapter declares the capability.
func TestADerivedReviewSectionIsDroppedUntilAnAdapterDeclaresIt(t *testing.T) {
	review := []config.Section{{Title: "Review", Role: config.RoleCode, Code: config.CodeSection{ReviewerMine: true, State: "open"}}}
	keep, notes, err := planSectionsAs(review, originDerived, jiraLike())
	if err != nil || len(keep) != 0 || len(notes) != 1 {
		t.Fatalf("keep=%v notes=%v err=%v -- a tab that vanishes with no sentence is the empty tab D5 refuses", keep, notes, err)
	}
	for _, want := range []string{"Review", "code.reviewerMine"} {
		if !strings.Contains(notes[0].Note, want) {
			t.Errorf("the note %q does not name %q", notes[0].Note, want)
		}
	}
	keep, notes, err = planSectionsAs(review, originDerived, reviewerCapableLike())
	if err != nil || len(keep) != 1 || len(notes) != 0 {
		t.Fatalf("on a host declaring the capability keep=%d notes=%v err=%v, want it kept and no note", len(keep), notes, err)
	}
}

// #131: on a host whose adapter cannot answer AuthorMine, a Mine section is
// refused by title when the person wrote it down, and honoured where the
// capability exists.
func TestAMineSectionIsRefusedWhereAuthorMineIsNotDeclared(t *testing.T) {
	mine := []config.Section{{Title: "My PRs", Role: config.RoleCode, Code: config.CodeSection{Mine: true}}}
	if _, _, err := planSections(mine, gitlabLike()); err == nil ||
		!strings.Contains(err.Error(), "My PRs") || !strings.Contains(err.Error(), "code.mine") {
		t.Fatalf("a Mine section somebody wrote down against GitLab gave err = %v, want a refusal naming its title and code.mine", err)
	}
	if keep, _, err := planSections(mine, jiraLike()); err != nil || len(keep) != 1 {
		t.Fatalf("the same section against Bitbucket gave keep=%v err=%v, want it honoured", keep, err)
	}
}

// The drop is the rule for a derived tab, not a special case for the one that
// needs it today: a derived wiki tab must not reintroduce "the program will
// not start", which is the defect being fixed.
func TestADerivedSectionForAnUnfilledRoleIsDroppedNotRefused(t *testing.T) {
	noWiki := jiraLike()
	noWiki.wiki = nil
	list := []config.Section{
		{Title: "Mine", Role: config.RoleCode, Code: config.CodeSection{Mine: true, State: "open"}},
		{Title: "Runbooks", Role: config.RoleWiki, Wiki: config.WikiSection{Space: "OPS"}},
	}
	keep, notes, err := planSectionsAs(list, originDerived, noWiki)
	if err != nil {
		t.Fatalf("a derived wiki section stopped the program on an organisation with no wiki: %v", err)
	}
	if len(keep) != 1 || keep[0].Title != "Mine" || len(notes) != 1 {
		t.Fatalf("keep=%+v notes=%v", keep, notes)
	}
	if !strings.Contains(notes[0].Note, "Runbooks") || !strings.Contains(notes[0].Note, "wiki") {
		t.Errorf("the note %q names neither the section nor the role", notes[0].Note)
	}
	// The same list written down by a person is still refused, by title.
	if _, _, err := planSections(list, noWiki); err == nil {
		t.Fatal("a wiki section somebody wrote down was accepted against an organisation with no wiki role")
	}
}

// N3, fixed rather than left: Capabilities.Can has a value receiver in all
// three packages, so a nil pointer is a panic in the one function whose job is
// to refuse cleanly. A panic in a test is a failure, so this test needs no
// assertion beyond returning.
func TestANilCapabilityAnswersFalseRatherThanPanicking(t *testing.T) {
	var none sectionFeatures
	for _, role := range config.AllRoles {
		if none.can(role, "anything-at-all") {
			t.Errorf("a nil %s capability answered true", role)
		}
	}
	_, _, err := planSections([]config.Section{
		{Title: "Review", Role: config.RoleCode, Code: config.CodeSection{ReviewerMine: true}},
	}, none)
	if err == nil {
		t.Fatal("a section was accepted against an organisation declaring nothing at all")
	}
}

// adapterFeatureNames is the CONSTANT each capability-bearing descriptor
// field's literal must equal, and the role whose package owns it.
//
// The role is graded too, against this table's own hand-written entry:
// TestTheFeatureNamesAreTheAdaptersOwn fails if config.SectionCapabilities()
// ever reports a different role for a field already listed here, which is
// what catches a field's role changing out from under its feature -- issues.jql
// relabelled RoleCode while still declaring tracker's own "raw-query", say. A
// field that keeps its role and starts carrying another package's feature
// instead -- a code field starting to carry tracker's "raw-query" -- is the
// FEATURE mismatch caught below, not this one.
//
// What it does NOT catch: the role recorded here is hand-written beside each
// field, not derived from anywhere the adapter packages could check. A new
// descriptor field that declares another package's feature -- code stating
// tracker.FeatureRawQuery, for instance -- passes this test as long as the
// role added here matches, wrong role and all. That is not a silent hole for a
// section the USER writes down naming it: that is refused loudly at load, by
// its own title. A SHIPPED default carrying the same defect is dropped
// instead, and named on the dashboard's tab row with its note under `?`.
var adapterFeatureNames = map[string]struct {
	role    config.Role
	feature string
}{
	"issues.jql":        {config.RoleIssues, tracker.FeatureRawQuery},
	"wiki.cql":          {config.RoleWiki, wiki.FeatureStructuredQuery},
	"wiki.space":        {config.RoleWiki, wiki.FeatureStructuredQuery},
	"code.reviewer":     {config.RoleCode, forge.FeatureReviewerByLogin},
	"code.reviewerMine": {config.RoleCode, forge.FeatureReviewerMine},
	"code.mine":         {config.RoleCode, forge.FeatureAuthorMine},
	"issues.sprint":     {config.RoleIssues, tracker.FeatureSprint},
}

// config.Section's table spells the feature names as literals, because
// pkg/config imports no adapter package. This is what stops a rename in
// forge, tracker or wiki switching that check off silently.
//
// It WALKS config.SectionCapabilities rather than listing the four that exist,
// and that is the difference between a check and a coincidence. As four
// hand-written cases it was complete only by arithmetic -- four features, four
// cases -- so a fifth capability-bearing field would have had its existence
// graded by pkg/config's featureDecisions and its spelling graded by
// nothing, in the one direction neither package can see on its own. Walking
// the real table makes the missing case a failure here, where the message says
// what to add.
func TestTheFeatureNamesAreTheAdaptersOwn(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range config.SectionCapabilities() {
		want, ok := adapterFeatureNames[c.Field]
		if !ok {
			t.Errorf("%s needs feature %q declared and no adapter constant is named for it here. "+
				"Add the constant this literal must equal -- pkg/config spells it as a "+
				"string because it imports no adapter package, so this is the only place a "+
				"rename in forge, tracker or wiki can be caught", c.Field, c.Feature)
			continue
		}
		seen[c.Field] = true
		if c.Role != want.role {
			t.Errorf("%s is a %s field; %q is %s's constant, which its adapter will never declare",
				c.Field, c.Role, want.feature, want.role)
		}
		if c.Feature != want.feature {
			t.Errorf("%s declares feature %q; the adapter constant is %q", c.Field, c.Feature, want.feature)
		}
		// And the value the method actually reports for a section stating
		// that field, which is what a correct column nobody reads would pass.
		s := config.Section{Title: "q", Role: c.Role}
		stateOnly(t, &s, c.Field)
		got := s.RequiredFeatures()
		if len(got) != 1 || got[0].Field != c.Field || got[0].Feature != want.feature {
			t.Errorf("%s: RequiredFeatures = %+v, want one {%q, %q}",
				c.Field, got, c.Field, want.feature)
		}
	}
	for field := range adapterFeatureNames {
		if !seen[field] {
			t.Errorf("%q is graded here and the descriptor no longer has it as a "+
				"capability-bearing field", field)
		}
	}
}

// stateOnly writes the one field named, so RequiredFeatures has exactly it to
// report. A switch rather than config's own Set, which is unexported: a field
// this does not know is a failure, which is the same "add your case" the walk
// above reports and not a silently empty section.
func stateOnly(t *testing.T, s *config.Section, field string) {
	t.Helper()
	switch field {
	case "issues.jql":
		s.Issues.JQL = "x"
	case "wiki.cql":
		s.Wiki.CQL = "x"
	case "wiki.space":
		s.Wiki.Space = "x"
	case "code.reviewer":
		s.Code.Reviewer = "a.reviewer"
	case "code.reviewerMine":
		s.Code.ReviewerMine = true
	case "code.mine":
		s.Code.Mine = true
	case "issues.sprint":
		s.Issues.Sprint = true
	default:
		t.Fatalf("no way to state %q here; add one beside its adapter constant", field)
	}
}
