package jenkinsv2

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
)

var deployPath = ci.JobPath{"team-folder", "deploy-one"}

func TestParamsReadsEachDefinitionWithItsKindDefaultAndChoices(t *testing.T) {
	a, asked := serve(t, func(p string) (int, string) {
		if p == deployJob+"/api/json" {
			return 200, fixture(t, "job-params.json")
		}
		return 404, ""
	})
	defs, err := a.Params(context.Background(), deployPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 3 {
		t.Fatalf("defs = %+v", defs)
	}
	v, w, tg := defs[0], defs[1], defs[2]
	if v.Name != "VERSION" || v.Kind != ci.KindString || v.Class != "hudson.model.StringParameterDefinition" ||
		v.Default == nil || *v.Default != "1.0.0" || v.Description != "The image version to deploy" {
		t.Errorf("VERSION = %+v", v)
	}
	// A boolean default arrives as a JSON bool, and is the text a form sends.
	if w.Kind != ci.KindBoolean || w.Default == nil || *w.Default != "false" {
		t.Errorf("WIPE_DB = %+v", w)
	}
	if tg.Kind != ci.KindChoice || strings.Join(tg.Choices, ",") != "dev,staging,prod" || *tg.Default != "dev" {
		t.Errorf("TARGET = %+v", tg)
	}
	if len(*asked) != 1 || !strings.Contains(mustUnescape((*asked)[0].uri),
		"tree=property[parameterDefinitions[_class,name,description,choices,defaultParameterValue[value]]]") {
		t.Errorf("asked %+v", *asked)
	}
}

// A type ci run cannot send keeps its name and class, and never a default:
// a password's default would be a secret, printed by `ci params`.
func TestParamsMarksEveryOtherTypeUnsupportedWithoutItsDefault(t *testing.T) {
	a, _ := serve(t, func(p string) (int, string) {
		return 200, `{"property":[{"parameterDefinitions":[` +
			`{"_class":"hudson.model.PasswordParameterDefinition","name":"DEPLOY_KEY","defaultParameterValue":{"value":"s3cret"}},` +
			`{"_class":"hudson.model.FileParameterDefinition","name":"UPLOAD"},` +
			`{"_class":"hudson.model.StringParameterDefinition","name":"NO_DEFAULT"},` +
			`{"_class":"hudson.model.BooleanParameterDefinition","name":"ODD","defaultParameterValue":{"value":"yes"}}]}]}`
	})
	defs, err := a.Params(context.Background(), deployPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 4 {
		t.Fatalf("defs = %+v", defs)
	}
	for _, d := range defs[:2] {
		if d.Kind != ci.KindUnsupported || d.Default != nil {
			t.Errorf("%s = %+v", d.Name, d)
		}
	}
	if defs[0].Class != "hudson.model.PasswordParameterDefinition" {
		t.Errorf("class = %q", defs[0].Class)
	}
	// No default, and a default of the wrong JSON type, are both no default.
	if defs[2].Kind != ci.KindString || defs[2].Default != nil {
		t.Errorf("NO_DEFAULT = %+v", defs[2])
	}
	if defs[3].Kind != ci.KindBoolean || defs[3].Default != nil {
		t.Errorf("ODD = %+v", defs[3])
	}
}

func TestParamsOfAMissingJobIsErrNoSuchJob(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 404, "" })
	if _, err := a.Params(context.Background(), deployPath); !errors.Is(err, ci.ErrNoSuchJob) {
		t.Errorf("err = %v", err)
	}
}

func runRoutes(t *testing.T) func(m, p string) answer {
	return func(m, p string) answer {
		switch {
		case m == "GET" && p == deployJob+"/api/json":
			return answer{200, fixture(t, "job-params.json"), ""}
		case m == "GET" && p == deployJob+"/4/api/json":
			return answer{200, `{"number":4,"result":"FAILURE","building":false,"timestamp":1,"duration":5,"url":"u",` +
				`"actions":[{"parameters":[` +
				`{"_class":"hudson.model.StringParameterValue","name":"VERSION","value":"0.9.0"},` +
				`{"_class":"hudson.model.BooleanParameterValue","name":"WIPE_DB","value":true}]}]}`, ""}
		case m == "POST" && p == deployJob+"/buildWithParameters":
			return answer{201, "", "/queue/item/88/"}
		}
		return answer{404, "", ""}
	}
}

// Every parameter is sent, the defaults included, so what runs is what the
// confirmation showed and not whatever Jenkins would fill in.
func TestRunSendsEveryResolvedParameterFormEncoded(t *testing.T) {
	w, got, _ := writeRig(t, false, runRoutes(t))
	ctx := context.Background()
	plan, err := w.PlanRun(ctx, deployPath, 0, []ci.Override{{Name: "VERSION", Value: "2.4.1"}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.JobURL != "https://ci.example.invalid/job/team-folder/job/deploy-one/" || plan.From != nil || len(plan.Params) != 3 {
		t.Fatalf("plan = %+v", plan)
	}
	if len(posts(*got)) != 0 {
		t.Fatalf("planning sent %+v", posts(*got))
	}
	q, err := w.Run(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(q.QueueURL, "/queue/item/88/") {
		t.Errorf("queue = %q", q.QueueURL)
	}
	ps := posts(*got)
	if len(ps) != 1 || ps[0].path != deployJob+"/buildWithParameters" || ps[0].contentType != "application/x-www-form-urlencoded" {
		t.Fatalf("posts = %+v", ps)
	}
	form, _ := url.ParseQuery(ps[0].body)
	want := url.Values{"VERSION": {"2.4.1"}, "WIPE_DB": {"false"}, "TARGET": {"dev"}}
	if form.Encode() != want.Encode() {
		t.Errorf("form = %v, want %v", form, want)
	}
}

// --from reads that build's values by its number, with the tree a rebuild
// reads them with, and they are the base an override sits on.
func TestRunFromABuildSendsItsValues(t *testing.T) {
	w, got, _ := writeRig(t, false, runRoutes(t))
	ctx := context.Background()
	plan, err := w.PlanRun(ctx, deployPath, 4, []ci.Override{{Name: "TARGET", Value: "staging"}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.From == nil || plan.From.Number != 4 {
		t.Fatalf("from = %+v", plan.From)
	}
	if _, err := w.Run(ctx, plan); err != nil {
		t.Fatal(err)
	}
	form, _ := url.ParseQuery(posts(*got)[0].body)
	want := url.Values{"VERSION": {"0.9.0"}, "WIPE_DB": {"true"}, "TARGET": {"staging"}}
	if form.Encode() != want.Encode() {
		t.Errorf("form = %v, want %v", form, want)
	}
	var asked bool
	for _, s := range *got {
		if s.method == "GET" && s.path == deployJob+"/4/api/json" &&
			strings.Contains(mustUnescape(s.query), "actions[parameters[_class,name,value]]") {
			asked = true
		}
	}
	if !asked {
		t.Errorf("the build's parameters were never read: %+v", *got)
	}
}

func TestRunFromAMissingBuildIsErrNoSuchBuild(t *testing.T) {
	w, _, _ := writeRig(t, false, runRoutes(t))
	if _, err := w.PlanRun(context.Background(), deployPath, 9, nil); !errors.Is(err, ci.ErrNoSuchBuild) {
		t.Errorf("err = %v", err)
	}
}

func TestRunOfAJobWithoutParametersPostsToBuildWithNoBody(t *testing.T) {
	w, got, _ := writeRig(t, false, func(m, p string) answer {
		switch {
		case m == "GET" && p == deployJob+"/api/json":
			return answer{200, `{"_class":"hudson.model.FreeStyleProject","buildable":true,"property":[]}`, ""}
		case m == "POST" && p == deployJob+"/build":
			return answer{201, "", "/queue/item/5/"}
		}
		return answer{404, "", ""}
	})
	ctx := context.Background()
	plan, err := w.PlanRun(ctx, deployPath, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Run(ctx, plan); err != nil {
		t.Fatal(err)
	}
	ps := posts(*got)
	if len(ps) != 1 || ps[0].path != deployJob+"/build" || ps[0].body != "" || ps[0].contentType != "" {
		t.Fatalf("posts = %+v", ps)
	}
}

// A POST to a folder's or a multibranch project's build starts a scan, not a
// build, and a disabled job is not run: each is refused before anything is
// asked or sent.
func TestRunRefusesWhatIsNotARunnableJob(t *testing.T) {
	for body, want := range map[string]string{
		`{"_class":"org.jenkinsci.plugins.workflow.multibranch.WorkflowMultiBranchProject","buildable":true}`: `(multibranch), and ci run starts only a pipeline or a freestyle job`,
		`{"_class":"com.cloudbees.hudson.plugins.folder.Folder","buildable":false}`:                           `(folder)`,
		`{"_class":"jenkins.branch.OrganizationFolder","buildable":true}`:                                     `"jenkins.branch.OrganizationFolder" (folder)`,
		`{"_class":"org.jenkinsci.plugins.workflow.job.WorkflowJob","buildable":false,"disabled":true}`:       `it is disabled`,
	} {
		w, got, _ := writeRig(t, false, func(m, p string) answer { return answer{200, body, ""} })
		_, err := w.PlanRun(context.Background(), deployPath, 0, nil)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), `"team-folder/deploy-one"`) {
			t.Errorf("%s: err = %v", body, err)
		}
		if len(posts(*got)) != 0 {
			t.Errorf("sent %+v", posts(*got))
		}
	}
}

func TestRunRefusesAnUnknownOverrideBeforeAnythingIsSent(t *testing.T) {
	w, got, _ := writeRig(t, false, runRoutes(t))
	_, err := w.PlanRun(context.Background(), deployPath, 0, []ci.Override{{Name: "VERSON", Value: "2"}})
	if !errors.Is(err, ci.ErrRunRefused) || !strings.Contains(err.Error(), `"VERSON"`) {
		t.Fatalf("err = %v", err)
	}
	if len(posts(*got)) != 0 {
		t.Errorf("sent %+v", posts(*got))
	}
}

func TestADryRunOfARunSendsNothing(t *testing.T) {
	w, got, _ := writeRig(t, true, func(m, p string) answer { return answer{500, "", ""} })
	plan := &ci.RunPlan{Job: deployPath, Params: []ci.RunParam{{Name: "A", Value: "1"}}}
	if q, err := w.Run(context.Background(), plan); q != nil || err != nil {
		t.Fatalf("q=%v err=%v", q, err)
	}
	if len(*got) != 0 {
		t.Errorf("a dry run reached the server: %+v", *got)
	}
}
