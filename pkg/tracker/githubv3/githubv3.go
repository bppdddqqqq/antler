// Package githubv3 reads GitHub issues through the tracker abstraction.
//
// Named for the REST contract it implements, v3, on the terms D2 sets: the
// contract id is github-saas-v3, and GitHub Enterprise Server is a different
// deployment with a different base path that earns its own contract when
// somebody has one to measure against.
//
// The sharpest thing in this package is a filter. GET /issues returns PULL
// REQUESTS as well as issues -- measured at 54 of 68 against this toolchain's
// own repository -- so an unfiltered listing is 79% wrong, and wrong in the
// most plausible-looking way: every row is a real thing with a real number and
// a real title. See D8.2.
package githubv3

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type Adapter struct {
	c *transport.Client
	// source is this source's name, carried because a login is source-local
	// and User.ID must say which server it came from (#45).
	source string
	// repos is what this source addresses, the same list the code role uses:
	// a GitHub repository is the container for issues and pull requests at
	// once, exactly as a GitLab project is.
	repos   []string
	lastRaw []byte
	sender  tracker.Sender
}

func New(c *transport.Client, source string, repos []string) *Adapter {
	return &Adapter{c: c, source: source, repos: repos}
}

// Capabilities declares two features and, by omission, two absences.
//
// GitHub users have a login, so an assignee needs no id lookup -- which is a
// third distinct answer to "how is a person named", after Jira Data Center's
// username and Jira Cloud's accountId-only. Its query language is its own
// search syntax (`is:issue assignee:@me repo:o/r`), so it declares
// FeatureRawQuery in that language (#162) and a caller building JQL never
// reaches it. It has no typed issue links, so declaring FeatureIssueLinks
// would be the false equivalence Capabilities exists to prevent.
func (a *Adapter) Capabilities() tracker.Capabilities {
	return tracker.Capabilities{
		Features: []string{tracker.FeatureAssigneeByLogin, tracker.FeatureRawQuery, tracker.FeatureSubIssues},
		Language: tracker.LanguageGitHub,
	}
}

func (a *Adapter) LastRaw() []byte { return a.lastRaw }

// issueRef is owner/repo#number.
type issueRef struct {
	Repo   string // "owner/repo"
	Number string
}

func (r issueRef) String() string { return r.Repo + "#" + r.Number }

// parseKey reads "owner/repo#42", "#42" or "42".
//
// A number is per repository, not global -- #42 exists in every repository
// GitHub hosts -- so the key carries the repository. A bare number resolves
// against the configured one because the common case is working in a single
// repo and the CLI already knows which; with more than one configured it is
// REFUSED by name rather than guessed at, because guessing which repository a
// number belongs to is how somebody comments on the wrong issue. This is
// gitlabv4.parseKey's rule, and it is the same rule because the ambiguity is
// the same.
func (a *Adapter) parseKey(key string) (issueRef, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return issueRef{}, fmt.Errorf("no issue was named")
	}
	if repo, num, found := strings.Cut(key, "#"); found && repo != "" {
		if err := validNumber(num); err != nil {
			return issueRef{}, fmt.Errorf("%q is not a GitHub issue: %w", key, err)
		}
		return issueRef{Repo: repo, Number: num}, nil
	}
	bare := strings.TrimPrefix(key, "#")
	if err := validNumber(bare); err != nil {
		return issueRef{}, fmt.Errorf("%q is not a GitHub issue: %w. "+
			"A GitHub issue is <owner>/<repo>#<number>, and a number is per repository", key, err)
	}
	switch len(a.repos) {
	case 0:
		return issueRef{}, fmt.Errorf("%q names no repository, and source %q has none configured. "+
			"Write it as <owner>/<repo>#%s", key, a.source, bare)
	case 1:
		return issueRef{Repo: a.repos[0], Number: bare}, nil
	}
	return issueRef{}, fmt.Errorf("%q names no repository, and source %q has %d configured, so #%s is ambiguous.\n"+
		"  write it as one of:  %s",
		key, a.source, len(a.repos), bare, strings.Join(a.repos, ", "))
}

func validNumber(s string) error {
	if s == "" {
		return fmt.Errorf("no issue number")
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return fmt.Errorf("%q is not an issue number", s)
	}
	return nil
}

// base is the repository's API prefix.
//
// The owner and the repository are SEPARATE path segments, built separately
// rather than by interpolating "owner/repo" whole. That is not cosmetic: the
// conformance walk reconstructs a template from the source, and one variable
// spanning two segments reconstructs as /repos/{}/issues where the
// specification says /repos/{}/{}/issues. The path is identical at runtime and
// the report would call it a mismatch -- a false finding, which is how a
// report becomes noise. Splitting here makes the source say what the path is.
func (r issueRef) base() (string, error) {
	owner, name, ok := strings.Cut(r.Repo, "/")
	if !ok || owner == "" || name == "" {
		return "", fmt.Errorf("repo %q is not addressable on GitHub, which needs exactly owner/repo", r.Repo)
	}
	return "/repos/" + owner + "/" + name, nil
}

// notFound turns GitHub's 404 into a sentence naming both things it can mean.
//
// GitHub answers 404 rather than 403 for a private repository the token has
// no access to -- deliberately, since a 403 would confirm the repository
// exists. So "no such repo" and "not yours" arrive identically, and the bare
// 404 sends a reader looking for a typo in a name that was correct.
//
// The forge adapter carries the same helper, for the same reason. They are
// separate because the packages are, and sharing one would mean a dependency
// between two adapters that implement different interfaces.
func (a *Adapter) notFound(repo string, err error) error {
	if err == nil || !errors.Is(err, transport.ErrNotFound) {
		return err
	}
	return fmt.Errorf("404 for %s: either it does not exist, or this token cannot see it.\n"+
		"  GitHub answers 404 rather than 403 for a private repository a token has no access to, "+
		"so the two are indistinguishable from the response.\n"+
		"  For a fine-grained token, check that it lists this repository and grants "+
		"Issues and Pull requests (read).", repo)
}
