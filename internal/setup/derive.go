package setup

import (
	"errors"
	"net"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// productLabels are the first labels of a host that name the product rather
// than the organisation: jira.example.com is example's Jira.
var productLabels = map[string]bool{
	"jira": true, "confluence": true, "wiki": true, "bitbucket": true, "stash": true,
	"git": true, "gitlab": true, "code": true, "www": true,
	"jenkins": true, "ci": true, "build": true, "builds": true,
}

// SuggestName is the workspace name a host suggests, which the person may
// change: a Cloud site's own name, github or gitlab for the two SaaS hosts,
// and otherwise the first label that names the organisation rather than the
// product. Reduced to lower-case letters, digits and '-', so it is always a
// name a profile can be stored under.
func SuggestName(host string) string {
	h := strings.ToLower(host)
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	switch {
	case strings.HasSuffix(h, ".atlassian.net"):
		return tidy(strings.TrimSuffix(h, ".atlassian.net"))
	case h == GitHubHost:
		return "github"
	case h == GitLabComHost:
		return "gitlab"
	}
	labels := strings.Split(h, ".")
	// The last label is the top-level domain, never the organisation, once
	// there are three or more.
	if len(labels) > 2 {
		labels = labels[:len(labels)-1]
	}
	for _, l := range labels {
		if !productLabels[l] {
			if n := tidy(l); n != "" {
				return n
			}
		}
	}
	return "workspace"
}

// tidy keeps [a-z0-9-], turning anything else into '-', and trims the dashes
// at either end.
func tidy(s string) string {
	b := []byte(strings.ToLower(s))
	for i, c := range b {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			b[i] = '-'
		}
	}
	return strings.Trim(string(b), "-")
}

// SourceName is the name a workspace's source for p is given.
func SourceName(workspace string, p Product) string { return workspace + "-" + string(p) }

// CredentialKey is the key a host's credential is stored under (A7): the host
// with each '.' (and a port's ':') replaced by '-'. One rule keeps both
// promises the naming call made: two Cloud sites never share a key, and Jira
// and Confluence on one site do.
func CredentialKey(host string) string {
	return strings.NewReplacer(".", "-", ":", "-").Replace(strings.ToLower(host))
}

// Roles is which product fills which role (A1), the way examples/profiles/
// fills them: issues is Jira, else the code host when its contract tracks
// issues (GitHub and GitLab do; Bitbucket Data Center does not); code is the
// one code host; wiki is Confluence, else GitLab when it is the code host.
// Confluence alone is allowed: a workspace that only reads a wiki.
func Roles(products []Product) (map[config.Role]Product, error) {
	if len(products) == 0 {
		return nil, errors.New("choose at least one of Jira, Confluence, GitHub, GitLab, Bitbucket or Jenkins")
	}
	has := map[Product]bool{}
	if containsProduct(products, Jenkins) && containsProduct(products, Actions) {
		return nil, errors.New("a workspace runs its builds on Jenkins or GitHub Actions, not both; drop the one it has first (antler setup edit <name> --drop jenkins, or --drop actions)")
	}
	if containsProduct(products, Actions) && !containsProduct(products, GitHub) {
		return nil, errors.New("GitHub Actions needs GitHub in the same workspace")
	}
	var code Product
	for _, p := range products {
		has[p] = true
		if p.CodeHost() {
			if code != "" && code != p {
				return nil, errors.New("a workspace has one code host; add a second workspace for the other")
			}
			code = p
		}
	}
	out := map[config.Role]Product{}
	switch {
	case has[Jira]:
		out[config.RoleIssues] = Jira
	case code == GitHub || code == GitLab:
		out[config.RoleIssues] = code
	}
	if code != "" {
		out[config.RoleCode] = code
	}
	switch {
	case has[Confluence]:
		out[config.RoleWiki] = Confluence
	case code == GitLab:
		out[config.RoleWiki] = GitLab
	}
	switch {
	case has[Jenkins]:
		out[config.RoleCI] = Jenkins
	case has[Actions]:
		out[config.RoleCI] = Actions
	}
	return out, nil
}
