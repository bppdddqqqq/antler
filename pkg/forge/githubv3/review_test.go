package githubv3

import (
	"context"
	"errors"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

func TestAMergeAndAVerdictAreForTheCommitThatWasRead(t *testing.T) {
	a, _ := routedHarness(t, map[string]string{
		"/repos/o/r/pulls/7": `{"number":7,"state":"open","head":{"sha":"new"}}`,
		"/repos/o/r":         `{"allow_merge_commit":true}`,
	}, nil)
	rec := &recorder{}
	a.sender = rec
	ctx, repo := context.Background(), forge.ParseRepoRef("o/r")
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
	if _, err := a.ReviewAt(ctx, repo, "7", "new", "approved", ""); err != nil {
		t.Fatal(err)
	}
	if got := rec.calls[0].Body["sha"]; got != "new" {
		t.Errorf("the merge was sent for sha %v", got)
	}
	if _, sent := rec.calls[1].Body["body"]; sent {
		t.Error("an approval with no words was sent with a body")
	}
	if _, err := a.ReviewAt(ctx, repo, "7", "new", "needs-work", "Why?"); err != nil || rec.calls[2].Body["body"] != "Why?" {
		t.Errorf("a request for changes needs its reason: %v, %+v", err, rec.calls)
	}
	if got := rec.calls[1].Body["commit_id"]; got != "new" {
		t.Errorf("the review was sent for commit %v", got)
	}
}

func TestVerdictsAreEachPersonsLatestAndAskedAgainIsWaiting(t *testing.T) {
	a, _ := routedHarness(t, map[string]string{"/repos/o/r/pulls/7/reviews?page=1": `[
	  {"user":{"login":"one"},"state":"CHANGES_REQUESTED","commit_id":"a"},
	  {"user":{"login":"one"},"state":"APPROVED","commit_id":"b"},
	  {"user":{"login":"one"},"state":"COMMENTED","commit_id":"b"},
	  {"user":{"login":"two"},"state":"APPROVED","commit_id":"b"},
	  {"user":{"login":"three"},"state":"APPROVED","commit_id":"b"},
	  {"user":{"login":"three"},"state":"DISMISSED","commit_id":"b"},
	  {"user":null,"state":"APPROVED"}]`}, nil)
	got, err := a.Verdicts(context.Background(), forge.ParseRepoRef("o/r"),
		&forge.PullRequest{ID: 7, Reviewers: []forge.Reviewer{{User: forge.User{Name: "two"}}}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"one": "approved", "two": "unapproved", "three": "unapproved"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for _, r := range got {
		if r.Status != want[r.User.Name] || r.Approved != (r.Status == "approved") {
			t.Errorf("%s is %q approved=%v, want %q", r.User.Name, r.Status, r.Approved, want[r.User.Name])
		}
	}
}
