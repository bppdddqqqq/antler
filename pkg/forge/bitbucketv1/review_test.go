package bitbucketv1

import (
	"context"
	"errors"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

func TestAMergeAndAnApprovalAreForTheCommitThatWasRead(t *testing.T) {
	a, s, _ := slugServer(t, slugFixture{login: "pat.sample",
		pr: `{"id":7,"version":3,"fromRef":{"latestCommit":"new"},"reviewers":[{"user":{"name":"pat.sample","slug":"pat.sample"}}]}`})
	ctx, repo := context.Background(), forge.ParseRepoRef("PROJ/repo-one")
	if err := a.MergeAt(ctx, repo, "7", "old", ""); !errors.Is(err, forge.ErrHeadMoved) {
		t.Errorf("a merge of an older head: %v", err)
	}
	if _, err := a.ReviewAt(ctx, repo, "7", "old", "approved", ""); !errors.Is(err, forge.ErrHeadMoved) {
		t.Errorf("an approval of an older head: %v", err)
	}
	if len(s.sent) != 0 {
		t.Fatalf("a refused write was sent: %+v", s.sent)
	}
	if err := a.MergeAt(ctx, repo, "7", "new", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReviewAt(ctx, repo, "7", "new", "approved", ""); err != nil {
		t.Fatal(err)
	}
	if len(s.sent) != 2 || s.sent[0].method != "POST" || s.sent[1].method != "PUT" {
		t.Errorf("sent %+v", s.sent)
	}
}
