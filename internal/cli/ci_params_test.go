package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
)

func TestCIParamsIsARead(t *testing.T) {
	reg := ciParamsRegistration()
	if reg.writes != scopeRead || reg.group != "ci" || strings.HasPrefix(reg.help, "WRITE") {
		t.Errorf("scope %q group %q help %q", reg.writes, reg.group, reg.help)
	}
}

func TestCIParamsListsEachDefinition(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	out, err := r.run(ciParamsRegistration(), "params", "team-folder/deploy-one")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  team-folder/deploy-one: 3 parameters\n",
		"    VERSION  string  default \"1.0.0\"\n",
		"      The image version to deploy\n",
		"    WIPE_DB  boolean  default \"false\"\n",
		// A description's line break is folded: it cannot start a line.
		"      Drop and recreate the database before deploying\n",
		"    TARGET  choice  default \"dev\"  choices \"dev\", \"staging\", \"prod\"\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, q := range r.asked("one") {
		if !strings.HasPrefix(q, "GET ") {
			t.Errorf("sent %s", q)
		}
	}
}

// A type ci run cannot send is listed with its class, and with no default:
// a password's would be a secret.
func TestCIParamsListsAnUnsupportedTypeWithoutItsDefault(t *testing.T) {
	r := newCIRig(t, func(p string) (int, string) {
		if p == deployOne+"/api/json" {
			return 200, `{"_class":"org.jenkinsci.plugins.workflow.job.WorkflowJob","buildable":true,"property":[{"parameterDefinitions":[` +
				`{"_class":"hudson.model.PasswordParameterDefinition","name":"DEPLOY_KEY","description":"x\u001b[31mred","defaultParameterValue":{"value":"s3cret"}},` +
				`{"_class":"hudson.model.StringParameterDefinition","name":"REQ"}]}]}`
		}
		return ciWriteRoutes(t, "")(p)
	})
	out, err := r.run(ciParamsRegistration(), "params", "team-folder/deploy-one")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"    DEPLOY_KEY  unsupported (hudson.model.PasswordParameterDefinition): ci run refuses this job\n",
		"    REQ  string  no default\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cret") || strings.Contains(out, "\x1b") {
		t.Errorf("a secret default or an escape reached the terminal:\n%q", out)
	}
}

func TestCIParamsOfAJobWithoutParameters(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	out, err := r.run(ciParamsRegistration(), "params", "team-folder/deploy-one")
	if err != nil || !strings.Contains(out, "team-folder/deploy-one: no parameters") {
		t.Fatalf("err=%v\n%s", err, out)
	}
}

func TestCIParamsJSON(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	r.env.Opts.JSON = true
	out, err := r.run(ciParamsRegistration(), "params", "team-folder/deploy-one")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Job        []string      `json:"job"`
		Parameters []ci.ParamDef `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one document: %v\n%s", err, out)
	}
	if strings.Join(doc.Job, "/") != "team-folder/deploy-one" || len(doc.Parameters) != 3 {
		t.Fatalf("doc = %+v", doc)
	}
	tg := doc.Parameters[2]
	if tg.Name != "TARGET" || tg.Kind != "choice" || tg.Default == nil || *tg.Default != "dev" || len(tg.Choices) != 3 ||
		tg.Class != "hudson.model.ChoiceParameterDefinition" {
		t.Errorf("TARGET = %+v", tg)
	}
}

// default is null, never absent, when there is none.
func TestCIParamsJSONDefaultIsNullWhenThereIsNone(t *testing.T) {
	r2 := newCIRig(t, func(p string) (int, string) {
		if p == deployOne+"/api/json" {
			return 200, `{"property":[{"parameterDefinitions":[{"_class":"hudson.model.StringParameterDefinition","name":"REQ"}]}]}`
		}
		return ciWriteRoutes(t, "")(p)
	})
	r2.env.Opts.JSON = true
	out, err := r2.run(ciParamsRegistration(), "params", "team-folder/deploy-one")
	if err != nil || !strings.Contains(out, `"default": null`) {
		t.Errorf("err=%v\n%s", err, out)
	}
}

func TestCIParamsRefusesABuildRef(t *testing.T) {
	r := newCIRig(t, ciRunRoutes(t, ""))
	_, err := r.run(ciParamsRegistration(), "params", "team-folder/deploy-one#4")
	if err == nil || !strings.Contains(err.Error(), "a job path, not a build") {
		t.Fatalf("err = %v", err)
	}
}

func TestCIParamsOfAMissingJob(t *testing.T) {
	r := newCIRig(t, ciWriteRoutes(t, ""))
	_, err := r.run(ciParamsRegistration(), "params", "team-folder/no-such-job")
	if !errors.Is(err, ci.ErrNoSuchJob) {
		t.Fatalf("err = %v", err)
	}
}
