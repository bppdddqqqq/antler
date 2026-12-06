package guard_test

import (
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard/guardtest"
)

// Every case the Python guard's tests held that a stub write set can answer,
// with the Python's exact answer. internal/cli runs the rest against the
// binary's own write set and parser; between the two, every case runs.
func TestEveryPythonCaseAStubCanAnswer(t *testing.T) {
	c := guardtest.Load(t)
	stub, real := guardtest.Partition(c)
	if len(stub)+len(real) != len(c.Cases) || len(c.Cases) < 500 {
		t.Fatalf("the corpus partitions %d cases into %d + %d", len(c.Cases), len(stub), len(real))
	}
	if ran := guardtest.Run(t, c, stub, nil); ran != len(stub) {
		t.Fatalf("ran %d of %d cases", ran, len(stub))
	}
}
