package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// multiorgCatalog is the catalog of tests/fixtures/profiles/multiorg: inhouse
// (GitLab) and public (GitHub), both tracked, and sharer, which fills its
// issues role with inhouse's source.
func multiorgCatalog(t *testing.T) *Catalog {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "tests", "fixtures", "profiles", "multiorg", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no multiorg fixtures: %v", err)
	}
	var docs []*Document
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		d, err := parseDocument(raw, p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		docs = append(docs, d)
	}
	return BuildCatalog(docs)
}

// mustProject parses body as a central project config named for its "name".
func mustProject(t *testing.T, body string) *ProjectConfig {
	t.Helper()
	name := between(body, `"name":"`, `"`)
	pc, err := ParseProjectConfig([]byte(body), centralOrigin(name), LocationCentral)
	if err != nil {
		t.Fatalf("project %s: %v", name, err)
	}
	return pc
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

func TestTraceForAProjectIsTheStrictestOfItsBoundOrganisations(t *testing.T) {
	cat := multiorgCatalog(t) // inhouse + public, both tracked
	cat.addProjectConfigs([]*ProjectConfig{mustProject(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public"]}}`)})
	if got := cat.TraceFor("mainline", ""); got != TraceTracked {
		t.Fatalf("both tracked: %s", got)
	}
	pub := cat.Organisations["public"]
	pub.Trace = ""
	cat.Organisations["public"] = pub
	if got := cat.TraceFor("mainline", ""); got != TraceNone {
		t.Fatalf("one none among bound must make the project none, got %s", got)
	}
}

func TestAnAlsoOrganisationThatDoesNotResolveIsAClashNotAFailure(t *testing.T) {
	cat := multiorgCatalog(t)
	cat.addProjectConfigs([]*ProjectConfig{mustProject(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["ghost"]}}`)})
	want := `project "mainline" binds organisation "ghost", which no profile declares; its sources are not read for this project`
	if !containsLine(cat.Clashes, want) {
		t.Fatalf("want clash %q in %v", want, cat.Clashes)
	}
	if _, err := cat.Resolve(ResolveInput{For: "mainline", SkipMarker: true}); err != nil {
		t.Fatalf("the primary must still resolve: %v", err)
	}
}

// An "also" that is declared but whose chain does not build is said as
// such, here and in a repository file, rather than as "not declared" --
// which would send the reader looking for a profile that is there.
func TestABrokenAlsoOrganisationIsSaidApartFromAMissingOne(t *testing.T) {
	cat, _ := lineageCatalog(t,
		orgsDoc("one", `"a":{"extends":"b","trace":"tracked"}`),
		orgsDoc("two", `"b":{"extends":"a","trace":"tracked"}`))
	const body = `{"schema":"3.3","name":"mainline","organisations":{"primary":"house","also":["a"]}}`
	cat.addProjectConfigs([]*ProjectConfig{mustProject(t, body)})
	want := `project "mainline" binds organisation "a", which does not resolve: organisations "a", "b" extend each other (a -> b -> a); its sources are not read for this project`
	if !containsLine(cat.Clashes, want) {
		t.Fatalf("want clash %q in %v", want, cat.Clashes)
	}
	err := checkRepoFileBody(t, cat, body)
	if err == nil || strings.Contains(err.Error(), "not installed") ||
		!strings.Contains(err.Error(), `names organisation "a" in "also", and organisation "a" does not resolve: organisations "a", "b" extend each other`) {
		t.Fatalf("repository file: %v", err)
	}
}

// Only the definition that won binds anything: a losing central config's
// unresolvable "also" is no clash.
func TestALosingProjectConfigsAlsoIsNotJudged(t *testing.T) {
	cat := multiorgCatalog(t)
	loser := mustProject(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["ghost"]}}`)
	winner := mustProject(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public"]}}`)
	winner.Origin = filepath.Join(t.TempDir(), "mainline.json")
	cat.addProjectConfigs([]*ProjectConfig{loser, winner})
	if got := clashesNaming(cat.Clashes, `"ghost"`); len(got) != 0 {
		t.Fatalf("a losing definition was judged: %q", got)
	}
	if got := cat.Projects["mainline"].Bound(); !reflect.DeepEqual(got, []string{"inhouse", "public"}) {
		t.Fatalf("Bound() = %v", got)
	}
}

// No profile may declare a name holding "|", so a project config naming one
// is refused where it is written (queue H): install.sh and doctor.sh print
// every bound organisation into a |-separated line.
func TestAProjectConfigNamingAnOrganisationWithAPipeIsRefused(t *testing.T) {
	for _, body := range []string{
		`{"schema":"3.3","name":"p","organisations":{"primary":"a|b"}}`,
		`{"schema":"3.3","name":"p","organisations":{"primary":"inhouse","also":["pub|lic"]}}`,
	} {
		_, err := ParseProjectConfig([]byte(body), centralOrigin("p"), LocationCentral)
		if err == nil || !strings.Contains(err.Error(), `holds a "|", which no organisation name may`) {
			t.Fatalf("%s: %v", body, err)
		}
	}
}

// Trace counts each bound organisation's lineage (ruling 2): an "also"
// organisation that is tracked itself but extends one that is none makes
// the whole project none (queue H, the lineage half).
func TestAnAlsoOrganisationsAncestorCountsTowardTheProjectsTrace(t *testing.T) {
	trace := func(parentTrace string) string {
		cat, _ := lineageCatalog(t, orgsDoc("fam",
			`"parent":{"roles":{"issues":"c-jira"},"trace":"`+parentTrace+`"},`+
				`"child":{"extends":"parent","trace":"tracked"}`))
		cat.addProjectConfigs([]*ProjectConfig{mustProject(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"house","also":["child"]}}`)})
		return cat.TraceFor("mainline", "")
	}
	if got := trace("tracked"); got != TraceTracked {
		t.Fatalf("every organisation and ancestor tracked: %s", got)
	}
	if got := trace("none"); got != TraceNone {
		t.Fatalf("the also organisation's parent is none, so the project must be: got %s", got)
	}
}
