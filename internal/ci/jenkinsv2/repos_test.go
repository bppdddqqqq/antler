package jenkinsv2

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
)

var testRepos = map[string]Repo{
	"repo-one":  {Branches: "team-folder/repo-one.commit.check", PullRequests: "team-folder/repo-one.pullrequests"},
	"repo-nopr": {Branches: "team-folder/repo-nopr.commit.check"},
	"repo-none": {},
}

// Join, PRJob and BranchJob read the mapping alone, which is why the CLI can
// ask them of an adapter with no client before any credential is read: this
// adapter has none, and would panic on a request.
func TestTheJoinIsAnsweredFromTheMappingWithNoClient(t *testing.T) {
	a := NewJoined(nil, testRepos)
	j, err := a.Join("PROJ/repo-one")
	if err != nil || !j.Branches || !j.PullRequests {
		t.Errorf("Join(PROJ/repo-one) = %+v, %v; want both, keyed by the slug", j, err)
	}
	if j, err := a.Join("repo-nopr"); err != nil || !j.Branches || j.PullRequests {
		t.Errorf("Join(repo-nopr) = %+v, %v", j, err)
	}
	// An entry naming neither project is still joined: --branch and --pr
	// then say which project it lacks, rather than that it has no entry.
	if j, err := a.Join("repo-none"); err != nil || j.Branches || j.PullRequests {
		t.Errorf("Join(repo-none) = %+v, %v", j, err)
	}
	_, err = a.Join("absent")
	if !errors.Is(err, ci.ErrNotJoined) || err.Error() != `repo "absent" has no jenkins.repos entry, so there is no job to look in` {
		t.Errorf("Join(absent) = %v", err)
	}
	if got := a.PRJob("repo-one", 12); !slices.Equal(got, ci.JobPath{"team-folder", "repo-one.pullrequests", "PR-12"}) {
		t.Errorf("PRJob = %v", got)
	}
	if got := a.BranchJob("repo-one", "feature/KEY-1-x"); !slices.Equal(got, ci.JobPath{"team-folder", "repo-one.commit.check", "feature/KEY-1-x"}) {
		t.Errorf("BranchJob = %v; the branch stays one decoded segment", got)
	}
	if a.PRJob("repo-nopr", 12) != nil || a.BranchJob("absent", "main") != nil {
		t.Error("a repository without the job has a job path")
	}
	if New(nil).PRJob("repo-one", 1) != nil {
		t.Error("an adapter with no mapping joins a repository")
	}
}

func TestAMissingProjectIsRefusedByNameBeforeAnyRequest(t *testing.T) {
	a, asked := serve(t, func(string) (int, string) { return 200, `{}` })
	a.repos = testRepos
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"PRBuilds":           func() error { _, err := a.PRBuilds(ctx, "repo-nopr", 1, 5); return err },
		"RecentPRBuilds":     func() error { _, err := a.RecentPRBuilds(ctx, "repo-nopr", 5); return err },
		"BranchBuilds":       func() error { _, err := a.BranchBuilds(ctx, "repo-none", "main", 5); return err },
		"Branches":           func() error { _, err := a.Branches(ctx, "repo-none"); return err },
		"RecentBranchBuilds": func() error { _, err := a.RecentBranchBuilds(ctx, "absent", 5); return err },
	} {
		err := call()
		if !errors.Is(err, ci.ErrNotJoined) {
			t.Errorf("%s: %v, want ErrNotJoined", name, err)
		}
	}
	if _, err := a.PRBuilds(ctx, "repo-nopr", 1, 5); err.Error() != `repo "repo-nopr" has a jenkins.repos entry with no pullRequests project` {
		t.Errorf("PRBuilds: %q", err)
	}
	if _, err := a.BranchBuilds(ctx, "repo-none", "main", 5); err.Error() != `repo "repo-none" has a jenkins.repos entry with no branches project` {
		t.Errorf("BranchBuilds: %q", err)
	}
	if len(*asked) != 0 {
		t.Errorf("a repository without the project cost requests: %v", *asked)
	}
}

// Each lookup is one GET on the job the mapping names: the same request the
// CLI sent when it held the mapping itself.
func TestEachLookupIsOneRequestOnTheMappedJob(t *testing.T) {
	a, asked := serve(t, func(p string) (int, string) {
		switch p {
		case "/job/team-folder/job/repo-one.commit.check/api/json":
			// Both Jobs and ChildBuilds read this document.
			return 200, `{"jobs":[{"name":"feature%2FKEY-1-x","_class":"x.WorkflowJob","builds":[]}]}`
		case "/job/team-folder/job/repo-one.pullrequests/api/json",
			"/job/team-folder/job/repo-one.pullrequests/job/PR-12/api/json",
			"/job/team-folder/job/repo-one.commit.check/job/feature%252FKEY-1-x/api/json":
			return 200, `{"jobs":[],"builds":[]}`
		}
		return 404, "Not Found"
	})
	a.repos = testRepos
	ctx := context.Background()
	steps := []struct {
		name string
		call func() error
		path string
	}{
		{"PRBuilds", func() error { _, err := a.PRBuilds(ctx, "repo-one", 12, 5); return err },
			"/job/team-folder/job/repo-one.pullrequests/job/PR-12/api/json"},
		{"BranchBuilds", func() error { _, err := a.BranchBuilds(ctx, "repo-one", "feature/KEY-1-x", 5); return err },
			"/job/team-folder/job/repo-one.commit.check/job/feature%252FKEY-1-x/api/json"},
		{"RecentPRBuilds", func() error { _, err := a.RecentPRBuilds(ctx, "repo-one", 5); return err },
			"/job/team-folder/job/repo-one.pullrequests/api/json"},
		{"RecentBranchBuilds", func() error { _, err := a.RecentBranchBuilds(ctx, "repo-one", 5); return err },
			"/job/team-folder/job/repo-one.commit.check/api/json"},
	}
	for _, s := range steps {
		before := len(*asked)
		if err := s.call(); err != nil {
			t.Errorf("%s: %v", s.name, err)
			continue
		}
		if len(*asked) != before+1 || !strings.HasPrefix((*asked)[before].uri, s.path+"?") {
			t.Errorf("%s asked %v, want one GET of %s", s.name, (*asked)[before:], s.path)
		}
	}
	before := len(*asked)
	names, err := a.Branches(ctx, "repo-one")
	if err != nil || !slices.Equal(names, []string{"feature/KEY-1-x"}) || len(*asked) != before+1 {
		t.Errorf("Branches = %v, %v after %d requests; want the decoded name in one", names, err, len(*asked)-before)
	}
	if _, err := a.PRBuilds(ctx, "repo-one", 99, 5); !errors.Is(err, ci.ErrNoSuchJob) {
		t.Errorf("a PR job the server lacks: %v, want ErrNoSuchJob", err)
	}
}

// IsPRBuild is the job comparison the CLI made itself before a server could
// keep a pull request's builds in several jobs: the build is pull request
// id's exactly when its job is PRJob(repo, id).
func TestIsPRBuildIsTheBuildsJob(t *testing.T) {
	a := NewJoined(nil, testRepos)
	b := ci.Build{Job: a.PRJob("PROJ/repo-one", 12), Number: 3}
	if !a.IsPRBuild("PROJ/repo-one", 12, b) {
		t.Errorf("a build of %v is not PR 12's", b.Job)
	}
	if a.IsPRBuild("PROJ/repo-one", 13, b) {
		t.Error("PR 12's build is PR 13's")
	}
	// A repository with no pull-request project has no pull-request build,
	// whatever the build's job says -- nil equals an empty job otherwise.
	for _, repo := range []string{"repo-nopr", "repo-none", "absent"} {
		for _, b := range []ci.Build{{}, b, {Job: ci.JobPath{"team-folder", "repo-one.pullrequests", "PR-12"}}} {
			if a.IsPRBuild(repo, 12, b) {
				t.Errorf("IsPRBuild(%s, 12, %v) is true for a repository with no pull-request job", repo, b.Job)
			}
		}
	}
}

// IsBranchBuild is the rule the Overview's main-branch row applied itself:
// the job's last segment, as Jenkins escapes a branch into it, is the branch.
func TestIsBranchBuildIsTheJobsLastSegment(t *testing.T) {
	a := NewJoined(nil, testRepos)
	job := func(seg string) ci.Build {
		return ci.Build{Job: ci.JobPath{"team-folder", "repo-one.commit.check", seg}}
	}
	for _, c := range []struct {
		branch string
		b      ci.Build
		want   bool
	}{
		{"main", job("main"), true},
		{"release/1.0", job("release%2F1.0"), true},
		{"release/1.0", job("main"), false},
		{"main", job("release%2F1.0"), false},
		{"main", job("mainline"), false},
		// A segment that does not unescape is compared as it stands.
		{"bad%zz", job("bad%zz"), true},
		{"main", ci.Build{}, false},
	} {
		if got := a.IsBranchBuild("repo-one", c.branch, c.b); got != c.want {
			t.Errorf("IsBranchBuild(%q, %v) = %v, want %v", c.branch, c.b.Job, got, c.want)
		}
	}
}
