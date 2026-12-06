package transport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// "Is the VPN up?" was appended to every unreachable host and every HTML
// answer, api.github.com and gitlab.com included (E5). It is the right first
// question for a company's own server and the wrong one for a service on the
// internet, where a person with no VPN at all is sent looking for one.
func TestTheNetworkHintFitsTheHost(t *testing.T) {
	const vpn, network = "Is the VPN up?", "Check your network connection, or the host's status page."
	for _, tc := range []struct {
		name string
		t    config.Target
		want string
	}{
		{"Jira Data Center", config.Target{Kind: "jira", Host: "jira.example.invalid", Deployment: "dc"}, vpn},
		{"a deployment nobody declared reads as Data Center", config.Target{Kind: "bitbucket", Host: "git.example.invalid"}, vpn},
		{"Jenkins", config.Target{Kind: "jenkins", Host: "ci.example.invalid", Deployment: "dc"}, vpn},
		{"Jira Cloud", config.Target{Kind: "jira", Host: "acme.atlassian.example", Deployment: "cloud"}, network},
		{"Confluence Cloud, which a profile never marks public", config.Target{Kind: "confluence", Host: "acme.atlassian.example", Deployment: "cloud"}, network},
		{"GitHub", config.Target{Kind: "github", Host: "api.github.com", Deployment: "saas", Public: true}, network},
		{"GitHub with public left unsaid: the contract is github.com's alone", config.Target{Kind: "github", Host: "api.github.com", Deployment: "saas"}, network},
		{"gitlab.com", config.Target{Kind: "gitlab", Host: "gitlab.com", Deployment: "saas", Public: true}, network},
		{"a company's own GitLab, which the saas contract also serves", config.Target{Kind: "gitlab", Host: "gitlab.example.invalid", Deployment: "saas"}, vpn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NetworkHint(tc.t); got != tc.want {
				t.Errorf("NetworkHint = %q, want %q", got, tc.want)
			}
		})
	}
}

// The hint reaches the message: an unreachable Cloud host is not a VPN
// question, and a Data Center one still is.
func TestAnUnreachableHostIsToldTheHintForItsDeployment(t *testing.T) {
	for _, tc := range []struct {
		deployment string
		want, not  string
	}{
		{"cloud", "Check your network connection", "VPN"},
		{"dc", "Is the VPN up?", "status page"},
	} {
		t.Run(tc.deployment, func(t *testing.T) {
			c, err := New(config.Target{Name: "jira", Kind: "jira", Host: "127.0.0.1:1", CredentialKey: "svc",
				Deployment: tc.deployment}, fakeStore{"svc": fakeToken}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			c.scheme = "http"
			_, err = c.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
			if !errors.Is(err, ErrUnreachable) {
				t.Fatalf("got %v, want ErrUnreachable", err)
			}
			if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.not) {
				t.Errorf("%q: want %q and no %q", err, tc.want, tc.not)
			}
		})
	}
}

// HTML where the API should be from GitHub is an outage page or a proxy, not
// a sign-in portal behind a VPN, and each of the four HTML refusals says so.
func TestHTMLFromGitHubDoesNotAskAboutAVPN(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<!DOCTYPE html><html><body>Unicorn!</body></html>"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	c.target.Kind, c.target.Deployment, c.target.Public = "github", "saas", true
	calls := map[string]func() error{
		"JSON":     func() error { return c.JSON(context.Background(), "/x", nil, nil) },
		"PostJSON": func() error { _, err := c.PostJSON(context.Background(), "/x", map[string]string{}, nil); return err },
		"OpenText": func() error { _, err := c.OpenText(context.Background(), "/x", nil); return err },
		"Send": func() error {
			_, err := c.Send(context.Background(), "POST", "/x", nil, map[string]string{})
			return err
		},
	}
	for name, call := range calls {
		err := call()
		if err == nil {
			t.Fatalf("%s: HTML was accepted", name)
		}
		if strings.Contains(err.Error(), "VPN") || !strings.Contains(err.Error(), "status page") {
			t.Errorf("%s: %q", name, err)
		}
	}
}
