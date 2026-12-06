package ci

import (
	"errors"
	"strings"
	"testing"
)

func str(s string) *string { return &s }

// runDefs is a job with one parameter of each kind ci run can send.
func runDefs() []ParamDef {
	return []ParamDef{
		{Name: "VERSION", Kind: KindString, Class: "hudson.model.StringParameterDefinition", Default: str("1.0.0")},
		{Name: "WIPE_DB", Kind: KindBoolean, Class: "hudson.model.BooleanParameterDefinition", Default: str("false")},
		{Name: "TARGET", Kind: KindChoice, Class: "hudson.model.ChoiceParameterDefinition", Default: str("dev"), Choices: []string{"dev", "staging", "prod"}},
		{Name: "NOTES", Kind: KindText, Class: "hudson.model.TextParameterDefinition", Default: str("")},
	}
}

var deployPath = JobPath{"team-folder", "deploy-one"}

func TestParseOverridesSplitsAtTheFirstEquals(t *testing.T) {
	got, err := ParseOverrides([]string{"VERSION=2.0=rc", "NOTES="})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (Override{"VERSION", "2.0=rc"}) || got[1] != (Override{"NOTES", ""}) {
		t.Errorf("got %+v", got)
	}
}

func TestParseOverridesRefusesEveryMalformedOneByName(t *testing.T) {
	_, err := ParseOverrides([]string{"NOEQUALS", "=x", "A=1", "A=2", "B=1"})
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{
		`--param "NOEQUALS": no "=" in it; write NAME=VALUE`,
		`--param "=x": the name before "=" is empty`,
		`--param "A=2": "A" is given twice`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%s", want, err)
		}
	}
	if strings.Contains(err.Error(), `"B=1"`) {
		t.Errorf("a good one is named:\n%s", err)
	}
}

// Every parameter is resolved, in the job's own order, each with where its
// value came from: nothing the job defines is left to Jenkins' defaults.
func TestResolveRunResolvesEveryParameterAndSaysWhereEachCameFrom(t *testing.T) {
	plan, err := ResolveRun(deployPath, runDefs(), nil, nil, []Override{{"VERSION", "2.4.1"}, {"WIPE_DB", "true"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []RunParam{
		{Name: "VERSION", Value: "2.4.1", Class: "hudson.model.StringParameterDefinition", Source: SourceSet},
		{Name: "WIPE_DB", Value: "true", Class: "hudson.model.BooleanParameterDefinition", Source: SourceSet},
		{Name: "TARGET", Value: "dev", Class: "hudson.model.ChoiceParameterDefinition", Source: SourceDefault},
		{Name: "NOTES", Value: "", Class: "hudson.model.TextParameterDefinition", Source: SourceDefault},
	}
	if len(plan.Params) != len(want) {
		t.Fatalf("params = %+v", plan.Params)
	}
	for i := range want {
		if plan.Params[i] != want[i] {
			t.Errorf("param %d = %+v, want %+v", i, plan.Params[i], want[i])
		}
	}
	if plan.From != nil || strings.Join(plan.Job, "/") != "team-folder/deploy-one" {
		t.Errorf("plan = %+v", plan)
	}
}

func TestResolveRunWithNoDefinitionsAndNoOverridesHasNoParameters(t *testing.T) {
	plan, err := ResolveRun(deployPath, nil, nil, nil, nil)
	if err != nil || plan.Params == nil || len(plan.Params) != 0 {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
}

// Every problem is reported at once, each by name with its reason, so one
// refusal says everything that has to change.
func TestResolveRunRefusesEveryBadOverrideByName(t *testing.T) {
	_, err := ResolveRun(deployPath, runDefs(), nil, nil, []Override{
		{"VERSON", "2"}, {"WIPE_DB", "yes"}, {"TARGET", "qa"}, {"VERSION", "ok"},
	})
	var rr *RunRefused
	if !errors.As(err, &rr) || !errors.Is(err, ErrRunRefused) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{
		`refusing to run "team-folder/deploy-one"`,
		`parameter "VERSON": the job defines no such parameter; it defines "VERSION", "WIPE_DB", "TARGET", "NOTES"`,
		`parameter "WIPE_DB" is a "hudson.model.BooleanParameterDefinition": "yes" is not true or false`,
		`parameter "TARGET" is a "hudson.model.ChoiceParameterDefinition": "qa" is not one of its choices: "dev", "staging", "prod"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%s", want, err)
		}
	}
	if strings.Contains(err.Error(), `"VERSION" is`) {
		t.Errorf("a good override is named:\n%s", err)
	}
}

func TestResolveRunNamesAJobWithNoParametersWhenAnOverrideIsUnknown(t *testing.T) {
	_, err := ResolveRun(deployPath, nil, nil, nil, []Override{{"X", "1"}})
	if err == nil || !strings.Contains(err.Error(), `parameter "X": the job defines no parameters`) {
		t.Fatalf("err = %v", err)
	}
}

// A type ci run cannot send refuses the whole run, every one named with its
// type, whether or not it was overridden: sending the rest would let Jenkins
// fill that one in unseen.
func TestResolveRunRefusesAJobWithAParameterTypeItCannotSend(t *testing.T) {
	defs := append(runDefs(),
		ParamDef{Name: "DEPLOY_KEY", Kind: KindUnsupported, Class: "hudson.model.PasswordParameterDefinition"},
		ParamDef{Name: "UPSTREAM", Kind: KindUnsupported, Class: "hudson.model.RunParameterDefinition"})
	_, err := ResolveRun(deployPath, defs, nil, nil, []Override{{"DEPLOY_KEY", "x"}})
	if !errors.Is(err, ErrRunRefused) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{
		`parameter "DEPLOY_KEY" is a "hudson.model.PasswordParameterDefinition": not a type antler can send`,
		`parameter "UPSTREAM" is a "hudson.model.RunParameterDefinition": not a type antler can send`,
		"Start it from the CI server's web UI",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%s", want, err)
		}
	}
}

// A parameter Jenkins named no default for is not guessed: it must be set.
func TestResolveRunRefusesAParameterWithoutADefaultUnlessItIsSet(t *testing.T) {
	defs := []ParamDef{{Name: "REQ", Kind: KindString, Class: "hudson.model.StringParameterDefinition"}}
	_, err := ResolveRun(deployPath, defs, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), `parameter "REQ" is a "hudson.model.StringParameterDefinition": the job gives no default for it; set it with --param REQ=VALUE`) {
		t.Fatalf("err = %v", err)
	}
	plan, err := ResolveRun(deployPath, defs, nil, nil, []Override{{"REQ", "v"}})
	if err != nil || plan.Params[0].Value != "v" {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
}

func fromBuild() *Build { return &Build{Job: deployPath, Number: 4, Result: "failure"} }

// With a build to start from, its values are the base; a parameter the build
// lacked takes the default and is marked; an override still wins.
func TestResolveRunFromABuildTakesItsValues(t *testing.T) {
	ran := []BuildValue{
		{Name: "VERSION", Class: "hudson.model.StringParameterValue", Value: "0.9.0"},
		{Name: "WIPE_DB", Class: "hudson.model.BooleanParameterValue", Value: "true"},
		{Name: "TARGET", Class: "hudson.model.StringParameterValue", Value: "staging"},
	}
	plan, err := ResolveRun(deployPath, runDefs(), fromBuild(), ran, []Override{{"WIPE_DB", "false"}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.From == nil || plan.From.Number != 4 {
		t.Fatalf("from = %+v", plan.From)
	}
	got := map[string]RunParam{}
	for _, p := range plan.Params {
		got[p.Name] = p
	}
	if p := got["VERSION"]; p.Value != "0.9.0" || p.Source != SourceBuild || p.NotInBuild {
		t.Errorf("VERSION = %+v", p)
	}
	if p := got["WIPE_DB"]; p.Value != "false" || p.Source != SourceSet {
		t.Errorf("WIPE_DB = %+v", p)
	}
	if p := got["TARGET"]; p.Value != "staging" || p.Source != SourceBuild {
		t.Errorf("TARGET = %+v", p)
	}
	if p := got["NOTES"]; p.Value != "" || p.Source != SourceDefault || !p.NotInBuild {
		t.Errorf("NOTES = %+v", p)
	}
}

func TestResolveRunFromABuildRefusesWhatCannotBeCarriedOver(t *testing.T) {
	ran := []BuildValue{
		{Name: "VERSION", Class: "hudson.model.StringParameterValue", Value: "0.9.0"},
		{Name: "GONE", Class: "hudson.model.StringParameterValue", Value: "x"},
		{Name: "TARGET", Class: "hudson.model.StringParameterValue", Value: "old-env"},
		{Name: "WIPE_DB", Class: "hudson.model.StringParameterValue", Value: "maybe"},
		{Name: "NOTES", Class: "hudson.model.PasswordParameterValue", Why: "not a type antler can send back unchanged"},
	}
	_, err := ResolveRun(deployPath, runDefs(), fromBuild(), ran, nil)
	if !errors.Is(err, ErrRunRefused) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{
		`refusing to run "team-folder/deploy-one" from #4`,
		`parameter "GONE" is a "hudson.model.StringParameterValue": #4 ran with it, but the job no longer defines it`,
		`parameter "TARGET" is a "hudson.model.ChoiceParameterDefinition": #4's "old-env" is not one of its choices: "dev", "staging", "prod"`,
		`parameter "WIPE_DB" is a "hudson.model.BooleanParameterDefinition": #4's "maybe" is not true or false`,
		`parameter "NOTES" is a "hudson.model.PasswordParameterValue": #4's value cannot be carried over: not a type antler can send back unchanged`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%s", want, err)
		}
	}
	// Overriding the ones that can be fixed leaves only the one that cannot.
	_, err = ResolveRun(deployPath, runDefs(), fromBuild(), ran,
		[]Override{{"TARGET", "prod"}, {"WIPE_DB", "false"}, {"NOTES", "n"}})
	if err == nil || strings.Contains(err.Error(), `"TARGET"`) || strings.Contains(err.Error(), `"NOTES"`) || !strings.Contains(err.Error(), `"GONE"`) {
		t.Fatalf("err = %v", err)
	}
}

// A default is checked as an override is: a choice whose default is not among
// its choices is not sent on the server's word.
func TestResolveRunRefusesADefaultThatIsNotAValidValue(t *testing.T) {
	defs := []ParamDef{{Name: "TARGET", Kind: KindChoice, Class: "hudson.model.ChoiceParameterDefinition",
		Default: str("gone"), Choices: []string{"dev", "prod"}}}
	_, err := ResolveRun(deployPath, defs, nil, nil, nil)
	want := `parameter "TARGET" is a "hudson.model.ChoiceParameterDefinition": its default "gone" is not one of its choices: "dev", "prod"; set it with --param TARGET=VALUE`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v", err)
	}
}

// The refusal is read on a GitHub organisation too, so it names the server by
// its role, never by a product.
func TestRebuildRefusedNamesNoProduct(t *testing.T) {
	e := &RebuildRefused{Job: JobPath{"team-folder", "deploy-one"}, Number: 4,
		Params: []UnsendableParam{{Name: "K", Class: "x.PasswordParameterDefinition", Why: "not a type antler can send"}}}
	got := e.Error()
	if !strings.Contains(got, "Rebuild it from the CI server's web UI") {
		t.Errorf("missing the neutral sentence in:\n%s", got)
	}
	if strings.Contains(got, "Jenkins") {
		t.Errorf("names a product in:\n%s", got)
	}
}
