package cli

import (
	"testing"

	glissues "github.com/bppdddqqqq/antler/pkg/tracker/gitlabv4"
)

// A total the server did not report must not print as a number.
//
// tracker.Issues.Search returns an int, and a tracker that cannot answer "how
// many match" reports gitlabv4.TotalUnknown -- measured: GitLab omits X-Total
// entirely past a threshold. Printing that verbatim gives "-1 matching", and
// substituting len(issues) gives a number that looks right and is wrong
// exactly when the answer matters most (spec D4).
//
// The unknown case is asserted against the adapter's own constant rather than
// a literal -1, so the two cannot drift into different spellings of the same
// fact.
func TestAnUnreportedTotalDoesNotPrintAsANumber(t *testing.T) {
	for _, c := range []struct {
		name         string
		total, shown int
		want         string
	}{
		{"the server counted", 214, 5, "214 matching; showing 5"},
		{"the server counted none", 0, 0, "0 matching; showing 0"},
		{"the server did not count", glissues.TotalUnknown, 20, "showing 20; the server did not say how many match"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := matchLine(c.total, c.shown); got != c.want {
				t.Errorf("matchLine(%d, %d) = %q, want %q", c.total, c.shown, got, c.want)
			}
		})
	}
}

// A created issue's key, and a posted comment's id, must render whether the
// server sent a string or a number.
//
// Found by running `antler issue create` against a real GitLab project: it
// printed "created group/project#" with nothing after the
// sigil, because jsonField reads a STRING and GitLab's iid is a number.
// Jira's issue key is a string, so the whole Go suite was green over it --
// the defect only exists where the two trackers disagree about a type, which
// is precisely what no single-tracker test can see.
func TestAnIdRendersWhetherItIsAStringOrANumber(t *testing.T) {
	for _, c := range []struct{ name, raw, key, want string }{
		{"Jira sends a string key", `{"key":"PROJ-100"}`, "key", "PROJ-100"},
		{"GitLab sends a numeric iid", `{"iid":4}`, "iid", "4"},
		{"GitLab sends a big numeric note id", `{"id":3875012300}`, "id", "3875012300"},
		{"absent stays empty", `{"other":1}`, "id", ""},
		{"a non-object is not a crash", `[1,2]`, "id", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := jsonNumberField([]byte(c.raw), c.key); got != c.want {
				t.Errorf("jsonNumberField(%s, %q) = %q, want %q", c.raw, c.key, got, c.want)
			}
		})
	}
	// The string-only reader is left alone deliberately: a caller that means
	// "the key" and one that means "the id" want different things from a
	// field that is absent, so widening it in place would change Jira's
	// behaviour to fix GitLab's.
	if got := jsonField([]byte(`{"iid":4}`), "iid"); got != "" {
		t.Errorf("jsonField widened to numbers: got %q", got)
	}
}
