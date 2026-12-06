package gitlabv4

import (
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// GitLab's merge endpoint has a squash boolean, so squash is honest there.
// Rebase is a different endpoint that does not merge, and refusing it by name
// is the alternative to quietly doing something else.
func TestGitLabSquashesWhenAskedAndRefusesRebaseByName(t *testing.T) {
	a, rec := writeHarness(t, `{}`)
	ref := forge.ParseRepoRef("g/p")
	var _ forge.MergeMethodChooser = a

	m, defaulted, err := a.ChooseMergeMethod(context.Background(), ref, "squash")
	if err != nil || m != "squash" || defaulted {
		t.Fatalf("squash = %q, %v, %v", m, defaulted, err)
	}
	if err := a.MergeWith(context.Background(), ref, "7", "msg", m); err != nil {
		t.Fatal(err)
	}
	got := rec.last(t)
	if got.method != "PUT" || !strings.HasSuffix(got.path, "/merge_requests/7/merge") ||
		got.body["squash"] != true || got.body["merge_commit_message"] != "msg" {
		t.Fatalf("sent %+v", got)
	}

	_, _, err = a.ChooseMergeMethod(context.Background(), ref, "rebase")
	if err == nil || !strings.Contains(err.Error(), "rebase") || !strings.Contains(err.Error(), "does not merge") {
		t.Fatalf("rebase err = %v", err)
	}
	if _, _, err := a.ChooseMergeMethod(context.Background(), ref, "fast-forward"); err == nil || !strings.Contains(err.Error(), "fast-forward") {
		t.Fatalf("unknown err = %v", err)
	}
}

// With no flag the request is the one it always was: the project's own squash
// setting decides, so nothing about squash is sent and nothing is claimed.
func TestGitLabMergeWithNoMethodSendsNoSquash(t *testing.T) {
	a, rec := writeHarness(t, `{}`)
	m, defaulted, err := a.ChooseMergeMethod(context.Background(), forge.ParseRepoRef("g/p"), "")
	if err != nil || m != "" || !defaulted {
		t.Fatalf("default = %q, %v, %v", m, defaulted, err)
	}
	if err := a.Merge(context.Background(), forge.ParseRepoRef("g/p"), "7", ""); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t); len(got.body) != 0 {
		t.Fatalf("body = %v, want none", got.body)
	}
	// An explicit merge is a plain merge commit: squash is sent as false.
	if err := a.MergeWith(context.Background(), forge.ParseRepoRef("g/p"), "7", "", "merge"); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t); got.body["squash"] != false {
		t.Fatalf("body = %v", got.body)
	}
}
