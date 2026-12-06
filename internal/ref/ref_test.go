package ref

import "testing"

// TestTheRefShapeRoundTrips is the gate the grand design names for this phase:
// every ref parses back to what it printed, for every source kind. A ref that
// prints one way and parses another is a mark written under one name and read
// under another, which reads on screen as "nothing has changed" forever.
func TestTheRefShapeRoundTrips(t *testing.T) {
	for _, want := range []string{
		"acme-jira:ACME-355",
		"acme-bitbucket:PROJ/acme-web#823",
		"widget-gitlab:widgets/internal/foosball/foosball!42",
		"acme-confluence:SPACE/123456",
	} {
		r, err := Parse(want)
		if err != nil {
			t.Errorf("Parse(%q): %v", want, err)
			continue
		}
		if got := r.String(); got != want {
			t.Errorf("round trip: %q -> %+v -> %q", want, r, got)
		}
	}
}

// The path is everything before the sigil, however many slashes it holds. This
// is the defect the three-part split had: a GitLab project path has more
// segments than a Bitbucket one, and counting segments cannot tell them apart.
func TestAPathKeepsEverySegmentBeforeTheSigil(t *testing.T) {
	r, err := Parse("acme-gitlab:a/b/c/d!42")
	if err != nil {
		t.Fatal(err)
	}
	if r.Path != "a/b/c/d" || r.ID != "42" || r.Kind != MR {
		t.Fatalf("got %+v", r)
	}
}

func TestParseRejectsWhatItCannotName(t *testing.T) {
	for _, bad := range []string{"", "no-colon", "src:", ":local", "src:path#"} {
		if r, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) returned %+v, want an error", bad, r)
		}
	}
}

// Two rules, so both are asserted: a GitLab ref pasted by a person must parse
// whoever prints it, and a ref this tool prints must carry the vendor's own
// sigil.
func TestEitherSigilParsesAndTheKindDecidesWhichIsPrinted(t *testing.T) {
	r, err := Parse("src:a/b!7")
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != MR {
		t.Fatalf("kind = %q, want MR", r.Kind)
	}
	r.Kind = PR
	if got := r.String(); got != "src:a/b#7" {
		t.Fatalf("reprinted as %q, want the PR sigil", got)
	}
}

// A source name may itself contain a dash and a digit; the split is on the
// FIRST colon, because a local part may not contain one and a source name may
// not either.
func TestTheSplitIsOnTheFirstColon(t *testing.T) {
	r, err := Parse("acme-jira:ACME-355")
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != "acme-jira" || r.ID != "ACME-355" {
		t.Fatalf("got %+v", r)
	}
}

// An empty path before # can only be an issue: a pull request ref always
// carries its repository. This is the spec's own example, and the spelling
// issueRefKey already mints for a bare #42 on GitHub or GitLab -- so "src:#12"
// leaving the bad list above is a decision, not a fix-up.
func TestAnIssueNumberWithNoPathIsAnIssueRef(t *testing.T) {
	r, err := Parse("antler-public:#42")
	if err != nil || r.Kind != Issue || r.Source != "antler-public" || r.ID != "#42" || r.Path != "" {
		t.Fatalf("got %+v, %v", r, err)
	}
	if r.String() != "antler-public:#42" {
		t.Fatalf("round trip: %q", r.String())
	}
	for _, bad := range []string{"src:#", "src:!12", "src:##4"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}
