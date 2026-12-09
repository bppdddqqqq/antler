package githubv3

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/bppdddqqqq/antler/internal/ci"
)

const contentsPath = repoPath + "/contents/.github/workflows/ci.yml"

// contents is the contents API's answer for a workflow file holding yml, in
// the shape contents-ci.json has: base64, wrapped at 60 characters.
func contents(t *testing.T, yml string) string {
	t.Helper()
	b := base64.StdEncoding.EncodeToString([]byte(yml))
	var lines []string
	for len(b) > 60 {
		lines = append(lines, b[:60])
		b = b[60:]
	}
	lines = append(lines, b)
	out, err := json.Marshal(map[string]any{
		"type": "file", "encoding": "base64", "path": ".github/workflows/ci.yml",
		"content": strings.Join(lines, "\n") + "\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// paramsServer answers the workflow and its file, the file's contents JSON
// being body.
func paramsServer(t *testing.T, body string) (*Adapter, *[]req) {
	t.Helper()
	return serve(t, func(_ http.Header, p, _ string) (int, string) {
		switch p {
		case repoPath + "/actions/workflows/ci.yml":
			return 200, fixture(t, "workflow-ci.json")
		case contentsPath:
			return 200, body
		}
		return 404, `{"message":"Not Found"}`
	})
}

func paramsOf(t *testing.T, yml string) ([]ci.ParamDef, error) {
	t.Helper()
	a, _ := paramsServer(t, contents(t, yml))
	return a.Params(context.Background(), wfP)
}

func TestParamsReadsTheWorkflowFileAtTheRef(t *testing.T) {
	ctx := context.Background()
	a, asked := paramsServer(t, fixture(t, "contents-ci.json"))
	if _, err := a.Params(ctx, wfP); err != nil {
		t.Fatal(err)
	}
	// The workflow is asked for its path; the file is then read at the
	// default branch, which is no ref at all.
	want := repoPath + "/actions/workflows/ci.yml\n" + contentsPath
	if got := uris(*asked); got != want {
		t.Errorf("asked:\n%s\nwant:\n%s", got, want)
	}

	*asked = nil
	if _, err := a.Params(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"}); err != nil {
		t.Fatal(err)
	}
	// A branch view reads at the branch's fully-qualified ref: a bare name
	// would let a tag of the same name be what is read, and the inputs shown
	// then belong to another file than the one a dispatch runs.
	want = repoPath + "/actions/workflows/ci.yml\n" + contentsPath + "?ref=refs%2Fheads%2Fmain"
	if got := uris(*asked); got != want {
		t.Errorf("asked on a branch:\n%s\nwant:\n%s", got, want)
	}
	for _, r := range *asked {
		if r.method != "GET" {
			t.Errorf("%s %s: the reader sends only GET", r.method, r.uri)
		}
	}
}

func TestParamsEscapesEachSegmentOfTheFilePathOnce(t *testing.T) {
	a, asked := serve(t, func(_ http.Header, p, _ string) (int, string) {
		if p == repoPath+"/actions/workflows/ci.yml" {
			return 200, `{"id":1,"path":".github/workflows/a b%.yml","state":"active"}`
		}
		if p == repoPath+"/contents/.github/workflows/a%20b%25.yml" {
			return 200, contents(t, "on: workflow_dispatch\n")
		}
		return 404, `{"message":"Not Found"}`
	})
	if _, err := a.Params(context.Background(), wfP); err != nil {
		t.Fatalf("%v; asked %v", err, *asked)
	}
}

func TestParamsMapsEachInputByTheTable(t *testing.T) {
	a, _ := paramsServer(t, fixture(t, "contents-ci.json"))
	defs, err := a.Params(context.Background(), wfP)
	if err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	want := []ci.ParamDef{
		{Name: "target", Kind: ci.KindString, Class: "string", Default: str("staging"), Description: "Where the build is deployed"},
		{Name: "dry_run", Kind: ci.KindBoolean, Class: "boolean", Default: str("true"), Description: "Skip the publish step"},
		{Name: "level", Kind: ci.KindChoice, Class: "choice", Default: str("debug"), Choices: []string{"info", "debug", "trace"}, Description: "Log level"},
		{Name: "ticket", Kind: ci.KindString, Class: "string", Description: "The ticket this run is for"},
		{Name: "retries", Kind: ci.KindUnsupported, Class: "number"},
		{Name: "deploy_to", Kind: ci.KindUnsupported, Class: "environment"},
		{Name: "version", Kind: ci.KindString, Class: "string", Default: str("1.10"), Description: "A version written as a float would read"},
		{Name: "ref", Kind: ci.KindString, Class: "string", Description: "An expression is not a value antler can show"},
	}
	got, _ := json.Marshal(defs)
	exp, _ := json.Marshal(want)
	if string(got) != string(exp) {
		t.Errorf("defs:\n%s\nwant:\n%s", got, exp)
	}
}

func TestParamsKeepsADefaultOnlyWhenItIsAValueOfItsKind(t *testing.T) {
	defs, err := paramsOf(t, `on:
  workflow_dispatch:
    inputs:
      yes_flag:
        type: boolean
        default: yes
      upper:
        type: boolean
        default: True
      off_menu:
        type: choice
        options: [a, b]
        default: c
      empty:
        default:
      listed:
        default: [a]
      bare:
`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*string{}
	for _, d := range defs {
		got[d.Name] = d.Default
	}
	if got["yes_flag"] != nil {
		t.Errorf("a boolean's default yes is kept as %q", *got["yes_flag"])
	}
	if got["upper"] == nil || *got["upper"] != "true" {
		t.Errorf("a boolean's default True: %v", got["upper"])
	}
	for _, n := range []string{"off_menu", "empty", "listed", "bare"} {
		if got[n] != nil {
			t.Errorf("%s: default kept as %q", n, *got[n])
		}
	}
	if len(defs) != 6 || defs[5].Kind != ci.KindString || defs[5].Class != "string" {
		t.Errorf("an input with no body: %+v", defs)
	}
}

func TestParamsReadsEverySpellingOfOn(t *testing.T) {
	for name, yml := range map[string]string{
		"list":            fixture(t, "workflow-on-list.yml"),
		"scalar":          "on: workflow_dispatch\n",
		"no value":        "on:\n  workflow_dispatch:\n",
		"no inputs":       "on:\n  workflow_dispatch:\n    inputs:\n",
		"quoted on":       "\"on\":\n  workflow_dispatch:\n",
		"document marker": "---\non: [workflow_dispatch]\n",
	} {
		defs, err := paramsOf(t, yml)
		if err != nil || defs == nil || len(defs) != 0 {
			t.Errorf("%s: %+v, %v", name, defs, err)
		}
	}
}

func TestParamsRefusesAWorkflowWithNoDispatchTrigger(t *testing.T) {
	ctx := context.Background()
	a, _ := paramsServer(t, contents(t, fixture(t, "workflow-no-dispatch.yml")))
	_, err := a.Params(ctx, ci.JobPath{"octo-org", "repo-one", "ci.yml", "main"})
	if err == nil || !strings.Contains(err.Error(), "octo-org/repo-one/ci.yml") ||
		!strings.Contains(err.Error(), "no workflow_dispatch trigger") || !strings.Contains(err.Error(), `"main"`) {
		t.Errorf("err = %v", err)
	}
	_, err = a.Params(ctx, wfP)
	if err == nil || !strings.Contains(err.Error(), "no workflow_dispatch trigger at its default branch") {
		t.Errorf("err = %v", err)
	}
	for name, yml := range map[string]string{
		"scalar": "on: push\n",
		"no on":  "name: x\njobs: {}\n",
		"list":   "on: [push]\n",
		"empty":  "",
	} {
		if _, err := paramsOf(t, yml); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParamsRefusesWhatItDoesNotFollow(t *testing.T) {
	const words = "uses YAML anchors, aliases, merge keys or tags, which antler does not follow; see its inputs on GitHub"
	for name, yml := range map[string]string{
		"anchor and alias": fixture(t, "workflow-anchor.yml"),
		"anchor only":      "on:\n  workflow_dispatch:\n    inputs:\n      a: &x\n        type: string\n",
		"merge key":        "base: &b {type: string}\non:\n  workflow_dispatch:\n    inputs:\n      a:\n        <<: *b\n",
		"tag":              "on:\n  workflow_dispatch:\n    inputs:\n      a:\n        default: !!str 1.10\n",
		"aliased on":       "x: &d {workflow_dispatch: {}}\non: *d\n",
		"merged root":      "base: &b {on: workflow_dispatch}\n<<: *b\n",
		"merge key alone":  "on:\n  workflow_dispatch:\n    inputs:\n      a:\n        <<: {type: string}\n",
	} {
		_, err := paramsOf(t, yml)
		if err == nil || !strings.Contains(err.Error(), words) || !strings.Contains(err.Error(), "octo-org/repo-one/ci.yml") {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	_, err := paramsOf(t, "on: workflow_dispatch\n---\non: push\n")
	if err == nil || !strings.Contains(err.Error(), "more than one YAML document") {
		t.Errorf("two documents: %v", err)
	}

	_, err = paramsOf(t, "on:\n  workflow_dispatch:\n  workflow_dispatch:\n")
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("a key given twice: %v", err)
	}
}

func TestParamsRefusesAChoiceWithNoOptions(t *testing.T) {
	for name, opts := range map[string]string{
		"absent":         "",
		"null":           "        options:\n",
		"not a sequence": "        options: info\n",
		"a mapping":      "        options: {a: b}\n",
		"empty":          "        options: []\n",
	} {
		_, err := paramsOf(t, "on:\n  workflow_dispatch:\n    inputs:\n      level:\n        type: choice\n"+opts)
		if err == nil || !strings.Contains(err.Error(), `gives workflow_dispatch input "level" no options`) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParamsRefusesAFileOverOneMegabyte(t *testing.T) {
	a, _ := paramsServer(t, `{"type":"file","encoding":"none","size":1048577,"content":"","path":".github/workflows/ci.yml"}`)
	_, err := a.Params(context.Background(), wfP)
	if err == nil || !strings.Contains(err.Error(), "over 1 MB") {
		t.Errorf("err = %v", err)
	}
}

func TestParamsOfAMissingWorkflowIsErrNoSuchJob(t *testing.T) {
	a, _ := serve(t, func(http.Header, string, string) (int, string) { return 404, `{"message":"Not Found"}` })
	if _, err := a.Params(context.Background(), wfP); !errors.Is(err, ci.ErrNoSuchJob) {
		t.Errorf("err = %v", err)
	}
	if _, err := a.Params(context.Background(), repoP); err == nil {
		t.Error("a repository has no parameters to read")
	}
}

// TestOnIsReadAsAKeyNotABoolean pins yaml v3's YAML 1.2 behaviour: a bare
// on is the string "on", not YAML 1.1's true. Were it true, every workflow's
// trigger would vanish from the lookup.
func TestOnIsReadAsAKeyNotABoolean(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("on: push\n"), &doc); err != nil {
		t.Fatal(err)
	}
	key := doc.Content[0].Content[0]
	if key.Value != "on" || key.ShortTag() != "!!str" {
		t.Errorf("on decodes as %q, tag %s", key.Value, key.ShortTag())
	}
}

func TestParamsRefusesADynamicWorkflowByName(t *testing.T) {
	a, asked := serve(t, func(_ http.Header, p, _ string) (int, string) {
		if p == repoPath+"/actions/workflows/7001" {
			return 200, `{"id":7001,"name":"Dependabot Updates","path":"dynamic/dependabot/dependabot-updates","state":"active"}`
		}
		return 404, `{"message":"Not Found"}`
	})
	_, err := a.Params(context.Background(), ci.JobPath{"octo-org", "repo-one", "7001"})
	if err == nil || errors.Is(err, ci.ErrNoSuchJob) || !strings.Contains(err.Error(), "one of GitHub's own") ||
		!strings.Contains(err.Error(), "cannot be run by hand") {
		t.Errorf("err = %v", err)
	}
	// Its path is no file, and none is asked for.
	if got := uris(*asked); got != repoPath+"/actions/workflows/7001" {
		t.Errorf("asked:\n%s", got)
	}
}
