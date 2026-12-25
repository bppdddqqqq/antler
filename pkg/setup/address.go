package setup

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// rootRoutes are the paths a Data Center product serves at its root, so a
// link starting with one is a link INTO the server rather than the server
// under a context path (A15). Jira's and Bitbucket's /projects/ are both
// here; a host is never both.
var rootRoutes = map[Product][]string{
	Jira:       {"/browse/", "/secure/", "/projects/", "/issues/"},
	Confluence: {"/display/", "/pages/", "/spaces/"},
	Bitbucket:  {"/projects/", "/users/", "/dashboard"},
	// What Jenkins serves at its root, so a link to a job or a view is a link
	// into the server and not a server under a context path.
	Jenkins: {"/job/", "/view/", "/me/", "/blue/", "/manage/", "/computer/", "/user/", "/login/", "/whoAmI/",
		"/securityRealm/", "/queue/", "/people/", "/configure"},
}

// The two code hosts A2 refuses by name, in the words both HostOf and Detect
// use for them.
const (
	whyGitHubEnterprise = "GitHub Enterprise Server is not supported yet: no contract covers it"
	whyBitbucketCloud   = "Bitbucket Cloud is not supported: its API is a different product from Bitbucket Data Center's"
)

// PlaceholderHost is the site the Atlassian Cloud example names. It is a
// real shape of address, so it can be a stranger's real site: an address
// refused by name, because a probe and then a token would go to whoever
// owns it.
const PlaceholderHost = "your-site.atlassian.net"

// placeholderDomain is RFC 2606's example.com, which the Data Center example
// names: reserved for documentation, and still a domain that resolves to a
// server somebody runs.
const placeholderDomain = "example.com"

// IsPlaceholderHost is whether host -- a source's host, a port allowed -- is
// one of the shipped examples' placeholders: PlaceholderHost, example.com, or
// any name under example.com. It is the one rule every path that asks for,
// stores, or sends a credential asks (I1), so a token is never typed for, bound
// to, or sent to an address the person never chose. A name under .invalid is
// not one: it never resolves, which is why the tests use it.
//
// HostOf refuses PlaceholderHost alone, and not example.com: an address a
// person typed is theirs, and only a credential is kept from it.
func IsPlaceholderHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(h, ".")
	return h == PlaceholderHost || h == placeholderDomain || strings.HasSuffix(h, "."+placeholderDomain)
}

// UnsupportedError is an address naming a product no contract covers. It is
// a type so `setup detect` can answer it with its document (outcome
// unsupported) where any other unreadable address is a plain refusal.
type UnsupportedError struct{ Host, Why string }

func (e *UnsupportedError) Error() string { return e.Host + ": " + e.Why }

// errContextPath is the refusal for an address under a path. Reducing it to
// its host would probe -- and later send a token to -- the wrong place:
// https://example.com/jira is not the Jira at example.com.
var errContextPath = errors.New("antler needs the server's own address; one under a path such as /jira is not supported")

// HostOf reduces what a person typed -- a bare host, a URL, a link to a
// ticket -- to the hostname a source's host holds (A15): lower-cased, with
// :443 dropped and any other port kept. It refuses plain http, an address
// carrying a user name, GitHub Enterprise Server and Bitbucket Cloud (no
// contract covers either, A2), and a path that could be a context path.
//
// A path is dropped where it cannot be one: anywhere on *.atlassian.net, on
// GitHub and on GitLab (whose paths are namespaces), and on a Data Center
// Jira, Confluence or Bitbucket only when it starts with a route the product
// serves at its root.
func HostOf(p Product, address string) (string, error) {
	a := strings.TrimSpace(address)
	if a == "" {
		return "", fmt.Errorf("no address given for %s", p.Name())
	}
	lower := strings.ToLower(a)
	switch {
	case strings.HasPrefix(lower, "http://"):
		return "", fmt.Errorf("%s is plain http; antler talks HTTPS only, so give the https:// address", a)
	case strings.HasPrefix(lower, "https://"):
	case strings.Contains(lower, "://"):
		return "", fmt.Errorf("%s is not a web address; antler talks HTTPS only", a)
	default:
		a = "https://" + a
	}
	u, err := url.Parse(a)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%s is not an address antler can read: give the server's host, such as jira.example.com", address)
	}
	if u.User != nil {
		return "", errors.New("an address carries no user name or password; give the server's address alone")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return "", fmt.Errorf("%s names no host", address)
	}
	if port := u.Port(); port != "" && port != "443" {
		host = net.JoinHostPort(host, port)
	}
	if strings.EqualFold(u.Hostname(), PlaceholderHost) || host == PlaceholderHost {
		return "", fmt.Errorf("%s is the example's placeholder, not a site; type your own site's address, such as acme.atlassian.net", PlaceholderHost)
	}
	path := strings.TrimRight(u.EscapedPath(), "/")

	switch p {
	case GitHub, Actions:
		switch host {
		case "github.com", "www.github.com", GitHubHost:
			return GitHubHost, nil
		}
		return "", &UnsupportedError{Host: host, Why: whyGitHubEnterprise}
	case GitLab:
		return host, nil
	case Bitbucket:
		if isBitbucketCloud(host) {
			return "", &UnsupportedError{Host: host, Why: whyBitbucketCloud}
		}
	}
	if path == "" || strings.HasSuffix(host, ".atlassian.net") {
		return host, nil
	}
	for _, r := range rootRoutes[p] {
		root := strings.TrimSuffix(r, "/")
		if path == root || strings.HasPrefix(path, root+"/") {
			return host, nil
		}
	}
	return "", errContextPath
}

// isBitbucketCloud is bitbucket.org under any of its names.
func isBitbucketCloud(host string) bool {
	return host == "bitbucket.org" || strings.HasSuffix(host, ".bitbucket.org")
}
