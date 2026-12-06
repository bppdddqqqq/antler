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

// ciRunRoutes is ciWriteRoutes with deploy-one defining a string, a boolean
// and a choice parameter (job-params.json), and build 4 having run with
// params.
func ciRunRoutes(t *testing.T, params string) func(string) (int, string) {
	base := ciWriteRoutes(t, params)
	return func(p string) (int, string) {
		if p == deployOne+"/api/json" {
			return 200, ciFixture(t, "job-params.json")
		}
		return base(p)
	}
}

func TestCIRunTakesARepeatableParamAndAFromBuild(t *testing.T) {
	flags := map[string]Kind{}
	for _, f := range ciRunRegistration().spec.allFlags() {
		flags[f.Long] = f.Kind
	}
	if flags["--param"] != StringSlice || flags["--from"] != Int {
		t.Errorf("flags = %v", flags)
	}
}

// The confirmation shows every parameter the job defines, not just the ones
// set, each with where its value came from; the dry run prints the whole form.
func TestCIRunDryRunShowsEveryParameterWithWhereItCameFrom(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--param", "VERSION=2.4.1", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  RUN team-folder/deploy-one?\n",
		"queues a new build with all 3 parameters the job defines:\n",
		"      VERSION=2.4.1  (set)\n",
		"      WIPE_DB=false  (default)\n",
		"      TARGET=dev  (default)\n",
		"    https://ci.example.invalid/job/team-folder/job/deploy-one/\n",
		deployOne + "/buildWithParameters\n",
		"[dry-run] body: application/x-www-form-urlencoded: TARGET=dev&VERSION=2.4.1&WIPE_DB=false\n",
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

func TestCIRunFromABuildMarksEachValuesSource(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, `{"_class":"hudson.model.StringParameterValue","name":"VERSION","value":"0.9.0"},`+
		`{"_class":"hudson.model.BooleanParameterValue","name":"WIPE_DB","value":true}`))
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--from", "4", "--param", "WIPE_DB=false", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  RUN team-folder/deploy-one, from the values #4 (failure) ran with?\n",
		"      VERSION=0.9.0  (from #4)\n",
		"      WIPE_DB=false  (set)\n",
		"      TARGET=dev  (default; #4 did not have it)\n",
		"body: application/x-www-form-urlencoded: TARGET=dev&VERSION=0.9.0&WIPE_DB=false\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCIRunFromABuildThatDoesNotExist(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	_, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--from", "99", "--yes")
	if !errors.Is(err, ci.ErrNoSuchBuild) || !strings.Contains(err.Error(), "#99") {
		t.Fatalf("err = %v", err)
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("sent %+v", w)
	}
}

// Everything is refused before the prompt; a malformed --param before any
// request at all.
func TestCIRunRefusesAMalformedParamBeforeAskingTheServer(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	_, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--param", "VERSION", "--param", "A=1", "--param", "A=2", "--yes")
	if err == nil || !strings.Contains(err.Error(), `--param "VERSION": no "="`) || !strings.Contains(err.Error(), `"A" is given twice`) {
		t.Fatalf("err = %v", err)
	}
	if q := r.asked("one"); len(q) != 0 {
		t.Errorf("asked the server %v", q)
	}
}

func TestCIRunRefusesBadOverridesByNameBeforeThePrompt(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one",
		"--param", "VERSON=2", "--param", "WIPE_DB=yes", "--param", "TARGET=qa", "--yes")
	if !errors.Is(err, ci.ErrRunRefused) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{
		`"VERSON": the job defines no such parameter; it defines "VERSION", "WIPE_DB", "TARGET"`,
		`"WIPE_DB" is a "hudson.model.BooleanParameterDefinition": "yes" is not true or false`,
		`"TARGET" is a "hudson.model.ChoiceParameterDefinition": "qa" is not one of its choices: "dev", "staging", "prod"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%s", want, err)
		}
	}
	if strings.Contains(out, "RUN") {
		t.Errorf("asked to confirm a run it would refuse:\n%s", out)
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("sent %+v", w)
	}
}

// A build ref is not a job path: a run starts from a build's values only when
// --from says so, never because a "#4" was typed out of habit.
func TestCIRunRefusesABuildRef(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	_, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one#4", "--yes")
	if err == nil || !strings.Contains(err.Error(), "--from 4") {
		t.Fatalf("err = %v", err)
	}
	if q := r.asked("one"); len(q) != 0 {
		t.Errorf("asked the server %v", q)
	}
}

func TestCIRunRefusesAFromThatIsNotABuildNumber(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	_, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--from", "0", "--yes")
	if err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("err = %v", err)
	}
	if q := r.asked("one"); len(q) != 0 {
		t.Errorf("asked the server %v", q)
	}
}

func TestCIRunRefusesWithoutATerminal(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	_, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one")
	if !errors.Is(err, write.ErrNoConfirmation) {
		t.Fatalf("err = %v", err)
	}
	if w := r.sentWrites(); len(w) != 0 {
		t.Fatalf("sent %+v", w)
	}
}

func TestCIRunWithYesPostsEveryParameterAndReportsTheQueueItem(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	r.location[deployOne+"/buildWithParameters"] = "https://ci.example.invalid/queue/item/78/"
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--param", "TARGET=prod", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	w := r.sentWrites()
	if len(w) != 1 || w[0].which != "one" || w[0].method != "POST" || w[0].path != deployOne+"/buildWithParameters" {
		t.Fatalf("sent %+v", w)
	}
	form, _ := url.ParseQuery(w[0].body)
	if form.Encode() != "TARGET=prod&VERSION=1.0.0&WIPE_DB=false" {
		t.Errorf("form = %q", w[0].body)
	}
	for _, want := range []string{"queued a run of team-folder/deploy-one", "queue item: https://ci.example.invalid/queue/item/78/"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCIRunJSONCarriesEveryParameterWithItsSource(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	r.env.Opts.JSON = true
	r.location[deployOne+"/buildWithParameters"] = "https://ci.example.invalid/queue/item/79/"
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--param", "WIPE_DB=true", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one document: %v\n%s", err, out)
	}
	if _, has := doc["from"]; has {
		t.Errorf("from without --from: %v", doc)
	}
	if doc["queueUrl"] != "https://ci.example.invalid/queue/item/79/" {
		t.Errorf("doc = %v", doc)
	}
	ps, _ := doc["parameters"].([]any)
	if len(ps) != 3 {
		t.Fatalf("parameters = %v", doc["parameters"])
	}
	wipe, _ := ps[1].(map[string]any)
	if wipe["name"] != "WIPE_DB" || wipe["value"] != "true" || wipe["source"] != "set" ||
		wipe["class"] != "hudson.model.BooleanParameterDefinition" {
		t.Errorf("WIPE_DB = %v", wipe)
	}
	if tg, _ := ps[2].(map[string]any); tg["source"] != "default" {
		t.Errorf("TARGET = %v", tg)
	}
}

// A long value is cut in the confirmation, which says so, and sent whole.
func TestCIRunCutsALongValueOnlyInTheConfirmation(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	long := strings.Repeat("v", ciParamShown+30)
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--param", "VERSION="+long, "--param", "WIPE_DB=", "--dry-run")
	if err == nil {
		t.Fatalf("an empty boolean was accepted:\n%s", out)
	}
	out, err = r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--param", "VERSION="+long, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "VERSION="+long[:ciParamShown]+"... [+30 chars]  (set)") || !strings.Contains(out, "VERSION="+long+"&") {
		t.Errorf("out:\n%s", out)
	}
}

func TestCIRunShowsAnEmptyValueAsEmpty(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--param", "VERSION=", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "      VERSION=  (set, empty)\n") {
		t.Errorf("out:\n%s", out)
	}
}

// A job that defines no parameters gets a bodiless POST to build, and the
// confirmation says there are none.
func TestCIRunOfAJobWithoutParametersPostsToBuild(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	out, err := r.run(ciRunRegistration(), "run", "team-folder/deploy-one", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "queues a new build with no parameters; the job defines none") {
		t.Errorf("out:\n%s", out)
	}
	if w := r.sentWrites(); len(w) != 1 || w[0].path != deployOne+"/build" || w[0].body != "" {
		t.Fatalf("sent %+v", w)
	}
}
