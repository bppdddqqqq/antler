package secret

import (
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The Fake's shape is the reason widening Store cost one production edit
// instead of a 23-file diff: it is still a map[string]string, so all 35
// `secret.Fake{"svc": "tok"}` literals in the tree keep compiling.
func TestFakeReturnsWhatItWasGiven(t *testing.T) {
	f := Fake{"svc": "tok"}
	got, err := f.Get("svc")
	if err != nil || got.Token != "tok" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := f.Get("absent"); err == nil {
		t.Fatal("an absent service must error")
	}
}

// An empty Kind means "decide from the source's kind". A Fake that claimed
// bearer would make every GitLab test send the wrong header.
func TestFakeLeavesTheSchemeToTheSource(t *testing.T) {
	c, _ := Fake{"svc": "tok"}.Get("svc")
	if c.Kind != "" {
		t.Fatalf("Fake set Kind to %q; it must stay empty", c.Kind)
	}
}

func TestFakeSupportsTheWholeStore(t *testing.T) {
	f := Fake{}
	if err := f.Put("b", transport.Credential{Token: "2"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Put("a", transport.Credential{Token: "1"}); err != nil {
		t.Fatal(err)
	}
	names, err := f.List()
	if err != nil || len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("List returned %v, %v; want [a b] sorted", names, err)
	}
	if err := f.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Get("a"); err == nil {
		t.Fatal("deleted credential still readable")
	}
}
