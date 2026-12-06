package tui

import (
	"go/ast"
	"reflect"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

func TestACodeSectionBecomesAPRFilter(t *testing.T) {
	for _, tc := range []struct {
		name    string
		section config.Section
		want    forge.PRFilter
	}{
		// code.mine becomes AuthorMine and nothing else: no login is resolved
		// for it, because "whoever this credential is" is the adapter's
		// question (#131) -- the same shape ReviewerMine already had.
		{"mine", config.Section{Title: "Mine", Role: config.RoleCode,
			Code: config.CodeSection{Mine: true, State: "open"}},
			forge.PRFilter{State: "open", AuthorMine: true}},
		{"not mine", config.Section{Title: "Everything", Role: config.RoleCode,
			Code: config.CodeSection{State: "merged"}},
			forge.PRFilter{State: "merged"}},
		{"limit travels", config.Section{Title: "Mine", Role: config.RoleCode, Limit: 20,
			Code: config.CodeSection{Mine: true, State: "open"}},
			forge.PRFilter{State: "open", AuthorMine: true, Limit: 20}},
		// A reviewer section must NOT set AuthorMine: that would list what the
		// person wrote rather than what is waiting on them, and would look
		// right on a screen nobody has checked.
		{"reviewerMine does not touch AuthorMine", config.Section{Title: "Review", Role: config.RoleCode,
			Code: config.CodeSection{ReviewerMine: true, State: "open"}},
			forge.PRFilter{State: "open", ReviewerMine: true}},
		// The state is what `antler pr list --state` would be handed: its own
		// default when the section states none, lower-cased as runPRs does.
		// Sent as "" instead, Bitbucket's state table refuses it and GitHub
		// reads it as open -- one section, two answers.
		{"no state is the command's own default", config.Section{Title: "Any", Role: config.RoleCode},
			forge.PRFilter{State: "open"}},
		{"a state is lower-cased", config.Section{Title: "Merged", Role: config.RoleCode,
			Code: config.CodeSection{State: "Merged"}},
			forge.PRFilter{State: "merged"}},
	} {
		if got := prFilter(tc.section); got != tc.want {
			t.Errorf("%s: prFilter = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// #120's two fields are wired now -- 5d45758 landed them and prFilter sets
// both. This test was what stopped that being forgotten: it skipped while
// neither field existed and failed the moment they did. It stays as the guard
// for the other direction -- it fails if either field is later dropped from
// the filter, and if a successor lands only half of D6.
//
// Reflection rather than direct field references, because direct ones would not
// compile until #120 lands and this file has to compile today.
func TestTheReviewerWiringLandsWithIssue120(t *testing.T) {
	typ := reflect.TypeOf(forge.PRFilter{})
	_, hasLogin := typ.FieldByName("Reviewer")
	_, hasMine := typ.FieldByName("ReviewerMine")
	switch {
	case !hasLogin && !hasMine:
		t.Skip(`#120 has not landed: forge.PRFilter carries neither a field named "Reviewer" nor one named ` +
			`"ReviewerMine" yet. This check matches on those two EXACT names via reflect.Type.FieldByName -- ` +
			`if #120 lands them under different names (say, ReviewerLogin/OnlyMyReviews), both lookups miss, ` +
			`this test keeps skipping forever, and silently, and it will need updating to whatever names #120 ` +
			`actually used before it can verify anything again.`)
	case hasLogin != hasMine:
		t.Fatalf("forge.PRFilter has Reviewer=%v ReviewerMine=%v; D6 as amended says BOTH, because a "+
			"login-only field reproduces the old author login's defect on GitLab and GitHub", hasLogin, hasMine)
	}
	for _, tc := range []struct {
		name     string
		section  config.Section
		login    string
		mine     bool
		wantAuth bool
	}{
		{"me", config.Section{Title: "Review", Role: config.RoleCode,
			Code: config.CodeSection{ReviewerMine: true}}, "", true, false},
		{"a login", config.Section{Title: "Alice", Role: config.RoleCode,
			Code: config.CodeSection{Reviewer: "someone"}}, "someone", false, false},
		{"unstated", config.Section{Title: "Mine", Role: config.RoleCode,
			Code: config.CodeSection{Mine: true}}, "", false, true},
	} {
		got := reflect.ValueOf(prFilter(tc.section))
		login := got.FieldByName("Reviewer")
		mine := got.FieldByName("ReviewerMine")
		if login.Kind() != reflect.String || login.String() != tc.login {
			t.Errorf("%s: PRFilter.Reviewer = %v, want %q -- prFilter must copy "+
				"s.Code.Reviewer through unchanged", tc.name, login, tc.login)
		}
		if mine.Kind() != reflect.Bool || mine.Bool() != tc.mine {
			t.Errorf("%s: PRFilter.ReviewerMine = %v, want %v -- prFilter must copy "+
				"s.Code.ReviewerMine through as a bool, resolving no login for it", tc.name, mine, tc.mine)
		}
		if a := got.FieldByName("AuthorMine"); a.Kind() != reflect.Bool || a.Bool() != tc.wantAuth {
			t.Errorf("%s: PRFilter.AuthorMine = %v, want %v; a reviewer filter must never be written as an author",
				tc.name, a, tc.wantAuth)
		}
	}
}

// This package may hold configuration DATA and must not ask configuration
// QUESTIONS. Options carries []config.Section because pkg/config is where
// the document's shape is decoded and a second copy would drift; that is the
// whole of the licence, and the allowlist below is its extent.
//
// Written as an ast scan rather than a convention for the reason rails_test.go
// gives for its own: a rail that is reviewed rather than asserted stops holding
// the first time nobody looks. forEachProductionFile is that file's helper.
func TestTheTUIUsesConfigForSectionDataOnly(t *testing.T) {
	// Config's board and section functions are deliberately NOT here.
	// Production code in this package may hold the config.Section TYPE and
	// its role constants -- that is the whole of Options' licence -- but
	// calling one is this package answering a configuration
	// QUESTION rather than being handed the answer: Sections would
	// give it a second opinion on what dashboard a person gets
	// (internal/cli's runTUI already calls Cfg.Sections(), which is the one
	// place that answer is decided), and ValidateSections would let it decide
	// for itself whether a list is acceptable rather than trusting the
	// refusal internal/cli's planSections already ran before the program
	// started. Allowing either here would make this rail pass while the
	// invariant it exists to check -- config.Section is DATA here, and a
	// resolution question asked twice is a resolution question that can
	// disagree with itself -- silently stopped holding.
	allowed := map[string]bool{
		"Section": true, "IssuesSection": true, "CodeSection": true, "WikiSection": true,
		"Role": true, "RoleIssues": true, "RoleCode": true, "RoleWiki": true, "AllRoles": true,
		// tui.theme is data of the same standing (#128): the TYPE only,
		// decoded by pkg/config and handed to ResolveTheme by
		// internal/cli. It carries style names and colours, never a source.
		"Theme": true,
		// The fourth section role (#127) is a role constant like the three
		// above it: a word a section's Role is compared against, not a
		// question. SectionRoles stays out, as AllRoles' counterpart nothing
		// here needs.
		"RoleNotifications": true,
		// The CI tab's role, likewise: a word the TUI compares a section's
		// Role against, as it does RoleNotifications. internal/cli builds the
		// tab; ValidateSections still refuses the role in a hand-written list.
		"RoleCI": true,
		// ShowValue is how every message shows a name a document supplied:
		// a pure function of a string, not a configuration question, so the
		// TUI's refusals name an organisation exactly as planBoard does.
		"ShowValue": true,
	}
	seen := 0
	forEachProductionFile(t, func(path string, file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "config" {
				return true
			}
			seen++
			if !allowed[sel.Sel.Name] {
				t.Errorf("%s reaches config.%s; this package may hold section DATA and must not "+
					"ask configuration questions -- resolution is internal/cli's, and a second "+
					"answer to it is what Options' own comments exist to prevent", path, sel.Sel.Name)
			}
			return true
		})
	})
	if seen == 0 {
		t.Fatal("no config.* reference was found in production code, so this check is asserting nothing")
	}
}
