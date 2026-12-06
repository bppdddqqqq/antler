package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Section is one list on the TUI's dashboard, written down by the person whose
// dashboard it is.
//
// It lives in the USER's config under "tui", beside defaultOrganisation and for
// that key's own reason: which organisation someone belongs to is a fact about
// them, and which lists they want on their landing screen is the same kind of
// fact one level down. A shipped profile carrying sections would be this
// repository picking one company's saved queries as the real ones -- and would
// write a project key and a repository list into a file
// TestNoCompanySpecificValueInGoSource derives its forbidden terms FROM.
//
// It is a TYPED descriptor and not a filter string. The query surface is not
// uniform: Jira declares tracker.FeatureRawQuery, GitLab issues deliberately
// declare its absence, and the code host has no query language at all. A filter
// mini-language parsed by antler would be a parser whose semantics differ per
// back-end, which is the thing GitLab issues already refuse to pretend to have.
type Section struct {
	// Title is what a tab shows and what a refusal names. Required: "the third
	// section" is not something a person can find in their own config file.
	Title string `json:"title"`
	// Role is which abstraction answers this section, spelled exactly as an
	// organisation's roles are. The same three words deliberately -- a second
	// vocabulary for the same three things is a second thing to keep in step.
	// A fourth, "notifications", is `antler log`'s report (#127): it names no
	// source of its own and has no role block, because every filter it has is
	// the one `antler log` already applies -- see RoleNotifications.
	Role Role `json:"role"`
	// Limit is how many rows to fetch; 0 means the screen's own default.
	// On a notifications section it is `antler log -n`: per source, not in total.
	Limit int `json:"limit"`
	// From is the organisation this section reads, one the resolved project
	// binds. Empty is the organisation acting this run. Whether it is bound
	// is internal/cli's question at start (fromRefusal); this package checks
	// only its shape.
	From string `json:"from"`

	Issues IssuesSection `json:"issues"`
	Code   CodeSection   `json:"code"`
	Wiki   WikiSection   `json:"wiki"`

	// JiraBoard is the Jira board a board tab reads, by its server id. It is
	// set only by tui.JiraBoardSection, from a board internal/cli read off
	// the server, and is never decoded: a board id is the server's number,
	// not something a person writes down, and the role it goes with is the
	// TUI's own, which Validate refuses as unknown. With the key undecodable
	// a hand-written section stating it is refused by UnmarshalJSON's
	// unknown-key rule rather than loaded as a tab nothing can explain. It is
	// a field here, not a tui-side wrapper, so the tab rides the one list
	// the board is built from -- and sectionSig carries it, so two boards
	// sharing a name never share a cache entry.
	JiraBoard int64 `json:"-"`

	// unread is the section-relative keys a project config of a newer minor
	// stated here and this antler could not read, taken out before decoding
	// (stripUnreadSectionKeys). Validate refuses a section holding any.
	unread []string `json:"-"`
}

// UnmarshalJSON refuses a key the descriptor does not have (#156).
//
// The default decoder drops one silently, so "reviwer", or "mine" written at
// the section's top level instead of inside "code", loaded as a section with
// no filter at all -- every pull request, under a title claiming a filter,
// which is the outcome the load-time check exists to prevent. The refusal
// names the section by title, since that is the only handle a person has on
// one entry of a list. The strictness reaches the role blocks too, because
// DisallowUnknownFields applies to every struct under the one it is set on.
func (s *Section) UnmarshalJSON(raw []byte) error {
	type tuiSection Section
	var p tuiSection
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		var loose tuiSection
		if json.Unmarshal(raw, &loose) != nil {
			return err // not an unknown key; the decoder's own words say what
		}
		return fmt.Errorf("tui section %q: %s. Check its spelling, and that a role's own keys sit inside "+
			"its %q, %q or %q block", loose.Title, strings.TrimPrefix(err.Error(), "json: "),
			"issues", "code", "wiki")
	}
	*s = Section(p)
	return nil
}

// IssuesSection is what an issues section narrows on. The fields mirror
// tracker.Query's by name so a descriptor and the query it becomes cannot drift
// into two vocabularies -- but this is NOT tracker.Query: pkg/config
// imports no other antler package but internal/envvar, which is what lets
// every layer above it depend on config without depending on each other.
type IssuesSection struct {
	Project string `json:"project"`
	// Mine is "assigned to whoever this credential is". It is a bool beside
	// Assignee rather than a login this package resolves, which is
	// tracker.Query's own arrangement and its stated reason: both trackers have
	// it as a first-class filter, so an adapter answers it the way its server
	// does rather than being handed a login somebody fetched first.
	Mine     bool   `json:"mine"`
	Assignee string `json:"assignee"`
	Sprint   bool   `json:"sprint"`
	// JQL is a raw server-side query, honoured only by a tracker that declares
	// tracker.FeatureRawQuery. A section naming it against one that does not is
	// refused at LOAD, by this section's own title -- see RequiredFeatures.
	// Refusing at fetch time instead would leave a dashboard that launches and
	// then shows one empty tab, which is indistinguishable from a project with
	// no issues and has nowhere to put the sentence explaining it.
	JQL string `json:"jql"`
}

// CodeSection is what a code section narrows on.
type CodeSection struct {
	// Repos is the repositories this section covers, by the names the source's
	// own settings block uses. Empty means every repository the configuration
	// remembers, so a section need name none.
	Repos []string `json:"repos"`
	// State is a user-facing pull-request state ("open", "draft", "merged").
	//
	// Deliberately NOT validated, here or anywhere in this package, and that is
	// a decision rather than an omission: forge.PRFilter.State documents the
	// vocabulary as each adapter's to map or refuse by name, and pkg/config
	// cannot import the adapter that owns it. A list of state words written here
	// would be a SECOND answer to that question, which is the drift the
	// abstraction exists to prevent. A bad state is the adapter's to refuse at
	// fetch time, which every code adapter does by name --
	// TestEveryCodeAdapterMapsEveryStateNameOrRefusesIt walks the contract
	// table for it. Do not add validation for it.
	State string `json:"state"`
	// Mine is "authored by whoever this credential is", which is what --mine
	// means for antler pr list, and it fills forge.PRFilter.AuthorMine -- a bool
	// the adapter answers in its own server's terms or refuses by name, never
	// a login resolved here or in internal/tui first.
	Mine bool `json:"mine"`
	// Reviewer is a named reviewer's login.
	Reviewer string `json:"reviewer"`
	// ReviewerMine is "pull requests I am a reviewer on", and it is a separate
	// key from Reviewer rather than a sentinel inside it.
	//
	// D6 as amended. tracker.Query's comment refuses a sentinel for Unassigned
	// because it "would need a sentinel string some real user could one day be
	// called", and the deeper half of the same comment is why this is a bool at
	// all: "me" is a first-class filter each server expresses in its own terms,
	// not a login the CLI resolves and hands over. forge.PRFilter's author
	// login was the counter-example and carried the defect -- --mine resolved
	// it through Bitbucket's X-AUSERNAME header, so it could not work on
	// GitLab or GitHub (#131, fixed by AuthorMine taking the same shape as
	// this). Building a reviewer filter the old way would have reproduced it.
	ReviewerMine bool `json:"reviewerMine"`
}

// WikiSection is what a wiki section narrows on.
type WikiSection struct {
	Space string `json:"space"`
	// CQL is a raw server-side query, honoured only by a wiki that declares
	// wiki.FeatureStructuredQuery. Refused at load exactly as IssuesSection.JQL
	// is, and for the same reason, through RequiredFeatures.
	CQL string `json:"cql"`
}

// sectionField is one leaf of the descriptor: its dotted name, the role that
// can express it, whether a given section states it, and how to state it.
//
// The table IS the predicate, the way internal/cli's contract table is the
// predicate for which role an adapter serves. A field belongs to exactly one
// role, so a section stating a field from another role is unexpressible and is
// refused by name. TestEveryDescriptorFieldIsExpressibleInExactlyOneRole walks
// every field x role cell, and TestEverySectionFieldIsInTheTable fails the
// build when a field is added to a struct without a row here -- so a forgotten
// field is a compile-time failure rather than a config key silently ignored.
//
// Set exists so the table test can build the section it is asserting about. The
// values it writes are deliberately generic: this file is Go source, which
// TestNoCompanySpecificValueInGoSource reads.
type sectionField struct {
	Name string
	Role Role
	// Feature is the capability the role's adapter must DECLARE for this
	// field to be honoured, or "" for a field that needs none.
	//
	// A column rather than a switch, and that is D3: the switch form --
	// RawQuery, which this replaced -- answered for jql and cql and let
	// RoleCode fall through to "no feature needed", so code.reviewerMine was
	// accepted at load and refused by all three adapters at fetch.
	//
	// What makes the cell un-forgettable is NOT
	// TestEverySectionFieldIsInTheTable, which D3 originally cited: that one
	// requires a row to exist and grades its Name and Role, never this
	// column. It is TestEveryCapabilityBearingFieldNamesItsFeature, which
	// walks this table against a second, independent list of what each field
	// must declare -- so a row with no entry there fails the build, and a
	// spurious feature on a field that needs none does too. A column graded
	// only by reading itself would be a comment with a type.
	//
	// The names are the adapter constants spelled as literals, because this
	// package imports no adapter or CLI package at all (internal/envvar is its
	// only internal import).
	// TestTheFeatureNamesAreTheAdaptersOwn in internal/cli grades every one
	// of them against the real constant, so a rename there fails the build
	// rather than quietly switching a check off. It reaches them through
	// SectionCapabilities and walks what that returns, which is what makes
	// "every one" true of a field nobody has written yet: a hand-written
	// table there would grade the four that exist and nothing else.
	Feature string
	Stated  func(Section) bool
	Set     func(*Section)
}

func sectionFields() []sectionField {
	return []sectionField{
		{"issues.project", RoleIssues, "",
			func(s Section) bool { return s.Issues.Project != "" },
			func(s *Section) { s.Issues.Project = "ABC" }},
		{"issues.mine", RoleIssues, "",
			func(s Section) bool { return s.Issues.Mine },
			func(s *Section) { s.Issues.Mine = true }},
		{"issues.assignee", RoleIssues, "",
			func(s Section) bool { return s.Issues.Assignee != "" },
			func(s *Section) { s.Issues.Assignee = "a.person" }},
		// issues.sprint names tracker.FeatureSprint (#151): only Jira has a
		// sprint, and GitLab's and GitHub's trackers refuse one by name, so a
		// sprint section on those is dropped or refused here rather than
		// launched as a tab that refuses at fetch.
		{"issues.sprint", RoleIssues, "sprint",
			func(s Section) bool { return s.Issues.Sprint },
			func(s *Section) { s.Issues.Sprint = true }},
		{"issues.jql", RoleIssues, "raw-query",
			func(s Section) bool { return s.Issues.JQL != "" },
			func(s *Section) { s.Issues.JQL = "type = Bug" }},
		{"code.repos", RoleCode, "",
			func(s Section) bool { return len(s.Code.Repos) > 0 },
			func(s *Section) { s.Code.Repos = []string{"some-repo"} }},
		// code.state carries no feature and must not gain one:
		// forge.PRFilter.State documents that vocabulary as each adapter's to
		// map or refuse BY NAME, and a word list here would be a second answer
		// to it.
		{"code.state", RoleCode, "",
			func(s Section) bool { return s.Code.State != "" },
			func(s *Section) { s.Code.State = "open" }},
		// code.mine fills forge.PRFilter.AuthorMine, which an adapter answers
		// in its own terms or refuses by name -- so since #131 it IS a
		// capability question, and the shipped "Mine" is dropped with a note
		// on a host that cannot answer it rather than launching a tab that
		// refuses at fetch (#149).
		{"code.mine", RoleCode, "author-mine",
			func(s Section) bool { return s.Code.Mine },
			func(s *Section) { s.Code.Mine = true }},
		{"code.reviewer", RoleCode, "reviewer-by-login",
			func(s Section) bool { return s.Code.Reviewer != "" },
			func(s *Section) { s.Code.Reviewer = "a.reviewer" }},
		{"code.reviewerMine", RoleCode, "reviewer-mine",
			func(s Section) bool { return s.Code.ReviewerMine },
			func(s *Section) { s.Code.ReviewerMine = true }},
		// wiki.space names wiki.FeatureStructuredQuery as wiki.cql does
		// (#163): a wiki section is always a search -- a space alone is sent
		// as the CQL Enter on the spaces list asks for -- and a GitLab wiki
		// cannot be searched at all, so a space section there was accepted
		// at load and failed its tab at fetch.
		{"wiki.space", RoleWiki, "structured-query",
			func(s Section) bool { return s.Wiki.Space != "" },
			func(s *Section) { s.Wiki.Space = "OPS" }},
		{"wiki.cql", RoleWiki, "structured-query",
			func(s Section) bool { return s.Wiki.CQL != "" },
			func(s *Section) { s.Wiki.CQL = "label = runbook" }},
	}
}

// Validate refuses a section that cannot be expressed, naming the section's own
// title -- which is the only handle a person has on one entry of a list.
//
// Structural only. Whether a raw query is HONOURED is a question about the
// adapter the role resolves to, and this package cannot see one. That half is
// RequiredFeatures' caller's, in internal/cli's planSections, and it happens at
// load too.
func (s Section) Validate() error {
	if strings.TrimSpace(s.Title) == "" {
		return fmt.Errorf("a tui section has no title, so nothing can name it on a tab or in a refusal")
	}
	switch s.Role {
	case RoleIssues, RoleCode, RoleWiki, RoleNotifications:
	case RoleCI:
		// A role an organisation fills, so roleList names it, but the board
		// has no section that draws build status: saying so beats the
		// generic refusal, which would list ci among the roles it accepts.
		return fmt.Errorf("tui section %q names role %q, which the board cannot show yet; the roles it can are %s",
			s.Title, s.Role, boardRoleList())
	default:
		return fmt.Errorf("tui section %q names role %q; the roles are %s", s.Title, s.Role, roleList())
	}
	if s.From != "" {
		if !SafeName(s.From) {
			return fmt.Errorf("tui section %q names a %q holding a character that is not printable", s.Title, "from")
		}
		for _, q := range []string{"org:", "project:"} {
			if bare, ok := strings.CutPrefix(s.From, q); ok {
				return fmt.Errorf("tui section %q names %q %q, which is qualified; %q names an organisation only, so write %q",
					s.Title, "from", s.From, "from", bare)
			}
		}
		if s.Role == RoleNotifications {
			return fmt.Errorf("tui section %q is a notifications section, which already reads the watched items of every "+
				"organisation the project binds; it takes no %q", s.Title, "from")
		}
	}
	if len(s.unread) > 0 {
		return fmt.Errorf("tui section %q states %q, which this antler does not read -- its project config is a newer schema; "+
			"update antler, or drop the key", s.Title, s.unread[0])
	}
	if s.Limit < 0 {
		return fmt.Errorf("tui section %q has limit %d; a limit is how many rows to fetch and cannot be negative",
			s.Title, s.Limit)
	}
	for _, f := range sectionFields() {
		if f.Stated(s) && f.Role != s.Role {
			return fmt.Errorf("tui section %q is a %s section and cannot state %q, which is a %s field",
				s.Title, s.Role, f.Name, f.Role)
		}
	}
	// Two reviewer filters at once is a question no adapter has been measured
	// for -- D7 says each mapping is measured before it lands, and none has
	// been. A refusal at load is cheap to relax; a silently wrong answer on a
	// tab whose whole job is "is anything waiting on me" is not.
	//
	// Neither filter ON ITS OWN is measured either, but that is a different
	// refusal and lives somewhere else: it is a question about the adapter,
	// so RequiredFeatures names the capability and internal/cli answers it.
	// This one is structural -- two filters name two different people
	// whatever the server can do -- which is why it belongs here.
	if s.Code.Reviewer != "" && s.Code.ReviewerMine {
		return fmt.Errorf("tui section %q states both %q and %q; a section asks for one reviewer filter or the other",
			s.Title, "code.reviewer", "code.reviewerMine")
	}
	// The issues role's counterpart, for the same structural reason: "assigned
	// to me" and "assigned to this login" name two people, and no antler command
	// asks both at once -- antler mine has no --assignee and antler issues no --mine
	// -- so there is no query for the dashboard to mirror. Sent anyway, the
	// two clauses would answer with nothing or with only one of them, under a
	// title claiming both.
	if s.Issues.Mine && s.Issues.Assignee != "" {
		return fmt.Errorf("tui section %q states both %q and %q; a section asks for one assignee filter or the other",
			s.Title, "issues.mine", "issues.assignee")
	}
	// A wiki section is always a search, and a search needs something to
	// search for: a space, a cql, or both (#175). One stating neither used to
	// pass here and reach sectionCQL in internal/tui, which refused it only
	// when the dashboard fetched the tab -- accepted at load, refused at fetch,
	// the shape planSections exists to prevent. Structural rather than a
	// capability question, so it holds on every host, Confluence included,
	// and this package can answer it without seeing an adapter.
	// Trimmed, as the title is: a space of " " would otherwise pass and be
	// sent as space = " ".
	if s.Role == RoleWiki && strings.TrimSpace(s.Wiki.Space) == "" && strings.TrimSpace(s.Wiki.CQL) == "" {
		return fmt.Errorf("tui section %q is a wiki section stating neither %q nor %q, so it has nothing to search",
			s.Title, "wiki.space", "wiki.cql")
	}
	return nil
}

// SectionFeature is one capability a section's own stated fields require: the
// field that asks for it, and the feature an adapter must declare to honour it.
type SectionFeature struct {
	Field   string
	Feature string
}

// RequiredFeatures is every capability this section's stated fields need, in
// the descriptor table's own order.
//
// It replaced RawQuery, which answered for jql and cql only and let every code
// field fall through -- the gap that let the shipped "Review" default be
// accepted at load and refused at fetch by all three adapters. Reading the
// table means a field that needs a declaration cannot be added without one,
// because TestEverySectionFieldIsInTheTable already requires the row.
//
// Whether a feature is DECLARED is a question about the adapter the role
// resolves to, and this package cannot see one. That half is the caller's, in
// internal/cli's planSections, and it happens at load.
func (s Section) RequiredFeatures() []SectionFeature {
	var out []SectionFeature
	for _, f := range sectionFields() {
		// The role test is not redundant with Validate: this method is
		// answerable on its own, and a section stating a field from another
		// role must not be reported as needing that role's capability.
		if f.Feature == "" || f.Role != s.Role || !f.Stated(s) {
			continue
		}
		out = append(out, SectionFeature{Field: f.Name, Feature: f.Feature})
	}
	return out
}

// SectionCapability is one capability-bearing descriptor field: its dotted
// name, the role whose adapter must declare the feature, and the feature it
// must declare.
type SectionCapability struct {
	Field   string
	Role    Role
	Feature string
}

// SectionCapabilities is every field in the descriptor table that needs an
// adapter to declare something, in the table's own order.
//
// It exists for one caller, internal/cli's TestTheFeatureNamesAreTheAdaptersOwn,
// and the reason it is exported rather than a hand-written list over there is
// completeness. Each feature is a LITERAL here, because this package imports
// no adapter package; the spelling can therefore only be graded from a package
// that does. A hand-written table in that package grades the fields somebody
// remembered to put in it -- true today, and silently untrue of the fifth
// capability-bearing field, whose existence featureDecisions would catch and
// whose spelling nothing would. Walking this makes an ungraded spelling
// impossible instead.
func SectionCapabilities() []SectionCapability {
	var out []SectionCapability
	for _, f := range sectionFields() {
		if f.Feature == "" {
			continue
		}
		out = append(out, SectionCapability{Field: f.Name, Role: f.Role, Feature: f.Feature})
	}
	return out
}

// ValidateSections refuses the list at the first section that cannot be
// expressed, and refuses two sections sharing a title: a tab bar with two tabs
// called "Mine" cannot say which one a refusal is about.
func ValidateSections(sections []Section) error {
	seen := map[string]bool{}
	for _, s := range sections {
		if err := s.Validate(); err != nil {
			return err
		}
		if seen[s.Title] {
			return fmt.Errorf("two tui sections are both called %q; a title is how a tab and a refusal name one", s.Title)
		}
		seen[s.Title] = true
	}
	return nil
}

// roleList is the roles a SECTION may name, which is one more than an
// organisation fills -- see RoleNotifications.
// boardRoleList is roleList without the roles the board cannot draw.
func boardRoleList() string {
	var names []string
	for _, r := range SectionRoles {
		if r != RoleCI {
			names = append(names, string(r))
		}
	}
	return strings.Join(names, ", ")
}

func roleList() string {
	names := make([]string, 0, len(SectionRoles))
	for _, r := range SectionRoles {
		names = append(names, string(r))
	}
	return strings.Join(names, ", ")
}
