package bitbucketv1

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

func TestBranchesAsksTheRightPathAndMapsTheDefaultFlag(t *testing.T) {
	a, asked := harness(t, `{"values":[{"displayId":"master","id":"refs/heads/master","isDefault":true}]}`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.BranchQuery{Match: "mas", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 || bs[0].Display != "master" || !bs[0].Default {
		t.Fatalf("branches = %+v", bs)
	}
	if !strings.HasSuffix((*asked)[0], "/repos/repo-one/branches") {
		t.Fatalf("asked for %v", *asked)
	}
}

// harness (pr_test.go) records only the request path, not its query --
// multiHarness records the full URL, which is what a query-parameter
// assertion needs.
func TestBranchesSendsFilterTextLimitOrderByAndDetails(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/branches": `{"values":[]}`}, nil)
	q := forge.BranchQuery{Match: "mas", Limit: 10, OrderBy: "ALPHABETICAL", Base: "master"}
	if _, err := a.Branches(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), q); err != nil {
		t.Fatal(err)
	}
	got := (*asked)[0]
	for _, want := range []string{"filterText=mas", "limit=10", "orderBy=ALPHABETICAL", "details=true", "base=master"} {
		if !strings.Contains(got, want) {
			t.Errorf("asked %q, want %s", got, want)
		}
	}
}

func TestBranchesOmitsFilterTextAndBaseWhenUnset(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/branches": `{"values":[]}`}, nil)
	q := forge.BranchQuery{Limit: 10, OrderBy: "MODIFICATION"}
	if _, err := a.Branches(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), q); err != nil {
		t.Fatal(err)
	}
	got := (*asked)[0]
	if strings.Contains(got, "filterText") {
		t.Errorf("asked %q, want no filterText when match is empty", got)
	}
	if strings.Contains(got, "base=") {
		t.Errorf("asked %q, want no base when unset", got)
	}
	// limit, orderBy and details are always sent, matching the Python implementation's
	// cmd_branches exactly.
	if !strings.Contains(got, "details=true") {
		t.Errorf("asked %q, want details=true always", got)
	}
}

func TestBranchesNonDefaultBranchMapsFalse(t *testing.T) {
	a, _ := harness(t, `{"values":[{"displayId":"feature/x","id":"refs/heads/feature/x","isDefault":false}]}`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.BranchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 || bs[0].Default {
		t.Fatalf("branches = %+v, want Default=false", bs)
	}
	if bs[0].ID != "refs/heads/feature/x" {
		t.Errorf("ID = %q", bs[0].ID)
	}
}

// oneBranchWithDetails is a trimmed shape of a real ?details=true response
// (tests/fixtures/replay/branches/...branches_details=true...): the metadata
// blob's keys are long, fully-qualified plugin names, and decodeBranch
// matches on a substring of each rather than the whole thing.
const oneBranchWithDetails = `{"values":[{
  "displayId": "feature/x", "id": "refs/heads/feature/x", "isDefault": false,
  "metadata": {
    "com.atlassian.bitbucket.server.bitbucket-branch:ahead-behind-metadata-provider": {"ahead": 2, "behind": 1},
    "com.atlassian.bitbucket.server.bitbucket-branch:latest-commit-metadata": {
      "id": "abc123fullsha", "displayId": "abc1234",
      "author": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true},
      "authorTimestamp": 1757000000000
    },
    "com.atlassian.bitbucket.server.bitbucket-ref-metadata:outgoing-pull-request-metadata": {
      "pullRequest": {"id": 7, "state": "OPEN"}
    }
  }
}]}`

func TestBranchesDecodesAheadBehindCommitAndOutgoingPR(t *testing.T) {
	a, _ := harness(t, oneBranchWithDetails)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.BranchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 {
		t.Fatalf("bs = %+v, want 1", bs)
	}
	b := bs[0]
	if b.AheadBehind == nil || b.AheadBehind.Ahead != 2 || b.AheadBehind.Behind != 1 {
		t.Errorf("AheadBehind = %+v, want {2 1}", b.AheadBehind)
	}
	if b.Commit == nil || b.Commit.Display != "abc1234" || b.Commit.Author.DisplayName != "A Dev" {
		t.Errorf("Commit = %+v", b.Commit)
	}
	if b.Commit.When.IsZero() {
		t.Error("Commit.When should not be zero")
	}
	if b.OutgoingPR == nil || b.OutgoingPR.ID != 7 || b.OutgoingPR.State != "open" {
		t.Errorf("OutgoingPR = %+v, want {7 open}", b.OutgoingPR)
	}
}

// A branch with no metadata at all (no ?details=true data, or the server's
// own default branch, which Bitbucket omits ahead/behind for) must decode
// with all three pointers nil, not zero-valued structs -- a real "0 ahead, 0
// behind" must stay distinguishable from "not computed" the same way a
// merge check does for a pull request not asked about one.
func TestBranchesWithNoMetadataLeavesAllThreePointersNil(t *testing.T) {
	a, _ := harness(t, `{"values":[{"displayId":"master","id":"refs/heads/master","isDefault":true}]}`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.BranchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	b := bs[0]
	if b.AheadBehind != nil {
		t.Errorf("AheadBehind = %+v, want nil", b.AheadBehind)
	}
	if b.Commit != nil {
		t.Errorf("Commit = %+v, want nil", b.Commit)
	}
	if b.OutgoingPR != nil {
		t.Errorf("OutgoingPR = %+v, want nil", b.OutgoingPR)
	}
}

// A repo with no branches must decode to an empty, non-nil slice -- nil
// marshals as null.
func TestBranchesWithNoneIsEmptyNonNilSlice(t *testing.T) {
	a, _ := harness(t, `{"values":[]}`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), forge.BranchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if bs == nil {
		t.Fatal("bs is nil, want a non-nil empty slice so it marshals as [] rather than null")
	}
	if len(bs) != 0 {
		t.Fatalf("bs = %+v, want none", bs)
	}
}

func TestReposAsksTheProjectPathAndBuildsRefNameAndSlug(t *testing.T) {
	a, asked := harness(t, `{"values":[{"slug":"repo-one","name":"Repo One"},{"slug":"repo-two","name":"Repo Two"}]}`)
	refs, err := a.Repos(context.Background(), "PROJ", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %+v", refs)
	}
	if refs[0].Ref.String() != "PROJ/repo-one" || refs[0].Slug != "repo-one" || refs[0].Name != "Repo One" {
		t.Errorf("refs[0] = %+v", refs[0])
	}
	if refs[1].Ref.String() != "PROJ/repo-two" || refs[1].Slug != "repo-two" || refs[1].Name != "Repo Two" {
		t.Errorf("refs[1] = %+v", refs[1])
	}
	want := "/rest/api/1.0/projects/PROJ/repos"
	if len(*asked) != 1 || !strings.HasPrefix((*asked)[0], want) {
		t.Fatalf("asked for %v, want a request to %s", *asked, want)
	}
}

func TestReposSendsLimit(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/repos": `{"values":[]}`}, nil)
	if _, err := a.Repos(context.Background(), "PROJ", 7); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*asked)[0], "limit="+strconv.Itoa(7)) {
		t.Errorf("asked %q, want limit=7", (*asked)[0])
	}
}

func TestReposOmitsLimitWhenZero(t *testing.T) {
	a, asked := multiHarness(t, map[string]string{"/repos": `{"values":[]}`}, nil)
	if _, err := a.Repos(context.Background(), "PROJ", 0); err != nil {
		t.Fatal(err)
	}
	if strings.Contains((*asked)[0], "limit") {
		t.Errorf("asked %q, want no limit when limit is 0", (*asked)[0])
	}
}

func TestReposWithNoneIsEmptyNonNilSlice(t *testing.T) {
	a, _ := harness(t, `{"values":[]}`)
	refs, err := a.Repos(context.Background(), "PROJ", 0)
	if err != nil {
		t.Fatal(err)
	}
	if refs == nil {
		t.Fatal("refs is nil, want a non-nil empty slice")
	}
	if len(refs) != 0 {
		t.Fatalf("refs = %+v, want none", refs)
	}
}
