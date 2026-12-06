package config

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// The table IS the predicate, so the test walks every cell of it.
//
// Same shape as internal/cli's TestEveryRoleHasAnAdapterOrRefusesByName: every
// (field, role) pair is either expressible or refused BY NAME, a refusal has to
// name the thing refused, and a floor count stops the loop quietly asserting
// nothing. An unexpressible combination fails the build here, and reaches a user
// as a sentence naming their own section there.
func TestEveryDescriptorFieldIsExpressibleInExactlyOneRole(t *testing.T) {
	const title = "Some list"
	accepted, refused := 0, 0
	for _, f := range sectionFields() {
		// SectionRoles rather than AllRoles: a notifications section (#127) is
		// a fourth role no field belongs to, so every field stated in one is a
		// cell that must be refused by name like any other.
		for _, role := range SectionRoles {
			if role == RoleCI {
				// The board cannot draw build status yet, so a ci section is
				// refused whole, before any field is looked at; that refusal
				// is pinned by TestACISectionIsRefusedAsAWhole.
				continue
			}
			s := Section{Title: title, Role: role}
			f.Set(&s)
			if !f.Stated(s) {
				t.Fatalf("%s: Set did not make Stated true, so this row checks nothing", f.Name)
			}
			err := s.Validate()
			if f.Role == role {
				accepted++
				if err != nil {
					t.Errorf("%s is a %s field and a %s section stating it was refused: %v", f.Name, f.Role, role, err)
				}
				continue
			}
			refused++
			if err == nil {
				t.Fatalf("a %s section stating %q is unexpressible and was accepted", role, f.Name)
			}
			msg := err.Error()
			if !strings.Contains(msg, title) {
				t.Errorf("refusing %s in a %s section says %q, which does not name the section", f.Name, role, msg)
			}
			if !strings.Contains(msg, f.Name) {
				t.Errorf("refusing %s in a %s section says %q, which does not name the field", f.Name, role, msg)
			}
			if !strings.Contains(msg, string(role)) {
				t.Errorf("refusing %s in a %s section says %q, which does not name the role", f.Name, role, msg)
			}
		}
	}
	// If either of these drifts the loop above has stopped asserting what it
	// says it asserts, which is how a gate stops being a gate without anybody
	// editing it. 12 fields, one role each, 4 section roles -- the fourth,
	// notifications, owning none of them.
	if accepted != 12 {
		t.Fatalf("%d expressible cells; the descriptor has 12 fields, one role each", accepted)
	}
	if refused != 36 {
		t.Fatalf("%d refused cells; 12 fields x 4 roles leaves 36 that must be refused", refused)
	}
}

// A field added to one of the three blocks and forgotten in sectionFields would
// be a config key silently ignored -- accepted, parsed and never read. The
// table cannot be allowed to go stale that way, so it is checked against the
// structs themselves.
func TestEverySectionFieldIsInTheTable(t *testing.T) {
	table := map[string]Role{}
	for _, f := range sectionFields() {
		if _, dup := table[f.Name]; dup {
			t.Fatalf("%s has two rows in sectionFields", f.Name)
		}
		table[f.Name] = f.Role
	}
	for _, block := range []struct {
		prefix string
		role   Role
		typ    reflect.Type
	}{
		{"issues", RoleIssues, reflect.TypeOf(IssuesSection{})},
		{"code", RoleCode, reflect.TypeOf(CodeSection{})},
		{"wiki", RoleWiki, reflect.TypeOf(WikiSection{})},
	} {
		for i := 0; i < block.typ.NumField(); i++ {
			tag := strings.Split(block.typ.Field(i).Tag.Get("json"), ",")[0]
			if tag == "" || tag == "-" {
				t.Fatalf("%s.%s carries no json tag, so no config key reaches it",
					block.prefix, block.typ.Field(i).Name)
			}
			name := block.prefix + "." + tag
			role, ok := table[name]
			if !ok {
				t.Errorf("%s is a descriptor field with no row in sectionFields, so nothing refuses it in the other two roles", name)
				continue
			}
			if role != block.role {
				t.Errorf("%s is listed under role %q; it belongs to %q", name, role, block.role)
			}
			delete(table, name)
		}
	}
	for name := range table {
		t.Errorf("sectionFields lists %q, which is not a field of any block", name)
	}
}

func TestASectionWithNoTitleIsRefused(t *testing.T) {
	if err := (Section{Role: RoleCode}).Validate(); err == nil {
		t.Fatal("a section with no title was accepted; nothing could then name it on a tab or in a refusal")
	}
	if err := (Section{Title: "   ", Role: RoleCode}).Validate(); err == nil {
		t.Fatal("a whitespace title was accepted")
	}
}

func TestAnUnknownRoleIsRefusedWithTheRolesListed(t *testing.T) {
	err := (Section{Title: "Tickets", Role: Role("jira")}).Validate()
	if err == nil {
		t.Fatal(`role "jira" was accepted; the roles are named neutrally on purpose`)
	}
	for _, want := range []string{"Tickets", "jira", "issues", "code", "wiki", "notifications"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}
}

// A notifications section (#127) states nothing but its title, role and limit:
// it is `antler log`'s report, whose filters are the ones that command applies.
// It is a SECTION role and not an organisation one, which is the other half of
// what is asserted: no profile can fill it, so it must stay out of AllRoles,
// where every contract would owe it a constructor.
func TestANotificationsSectionIsASectionRoleAndNotAnOrganisationRole(t *testing.T) {
	if err := (Section{Title: "Inbox", Role: RoleNotifications, Limit: 10}).Validate(); err != nil {
		t.Fatalf("a bare notifications section was refused: %v", err)
	}
	for _, r := range AllRoles {
		if r == RoleNotifications {
			t.Fatal("notifications is in AllRoles; it is composed from the issues and code roles and fills no contract cell")
		}
	}
	found := false
	for _, r := range SectionRoles {
		found = found || r == RoleNotifications
	}
	if !found {
		t.Fatal("notifications is not in SectionRoles, so no section can name it")
	}
}

func TestANegativeLimitIsRefused(t *testing.T) {
	if err := (Section{Title: "Mine", Role: RoleCode, Limit: -1}).Validate(); err == nil {
		t.Fatal("limit -1 was accepted")
	}
}

// D6 splits "me" from "a login" into two keys rather than one field with a
// sentinel. Stating both is a question no adapter has been measured for, so it
// is refused at load -- see the plan's OQ2 if the conjunction is wanted later.
func TestAReviewerCannotBeBothMeAndSomebodyElse(t *testing.T) {
	err := Section{Title: "Review", Role: RoleCode,
		Code: CodeSection{Reviewer: "a.reviewer", ReviewerMine: true}}.Validate()
	if err == nil {
		t.Fatal("a section stating both reviewer filters was accepted")
	}
	for _, want := range []string{"Review", "code.reviewer", "code.reviewerMine"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}
	// Each on its own is fine, or the split would have bought nothing.
	if err := (Section{Title: "Review", Role: RoleCode, Code: CodeSection{ReviewerMine: true}}).Validate(); err != nil {
		t.Errorf("reviewerMine alone was refused: %v", err)
	}
	if err := (Section{Title: "Alice", Role: RoleCode, Code: CodeSection{Reviewer: "a.reviewer"}}).Validate(); err != nil {
		t.Errorf("a named reviewer alone was refused: %v", err)
	}
}

// The issues role's counterpart. antler mine has no --assignee and antler issues no
// --mine, so a section stating both has no command for the dashboard to mirror
// (#122) and is refused at load rather than sent as two clauses naming two
// people.
func TestAnAssigneeCannotBeBothMeAndSomebodyElse(t *testing.T) {
	err := Section{Title: "Both", Role: RoleIssues,
		Issues: IssuesSection{Mine: true, Assignee: "a.person"}}.Validate()
	if err == nil {
		t.Fatal("a section stating both assignee filters was accepted")
	}
	for _, want := range []string{"Both", "issues.mine", "issues.assignee"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}
	if err := (Section{Title: "Mine", Role: RoleIssues, Issues: IssuesSection{Mine: true}}).Validate(); err != nil {
		t.Errorf("mine alone was refused: %v", err)
	}
	if err := (Section{Title: "Theirs", Role: RoleIssues, Issues: IssuesSection{Assignee: "a.person"}}).Validate(); err != nil {
		t.Errorf("an assignee alone was refused: %v", err)
	}
}

// A wiki section is always a search, so one stating neither a space nor a cql
// has nothing to search for (#175). It used to pass here and fail its own tab
// at fetch, in sectionCQL -- on every host, because the gap is structural.
func TestAWikiSectionWithNothingToSearchIsRefused(t *testing.T) {
	err := Section{Title: "Docs", Role: RoleWiki}.Validate()
	if err == nil {
		t.Fatal("a wiki section stating neither a space nor a cql was accepted")
	}
	if err := (Section{Title: "Docs", Role: RoleWiki, Wiki: WikiSection{Space: "  ", CQL: " "}}).Validate(); err == nil {
		t.Error("a wiki section whose space and cql are only whitespace was accepted")
	}
	for _, want := range []string{"Docs", "wiki.space", "wiki.cql"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not name %q", err.Error(), want)
		}
	}
	// Either on its own is a search, and so is both.
	for _, w := range []WikiSection{{Space: "OPS"}, {CQL: "label = runbook"}, {Space: "OPS", CQL: "label = runbook"}} {
		if err := (Section{Title: "Docs", Role: RoleWiki, Wiki: w}).Validate(); err != nil {
			t.Errorf("wiki section %+v was refused: %v", w, err)
		}
	}
}

func TestTwoSectionsCannotShareATitle(t *testing.T) {
	err := ValidateSections([]Section{
		{Title: "Mine", Role: RoleCode},
		{Title: "Mine", Role: RoleIssues},
	})
	if err == nil || !strings.Contains(err.Error(), "Mine") {
		t.Fatalf("two sections called Mine gave %v; a title is the only handle a refusal has", err)
	}
}

// featureDecisions is the SECOND place each descriptor field's capability is
// written down, and the only reason the walk below grades anything.
//
// sectionField.Feature cannot grade itself: a test that read the column and
// asserted the column would pass whatever the column said. So every field is
// listed here with the feature it must declare -- "" for one that needs none,
// and a reason, because a row that needs none needs a decision rather than a
// blank.
//
// It is a list rather than a lookup the walk consults opportunistically: the
// walk drives sectionFields(), so a field with no entry here FAILS. That is
// what makes a new capability-bearing field impossible to add ungraded, which
// is the claim D3 makes for the column and which the eight hand-written cases
// this replaced did not deliver -- issues.project, issues.assignee,
// issues.sprint and code.repos appeared in none of them.
var featureDecisions = []struct {
	field   string
	feature string
	why     string
}{
	{"issues.project", "", "every tracker narrows by project; it is the ordinary case"},
	{"issues.mine", "", "both trackers have assigned-to-me as a first-class filter"},
	{"issues.assignee", "", "a general assignee filter works on both; only the BY-LOGIN " +
		"spelling is in doubt, and that is tracker.FeatureAssigneeByLogin's own question, " +
		"asked of a login the adapter resolves rather than of this key"},
	{"issues.sprint", "sprint", "only Jira has a sprint: GitLab's tracker refuses it by name " +
		"(an iteration is not modelled) and GitHub's does too since #145 (a milestone is not a " +
		"sprint), so accepting it at load everywhere was accepted-at-load, refused-at-fetch (#151)"},
	{"issues.jql", "raw-query", "Jira has a query language and GitLab issues deliberately " +
		"declare none: an approximation is a filter that silently returns the wrong set"},
	{"code.repos", "", "a repository list is what every code host addresses a listing by"},
	{"code.state", "", "forge.PRFilter.State documents that vocabulary as each adapter's to " +
		"map or refuse BY NAME; a word list here would be a second answer to it"},
	{"code.mine", "author-mine", "it fills forge.PRFilter.AuthorMine, which an adapter answers " +
		"from its own identity or refuses by name (#131) -- Bitbucket and GitLab can (#150), " +
		"GitHub's listing has no author filter"},
	{"code.reviewer", "reviewer-by-login", "each host's reviewer parameter is measured before it is " +
		"declared (#150); GitHub's listing ignores one"},
	{"code.reviewerMine", "reviewer-mine", "a separate capability from the login spelling by D2: " +
		"a host identifying an account by opaque id can express me and not a login"},
	{"wiki.space", "structured-query", "a wiki section is always a search -- a space alone is " +
		"sent as the CQL Enter on the spaces list asks for -- and a GitLab wiki cannot be searched " +
		"at all, so accepting it at load was accepted-at-load, refused-at-fetch (#163)"},
	{"wiki.cql", "structured-query", "Confluence has one and a GitLab wiki does not"},
}

// RequiredFeatures is D5's rule on this side of the seam: which fields need a
// declaration, and which one. The name it replaced -- RawQuery -- answered for
// jql and cql only, and the case this test's predecessor carried, "code never
// has one", was the defect written down as an expectation.
//
// This WALKS sectionFields() rather than listing cases, against
// featureDecisions above. Eight hand-written cases against twelve rows left
// four fields graded by nothing, so a spurious feature on one of them -- which
// refuses every user section naming that key at startup -- and a new
// capability-bearing field arriving with no feature at all were both invisible
// to the whole suite.
//
// Each row is graded twice: the column itself, and the value RequiredFeatures
// actually reports for a section stating that field. The second half is not a
// restatement of the first -- it is what catches a correct column that the
// method does not read.
//
// The SPELLING of each feature is graded against the adapter constants in
// internal/cli's TestTheFeatureNamesAreTheAdaptersOwn, because this package
// imports no adapter package.

// wantDecided is how many descriptor fields featureDecisions is expected to
// grade. Bumping it is a deliberate act -- it means a new capability-bearing
// field was added to the descriptor on purpose, not that the count drifted.
const wantDecided = 12

func TestEveryCapabilityBearingFieldNamesItsFeature(t *testing.T) {
	decided := map[string]string{}
	for _, d := range featureDecisions {
		if _, dup := decided[d.field]; dup {
			t.Fatalf("%s is decided twice in featureDecisions", d.field)
		}
		if d.why == "" {
			t.Errorf("%s carries no reason; a field's capability is a decision, not a blank", d.field)
		}
		decided[d.field] = d.feature
	}
	walked := 0
	for _, f := range sectionFields() {
		want, ok := decided[f.Name]
		if !ok {
			t.Errorf("%s is a descriptor field that featureDecisions does not grade. Decide whether "+
				"it needs an adapter to declare a capability and say so there -- a row nothing "+
				"grades is how a field accepted at load and refused at fetch arrives", f.Name)
			continue
		}
		walked++
		delete(decided, f.Name)
		switch {
		case want == "" && f.Feature != "":
			t.Errorf("%s declares feature %q; featureDecisions says it needs none, because %s. "+
				"A spurious feature refuses every section naming this key at startup",
				f.Name, f.Feature, reasonFor(f.Name))
		case want != "" && f.Feature == "":
			t.Errorf("%s declares no feature; it needs %q, because %s. A capability-bearing field "+
				"with no feature is accepted at load and refused at fetch",
				f.Name, want, reasonFor(f.Name))
		case f.Feature != want:
			t.Errorf("%s declares feature %q, want %q", f.Name, f.Feature, want)
		}
		// The column is what the table says; this is what a section built from
		// that row actually reports. A method that stopped reading the column
		// would pass every assertion above.
		s := Section{Title: "q", Role: f.Role}
		f.Set(&s)
		var expect []SectionFeature
		if want != "" {
			expect = []SectionFeature{{Field: f.Name, Feature: want}}
		}
		if got := s.RequiredFeatures(); !reflect.DeepEqual(got, expect) {
			t.Errorf("a section stating %s reports RequiredFeatures %+v, want %+v", f.Name, got, expect)
		}
	}
	for name := range decided {
		t.Errorf("featureDecisions grades %q, which sectionFields no longer has", name)
	}
	// If this drifts the loop has stopped asserting what it says it asserts.
	//
	// walked counts the fields that were GRADED, not the fields that exist --
	// a field featureDecisions does not carry is reported above and skipped
	// here -- so the message says both numbers. "12 walked; the descriptor
	// has 12" while the descriptor had thirteen was true of the count and
	// wrong about the descriptor, which is the one thing a reader of this
	// line needs right.
	if walked != wantDecided {
		t.Fatalf("%d of the descriptor's %d fields were graded and %d are decided in "+
			"featureDecisions; wantDecided is %d -- bump it if the new field is deliberate",
			walked, len(sectionFields()), len(featureDecisions), wantDecided)
	}
}

func reasonFor(field string) string {
	for _, d := range featureDecisions {
		if d.field == field {
			return d.why
		}
	}
	return "no reason is recorded"
}

// Two keys, two plain JSON types, no union and no custom unmarshaller. The
// second half of this test is what stops a union creeping back: a boolean in
// the string key must be a parse error, not a sentinel.
func TestTheTwoReviewerKeysAreOrdinaryJSON(t *testing.T) {
	c, err := Load(writeTemp(t, `{"tui": {"sections": [
		{"title": "Alice", "role": "code", "code": {"reviewer": "a.reviewer"}},
		{"title": "Review", "role": "code", "code": {"reviewerMine": true}}
	]}}`))
	if err != nil {
		t.Fatal(err)
	}
	got := c.Sections()
	if len(got) != 2 {
		t.Fatalf("%d sections", len(got))
	}
	if got[0].Code.Reviewer != "a.reviewer" || got[0].Code.ReviewerMine {
		t.Errorf("a named reviewer decoded as %+v", got[0].Code)
	}
	if got[1].Code.Reviewer != "" || !got[1].Code.ReviewerMine {
		t.Errorf("reviewerMine decoded as %+v", got[1].Code)
	}
	if _, err := Load(writeTemp(t, `{"tui": {"sections": [
		{"title": "Review", "role": "code", "code": {"reviewer": true}}
	]}}`)); err == nil {
		t.Fatal(`"reviewer": true was accepted; the key is a login, and "me" is reviewerMine`)
	}
}

// D5's second rule, which is half the design: a declared list stands alone.
// The assertion that matters is that NOTHING survives into the user's first
// section but what they wrote -- the element-wise merge the design refuses,
// which would arrive by accident through json.Unmarshal decoding into a
// pre-seeded slice.
func TestADeclaredSectionListIsExactlyWhatWasWritten(t *testing.T) {
	c, err := Load(writeTemp(t, `{"tui": {"sections": [
		{"title": "Only this", "role": "wiki", "wiki": {"space": "OPS"}}
	]}}`))
	if err != nil {
		t.Fatal(err)
	}
	got := c.Sections()
	if len(got) != 1 {
		t.Fatalf("declaring one section gave %d", len(got))
	}
	if got[0].Title != "Only this" || got[0].Role != RoleWiki || got[0].Wiki.Space != "OPS" {
		t.Fatalf("the declared section came back as %+v", got[0])
	}
	if got[0].Code.Mine || got[0].Code.State != "" || got[0].Code.ReviewerMine || got[0].Code.Reviewer != "" {
		t.Fatalf("a field the user did not state appeared in their first section: %+v", got[0])
	}
}

func TestNoTUIBlockDeclaresNoSections(t *testing.T) {
	c, err := Load(writeTemp(t, `{"defaultOrganisation": "acme"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Sections(); got != nil {
		t.Fatalf("%d sections with no tui block; the Overview and derived tabs are not this list", len(got))
	}
}

// An empty list stays non-nil, so a layer stating "none" still stops the
// layers below it in board().
func TestAnEmptySectionListIsDeclaredButEmpty(t *testing.T) {
	c, err := Load(writeTemp(t, `{"tui": {"sections": []}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Sections(); got == nil || len(got) != 0 {
		t.Fatalf(`"sections": [] gave %v`, got)
	}
}

func TestSectionsSurviveTheRestOfTheUserDocument(t *testing.T) {
	c, err := Load(writeTemp(t, `{
		"defaultOrganisation": "acme",
		"jira": {"project": "ABC"},
		"tui": {"sections": [{"title": "Review", "role": "code", "code": {"reviewerMine": true, "state": "open"}}]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultOrganisation != "acme" || c.Eff.String("jira", "project") != "ABC" {
		t.Fatal("the rest of the document stopped loading once tui was added")
	}
	got := c.Sections()
	if len(got) != 1 || !got[0].Code.ReviewerMine || got[0].Code.State != "open" {
		t.Fatalf("sections = %+v", got)
	}
}

func TestABadSectionInTheUserFileIsAParseError(t *testing.T) {
	if _, err := Load(writeTemp(t, `{"tui": {"sections": [{"title": "x", "role": "code", "code": {"mine": "yes"}}]}}`)); err == nil {
		t.Fatal(`code.mine "yes" loaded without complaint`)
	}
}

// A key the descriptor does not have is refused by the section's title, not
// dropped (#156). Dropped, "reviwer" or a top-level "mine" loaded as a section
// with no filter -- every pull request under a title claiming one.
func TestAnUnknownSectionKeyIsRefusedByTitle(t *testing.T) {
	for name, doc := range map[string]string{
		"misspelled in the role block": `{"tui": {"sections": [{"title": "Waiting", "role": "code", "code": {"reviwer": "b.dev"}}]}}`,
		"role key at the top level":    `{"tui": {"sections": [{"title": "Waiting", "role": "code", "mine": true}]}}`,
	} {
		_, err := Load(writeTemp(t, doc))
		if err == nil {
			t.Errorf("%s: loaded without complaint", name)
			continue
		}
		for _, want := range []string{`"Waiting"`, "unknown field"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q does not name %s", name, err, want)
			}
		}
	}
	_, err := Load(writeTemp(t, `{"tui": {"sectons": [{"title": "x", "role": "code"}]}}`))
	if err == nil || !strings.Contains(err.Error(), `"sectons"`) {
		t.Errorf("a misspelled sections key was not refused by name: %v", err)
	}
}

// Sections are a fact about a PERSON. A profile that shipped some would be this
// repository picking one company's saved queries as the real ones, and would put
// a project key and a repository list into a file the boundary test derives its
// forbidden terms from. Load is the only thing that unmarshals into Config and
// it reads the user's file, so this cannot happen by the code paths that exist
// -- this guards against somebody adding a path.
func TestNoShippedProfileDeclaresSections(t *testing.T) {
	for _, d := range shippedProfiles(t) {
		raw, err := os.ReadFile(d.Origin)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"tui"`) {
			t.Errorf("profile %s declares a tui block; sections belong in the user's own config", d.Origin)
		}
	}
}

func TestFromIsCheckedForShapeAndRefusedOnNotifications(t *testing.T) {
	for _, tc := range []struct {
		s    Section
		want string
	}{
		{Section{Title: "A", Role: RoleIssues, From: "org:pub"},
			`tui section "A" names "from" "org:pub", which is qualified; "from" names an organisation only, so write "pub"`},
		{Section{Title: "B", Role: RoleIssues, From: "pub\x1b"},
			`tui section "B" names a "from" holding a character that is not printable`},
		{Section{Title: "C", Role: RoleNotifications, From: "pub"},
			`tui section "C" is a notifications section, which already reads the watched items of every organisation the project binds; it takes no "from"`},
	} {
		if err := tc.s.Validate(); err == nil || err.Error() != tc.want {
			t.Errorf("%s: want %q, got %v", tc.s.Title, tc.want, err)
		}
	}
	if err := (Section{Title: "D", Role: RoleIssues, From: "pub"}).Validate(); err != nil {
		t.Fatalf("a plain from was refused: %v", err)
	}
}

// TestACISectionIsRefusedAsAWhole: ci is an organisation role and so is in
// SectionRoles, but no board section draws it, and accepting one would load a
// tab nothing can fill.
func TestACISectionIsRefusedAsAWhole(t *testing.T) {
	err := Section{Title: "Some list", Role: RoleCI}.Validate()
	if err == nil || !strings.Contains(err.Error(), "Some list") || !strings.Contains(err.Error(), `"ci"`) {
		t.Fatalf("a ci section was not refused by name: %v", err)
	}
	if strings.Contains(err.Error(), "wiki, ci") {
		t.Errorf("the refusal lists ci among the roles the board can show: %v", err)
	}
}

// TestAJiraBoardKeyIsRefusedInTuiSections: a board tab is the TUI's own,
// minted by tui.JiraBoardSection from a board internal/cli read off the
// server. Neither its role nor its board id is something a hand-written
// section can state: the role is refused as unknown where every section is
// validated, and the id as a key the descriptor does not have, at decode.
func TestAJiraBoardKeyIsRefusedInTuiSections(t *testing.T) {
	c, err := Load(writeTemp(t, `{"tui": {"sections": [{"title": "X", "role": "jira-board"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	err = ValidateSections(c.Sections())
	if err == nil || !strings.Contains(err.Error(), `"X"`) || !strings.Contains(err.Error(), `"jira-board"`) {
		t.Errorf("a jira-board section was not refused as an unknown role: %v", err)
	}
	_, err = Load(writeTemp(t, `{"tui": {"sections": [{"title": "X", "role": "issues", "JiraBoard": 1}]}}`))
	if err == nil || !strings.Contains(err.Error(), "unknown field") || !strings.Contains(err.Error(), `"X"`) {
		t.Errorf("a section stating JiraBoard was not refused as an unknown key: %v", err)
	}
}
