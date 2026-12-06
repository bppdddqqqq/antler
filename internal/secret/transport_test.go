package secret

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

type getterFunc func(string) (transport.Credential, error)

func (f getterFunc) Get(s string) (transport.Credential, error) { return f(s) }

func TestCredentialsIsCheckHostThenStampsTheOrigin(t *testing.T) {
	got, err := Credentials(Fake{"k": "t"}).Credential("k", "https://h.example")
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "https://h.example" || got.Token != "t" {
		t.Fatalf("got Host %q Token-matches %v; want the origin stamped and the token kept", got.Host, got.Token == "t")
	}

	bound := getterFunc(func(string) (transport.Credential, error) {
		return transport.Credential{Token: "t", Host: "https://a.example"}, nil
	})
	_, err = Credentials(bound).Credential("k", "https://b.example")
	if err == nil || !strings.Contains(err.Error(), "is bound to") {
		t.Fatalf("a credential bound elsewhere must be refused by CheckHost's own words; got %v", err)
	}

	if _, err := Credentials(Fake{}).Credential("absent", "https://h.example"); err == nil ||
		err.Error() != `no credential for "absent"` {
		t.Fatalf("a missing credential must come back as the store's own error; got %v", err)
	}
}

// Origin is not idempotent on every host ("h.example:443." gives
// "https://h.example:443", and normalising that again drops the port), so
// the origin Credentials is handed must be compared as it came. These are the
// hosts where a second normalisation would accept a credential bound to
// https://h.example; CheckHost on the raw host -- what transport.New called
// before the store answered for a host -- refuses each, and so must this.
func TestCredentialsComparesTheOriginItWasHandedWithoutRenormalising(t *testing.T) {
	bound := getterFunc(func(string) (transport.Credential, error) {
		return transport.Credential{Token: "t", Host: "https://h.example"}, nil
	})
	for _, host := range []string{"h.example:443.", "h.example//", "h.example.:443."} {
		cred, _ := bound.Get("k")
		if err := CheckHost(bound, "k", cred, host); err == nil {
			t.Fatalf("CheckHost(%q) accepts a credential bound to https://h.example; the premise moved", host)
		}
		_, err := Credentials(bound).Credential("k", transport.Origin(host))
		if err == nil || !strings.Contains(err.Error(), "is bound to https://h.example,") {
			t.Errorf("target host %q (origin %q): a credential bound to https://h.example was not refused: %v",
				host, transport.Origin(host), err)
		}
	}
}
