package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

func fullDefaults() create.PRDefaults {
	return create.PRDefaults{
		Target: "develop", Reviewers: []string{"c.dev", "d.dev"}, ReviewersKnown: true,
		HasGroups: true,
		Groups: []forge.ReviewerGroup{
			{Name: "qa", Members: []string{"a", "b"}},
			{Name: "core", Members: []string{"a", "b", "c"}},
		},
	}
}

// fill types a title and a description where a person would: on the empty
// lines between the header and the scissors.
func fill(t *testing.T, template, title, body string) string {
	t.Helper()
	i := strings.Index(template, "\n"+scissors)
	if i < 0 {
		t.Fatalf("no scissors line in the template:\n%s", template)
	}
	head := strings.TrimRight(template[:i], "\n")
	return head + "\n\n" + title + "\n\n" + body + "\n" + template[i+1:]
}

func TestTheCreateTemplateRoundTripsItsDefaults(t *testing.T) {
	tpl := renderPRTemplate(forge.ParseRepoRef("PROJ/repo-one"), "feature/x", fullDefaults())
	for _, want := range []string{"Target: develop\n", "Reviewers: c.dev, d.dev\n", scissors,
		"PROJ/repo-one from feature/x", "core (3), qa (2)"} {
		if !strings.Contains(tpl, want) {
			t.Fatalf("template lacks %q:\n%s", want, tpl)
		}
	}
	r, err := parsePRTemplate(fill(t, tpl, "Add it", "why"))
	if err != nil || r == nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if r.Target != "develop" || r.Title != "Add it" || r.Body != "why" {
		t.Fatalf("request = %+v", r)
	}
	if !r.NoDefaultReviewers || len(r.Reviewers) != 2 || r.Reviewers[0] != "c.dev" || r.Reviewers[1] != "d.dev" {
		t.Fatalf("reviewers = %v (NoDefaultReviewers %v); what was saved is what is sent", r.Reviewers, r.NoDefaultReviewers)
	}
}

func TestAnUntouchedCreateTemplateAborts(t *testing.T) {
	r, err := parsePRTemplate(renderPRTemplate(forge.ParseRepoRef("PROJ/repo-one"), "feature/x", fullDefaults()))
	if r != nil || err != nil {
		t.Fatalf("r = %+v, err = %v; an empty title must abort quietly", r, err)
	}
}

// Jira wiki markup's numbered list is "# item", and a Markdown heading is
// "## Testing". Stripping every # line, as comment templates do, would delete
// both without a word.
func TestAHashLineInTheDescriptionSurvives(t *testing.T) {
	raw := "Target: develop\n\nTitle\n\n# Steps\n# one\n## Testing\n" + scissors + "\n# instructions\n"
	r, err := parsePRTemplate(raw)
	if err != nil || r == nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if r.Body != "# Steps\n# one\n## Testing" {
		t.Fatalf("body = %q", r.Body)
	}
}

func TestTheHeaderRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"Reviewer: a\n\nT", `unknown header "Reviewer:"`},
		{"Reviewer: a\n\nT", "Target, Reviewers, Groups"},
		{"Target: a\nTarget: b\n\nT", "Target: is given twice"},
		{"Fix: login\n\nbody", `unknown header "Fix:"`},
		{"Fix: login\n\nbody", "blank line above it"},
	} {
		_, err := parsePRTemplate(c.raw)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("parse(%q) err = %v, want it to mention %q", c.raw, err, c.want)
		}
	}
}

// A title typed straight under the header, with no blank line between, makes
// the first block something other than all "Key: value" -- which would read
// the whole header as the title and send none of it, with no error. A block
// that opens on a key this template knows was meant as a header.
func TestATitleTypedStraightUnderTheHeaderIsRefused(t *testing.T) {
	for _, raw := range []string{
		"Target: develop\nAdd it\n\nbody",
		"Target: develop\nReviewers: a\n# note\n\nT",
		"reviewers: a\nAdd it",
		// The first key mistyped does not make the rest of the block a
		// title: a known key further down still says it was a header.
		"Taget: develop\nReviewers: a\nAdd it",
	} {
		r, err := parsePRTemplate(raw)
		if err == nil || !strings.Contains(err.Error(), "blank line") {
			t.Errorf("parse(%q) = %+v, %v; want a refusal asking for a blank line", raw, r, err)
		}
	}
	// A title shaped like an unknown key, with a description under it, is
	// still a title: the brief's rule for a template whose header was deleted.
	if r, err := parsePRTemplate("Fix: login\nmore"); err != nil || r == nil || r.Title != "Fix: login" {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	// A block that opens on a title has no header, whatever a later line of
	// its description reads like.
	if r, err := parsePRTemplate("Fix the login\nTarget: faster sign-in"); err != nil || r == nil || r.Title != "Fix the login" {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}

func TestATitleThatLooksLikeAHeaderNeedsABlankLineAbove(t *testing.T) {
	r, err := parsePRTemplate("\nFix: login\n\nbody")
	if err != nil || r == nil || r.Title != "Fix: login" || r.Body != "body" {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}

func TestATitleWithNoHeaderAtAll(t *testing.T) {
	r, err := parsePRTemplate("Fix the login\nmore")
	if err != nil || r == nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if r.Title != "Fix the login" || r.Body != "more" || r.Target != "" || r.NoDefaultReviewers {
		t.Fatalf("request = %+v", r)
	}
}

func TestHeaderKeysIgnoreCaseAndListsDropBlanks(t *testing.T) {
	r, err := parsePRTemplate("target: develop\nREVIEWERS: a, ,b\ngroups: core\n\nT")
	if err != nil || r == nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if r.Target != "develop" || strings.Join(r.Reviewers, "|") != "a|b" || strings.Join(r.Groups, "|") != "core" {
		t.Fatalf("request = %+v", r)
	}
}

func TestDeletingTheReviewersLineMeansServerDefaults(t *testing.T) {
	r, err := parsePRTemplate("Target: develop\n\nT")
	if err != nil || r == nil || r.NoDefaultReviewers {
		t.Fatalf("r = %+v, err = %v; no Reviewers line must leave the server's defaults on", r, err)
	}
}

func TestAnEmptyReviewersLineMeansNobody(t *testing.T) {
	r, err := parsePRTemplate("Reviewers:\n\nT")
	if err != nil || r == nil || !r.NoDefaultReviewers || len(r.Reviewers) != 0 {
		t.Fatalf("r = %+v, err = %v; an empty Reviewers line means nobody", r, err)
	}
}

func TestATemplateSavedWithCRLFStillParses(t *testing.T) {
	tpl := renderPRTemplate(forge.ParseRepoRef("PROJ/repo-one"), "feature/x", fullDefaults())
	raw := strings.ReplaceAll(fill(t, tpl, "Add it", "why"), "\n", "\r\n")
	r, err := parsePRTemplate(raw)
	if err != nil || r == nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if r.Title != "Add it" || r.Target != "develop" || r.Body != "why" {
		t.Fatalf("request = %+v", r)
	}
}

func TestAFailedReviewerReadLeavesTheLineOut(t *testing.T) {
	d := create.PRDefaults{Target: "develop", Problems: []string{"the default reviewers: boom"}}
	tpl := renderPRTemplate(forge.ParseRepoRef("PROJ/repo-one"), "feature/x", d)
	for _, line := range strings.Split(tpl, "\n") {
		if strings.HasPrefix(line, "Reviewers:") {
			t.Fatalf("an unknown default wrote %q, which would mean nobody:\n%s", line, tpl)
		}
	}
	if !strings.Contains(tpl, "# could not read the default reviewers: boom") {
		t.Fatalf("the failed read is not said:\n%s", tpl)
	}
}

func TestTheGroupsLineIsOnlyDescribedWhereTheHostHasGroups(t *testing.T) {
	d := fullDefaults()
	d.HasGroups, d.Groups = false, nil
	if tpl := renderPRTemplate(forge.ParseRepoRef("PROJ/repo-one"), "feature/x", d); strings.Contains(tpl, "Groups") {
		t.Fatalf("a host without reviewer groups was offered them:\n%s", tpl)
	}
}

func TestWithErrorReplacesTheLastRefusal(t *testing.T) {
	raw := "Target: develop\n\nTitle\n\n# Steps\n" + scissors + "\n# instructions\n"
	once := withError(raw, errors.New("first"))
	twice := withError(once, errors.New("branch 'x' is not on the server\n  git push -u origin x"))
	if strings.Contains(twice, "first") {
		t.Fatalf("the earlier refusal piled up:\n%s", twice)
	}
	for _, want := range []string{"# error: branch 'x' is not on the server\n", "# error:   git push -u origin x\n"} {
		if !strings.Contains(twice, want) {
			t.Fatalf("lacks %q:\n%s", want, twice)
		}
	}
	// The way to retry as it is -- deleting the error lines -- is said once,
	// however many refusals came before: an unchanged save cancels, and
	// nothing else in the buffer tells a person so.
	if n := strings.Count(twice, retryHint); n != 1 {
		t.Fatalf("the retry instruction appears %d times, want 1:\n%s", n, twice)
	}
	if !strings.Contains(twice, "# error:   git push -u origin x\n"+retryHint+"\n") {
		t.Fatalf("the retry instruction is not directly under the refusal:\n%s", twice)
	}
	above := func(s string) string { return s[:strings.Index(s, scissors)] }
	if above(twice) != above(raw) {
		t.Fatalf("the text above the scissors changed:\n%q\n%q", above(raw), above(twice))
	}
	if r, err := parsePRTemplate(twice); err != nil || r == nil || r.Body != "# Steps" {
		t.Fatalf("the reopened buffer no longer parses to what was typed: r = %+v, err = %v", r, err)
	}
}

// The missing-fields report carries blank lines. Written as "# error: " they
// end in a space an editor may strip, and "# error:" alone no longer matched
// the prefix, so every later refusal stacked on the remains of the last.
func TestARefusalSurvivesAnEditorStrippingTrailingWhitespace(t *testing.T) {
	raw := "Project: PROJ\n\nIt broke\n" + scissors + "\n# instructions\n"
	once := withError(raw, errors.New("\ncannot create PROJ/Task - required field(s) missing:\n\n  first\n"))
	lines := strings.Split(once, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	twice := withError(strings.Join(lines, "\n"), errors.New("second"))
	for _, l := range strings.Split(twice, "\n") {
		if strings.HasPrefix(l, "# error:") && l != "# error: second" {
			t.Fatalf("a line of the first refusal survived the second, %q:\n%s", l, twice)
		}
	}
	if !strings.Contains(twice, scissors+"\n# error: second\n"+retryHint+"\n# instructions\n") {
		t.Fatalf("buffer:\n%s", twice)
	}
}

func TestWithErrorWhenTheScissorsWereDeleted(t *testing.T) {
	got := withError("Target: develop\n\nTitle\n", errors.New("boom"))
	if !strings.Contains(got, scissors+"\n# error: boom") || !strings.HasPrefix(got, "Target: develop\n\nTitle") {
		t.Fatalf("got:\n%s", got)
	}
}

func issueDefaults() create.IssueDefaults {
	return create.IssueDefaults{
		Project: "PROJ", HasTypes: true, Type: "Task",
		Types:    []create.IssueType{{Name: "Task"}, {Name: "Bug"}, {Name: "Sub-task", Subtask: true}},
		Required: []create.RequiredField{{ID: "customfield_10200", Name: "Team"}},
	}
}

func TestTheIssueTemplateRoundTrips(t *testing.T) {
	tpl := renderIssueTemplate(issueDefaults(), "")
	for _, want := range []string{"Project: PROJ\n", "Type: Task\n", "Link-Type: Relates\n", scissors,
		"Task, Bug", "Sub-task", "Team (customfield_10200)"} {
		if !strings.Contains(tpl, want) {
			t.Fatalf("template lacks %q:\n%s", want, tpl)
		}
	}
	raw := strings.Replace(fill(t, tpl, "It broke", "# Steps\n# one"), "Field:", "Field: customfield_10200=Core", 1)
	r, err := parseIssueTemplate(raw)
	if err != nil || r == nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if r.Project != "PROJ" || r.Type != "Task" || r.Summary != "It broke" || r.Description != "# Steps\n# one" ||
		r.LinkType != "Relates" || strings.Join(r.Fields, "|") != "customfield_10200=Core" {
		t.Fatalf("request = %+v", r)
	}
}

func TestAnIssueTemplateFromAnIssuePreFillsRelatedAndSaysHowToMakeASubTask(t *testing.T) {
	tpl := renderIssueTemplate(issueDefaults(), "PROJ-1")
	// "clear Related" because following the hint otherwise links the
	// sub-task to its own parent as well.
	if !strings.Contains(tpl, "Related: PROJ-1\n") || !strings.Contains(tpl, "Parent to PROJ-1, and clear Related.") {
		t.Fatalf("template:\n%s", tpl)
	}
	r, err := parseIssueTemplate(fill(t, tpl, "Follow-up", ""))
	if err != nil || r == nil || strings.Join(r.RelatedTo, "|") != "PROJ-1" {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}

func TestTheIssueTemplateOffersNoJiraLinesWithoutTypes(t *testing.T) {
	tpl := renderIssueTemplate(create.IssueDefaults{Project: "acme/widgets"}, "")
	for _, absent := range []string{"Type:", "Parent:", "Field:"} {
		for _, line := range strings.Split(tpl, "\n") {
			if strings.HasPrefix(line, absent) {
				t.Fatalf("a tracker without types was offered %q:\n%s", line, tpl)
			}
		}
	}
}

func TestFieldAndRelatedRepeatAndEmptyFieldIsIgnored(t *testing.T) {
	r, err := parseIssueTemplate("Related: PROJ-1, PROJ-2\nRelated: PROJ-3\nField:\nField: a=1\nfield: b=2\n\nS")
	if err != nil || r == nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if strings.Join(r.RelatedTo, "|") != "PROJ-1|PROJ-2|PROJ-3" || strings.Join(r.Fields, "|") != "a=1|b=2" {
		t.Fatalf("request = %+v", r)
	}
}

func TestTheIssueHeaderRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"Typ: Bug\n\nS", `unknown header "Typ:"`},
		{"Typ: Bug\n\nS", "Project, Type, Parent, Assignee, Labels, Related, Link-Type, Field"},
		{"Type: Bug\nType: Task\n\nS", "Type: is given twice"},
		{"Target: develop\n\nS", `unknown header "Target:"`},
		{"Project: PROJ\nIt broke\n\nS", `"It broke" is not a "Key: value" header line`},
	} {
		if _, err := parseIssueTemplate(c.raw); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("parse(%q) err = %v, want %q", c.raw, err, c.want)
		}
	}
}

func TestAnUntouchedIssueTemplateAborts(t *testing.T) {
	if r, err := parseIssueTemplate(renderIssueTemplate(issueDefaults(), "PROJ-1")); r != nil || err != nil {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}

func TestAnEmptyLinkTypeMeansRelates(t *testing.T) {
	r, err := parseIssueTemplate("Related: PROJ-1\nLink-Type:\n\nS")
	if err != nil || r == nil || r.LinkType != "Relates" {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}
