//go:build darwin || linux

package secret

import (
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Every antler's vault writes take the file lock beside the vault, so a bind
// riding on a read in one process cannot drop what `antler auth add` stores
// in another. A bind that finds the lock held gives up rather than wait --
// it is redone on the next use -- and writes nothing.
func TestABindDoesNotWriteWhileAnotherProcessHoldsTheLock(t *testing.T) {
	v, _ := trusting(t, map[string][]string{"k": {"h.example"}})
	if err := v.Put("k", transport.Credential{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	c, _ := v.Get("k")
	// A second open of the lock file is a second holder, exactly as another
	// process's would be: flock locks belong to the open file, not the process.
	release, err := lockPath(v.path+".lock", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.bind("k", c, "https://h.example"); err == nil {
		t.Fatal("a bind wrote while another writer held the lock")
	}
	if got, _ := v.Get("k"); got.Host != "" {
		t.Fatalf("bound to %q under another writer's lock", got.Host)
	}
	release()
	if err := v.bind("k", c, "https://h.example"); err != nil {
		t.Fatal(err)
	}
	if got, _ := v.Get("k"); got.Host != "https://h.example" {
		t.Fatalf("not bound once the lock was free: %q", got.Host)
	}
}
