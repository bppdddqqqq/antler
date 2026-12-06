package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// mutexSpec holds one group per kind that is not a bool, each paired with a
// bool -- the shapes #132 found enforcing nothing, because only a bool
// recorded its parse order.
func mutexSpec() Spec {
	return Spec{
		Name: "t",
		Flags: []Flag{
			{Long: "--who", Kind: String},
			{Long: "--me", Kind: Bool},
			{Long: "--count", Kind: Int},
			{Long: "--every", Kind: Bool},
			{Long: "--tag", Kind: StringSlice},
			{Long: "--untagged", Kind: Bool},
			{Long: "--ratio", Kind: Float},
			{Long: "--whole", Kind: Bool},
		},
		Mutex: [][]string{
			{"--who", "--me"},
			{"--count", "--every"},
			{"--tag", "--untagged"},
			{"--ratio", "--whole"},
		},
	}
}

// runSpec parses argv through newSubcommand -- the path every registered
// command takes -- and reports what the command body read, or the refusal.
func runSpec(t *testing.T, argv ...string) (string, error) {
	t.Helper()
	var read string
	cmd := newSubcommand(nil, mutexSpec(), "", func(_ *Env, _ Spec, fl flagLookup, _ []string) error {
		read = fmt.Sprintf("who=%q me=%v count=%d every=%v tag=%v untagged=%v ratio=%v whole=%v",
			fl.String("who"), fl.Bool("me"), fl.Int("count"), fl.Bool("every"),
			fl.Strings("tag"), fl.Bool("untagged"), fl.Float("ratio"), fl.Bool("whole"))
		return nil
	})
	cmd.SetArgs(argv)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err := cmd.Execute()
	return read, err
}

// Two members of a group are refused whatever their kinds, in either order,
// and the message names the later one as the subject -- the rule the bool
// group has always followed.
func TestAMutexGroupIsEnforcedForEveryFlagKind(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"--who", "a.dev", "--me"}, "argument --me: not allowed with argument --who"},
		{[]string{"--me", "--who", "a.dev"}, "argument --who: not allowed with argument --me"},
		{[]string{"--count", "3", "--every"}, "argument --every: not allowed with argument --count"},
		{[]string{"--every", "--count=3"}, "argument --count: not allowed with argument --every"},
		{[]string{"--tag", "x", "--untagged"}, "argument --untagged: not allowed with argument --tag"},
		{[]string{"--untagged", "--tag", "x"}, "argument --tag: not allowed with argument --untagged"},
		{[]string{"--ratio", "0.5", "--whole"}, "argument --whole: not allowed with argument --ratio"},
	} {
		t.Run(strings.Join(c.argv, " "), func(t *testing.T) {
			read, err := runSpec(t, c.argv...)
			var ue *usageError
			if !errors.As(err, &ue) {
				t.Fatalf("err = %v (%T), want a usage error; the command ran and read %s", err, err, read)
			}
			if !strings.Contains(ue.msg, c.want) {
				t.Errorf("msg = %q, want it to contain %q", ue.msg, c.want)
			}
		})
	}
}

// Wrapping a member to record its order must not change what the command
// reads: each member alone parses to its own kind's value, a bool member
// still stands bare, and a repeated slice member is one flag, not a clash.
func TestAMutexMemberAloneReadsAsItsOwnKind(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"--who", "a.dev"}, `who="a.dev"`},
		{[]string{"--me"}, "me=true"},
		{[]string{"--count", "3"}, "count=3"},
		{[]string{"--tag", "x", "--tag", "y"}, "tag=[x y]"},
		{[]string{"--ratio", "0.5"}, "ratio=0.5"},
		{[]string{"--who", "a.dev", "--count", "2", "--untagged"}, `who="a.dev" me=false count=2 every=false tag=[] untagged=true`},
	} {
		t.Run(strings.Join(c.argv, " "), func(t *testing.T) {
			read, err := runSpec(t, c.argv...)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !strings.Contains(read, c.want) {
				t.Errorf("read %s, want it to contain %s", read, c.want)
			}
		})
	}
}

// A group naming a flag the spec never declares would record nothing for
// that name and so enforce nothing, which is #132's defect by a different
// route -- so every registered group is checked against its own flags.
func TestEveryMutexGroupNamesDeclaredFlags(t *testing.T) {
	groups := 0
	for _, r := range registry(config.Builtin()) {
		declared := map[string]bool{}
		for _, f := range r.spec.Flags {
			declared[f.Long] = true
		}
		for _, group := range r.spec.Mutex {
			groups++
			if len(group) < 2 {
				t.Errorf("%s: mutex group %v has fewer than two members and can never refuse", r.spec.Name, group)
			}
			for _, long := range group {
				if !declared[long] {
					t.Errorf("%s: mutex group %v names %s, which the spec does not declare", r.spec.Name, group, long)
				}
			}
		}
	}
	if groups == 0 {
		t.Fatal("no mutex group found in the registry; pr edit's --ready/--draft should be one")
	}
}
