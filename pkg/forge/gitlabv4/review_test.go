package gitlabv4

import (
	"context"
	"errors"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

func TestAMergeAndAnApprovalAreForTheCommitThatWasRead(t *testing.T) {
	a, rec := writeHarness(t, `{"iid":7,"state":"opened","sha":"new","username":"pat.sample"}`)
	ctx, repo := context.Background(), forge.ParseRepoRef("group/project")
	if err := a.MergeAt(ctx, repo, "7", "old", ""); !errors.Is(err, forge.ErrHeadMoved) {
		t.Errorf("a merge of an older head: %v", err)
	}
	if _, err := a.ReviewAt(ctx, repo, "7", "old", "approved", ""); !errors.Is(err, forge.ErrHeadMoved) {
		t.Errorf("an approval of an older head: %v", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("a refused write was sent: %+v", rec.calls)
	}
	if err := a.MergeAt(ctx, repo, "7", "new", ""); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t).body["sha"]; got != "new" {
		t.Errorf("the merge was sent for sha %v", got)
	}
	if _, err := a.ReviewAt(ctx, repo, "7", "new", "approved", ""); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t).body["sha"]; got != "new" {
		t.Errorf("the approval was sent for sha %v", got)
	}
}

func TestVerdictsNameEveryoneWhoApproved(t *testing.T) {
	a, _ := checksHarness(t, map[string]string{
		glProject + "/merge_requests/7/approvals": `{"approved_by":[{"user":{"username":"one"}},{"user":{"username":"extra"}}]}`,
	}, nil)
	got, err := a.Verdicts(context.Background(), forge.ParseRepoRef("group/project"), &forge.PullRequest{ID: 7,
		Reviewers: []forge.Reviewer{{User: forge.User{Name: "one"}, Status: "unapproved"}, {User: forge.User{Name: "two"}, Status: "unapproved"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"one": "approved", "two": "unapproved", "extra": "approved"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for _, r := range got {
		if r.Status != want[r.User.Name] {
			t.Errorf("%s is %q, want %q", r.User.Name, r.Status, want[r.User.Name])
		}
	}
}
