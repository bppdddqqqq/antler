package setup

import (
	"strings"
	"testing"
)

// A15: an address is a hostname. A link to a ticket still works, by dropping
// a path where it cannot be a context path; any other path is refused rather
// than reduced to its host and probed at the wrong place.
func TestHostOf(t *testing.T) {
	for _, c := range []struct {
		product Product
		address string
		want    string // "" when an error is wanted
		errHas  string
	}{
		{Jira, "https://example.atlassian.net/browse/KEY-1", "example.atlassian.net", ""},
		{Jira, "jira.example.com", "jira.example.com", ""},
		{Jira, "https://jira.example.com/browse/KEY-1", "jira.example.com", ""},
		{Jira, "https://JIRA.Example.com/", "jira.example.com", ""},
		{Jira, "jira.example.com:443", "jira.example.com", ""},
		{Jira, "jira.example.com:8443", "jira.example.com:8443", ""},
		{Jira, "https://jira.example.com/secure/Dashboard.jspa", "jira.example.com", ""},
		{Jira, "https://example.com/jira/browse/KEY-1", "", "not supported"},
		{Jira, "http://jira.example.com", "", "HTTPS"},
		{Jira, "", "", "no address"},
		{Jira, "https://user:pass@jira.example.com", "", "user name"},
		{Confluence, "https://confluence.example.com/display/SPACE/Page", "confluence.example.com", ""},
		{Confluence, "https://example.atlassian.net/wiki/spaces/SPACE", "example.atlassian.net", ""},
		{Confluence, "https://example.com/confluence", "", "not supported"},
		{Bitbucket, "https://bitbucket.example.com/projects/PROJ/repos/app", "bitbucket.example.com", ""},
		{Bitbucket, "bitbucket.org", "", "Bitbucket Cloud"},
		{Bitbucket, "https://bitbucket.org/team/repo", "", "Bitbucket Cloud"},
		{GitHub, "github.com/owner/repo", GitHubHost, ""},
		{GitHub, "https://www.github.com", GitHubHost, ""},
		{GitHub, "api.github.com", GitHubHost, ""},
		{GitHub, "ghe.example.com", "", "GitHub Enterprise Server"},
		{GitLab, "gitlab.com/group/sub/project", GitLabComHost, ""},
		{GitLab, "https://gitlab.example.com/group/project/-/merge_requests/1", "gitlab.example.com", ""},
	} {
		got, err := HostOf(c.product, c.address)
		if c.errHas != "" {
			if err == nil || !strings.Contains(err.Error(), c.errHas) {
				t.Errorf("HostOf(%s, %q) = %q, %v; want an error containing %q", c.product, c.address, got, err, c.errHas)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("HostOf(%s, %q) = %q, %v; want %q", c.product, c.address, got, err, c.want)
		}
	}
}

// The example's placeholder site can be a stranger's real Atlassian Cloud
// site, so it is never an address, whatever dress it comes in.
func TestHostOfRefusesTheExamplesPlaceholderSite(t *testing.T) {
	for _, address := range []string{
		"your-site.atlassian.net", "YOUR-SITE.atlassian.net", "https://your-site.atlassian.net/browse/KEY-1",
		"your-site.atlassian.net:443", "your-site.atlassian.net.",
	} {
		for _, p := range []Product{Jira, Confluence} {
			got, err := HostOf(p, address)
			if err == nil || !strings.Contains(err.Error(), "placeholder") || !strings.Contains(err.Error(), "your own site") {
				t.Errorf("HostOf(%s, %q) = %q, %v; want the placeholder refusal", p, address, got, err)
			}
		}
	}
	if _, err := HostOf(Jira, "your-site-two.atlassian.net"); err != nil {
		t.Errorf("a different site was refused: %v", err)
	}
}

// I1: the one rule every credential path asks. The shipped examples name
// your-site.atlassian.net and RFC 2606's example.com, and each resolves to a
// server somebody runs; .invalid never resolves, so it is not one.
func TestIsPlaceholderHost(t *testing.T) {
	for host, want := range map[string]bool{
		"your-site.atlassian.net":     true,
		"YOUR-SITE.atlassian.net":     true,
		"your-site.atlassian.net.":    true,
		"example.com":                 true,
		"jira.example.com":            true,
		"Bitbucket.Example.COM":       true,
		"jira.example.com:8443":       true,
		"a.b.example.com":             true,
		"acme.atlassian.net":          false,
		"example.atlassian.net":       false,
		"your-site-two.atlassian.net": false,
		"jira.example.invalid":        false,
		"example.com.evil.invalid":    false,
		"notexample.com":              false,
		"jira.public.example":         false,
		"127.0.0.1:8443":              false,
		"":                            false,
		"api.github.com":              false,
		"gitlab.com":                  false,
	} {
		if got := IsPlaceholderHost(host); got != want {
			t.Errorf("IsPlaceholderHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestParseProduct(t *testing.T) {
	for _, p := range Products {
		got, err := ParseProduct(strings.ToUpper(string(p)))
		if err != nil || got != p {
			t.Errorf("ParseProduct(%q) = %q, %v", strings.ToUpper(string(p)), got, err)
		}
	}
	if _, err := ParseProduct("travis"); err == nil || !strings.Contains(err.Error(), "jira, confluence, github, gitlab, bitbucket, jenkins or actions") {
		t.Errorf("ParseProduct(travis) = %v", err)
	}
	for p, code := range map[Product]bool{Jira: false, Confluence: false, GitHub: true, GitLab: true, Bitbucket: true} {
		if p.CodeHost() != code {
			t.Errorf("%s.CodeHost() = %v", p, !code)
		}
	}
}
