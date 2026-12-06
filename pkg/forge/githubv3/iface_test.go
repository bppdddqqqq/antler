package githubv3

import (
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// The compiler is the assertion: if githubv3 stops satisfying forge.Code this
// does not build, which is the earliest anything could notice.
var _ forge.Code = (*Adapter)(nil)

func TestTheAdapterSatisfiesForgeCode(t *testing.T) {}
