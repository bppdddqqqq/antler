package cli

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/write"
)

const deployOne = "/job/team-folder/job/deploy-one"

// ciWriteRoutes is ciRoutes plus build 4 of deploy-one, which ran with
// parameters, and the answers Jenkins gives the two writes: 201 to a build
// request, and a redirect back to the build's page after a stop.
func ciWriteRoutes(t *testing.T, params string) func(string) (int, string) {
	read := ciRoutes(t, "")
	return func(p string) (int, string) {
		switch {
		case p == deployOne+"/4/api/json":
			return 200, `{"number":4,"result":"FAILURE","building":false,"timestamp":1760000000000,"duration":1000,` +
				`"url":"https://ci.example.invalid/job/team-folder/job/deploy-one/4/","actions":[{"parameters":[` + params + `]}]}`
		case strings.HasSuffix(p, "/build"), strings.HasSuffix(p, "/buildWithParameters"):
			return 201, ""
		case strings.HasSuffix(p, "/stop"):
			return 302, ""
		}
		return read(p)
	}
}

const ciTwoParams = `{"_class":"hudson.model.StringParameterValue","name":"TARGET","value":"dev"},` +
	`{"_class":"hudson.model.BooleanParameterValue","name":"CLEAN","value":true}`

func (r *ciRig) sentWrites() []ciWrite {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]ciWrite(nil), r.writes...)
}

func TestTheCIWritesAreSharedWritesInTheCIGroup(t *testing.T) {
	for _, reg := range []registration{ciRebuildRegistration(), ciRunRegistration(), ciAbortRegistration()} {
		if reg.writes != scopeShared || reg.group != "ci" || !strings.HasPrefix(reg.help, "WRITE: ") {
			t.Errorf("%s: scope %q group %q help %q", reg.spec.Name, reg.writes, reg.group, reg.help)
		}
		has := map[string]bool{}
		for _, f := range reg.spec.allFlags() {
			has[f.Long] = true
		}
		if !has["--yes"] || !has["--dry-run"] {
			t.Errorf("%s lacks --yes or --dry-run", reg.spec.Name)
		}
	}
}

// Without a terminal and without --yes, nothing is sent: the build is read for
// the confirmation, and the gate refuses.
func TestCIRebuildRefusesWithoutATerminal(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ciTwoParams))
	_, err := r.run(ciRebuildRegistration(), "rebuild", "team-folder/deploy-one#4")
	if !errors.Is(err, write.ErrNoConfirmation) {
		t.Fatalf("err = %v", err)
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("sent %+v", w)
	}
}

func TestCIRebuildDryRunPrintsTheFormAndSendsNothing(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ciTwoParams))
	out, err := r.run(ciRebuildRegistration(), "rebuild", "team-folder/deploy-one#4", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"REBUILD team-folder/deploy-one #4 (failure)?",
		"with the 2 parameters #4 ran with:",
		"      TARGET=dev\n",
		"      CLEAN=true\n",
		deployOne + "/buildWithParameters\n",
		"[dry-run] body: application/x-www-form-urlencoded: CLEAN=true&TARGET=dev\n",
		"[dry-run] nothing was sent.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("a dry run sent %+v", w)
	}
}

func TestCIRebuildWithYesPostsTheParametersAndReportsTheQueueItem(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ciTwoParams))
	r.location[deployOne+"/buildWithParameters"] = "https://ci.example.invalid/queue/item/77/"
	out, err := r.run(ciRebuildRegistration(), "rebuild", "team-folder/deploy-one#4", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	w := r.sentWrites()
	if len(w) != 1 || w[0].which != "one" || w[0].method != "POST" || w[0].path != deployOne+"/buildWithParameters" ||
		w[0].contentType != "application/x-www-form-urlencoded" {
		t.Fatalf("sent %+v", w)
	}
	if form, _ := url.ParseQuery(w[0].body); form.Get("TARGET") != "dev" || form.Get("CLEAN") != "true" || len(form) != 2 {
		t.Errorf("form = %q", w[0].body)
	}
	for _, want := range []string{"queued a rebuild of team-folder/deploy-one #4", "queue item: https://ci.example.invalid/queue/item/77/"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// A build with no parameters is rebuilt with a bodiless POST to build, and the
// job path alone means its last build.
func TestCIRebuildWithoutParametersPostsToBuild(t *testing.T) {
	r := newCIRig(t, func(p string) (int, string) {
		switch p {
		case deployOne + "/lastBuild/api/json":
			return 200, ciFixture(t, "build-pr.json")
		}
		return ciWriteRoutes(t, "")(p)
	})
	r.env.Opts.JSON = true
	r.location[deployOne+"/build"] = "https://ci.example.invalid/queue/item/5/"
	out, err := r.run(ciRebuildRegistration(), "rebuild", "team-folder/deploy-one", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	w := r.sentWrites()
	if len(w) != 1 || w[0].path != deployOne+"/build" || w[0].body != "" {
		t.Fatalf("sent %+v", w)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one document: %v\n%s", err, out)
	}
	if doc["rebuiltFrom"] != float64(3) || doc["queueUrl"] != "https://ci.example.invalid/queue/item/5/" {
		t.Errorf("doc = %v", doc)
	}
	if ps, ok := doc["parameters"].([]any); !ok || len(ps) != 0 {
		t.Errorf("parameters must be an empty array, not absent: %v", doc["parameters"])
	}
}

// A parameter that does not round-trip stops the rebuild before the prompt,
// named with its type; nothing is sent.
func TestCIRebuildRefusesAPasswordParameterByName(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ciTwoParams+`,{"_class":"hudson.model.PasswordParameterValue","name":"DEPLOY_KEY"}`))
	out, err := r.run(ciRebuildRegistration(), "rebuild", "team-folder/deploy-one#4", "--yes")
	if !errors.Is(err, ci.ErrNotRoundTrippable) || !strings.Contains(err.Error(), `"DEPLOY_KEY" is a "hudson.model.PasswordParameterValue"`) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(out, "REBUILD") {
		t.Errorf("asked to confirm a rebuild it would refuse:\n%s", out)
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("sent %+v", w)
	}
}

func TestCIAbortStopsARunningBuildAfterShowingIt(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	r.location[deployOne+"/12/stop"] = "."
	out, err := r.run(ciAbortRegistration(), "abort", "team-folder/deploy-one#12", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ABORT team-folder/deploy-one #12?",
		"cause: (the server gave no cause)",
		"started: 20",
		"asked the CI server to stop team-folder/deploy-one #12",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The plugin's queue sends a write only when its dry run made again reads
	// exactly as the one approved, so nothing in the preview may move with the
	// clock: "running for" did, and no abort of a running build could be sent.
	if strings.Contains(out, "running for") {
		t.Errorf("the preview moves with the clock:\n%s", out)
	}
	if w := r.sentWrites(); len(w) != 1 || w[0].method != "POST" || w[0].path != deployOne+"/12/stop" || w[0].body != "" {
		t.Fatalf("sent %+v", w)
	}
}

func TestCIAbortJSONSaysAStopWasRequested(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	r.location[deployOne+"/12/stop"] = "."
	r.env.Opts.JSON = true
	out, err := r.run(ciAbortRegistration(), "abort", "team-folder/deploy-one#12", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Job           []string `json:"job"`
		Number        int      `json:"number"`
		StopRequested bool     `json:"stopRequested"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one document: %v\n%s", err, out)
	}
	if strings.Join(doc.Job, "/") != "team-folder/deploy-one" || doc.Number != 12 || !doc.StopRequested {
		t.Errorf("doc = %+v", doc)
	}
}

// A build that has finished is refused by what it finished as, before the
// prompt: nobody is asked to confirm stopping something already stopped.
func TestCIAbortRefusesABuildThatIsNotRunning(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	out, err := r.run(ciAbortRegistration(), "abort", "team-folder/deploy-one#3", "--yes")
	if err == nil || err.Error() != "build #3 of team-folder/deploy-one is not running; it finished success" {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(out, "ABORT") {
		t.Errorf("asked to confirm:\n%s", out)
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("sent %+v", w)
	}
}

func TestCIAbortDryRunSendsNothing(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	out, err := r.run(ciAbortRegistration(), "abort", "team-folder/deploy-one#12", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[dry-run] POST https://") || !strings.Contains(out, deployOne+"/12/stop\n") {
		t.Errorf("dry run:\n%s", out)
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("a dry run sent %+v", w)
	}
}

// A <source>: prefix sends the write to that organisation's Jenkins, and the
// gate names where it is going.
func TestCIAbortGoesWhereTheRefPoints(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	out, err := r.run(ciAbortRegistration(), "abort", "other-ci:team-folder/deploy-one#12", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if r.askedMatching("one", "/12/") != 0 || r.askedMatching("other", "/12/api/json") == 0 {
		t.Errorf("one=%v other=%v", r.asked("one"), r.asked("other"))
	}
	if !strings.Contains(out, "ci-two") {
		t.Errorf("the gate does not name the organisation it reaches:\n%s", out)
	}
}

func TestTheMergeBuildReasonNamesNoCodeHost(t *testing.T) {
	if strings.Contains(prMergeCommitUnknown, "Bitbucket") {
		t.Errorf("names a code host: %s", prMergeCommitUnknown)
	}
	const want = "the pull request, as antler reads it, carries no merge commit, so the merge build cannot be told from any other build of the target branch"
	if prMergeCommitUnknown != want {
		t.Errorf("got %q", prMergeCommitUnknown)
	}
}

func TestCIRebuildSummaryPrintsTheServersNoteInPlaceOfTheParameters(t *testing.T) {
	p := ci.JobPath{"team-folder", "deploy-one"}
	b := ci.Build{Number: 4}
	withNote := ciRebuildSummary(p, &ci.RebuildPlan{Build: b, Params: []ci.Param{}, Note: "re-runs every job of run #4"})
	if !strings.Contains(withNote, "re-runs every job of run #4") || strings.Contains(withNote, "with no parameters, as #") {
		t.Errorf("note summary:\n%s", withNote)
	}
	plain := ciRebuildSummary(p, &ci.RebuildPlan{Build: b, Params: []ci.Param{}})
	if !strings.Contains(plain, "queues a new build with no parameters, as #4 had none") {
		t.Errorf("plain summary:\n%s", plain)
	}
}

func TestCIQueuedLineNamesWhereTheBuildWillBeWhenTheServerNamedNoQueueItem(t *testing.T) {
	p := ci.JobPath{"team-folder", "deploy-one"}
	if got, want := ciQueuedLines(p, &ci.Queued{QueueURL: "https://ci.example.invalid/queue/item/77/"}),
		"  queue item: https://ci.example.invalid/queue/item/77/\n"; got != want {
		t.Errorf("got %q", got)
	}
	if got, want := ciQueuedLines(p, &ci.Queued{}),
		"  the server named no queue item; antler ci builds team-folder/deploy-one lists the build once it starts\n"; got != want {
		t.Errorf("got %q", got)
	}
}
