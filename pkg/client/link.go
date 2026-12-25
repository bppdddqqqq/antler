package client

import (
	"regexp"
	"slices"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The link between a pull request and its ticket is answered from NAMES, not
// from a server-side relation: neither model carries one. The branch and title
// convention holds on every host.

// issueKeyCandidateRe finds what could be a ticket key inside a branch name or
// a title. It is a Jira key unanchored and case-sensitive: a lower-cased match
// would read `release-2` as the ticket RELEASE-2.
//
// The edges are checked by IssueKeysIn rather than with \b, because Go counts
// `_` as a word character: `\b` would refuse `feature/PROJ-12_fix`, the
// convention's own underscore spelling. RE2 has no lookaround, and a pattern
// that consumed the edge characters would swallow the `-` between
// `PROJ-3-PROJ-4` and lose the second key.
var issueKeyCandidateRe = regexp.MustCompile(`[A-Z][A-Z0-9_]*-\d+`)

// IssueKeysIn returns each distinct key in s, in the order they appear. A
// candidate touching a letter or a digit on either side is part of a longer
// word (`xPROJ-1`, `PROJ-12x`) and is not one; `_`, `/`, `-` and the rest are
// separators.
func IssueKeysIn(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, loc := range issueKeyCandidateRe.FindAllStringIndex(s, -1) {
		if loc[0] > 0 && isAlnum(s[loc[0]-1]) || loc[1] < len(s) && isAlnum(s[loc[1]]) {
			continue
		}
		if k := s[loc[0]:loc[1]]; !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

func isAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// keysWithPrefix keeps the keys whose project part is one of prefixes. The
// shape alone cannot tell a ticket from `UTF-8`, `CVE-2024` or `AES-256`, so
// the organisation's own project keys decide. No prefixes configured keeps
// every key: an organisation that has declared none gets the shape match
// rather than an answer that is always empty.
func keysWithPrefix(keys, prefixes []string) []string {
	if len(prefixes) == 0 {
		return keys
	}
	var out []string
	for _, k := range keys {
		project := k[:strings.LastIndex(k, "-")]
		if slices.Contains(prefixes, project) {
			out = append(out, k)
		}
	}
	return out
}

// PRIssueKeys is the pull request's ticket: the keys its source branch names,
// else the keys its title names. The branch wins because it is what the
// tooling generated from the ticket; a title is typed by hand and may mention
// a related ticket as well. Each side is filtered before it is chosen, so a
// branch naming only `UTF-8` still falls back to the title's real key.
func PRIssueKeys(pr forge.PullRequest, prefixes []string) []string {
	if keys := keysWithPrefix(IssueKeysIn(pr.Source.Display), prefixes); len(keys) > 0 {
		return keys
	}
	return keysWithPrefix(IssueKeysIn(pr.Title), prefixes)
}

// PRMentionsIssue reports whether key is among the pull request's keys by the
// same rule, so the two directions cannot disagree about one pull request.
// Both the branch and the title are read here, though: asking from the
// ticket's side, a title naming it is still a pull request about it.
func PRMentionsIssue(pr forge.PullRequest, key string) bool {
	for _, s := range []string{pr.Source.Display, pr.Title} {
		for _, k := range IssueKeysIn(s) {
			if k == key {
				return true
			}
		}
	}
	return false
}
