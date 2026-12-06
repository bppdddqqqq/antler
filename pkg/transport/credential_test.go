package transport

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

type storeFunc func(key, origin string) (Credential, error)

func (f storeFunc) Credential(k, o string) (Credential, error) { return f(k, o) }

// A store the caller wrote never judges. So the transport refuses anything
// not bound to the host it is about to send to, unbound included (spec D4).
func TestNewRefusesACredentialNotBoundToTheTarget(t *testing.T) {
	const want = "https://jira.example.invalid"
	target := config.Target{Name: "jira", Host: "jira.example.invalid", CredentialKey: "svc"}
	for _, host := range []string{"", "https://other.example.invalid"} {
		s := storeFunc(func(string, string) (Credential, error) {
			return Credential{Token: fakeToken, Host: host}, nil
		})
		c, err := New(target, s, Options{})
		if err == nil {
			t.Fatalf("a credential bound to %q was accepted for %s", host, want)
		}
		if c != nil {
			t.Errorf("a refusal for Host %q still returned a client", host)
		}
		msg := err.Error()
		for _, part := range []string{`"svc"`, want, "nothing was sent"} {
			if !strings.Contains(msg, part) {
				t.Errorf("refusal for Host %q does not name %s: %s", host, part, msg)
			}
		}
		if strings.Contains(msg, fakeToken) {
			t.Fatalf("refusal for Host %q formats the token: %s", host, msg)
		}
	}
	// A target naming no host has the origin "": an unbound credential's
	// empty Host must not count as bound to it.
	unbound := storeFunc(func(string, string) (Credential, error) {
		return Credential{Token: fakeToken}, nil
	})
	c, err := New(config.Target{Name: "jira", CredentialKey: "svc"}, unbound, Options{})
	if err == nil || c != nil {
		t.Fatal("an unbound credential was accepted for a target with no host")
	}
	if msg := err.Error(); !strings.Contains(msg, "names no host") || !strings.Contains(msg, `"svc"`) ||
		strings.Contains(msg, fakeToken) {
		t.Errorf("the no-host refusal should say the source names no host and name the key, never the token: %s", msg)
	}
	s := storeFunc(func(string, string) (Credential, error) {
		return Credential{Token: fakeToken, Host: want}, nil
	})
	if _, err := New(target, s, Options{}); err != nil {
		t.Fatalf("a credential bound to the target's own origin was refused: %v", err)
	}
}

// The store is asked for the credential stored FOR the host the client sends
// to, in the normalised form a store records it in.
func TestNewAsksTheStoreForTheTargetsOrigin(t *testing.T) {
	var gotKey, gotOrigin string
	s := storeFunc(func(k, o string) (Credential, error) {
		gotKey, gotOrigin = k, o
		return Credential{Token: fakeToken, Host: o}, nil
	})
	if _, err := New(config.Target{Name: "jira", Host: "JIRA.example.invalid.", CredentialKey: "svc"}, s, Options{}); err != nil {
		t.Fatal(err)
	}
	if gotKey != "svc" || gotOrigin != "https://jira.example.invalid" {
		t.Fatalf("store asked for (%q, %q), want (%q, %q)", gotKey, gotOrigin, "svc", "https://jira.example.invalid")
	}
}

// Under replay no request leaves, so no credential is read: a store that
// fails the test when asked is never asked.
func TestReplayReadsNoCredential(t *testing.T) {
	s := storeFunc(func(string, string) (Credential, error) {
		t.Fatal("the store was asked for a credential under replay")
		return Credential{}, nil
	})
	if _, err := New(config.Target{Name: "jira", Host: "jira.example.invalid", CredentialKey: "svc"}, s, Options{Replay: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
}

func TestOriginNormalisesAHost(t *testing.T) {
	for in, want := range map[string]string{
		"Jira.Example.Invalid":         "https://jira.example.invalid",
		"jira.example.invalid.":        "https://jira.example.invalid",
		"jira.example.invalid:443":     "https://jira.example.invalid",
		"jira.example.invalid:8443":    "https://jira.example.invalid:8443",
		"https://jira.example.invalid": "https://jira.example.invalid",
		"":                             "",
	} {
		if got := Origin(in); got != want {
			t.Errorf("Origin(%q) = %q, want %q", in, got, want)
		}
	}
}
