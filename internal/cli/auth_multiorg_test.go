package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
)

func TestAuthListCoversEveryBoundOrganisationPrimaryFirst(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	var doc struct{ Credentials []authRow }
	mustJSON(t, mustRun(t, "auth", "list", "--json"), &doc)
	var got []string
	for _, r := range doc.Credentials {
		got = append(got, r.Organisation+"/"+r.Source)
	}
	if !reflect.DeepEqual(got, []string{"inhouse/inhouse-gitlab", "public/public-github"}) {
		t.Fatalf("got %v", got)
	}
	for _, r := range doc.Credentials {
		if !r.InScope {
			t.Fatalf("a bound organisation's credential reads as outside the resolution: %+v", r)
		}
	}
}

// The primary comes first even where a bound organisation's source sorts
// ahead of it by name, and narrowing changes who acts, not that order.
func TestAuthListOrdersByBoundOrganisationBeforeName(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"flipped","organisations":{"primary":"public","also":["inhouse"]}}`))
	for _, argv := range [][]string{{"auth", "list", "--json"}, {"--for", "inhouse", "auth", "list", "--json"}} {
		var doc struct{ Credentials []authRow }
		mustJSON(t, mustRun(t, argv...), &doc)
		var got []string
		for _, r := range doc.Credentials {
			got = append(got, r.Organisation+"/"+r.Source)
		}
		if !reflect.DeepEqual(got, []string{"public/public-github", "inhouse/inhouse-gitlab"}) {
			t.Fatalf("%v: got %v", argv, got)
		}
	}
}

// auth test asks about every bound organisation's credential, the primary's
// first. The store is empty, so each fails on the missing credential before
// anything reaches a network.
func TestAuthTestCoversEveryBoundOrganisation(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	cfg, err := config.Assemble(config.ResolveInput{})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	env := &Env{Cfg: cfg, Opts: &Options{}, Stdout: &out, Stderr: &bytes.Buffer{},
		Stdin: strings.NewReader(""), Store: secret.Fake{}}
	err = runAuthTest(env, authTestRegistration().spec, flagsFrom(t), nil)
	if err == nil || !strings.Contains(err.Error(), "2 of 2 credentials") {
		t.Fatalf("err %v, out:\n%s", err, out.String())
	}
	var tested []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		tested = append(tested, strings.Fields(l)[0])
	}
	if !reflect.DeepEqual(tested, []string{"inhouse-gitlab", "public-github"}) {
		t.Fatalf("tested %v:\n%s", tested, out.String())
	}
}

// A bound organisation that does not resolve has no roles to read a
// credential from, so it is said on stderr rather than dropped unsaid, and
// the JSON document keeps its shape.
func TestAuthListSaysABoundOrganisationThatDoesNotResolve(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"ghostly","organisations":{"primary":"inhouse","also":["public","ghost"]}}`))
	out, stderr, code := runAntler(t, "auth", "list", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	want := `antler: ghost: this project binds it, but it is not read: no organisation named "ghost"; its credentials are not included` + "\n"
	if stderr != want {
		t.Fatalf("stderr %q, want %q", stderr, want)
	}
	var doc struct{ Credentials []authRow }
	mustJSON(t, out, &doc)
	if len(doc.Credentials) != 2 {
		t.Fatalf("got %+v", doc.Credentials)
	}
}

// Under --all every credential IS listed -- an unreadable organisation's as
// outside the project -- so "not included" would be false there (queue F).
// ghost is installed nowhere, so it has none to list, and the line says that
// rather than pointing at rows that are not there (re-review N3).
func TestAuthListAllDoesNotSayAnUnreadOrganisationsCredentialsAreLeftOut(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"ghostly","organisations":{"primary":"inhouse","also":["public","ghost"]}}`))
	_, stderr, code := runAntler(t, "auth", "list", "--all", "--json")
	want := `antler: ghost: this project binds it, but it is not read: no organisation named "ghost"; ` +
		`no installed profile declares it, so it has no credential to list` + "\n"
	if code != 0 || stderr != want {
		t.Fatalf("exit %d, stderr %q, want %q", code, stderr, want)
	}
}

// A bound organisation whose configuration cannot be built is skipped by
// the credential scope, and is said rather than dropped unsaid (queue F).
func TestAuthSaysABoundOrganisationItCannotBuild(t *testing.T) {
	var errb bytes.Buffer
	env := &Env{Stderr: &errb, Cfg: &config.Config{Resolution: &config.Resolution{
		Org: "inhouse", Primary: "inhouse", Project: "p",
		Bound: []string{"inhouse", "public"}, Declared: []string{"inhouse", "public"}}}}
	if sets := boundRoleSets(env); len(sets) != 1 {
		t.Fatalf("this configuration should leave public unbuildable, got %d sets", len(sets))
	}
	sayUnreadBound(env, false)
	want := `antler: public: this project binds it, but it cannot be read: organisation "public" cannot be acted on: ` +
		"this configuration was not assembled; its credentials are not included\n"
	if errb.String() != want {
		t.Fatalf("got %q, want %q", errb.String(), want)
	}
}

// The scope is a project's bound set now, so every line naming it says
// "organisation or project", as the empty-scope line already did (final
// review M5): the dropped-count footer and an --all row's marker.
func TestAuthNamesItsScopeAsTheOrganisationOrProject(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"solo","organisations":{"primary":"inhouse"}}`))
	out := mustRun(t, "auth", "list")
	if !strings.Contains(out, "\n1 credential(s) outside the resolved organisation or project skipped; --all includes them.\n") {
		t.Fatalf("footer:\n%s", out)
	}
	out = mustRun(t, "auth", "list", "--all")
	if !strings.Contains(out, "public-github   missing  github  -  (outside the resolved organisation or project)\n") {
		t.Fatalf("--all row:\n%s", out)
	}
}

// An installed organisation that does not resolve has credentials, and
// under --all they are listed as outside the project, which is what its
// line says.
func TestAuthListAllSaysAnInstalledButBrokenOrganisationsCredentialsAreOutside(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public","broken"]}}`, brokenProfile))
	out, stderr, code := runAntler(t, "auth", "list", "--all")
	if code != 0 || !strings.Contains(stderr, `antler: broken: this project binds it, but it is not read: organisation "broken" does not resolve`) ||
		!strings.HasSuffix(stderr, "; its credentials are listed as outside the project\n") ||
		!strings.Contains(out, "broken-jira") {
		t.Fatalf("exit %d\n%s\n%s", code, out, stderr)
	}
}
