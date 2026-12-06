package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// ciSeamProjects is the four projects of the two mapped repos the seam rig
// remembers, as escaped paths.
var ciSeamProjects = []string{
	"/job/team-folder/job/repo-one.commit.check",
	"/job/team-folder/job/repo-one.pullrequests",
	"/job/team-folder/job/repo-two.commit.check",
	"/job/team-folder/job/repo-two.pullrequests",
}

// ciSeamRig is newCIRigRepos over repo-one and repo-two, each project
// answering one child job with seven builds. The four projects' start times
// interleave (project i's build k starts at base + 4k + i minutes), so the
// newest twenty of the twenty-eight come from every project, and only a merge
// across them puts them in order.
func ciSeamRig(t *testing.T) *ciRig {
	t.Helper()
	const base = int64(1760000000000)
	return newCIRigRepos(t, `["team-folder"]`, `["repo-one","repo-two"]`, func(p string) (int, string) {
		for i, project := range ciSeamProjects {
			if p != project+"/api/json" {
				continue
			}
			var builds []string
			for k := 7; k >= 1; k-- {
				ts := base + int64(4*k+i)*60000
				result := "SUCCESS"
				if k%3 == 0 {
					result = "FAILURE"
				}
				builds = append(builds, ciWireBuild(10*i+k, result, fmt.Sprintf("%02d%038d", 10*i+k, 0), ts))
			}
			return 200, `{"jobs":[{"name":"child-` + fmt.Sprint(i) + `","builds":[` + strings.Join(builds, ",") + `]}]}`
		}
		return 404, "Not Found"
	})
}

func TestTheCISeamListsBothProjectsOfEveryMappedRepoNewestFirst(t *testing.T) {
	r := ciSeamRig(t)
	builds, _, note := r.env.tuiCISeams()
	if builds == nil || note != "" {
		t.Fatalf("no builds seam (note %q)", note)
	}
	got, err := builds(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != ciBuildsLimit {
		t.Fatalf("%d builds, want ciBuildsLimit (%d) of the 28 the four projects hold", len(got), ciBuildsLimit)
	}
	seen := map[string]bool{}
	for i, b := range got {
		if i > 0 && b.Build.Started.After(got[i-1].Build.Started) {
			t.Errorf("row %d (%v) is newer than row %d (%v): not newest first", i, b.Build.Started, i-1, got[i-1].Build.Started)
		}
		status, _, commit, job := ciBuildCells(b.Build)
		if b.Status != status || b.Commit != commit || b.Job != job {
			t.Errorf("row %d cells %q/%q/%q, want ciBuildCells' %q/%q/%q", i, b.Status, b.Commit, b.Job, status, commit, job)
		}
		seen[b.Build.Job[1]] = true
	}
	for _, p := range []string{"repo-one.commit.check", "repo-one.pullrequests", "repo-two.commit.check", "repo-two.pullrequests"} {
		if !seen[p] {
			t.Errorf("no build of project %s in the list: %v", p, seen)
		}
	}
	// One request a project, each bounded per job to the command's own
	// default, and nothing else: Jenkins is shared company-wide.
	asked := r.asked("one")
	if len(asked) != len(ciSeamProjects) {
		t.Fatalf("requests %v, want one per project", asked)
	}
	for _, project := range ciSeamProjects {
		if !slices.Contains(asked, "GET "+project+"/api/json") {
			t.Errorf("no ChildBuilds request for %s in %v", project, asked)
		}
	}
	for _, u := range ciUnescaped(r, "one") {
		if !strings.Contains(u, fmt.Sprintf("{0,%d}", ciBuildsLimit)) {
			t.Errorf("no %d-build bound in %s", ciBuildsLimit, u)
		}
	}
	if o, c := r.asked("other"), r.asked("code"); len(o) != 0 || len(c) != 0 {
		t.Errorf("the seam reached another server: other %v, code %v", o, c)
	}

	// A limit given is the cap.
	if got, err := builds(context.Background(), 3); err != nil || len(got) != 3 {
		t.Errorf("builds(3) = %d rows, %v", len(got), err)
	}
}

func TestTheCISeamsBuildTextIsAntlerCIBuildsOwnOutput(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, stepLines(45)))
	_, build, note := r.env.tuiCISeams()
	if build == nil || note != "" {
		t.Fatalf("no build seam (note %q)", note)
	}
	for _, c := range []struct {
		ref     string
		job     ci.JobPath
		n       int
		running bool
	}{
		{ciFailedRef, ci.JobPath{"team-folder", "repo-one.commit.check", "feature/KEY-123-x"}, 7, false},
		{"team-folder/deploy-one#12", ci.JobPath{"team-folder", "deploy-one"}, 12, true},
	} {
		want, err := r.run(ciBuildRegistration(), "build", c.ref)
		if err != nil {
			t.Fatalf("antler ci build %s: %v", c.ref, err)
		}
		view, err := build(context.Background(), c.job, c.n)
		if err != nil {
			t.Fatalf("seam %s: %v", c.ref, err)
		}
		if view.Text != want {
			t.Errorf("seam text for %s differs from antler ci build's stdout\n--- seam ---\n%s\n--- command ---\n%s", c.ref, view.Text, want)
		}
		if view.Running != c.running {
			t.Errorf("%s Running = %v, want %v", c.ref, view.Running, c.running)
		}
	}
	// A build that is not there is the command's own error.
	if _, err := build(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 99); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("a missing build: %v, want ErrNoSuchBuild", err)
	}
}

func TestNoCIRoleOrNoMappedRepoGivesNoSeamAndNoNote(t *testing.T) {
	// No ci role at all.
	w := newTUIWiring(t, "")
	w.env.tuiCI = func(string) (ci.CI, error) {
		t.Error("tuiCI was asked for an organisation with no ci role")
		return nil, errors.New("unasked")
	}
	if b, d, note := w.env.tuiCISeams(); b != nil || d != nil || note != "" {
		t.Errorf("no ci role: builds %v, build %v, note %q; want no seam and no note", b != nil, d != nil, note)
	}

	// A ci role, and no remembered repository with a jenkins mapping.
	r := newCIRigRepos(t, `["team-folder"]`, `["unmapped"]`, func(string) (int, string) { return 404, "Not Found" })
	if b, d, note := r.env.tuiCISeams(); b != nil || d != nil || note != "" {
		t.Errorf("no mapped repo: builds %v, build %v, note %q; want no seam and no note", b != nil, d != nil, note)
	}
	if got := r.asked("one"); len(got) != 0 {
		t.Errorf("deciding there is no CI tab made requests: %v", got)
	}
}

// ciSeamTUI points r's Env at a stub tui.Run and stub adapters, so runTUI
// runs its body to the program and hands back the Options it would start.
func ciSeamTUI(r *ciRig, got *tui.Options, ran *bool) {
	code := tuiStubCode{caps: forge.Capabilities{Features: []string{forge.FeatureAuthorMine}}}
	issues := tuiStubIssues{caps: tracker.Capabilities{Language: tracker.LanguageJQL}}
	r.env.StdinIsTTY = true
	r.env.tuiAdapters = func(string) (forge.Code, tracker.Issues, wiki.Wiki, error) { return code, issues, nil, nil }
	r.env.tuiRun = func(o tui.Options) error { *got, *ran = o, true; return nil }
}

func TestACISourceThatCannotOpenGivesANoteAndTheProgramStarts(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))
	var asked []string
	r.env.tuiCI = func(org string) (ci.CI, error) {
		asked = append(asked, org)
		return nil, errors.New("no credential for it")
	}
	var opts tui.Options
	var ran bool
	ciSeamTUI(r, &opts, &ran)
	if err := runTUI(r.env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil {
		t.Fatalf("a CI source that cannot open stopped antler tui: %v", err)
	}
	if !ran {
		t.Fatal("the program was not started")
	}
	if opts.CIBuilds != nil || opts.CIBuild != nil {
		t.Error("a CI source that cannot open still handed the program CI seams")
	}
	if len(asked) == 0 || asked[0] != "ci-one" {
		t.Errorf("tuiCI asked for %v, want the acting organisation ci-one", asked)
	}
	ot, err := r.env.tuiOrgOptions()
	if err != nil {
		t.Fatal(err)
	}
	if want := "the ci role's source cannot be opened: no credential for it"; ot.ciNote != want {
		t.Errorf("ciNote = %q, want %q", ot.ciNote, want)
	}
}

// ciNoChildBuilds is a CI source that cannot list a project's builds in one
// request.
type ciNoChildBuilds struct{ ci.CI }

func TestACISourceWithoutChildBuildsGivesANote(t *testing.T) {
	r := newCIRig(t, ciRoutes(t, ""))
	r.env.tuiCI = func(string) (ci.CI, error) { return ciNoChildBuilds{}, nil }
	b, d, note := r.env.tuiCISeams()
	if b != nil || d != nil {
		t.Error("a source without ChildBuilds was given seams")
	}
	if want := "a CI source that can list a project's builds in one request, and this one cannot"; note != want {
		t.Errorf("note = %q, want %q", note, want)
	}
	// And through tuiOrgOptions, which is what Task 6 reads.
	ot, err := r.env.tuiOrgOptions()
	if err != nil {
		t.Fatal(err)
	}
	if ot.ciNote != note || ot.opts.CIBuilds != nil {
		t.Errorf("tuiOrgOptions: ciNote %q, CIBuilds set %v", ot.ciNote, ot.opts.CIBuilds != nil)
	}
}

// The seams reach the program: tuiOrgOptions hands them to runTUI's Options.
func TestTheProgramIsHandedTheCISeams(t *testing.T) {
	r := ciSeamRig(t)
	var opts tui.Options
	var ran bool
	ciSeamTUI(r, &opts, &ran)
	if err := runTUI(r.env, Spec{Name: "tui"}, flagLookup{}, nil); err != nil || !ran {
		t.Fatalf("runTUI: %v (ran %v)", err, ran)
	}
	if opts.CIBuilds == nil || opts.CIBuild == nil {
		t.Fatal("the program was started without the CI seams")
	}
	if got, err := opts.CIBuilds(context.Background(), 0); err != nil || len(got) != ciBuildsLimit {
		t.Errorf("opts.CIBuilds(0) = %d rows, %v", len(got), err)
	}
}
