package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

const me = "psample"

func prWith(reviewers []forge.Reviewer, draft bool) forge.PullRequest {
	return forge.PullRequest{
		ID: 823, Title: "Fix the login redirect", State: "OPEN",
		Draft: draft, Reviewers: reviewers,
	}
}

func rev(status, name string) forge.Reviewer {
	return forge.Reviewer{
		Status:   status,
		Approved: status == "approved",
		User:     forge.User{Name: name, DisplayName: "Someone"},
	}
}

// One badge, not several: the row has a column for it, and two competing
// annotations in one column is how a row stops being readable at a glance. The
// order is by how much the pull request wants something FROM YOU.
func TestBadge(t *testing.T) {
	tests := []struct {
		name       string
		pr         forge.PullRequest
		me         string
		wantText   string
		wantStyle  string
		onlyText   bool
		wantNotTxt string
	}{
		{name: "a PR awaiting my review is the loudest thing it can say",
			pr: prWith([]forge.Reviewer{rev("unapproved", me)}, false), me: me,
			wantText: "review", wantStyle: "attention"},
		{name: "my own approval takes the review badge away",
			pr: prWith([]forge.Reviewer{rev("approved", me)}, false), me: me,
			wantText: "1/1", wantStyle: "ok"},
		{name: "matching ignores case",
			pr: prWith([]forge.Reviewer{rev("unapproved", "PSAMPLE")}, false), me: me,
			wantText: "review", onlyText: true},
		{name: "needs work when nobody is waiting on me",
			pr: prWith([]forge.Reviewer{rev("needs-work", "other")}, false), me: me,
			wantText: "needs work", wantStyle: "warn"},
		{name: "a draft says so",
			pr: prWith(nil, true), me: me,
			wantText: "draft", wantStyle: "muted"},
		{name: "needs work outranks draft",
			pr: prWith([]forge.Reviewer{rev("needs-work", "other")}, true), me: me,
			wantText: "needs work", onlyText: true},
		{name: "a fully approved PR reads as ok",
			pr: prWith([]forge.Reviewer{rev("approved", "a"), rev("approved", "b")}, false), me: me,
			wantText: "2/2", wantStyle: "ok"},
		{name: "a partly approved PR is a bare count",
			pr: prWith([]forge.Reviewer{rev("approved", "a"), rev("unapproved", "b")}, false), me: me,
			wantText: "1/2", wantStyle: ""},
		// "0/0" is not information; an empty column is.
		{name: "a PR with no reviewers wears no badge",
			pr: prWith(nil, false), me: me,
			wantText: "", wantStyle: ""},
		// The identity fetch is allowed to fail. Everything that does not
		// depend on it must still render.
		{name: "needs work survives a failed identity lookup",
			pr: prWith([]forge.Reviewer{rev("needs-work", "other")}, false), me: "",
			wantText: "needs work", wantStyle: "warn"},
		{name: "draft survives a failed identity lookup",
			pr: prWith(nil, true), me: "",
			wantText: "draft", onlyText: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, style := badge(tt.pr, tt.me)
			if text != tt.wantText {
				t.Fatalf("text = %q, want %q", text, tt.wantText)
			}
			if !tt.onlyText && style != tt.wantStyle {
				t.Fatalf("style = %q, want %q", style, tt.wantStyle)
			}
		})
	}
}

// A missing badge is safe; a badge on the wrong pull request is not.
func TestABadgeIsNeverGuessed(t *testing.T) {
	t.Run("someone else's pending review is not mine", func(t *testing.T) {
		text, _ := badge(prWith([]forge.Reviewer{rev("unapproved", "other")}, false), me)
		if text == "review" {
			t.Fatal("another reviewer's pending review was badged as mine")
		}
	})
	// The payload is the server's, so "the field is always there" is not ours
	// to assume.
	t.Run("a reviewer carrying no login never matches", func(t *testing.T) {
		r := forge.Reviewer{Status: "unapproved", User: forge.User{DisplayName: "Someone"}}
		text, _ := badge(prWith([]forge.Reviewer{r}, false), me)
		if text == "review" {
			t.Fatal("a reviewer with no login was matched")
		}
	})
	// Guessing that an unidentified user is a reviewer would put "review" on
	// someone else's pull request.
	t.Run("no identity means no review badge rather than a guess", func(t *testing.T) {
		text, _ := badge(prWith([]forge.Reviewer{rev("unapproved", me)}, false), "")
		if text == "review" {
			t.Fatal("a failed identity lookup produced a review badge anyway")
		}
	})
	// A reviewer must never be matched on their display name: two colleagues
	// can share one, and the login is what antler itself compares against.
	t.Run("a display name is never matched", func(t *testing.T) {
		r := forge.Reviewer{Status: "unapproved",
			User: forge.User{Name: "someone-else", DisplayName: me}}
		text, _ := badge(prWith([]forge.Reviewer{r}, false), me)
		if text == "review" {
			t.Fatal("the badge matched a display name")
		}
	})
}

func TestMyPendingReviewOutranksSomeoneElsesNeedsWork(t *testing.T) {
	pr := prWith([]forge.Reviewer{rev("needs-work", "other"), rev("unapproved", me)}, false)
	if text, _ := badge(pr, me); text != "review" {
		t.Fatalf("badge = %q, want review -- what it wants from YOU comes first", text)
	}
}

// A style name with no entry in the palette degrades to plain, silently -- so
// a typo here would be a badge that never colours and never errors.
func TestEveryStyleABadgeCanReturnIsAKnownOne(t *testing.T) {
	cases := []struct {
		pr forge.PullRequest
		me string
	}{
		{prWith([]forge.Reviewer{rev("unapproved", me)}, false), me},
		{prWith([]forge.Reviewer{rev("needs-work", "o")}, false), me},
		{prWith(nil, true), me},
		{prWith([]forge.Reviewer{rev("approved", "a")}, false), me},
		{prWith([]forge.Reviewer{rev("approved", "a"), rev("unapproved", "b")}, false), me},
		{prWith(nil, false), me},
	}
	for _, c := range cases {
		_, style := badge(c.pr, c.me)
		if style == "" {
			continue // plain is a legitimate answer
		}
		if !knownStyle(style) {
			t.Errorf("badge returned style %q, which the palette does not define", style)
		}
	}
}

// approvalSummary reads the NORMALISED status, not a server's own vocabulary.
// Reading Bitbucket's would score every GitLab reviewer as unapproved, since
// GitLab cannot express needs-work at all.
func TestApprovalSummaryReadsTheNormalisedStatus(t *testing.T) {
	pr := prWith([]forge.Reviewer{
		rev("approved", "a"), rev("needs-work", "b"), rev("unapproved", "c"),
	}, false)
	approved, needs, total := approvalSummary(pr)
	if approved != 1 || needs != 1 || total != 3 {
		t.Fatalf("approved=%d needs=%d total=%d, want 1/1/3", approved, needs, total)
	}
	// A server's own spelling must NOT be counted. This is the case that
	// would pass silently if the port read Bitbucket's UPPER_SNAKE values.
	shouting := prWith([]forge.Reviewer{
		{Status: "APPROVED", User: forge.User{Name: "a"}},
		{Status: "NEEDS_WORK", User: forge.User{Name: "b"}},
	}, false)
	approved, needs, total = approvalSummary(shouting)
	if approved != 0 || needs != 0 || total != 2 {
		t.Fatalf("a server's own vocabulary was counted: approved=%d needs=%d total=%d",
			approved, needs, total)
	}
}

// The badges reach the list, and the badge column is sized to the widest badge
// actually present -- so a list with no badges wastes no width and one with a
// long badge still lines up.
func TestTheListShowsBadgesAndLinesThemUp(t *testing.T) {
	code := &fakeCode{
		me: "psample",
		prs: []forge.PullRequest{
			{ID: 1, State: "OPEN", Title: "Alpha ticket",
				Reviewers: []forge.Reviewer{rev("unapproved", "psample")}},
			{ID: 2, State: "OPEN", Title: "Beta ticket",
				Reviewers: []forge.Reviewer{rev("needs-work", "other")}},
		},
	}
	m, _ := onPRs(t, Options{Code: code, Repo: forge.ParseRepoRef("PROJ/repo-one")}, "open")
	m.cache.put(meKeyFor(""), "psample")
	m.cache.put(m.listKey, code.prs)
	m.reload()

	if len(m.list.Rows) != 2 {
		t.Fatalf("got %d rows", len(m.list.Rows))
	}
	if !strings.Contains(m.list.Rows[0].text(), "review") {
		t.Fatalf("row 0 = %q, want the review badge", m.list.Rows[0].text())
	}
	// The titles deliberately contain neither badge word: strings.Index would
	// otherwise find the badge rather than the title and the alignment check
	// below would measure the wrong thing.
	if m.list.Rows[0].Style != "attention" {
		t.Fatalf("row 0 style = %q, want attention", m.list.Rows[0].Style)
	}
	if m.list.Rows[1].Style != "warn" {
		t.Fatalf("row 1 style = %q, want warn", m.list.Rows[1].Style)
	}
	// Both titles start at the same column, which is what the badge column
	// buys. Measured on the LAID-OUT row rather than on the cells, because the
	// padding is the column renderer's job now and asserting on the cells
	// would grade a layout nobody draws.
	cols := resolveColumns(prColumns, cellsOf(m.list.Rows))
	c0 := strings.Index(renderCells(m.list.Rows[0].Cells, cols, 80), "Alpha ticket")
	c1 := strings.Index(renderCells(m.list.Rows[1].Cells, cols, 80), "Beta ticket")
	if c0 < 0 || c1 < 0 {
		t.Fatalf("a title is missing from the row: %d %d", c0, c1)
	}
	if c0 != c1 {
		t.Fatalf("titles start at columns %d and %d; the badge column is not lined up", c0, c1)
	}
}

// A failed identity lookup costs the badges that need it and nothing else:
// the list still renders, and no banner appears. Reporting it would put
// "could not determine the user for this PAT" over a list nobody had trouble
// reading.
func TestAFailedIdentityLookupCostsOnlyTheBadgesThatNeedIt(t *testing.T) {
	code := &fakeCode{
		meErr: errors.New("could not determine the user for this PAT"),
		prs: []forge.PullRequest{
			{ID: 1, State: "OPEN", Title: "Alpha ticket",
				Reviewers: []forge.Reviewer{rev("unapproved", "psample")}},
			{ID: 2, State: "OPEN", Title: "Beta ticket",
				Reviewers: []forge.Reviewer{rev("needs-work", "other")}},
		},
	}
	m, cmd := onPRs(t, Options{Code: code, Repo: forge.ParseRepoRef("PROJ/repo-one")}, "open")
	msgs := runCmd(t, cmd)

	meMsg := loadedFor(t, msgs, meKeyFor(""))
	if meMsg.err != nil {
		t.Fatalf("the identity failure was reported as an error: %v", meMsg.err)
	}
	if meMsg.value != "" {
		t.Fatalf("a failed lookup cached %q, want the empty identity", meMsg.value)
	}

	m.cache.put(meKeyFor(""), "")
	m.cache.put(m.listKey, code.prs)
	m.reload()
	if strings.Contains(m.list.Rows[0].text(), "review") {
		t.Fatal("a review badge appeared with no identity to justify it")
	}
	if !strings.Contains(m.list.Rows[1].text(), "needs work") {
		t.Fatal("the needs-work badge, which needs no identity, was lost too")
	}
}
