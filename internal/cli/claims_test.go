package cli

import "testing"

// What a tracker claims is grammar plus configuration (ruling 8). A wrong
// claim is either a false ambiguity -- every key refused -- or a key routed
// to a server nobody named, so the table is the specification.
func TestWhatEachKindClaimsIsItsKeyShape(t *testing.T) {
	for _, c := range []struct {
		kind, key string
		prefixes  []string
		claims    bool
	}{
		{"jira", "ABC-1", nil, true},
		{"jira", "abc-1", nil, true}, // upper-cased, as issueRefKey does
		{"jira", "ABC-1", []string{"XYZ"}, false},
		{"jira", "ABC-1", []string{"XYZ", "abc"}, true},
		{"jira", "42", nil, false},
		{"gitlab", "42", nil, true},
		{"gitlab", "#42", nil, true},
		{"gitlab", "inhouse/app#42", nil, true},
		{"gitlab", "ABC-1", nil, false},
		{"github", "#42", nil, true},
		{"github", "owner/repo#42", nil, true},
		{"github", "ABC-1", nil, false},
		{"github", "#", nil, false},
		{"github", "owner/repo#x", nil, false},
		{"confluence", "42", nil, false}, // not an issues kind
		{"bitbucket", "42", nil, false},
	} {
		if got := kindClaimsIssueKey(c.kind, c.key, c.prefixes); got != c.claims {
			t.Errorf("kindClaimsIssueKey(%q, %q, %v) = %v, want %v", c.kind, c.key, c.prefixes, got, c.claims)
		}
	}
}

// A candidate's local part is the typed key normalised the way the ref it
// prints must be typed back: 42 and #42 are one issue, and a Jira key is
// upper-cased.
func TestAClaimedKeyIsNormalisedForItsRef(t *testing.T) {
	for _, c := range []struct{ kind, key, want string }{
		{"jira", "abc-1", "ABC-1"},
		{"gitlab", "42", "#42"},
		{"github", "#42", "#42"},
		{"gitlab", "inhouse/app#42", "inhouse/app#42"},
	} {
		if got := issueLocal(c.kind, c.key); got != c.want {
			t.Errorf("issueLocal(%q, %q) = %q, want %q", c.kind, c.key, got, c.want)
		}
	}
}
