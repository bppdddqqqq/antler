// Package githubv3 reads GitHub pull requests through the forge abstraction.
//
// Named for the REST contract, v3, on D2's terms: the contract id is
// github-saas-v3, and GitHub Enterprise Server is a different deployment with
// a different base path that earns its own contract when somebody has one to
// measure against.
//
// The anchor rules live in anchor.go and are measured rather than read. See
// the package comment there before touching anything that builds a position.
package githubv3

import (
	"sync"

	"errors"
	"fmt"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type Adapter struct {
	c *transport.Client
	// host is the browser host, for building the links a model carries. It is
	// NOT api.github.com: a pull request's web URL is github.com's.
	host string
	// source names this source, because a login is source-local and two
	// servers can each have the same one (#45).
	source  string
	lastRaw []byte
	// listTruncated is whether the last listing stopped at the limit.
	listTruncated bool
	sender        forge.Sender
	// me is memoised; one process is one run.
	me *forge.User
	// meMu is held for the whole of Me, lookup included, so callers asking
	// at the same moment -- a dashboard's launch does -- share one request
	// rather than each sending their own, and the memo is not a data race.
	meMu sync.Mutex
}

func New(c *transport.Client, host, source string) *Adapter {
	return &Adapter{c: c, host: host, source: source}
}

func NewWriter(c *transport.Client, host, source string, s forge.Sender) *Adapter {
	a := New(c, host, source)
	a.sender = s
	return a
}

// ListTruncated satisfies forge.ListTruncation. See PRs, which sets it.
func (a *Adapter) ListTruncated() bool { return a.listTruncated }

func (a *Adapter) LastRaw() []byte { return a.lastRaw }

// base is a repository's API prefix. owner and repo are separate path
// segments, unlike GitLab where the whole namespace is one escaped segment --
// which is why this needs no url.PathEscape and gitlabv4's equivalent does.
func (a *Adapter) base(repo forge.RepoRef) (string, error) {
	seg := repo.Segments()
	if len(seg) != 2 {
		return "", fmt.Errorf("repo %q is not addressable on GitHub, which needs exactly owner/repo", repo)
	}
	return "/repos/" + seg[0] + "/" + seg[1], nil
}

// notFound turns GitHub's 404 into a sentence naming both things it can mean.
//
// GitHub answers 404 rather than 403 for a private repository the token has
// no access to. That is deliberate on GitHub's part -- a 403 would confirm
// the repository exists -- and the consequence for a reader is that "no such
// repo" and "not yours" arrive identically. The bare 404 sends them looking
// for a typo in a name that was correct.
//
// This is the GitLab 403 problem from the other side, and takes the same
// answer: name both possibilities rather than guess between them.
func (a *Adapter) notFound(repo forge.RepoRef, err error) error {
	if err == nil || !errors.Is(err, transport.ErrNotFound) {
		return err
	}
	return fmt.Errorf("404 for %s: either it does not exist, or this token cannot see it.\n"+
		"  GitHub answers 404 rather than 403 for a private repository a token has no access to, "+
		"so the two are indistinguishable from the response.\n"+
		"  For a fine-grained token, check that it lists this repository and grants "+
		"Issues and Pull requests (read).", repo)
}

// webURL is the browser link for a pull request.
func (a *Adapter) webURL(repo forge.RepoRef, id int64) string {
	return fmt.Sprintf("https://%s/%s/pull/%d", a.browserHost(), repo, id)
}

// browserHost is where a person reads this, which is not where the API is.
// A source configured against api.github.com is read at github.com.
func (a *Adapter) browserHost() string {
	if strings.EqualFold(a.host, "api.github.com") {
		return "github.com"
	}
	return a.host
}
