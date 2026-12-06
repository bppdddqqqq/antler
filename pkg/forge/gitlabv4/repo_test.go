package gitlabv4

import (
	"context"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

func TestBranchesAsksTheRightPathAndMapsTheDefaultFlag(t *testing.T) {
	a, asked := harness(t, `[{"name":"master","default":true}]`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), forge.BranchQuery{Match: "mas", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 || bs[0].Display != "master" || !bs[0].Default {
		t.Fatalf("branches = %+v", bs)
	}
	want := "/api/v4/projects/group%2Fproject/repository/branches"
	if len(*asked) != 1 || (*asked)[0] != want {
		t.Fatalf("asked for %v, want [%s]", *asked, want)
	}
}

func TestBranchesSendsSearchAndPerPage(t *testing.T) {
	a, asked := requestHarness(t, `[]`)
	if _, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), forge.BranchQuery{Match: "mas", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	q := (*asked)[0].Query()
	if q.Get("search") != "mas" {
		t.Errorf("search = %q, want mas", q.Get("search"))
	}
	if q.Get("per_page") != "10" {
		t.Errorf("per_page = %q, want 10", q.Get("per_page"))
	}
}

func TestBranchesOmitsSearchAndPerPageWhenUnset(t *testing.T) {
	a, asked := requestHarness(t, `[]`)
	if _, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), forge.BranchQuery{}); err != nil {
		t.Fatal(err)
	}
	q := (*asked)[0].Query()
	if q.Has("search") {
		t.Errorf("query = %v, want no search", q)
	}
	if q.Has("per_page") {
		t.Errorf("query = %v, want no per_page", q)
	}
}

// GitLab has no equivalent of Bitbucket's base/orderBy at all -- both must be
// silently ignored rather than reaching the wire in some other form.
func TestBranchesIgnoresBaseAndOrderBy(t *testing.T) {
	a, asked := requestHarness(t, `[]`)
	q := forge.BranchQuery{Base: "master", OrderBy: "ALPHABETICAL"}
	if _, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), q); err != nil {
		t.Fatal(err)
	}
	got := (*asked)[0].Query()
	if got.Has("base") || got.Has("orderBy") || got.Has("order_by") {
		t.Errorf("query = %v, want neither base nor an orderBy key", got)
	}
}

func TestBranchesNonDefaultBranchMapsFalseAndBuildsTheRef(t *testing.T) {
	a, _ := harness(t, `[{"name":"feature/x","default":false}]`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), forge.BranchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 || bs[0].Default {
		t.Fatalf("branches = %+v, want Default=false", bs)
	}
	if bs[0].ID != "refs/heads/feature/x" {
		t.Errorf("ID = %q, want refs/heads/feature/x", bs[0].ID)
	}
}

const oneBranchWithCommit = `[{
  "name": "feature/x", "default": false,
  "commit": {
    "id": "abc123fullsha", "short_id": "abc1234",
    "author_name": "A Dev", "author_email": "a@example.invalid",
    "authored_date": "2026-09-11T10:00:00.000Z"
  }
}]`

func TestBranchesDecodesTheCommitGitLabAlwaysSends(t *testing.T) {
	a, _ := harness(t, oneBranchWithCommit)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), forge.BranchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 || bs[0].Commit == nil {
		t.Fatalf("bs = %+v, want a Commit", bs)
	}
	c := bs[0].Commit
	if c.Display != "abc1234" || c.Author.DisplayName != "A Dev" {
		t.Errorf("Commit = %+v", c)
	}
	if c.When.IsZero() {
		t.Error("Commit.When should not be zero")
	}
	// GitLab's branch list has no outgoing-MR concept on this endpoint.
	if bs[0].OutgoingPR != nil {
		t.Errorf("OutgoingPR = %+v, want nil", bs[0].OutgoingPR)
	}
	if bs[0].AheadBehind != nil {
		t.Errorf("AheadBehind = %+v, want nil", bs[0].AheadBehind)
	}
}

func TestBranchesWithNoCommitLeavesItNil(t *testing.T) {
	a, _ := harness(t, `[{"name":"feature/x","default":false}]`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), forge.BranchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if bs[0].Commit != nil {
		t.Errorf("Commit = %+v, want nil", bs[0].Commit)
	}
}

func TestBranchesWithNoneIsEmptyNonNilSlice(t *testing.T) {
	a, _ := harness(t, `[]`)
	bs, err := a.Branches(context.Background(), forge.ParseRepoRef("group/project"), forge.BranchQuery{})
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

// A subgroup nests, so the group id has to be URL-encoded into one path
// segment exactly the way a project id already is (base in pr.go).
func TestReposURLEncodesANestedGroupIntoOneSegmentAndBuildsNameAndSlug(t *testing.T) {
	a, asked := harness(t, `[{"path_with_namespace":"group/subgroup/project-one","name":"Project One","path":"project-one"}]`)
	refs, err := a.Repos(context.Background(), "group/subgroup", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 {
		t.Fatalf("refs = %+v", refs)
	}
	r := refs[0]
	if r.Ref.String() != "group/subgroup/project-one" || r.Name != "Project One" || r.Slug != "project-one" {
		t.Errorf("refs[0] = %+v", r)
	}
	want := "/api/v4/groups/group%2Fsubgroup/projects"
	if len(*asked) != 1 || (*asked)[0] != want {
		t.Fatalf("asked for %v, want [%s]", *asked, want)
	}
}

func TestReposSendsPerPage(t *testing.T) {
	a, asked := requestHarness(t, `[]`)
	if _, err := a.Repos(context.Background(), "group", 7); err != nil {
		t.Fatal(err)
	}
	if got := (*asked)[0].Query().Get("per_page"); got != "7" {
		t.Errorf("per_page = %q, want 7", got)
	}
}

func TestReposOmitsPerPageWhenZero(t *testing.T) {
	a, asked := requestHarness(t, `[]`)
	if _, err := a.Repos(context.Background(), "group", 0); err != nil {
		t.Fatal(err)
	}
	if (*asked)[0].Query().Has("per_page") {
		t.Errorf("query = %v, want no per_page", (*asked)[0].Query())
	}
}

func TestReposWithNoneIsEmptyNonNilSlice(t *testing.T) {
	a, _ := harness(t, `[]`)
	refs, err := a.Repos(context.Background(), "group", 0)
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
