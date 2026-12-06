package pack

import (
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// contentsOf is a Contents holding raw's profiles and the named plugins, as
// a staged or installed pack would after Validate.
func contentsOf(t *testing.T, plugins []string, raws ...string) *Contents {
	t.Helper()
	c := &Contents{}
	for i, raw := range raws {
		d, err := config.ParseProfile([]byte(raw), "profiles/p"+string(rune('a'+i))+".json")
		if err != nil {
			t.Fatal(err)
		}
		c.Docs = append(c.Docs, d)
	}
	for _, p := range plugins {
		c.Plugins = append(c.Plugins, Plugin{Dir: p, Kind: "org", Target: strings.TrimPrefix(p, "org-")})
	}
	return c
}

func changeLines(cs []Change) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.String())
	}
	return out
}

const diffBase = `{"schema": "3.0", "name": "example",
  "sources": {
    "example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat"},
    "example-wiki": {"kind": "confluence", "host": "wiki.example.invalid", "credentialKey": "example-wiki-pat"}
  },
  "organisations": {"example-org": {"roles": {"issues": "example-jira", "wiki": "example-wiki"}}}}
`

func TestDiffOfAFirstInstallIsEveryThingAdded(t *testing.T) {
	got := changeLines(Diff(nil, contentsOf(t, []string{"org-example-org"}, diffBase)))
	want := []string{
		"+ organisation example-org",
		"+ source example-jira  jira  jira.example.invalid",
		"+ source example-wiki  confluence  wiki.example.invalid",
		"+ plugin org-example-org",
		"+ profile example",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff(nil, staged) =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestDiffNamesAddedRemovedAndChangedSources(t *testing.T) {
	staged := `{"schema": "3.0", "name": "example",
  "sources": {
    "example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat", "contract": "jira-cloud"},
    "example-code": {"kind": "bitbucket", "host": "code.example.invalid", "credentialKey": "example-code-pat"}
  },
  "organisations": {"example-org": {"roles": {"issues": "example-jira", "code": "example-code"}}}}
`
	got := changeLines(Diff(contentsOf(t, nil, diffBase), contentsOf(t, nil, staged)))
	// The organisation's roles changed with its sources (Phase 4 ruling 10).
	want := []string{
		"~ organisation example-org  roles issues=example-jira wiki=example-wiki -> issues=example-jira code=example-code",
		"+ source example-code  bitbucket  code.example.invalid",
		"~ source example-jira  contract (none) -> jira-cloud",
		"- source example-wiki  confluence  wiki.example.invalid",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Ruling 6, Review Focus 1: an update that keeps a source's credential key
// and moves its host passes the cross-pack check -- the other claimant is
// the pack's own installed copy -- so the diff is where the person learns
// their token now goes somewhere else.
func TestAHostChangeCarriesWhereTheCredentialGoes(t *testing.T) {
	moved := strings.Replace(diffBase, "jira.example.invalid", "moved.example.invalid", 1)
	got := changeLines(Diff(contentsOf(t, nil, diffBase), contentsOf(t, nil, moved)))
	want := []string{
		"~ source example-jira  host jira.example.invalid -> moved.example.invalid  (credential key example-jira-pat will be sent to moved.example.invalid)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Renamed while moved: the same token going somewhere new, which a
	// comparison by source name alone would report as a harmless add.
	renamed := strings.Replace(moved, `"example-jira": {`, `"example-issues": {`, 1)
	renamed = strings.Replace(renamed, `"issues": "example-jira"`, `"issues": "example-issues"`, 1)
	got = changeLines(Diff(contentsOf(t, nil, diffBase), contentsOf(t, nil, renamed)))
	want = []string{
		"~ organisation example-org  roles issues=example-jira wiki=example-wiki -> issues=example-issues wiki=example-wiki",
		"~ source example-issues  host jira.example.invalid -> moved.example.invalid  (credential key example-jira-pat will be sent to moved.example.invalid)",
		"- source example-jira  jira  jira.example.invalid",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff of a rename =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A host differing only in case is the same host, as the credential
	// check folds it.
	if got := Diff(contentsOf(t, nil, diffBase), contentsOf(t, nil, strings.Replace(diffBase, "jira.example.invalid", "JIRA.example.invalid", 1))); len(got) != 0 {
		t.Fatalf("a case-only host change is reported: %v", changeLines(got))
	}
}

func TestDiffOfIdenticalContentsIsEmpty(t *testing.T) {
	a := contentsOf(t, []string{"org-example-org"}, diffBase)
	b := contentsOf(t, []string{"org-example-org"}, diffBase)
	if got := Diff(a, b); len(got) != 0 {
		t.Fatalf("Diff of identical contents = %v, want none", changeLines(got))
	}
}

func TestDiffNamesAddedAndRemovedPluginsAndOrganisations(t *testing.T) {
	staged := strings.Replace(diffBase, `"example-org"`, `"example-other"`, 1)
	got := changeLines(Diff(contentsOf(t, []string{"org-example-org"}, diffBase), contentsOf(t, []string{"org-example-other"}, staged)))
	want := []string{
		"- organisation example-org",
		"+ organisation example-other",
		"- plugin org-example-org",
		"+ plugin org-example-other",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// An overlay changes another organisation's defaults, so adding one,
// removing one and changing what it carries are all said.
func TestDiffNamesOverlays(t *testing.T) {
	withOverlay := func(project string) string {
		return strings.Replace(diffBase, `"organisations": {`,
			`"organisations": {"house": {"defaults": {"jira": {"project": "`+project+`"}}}, `, 1)
	}
	if got := changeLines(Diff(contentsOf(t, nil, diffBase), contentsOf(t, nil, withOverlay("A")))); !reflect.DeepEqual(got, []string{"+ overlay house"}) {
		t.Errorf("added: %v", got)
	}
	if got := changeLines(Diff(contentsOf(t, nil, withOverlay("A")), contentsOf(t, nil, diffBase))); !reflect.DeepEqual(got, []string{"- overlay house"}) {
		t.Errorf("removed: %v", got)
	}
	if got := changeLines(Diff(contentsOf(t, nil, withOverlay("A")), contentsOf(t, nil, withOverlay("B")))); !reflect.DeepEqual(got, []string{"~ overlay house  its defaults changed"}) {
		t.Errorf("changed: %v", got)
	}
	if got := Diff(contentsOf(t, nil, withOverlay("A")), contentsOf(t, nil, withOverlay("A"))); len(got) != 0 {
		t.Errorf("unchanged: %v", changeLines(got))
	}
}

// Final review finding 2: a project's roots decide where install.sh enables
// its organisation's plugin and where commands re-resolve, so a change to
// them is said like a change to a source.
func TestDiffNamesAddedRemovedAndChangedProjects(t *testing.T) {
	withProjects := func(projects string) string {
		return strings.Replace(diffBase, `"organisations"`, `"projects": {`+projects+`},
  "organisations"`, 1)
	}
	old := contentsOf(t, nil, withProjects(`"web": {"organisation": "example-org", "roots": ["~/src/web"]},
    "gone": {"organisation": "example-org"},
    "same": {"organisation": "example-org", "roots": ["~/same"]}`))
	new := contentsOf(t, nil, withProjects(`"web": {"organisation": "example-org", "roots": ["~/src/web", "~/elsewhere"]},
    "same": {"organisation": "example-org", "roots": ["~/same"]},
    "added": {"organisation": "example-org", "roots": ["~/a", "~/b"]}`))
	got := changeLines(Diff(old, new))
	want := []string{
		"+ project added  example-org  roots ~/a, ~/b",
		"- project gone  example-org  roots (none)",
		"~ project web  roots ~/src/web -> ~/src/web, ~/elsewhere",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// tracedProfile is a 3.1 profile declaring organisation example with trace
// (none when trace is "").
func tracedProfile(trace string) string {
	t := ""
	if trace != "" {
		t = `, "trace": "` + trace + `"`
	}
	return `{"schema": "3.1", "name": "example",
  "sources": {"example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat"}},
  "organisations": {"example": {"roles": {"issues": "example-jira"}` + t + `}}}`
}

// Ruling 15: tracked relaxes the confidentiality rail -- the toolchain may
// then leave a committed trace in a client's repository -- so flipping it
// is a line the person reads before saying yes, in either direction.
func TestATraceChangeIsADiffLine(t *testing.T) {
	got := changeLines(Diff(contentsOf(t, nil, tracedProfile("")), contentsOf(t, nil, tracedProfile("tracked"))))
	if want := []string{"~ organisation example  trace none -> tracked"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff = %q, want %q", got, want)
	}
	got = changeLines(Diff(contentsOf(t, nil, tracedProfile("tracked")), contentsOf(t, nil, tracedProfile("none"))))
	if want := []string{"~ organisation example  trace tracked -> none"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff = %q, want %q", got, want)
	}
	// An undeclared trace reads as none, so spelling it out changes nothing.
	if got := Diff(contentsOf(t, nil, tracedProfile("")), contentsOf(t, nil, tracedProfile("none"))); len(got) != 0 {
		t.Fatalf("none spelled out = %q", changeLines(got))
	}
	// A new organisation arriving tracked says so on its own line.
	got = changeLines(Diff(nil, contentsOf(t, nil, tracedProfile("tracked"))))
	if len(got) == 0 || got[0] != "+ organisation example  trace tracked" {
		t.Fatalf("Diff(nil, tracked) = %q", got)
	}
}

// projectConfigOf parses raw as the pack's projects/<name>.json.
func projectConfigOf(t *testing.T, name, raw string) *config.ProjectConfig {
	t.Helper()
	p, err := config.ParseProjectConfig([]byte(raw), "projects/"+name+".json", config.LocationCentral)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A project config is a project like a profile's block, and a change to it
// is said the same way.
func TestAProjectConfigChangeIsADiffLine(t *testing.T) {
	file := func(roots, settings string) string {
		return `{"schema": "3.1", "name": "x", "organisations": {"primary": "example-org"}, "roots": [` + roots +
			`], "settings": {"jira": {"project": "` + settings + `"}}}`
	}
	old := contentsOf(t, nil, diffBase)
	old.Projects = []*config.ProjectConfig{projectConfigOf(t, "x", file(`"~/src/x"`, "A"))}
	new := contentsOf(t, nil, diffBase)
	new.Projects = []*config.ProjectConfig{projectConfigOf(t, "x", file(`"~/src/x", "~/src/x-2"`, "B"))}
	got := changeLines(Diff(old, new))
	want := []string{"~ project x  roots ~/src/x -> ~/src/x, ~/src/x-2  its settings changed"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff = %q, want %q", got, want)
	}
	if got := changeLines(Diff(contentsOf(t, nil, diffBase), new)); !reflect.DeepEqual(got, []string{"+ project x  example-org  roots ~/src/x, ~/src/x-2"}) {
		t.Fatalf("added: %q", got)
	}

	// A file wins over a profile block of the same name, as in the catalog.
	both := contentsOf(t, nil, strings.Replace(diffBase, `"organisations"`, `"projects": {"x": {"organisation": "example-org"}}, "organisations"`, 1))
	both.Projects = new.Projects
	if p := ProjectsOf(both)["x"]; RootsOf(p) != "~/src/x, ~/src/x-2" || p.Location != config.LocationCentral {
		t.Fatalf("ProjectsOf = %+v, want the project config's", p)
	}
}

// The migration ruling 13 names -- a profile's projects block moved into
// the pack's projects/ -- changes no project when the values are the same,
// whatever bytes carry its settings.
func TestAProjectMovedFromABlockIntoAFileIsNoChange(t *testing.T) {
	old := contentsOf(t, nil, strings.Replace(diffBase, `"organisations"`,
		`"projects": {"x": {"organisation": "example-org", "roots": ["~/src/x"], "settings": {"jira": {"project": "A"}}}}, "organisations"`, 1))
	new := contentsOf(t, nil, diffBase)
	new.Projects = []*config.ProjectConfig{projectConfigOf(t, "x", `{"schema": "3.1", "name": "x",
  "organisations": {"primary": "example-org"}, "roots": ["~/src/x"],
  "settings": {
    "jira": {"project": "A"}
  }}`)}
	if got := Diff(old, new); len(got) != 0 {
		t.Fatalf("Diff = %q, want none", changeLines(got))
	}
}

// An extends-only organisation is an organisation in the diff, never an
// overlay (Phase 4 ruling 2).
func TestAnExtendsOnlyOrganisationIsNotAnOverlayInTheDiff(t *testing.T) {
	staged := strings.Replace(strings.Replace(diffBase, `"3.0"`, `"3.2"`, 1), `"organisations": {`,
		`"organisations": {"example-team": {"extends": "example-org"}, `, 1)
	got := changeLines(Diff(contentsOf(t, nil, diffBase), contentsOf(t, nil, staged)))
	if !reflect.DeepEqual(got, []string{"+ organisation example-team  extends example-org"}) {
		t.Errorf("Diff = %v", got)
	}
}

// extendsProfile is a 3.2 profile declaring organisation x (extends parent
// when parent != "", trace when trace != "") over roles, and organisations a,
// b and the sources s, t and u for it to name.
func extendsProfile(x, parent, roles, trace string) string {
	body := `"roles": {` + roles + `}`
	if parent != "" {
		body += `, "extends": "` + parent + `"`
	}
	if trace != "" {
		body += `, "trace": "` + trace + `"`
	}
	return `{"schema": "3.2", "name": "example",
  "sources": {
    "s": {"kind": "jira", "host": "s.example.invalid", "credentialKey": "s-pat"},
    "t": {"kind": "bitbucket", "host": "t.example.invalid", "credentialKey": "t-pat"},
    "u": {"kind": "jira", "host": "u.example.invalid", "credentialKey": "u-pat"}
  },
  "organisations": {"a": {"roles": {"issues": "s"}}, "b": {"roles": {"issues": "u"}}, "` + x + `": {` + body + `}}}`
}

// Phase 4 ruling 10 (Review Focus 5, diff half): re-parenting an
// organisation, or changing the roles it declares, moves the work of every
// organisation extending it, so each is a line of its own.
func TestReparentingOrChangingRolesIsADiffLine(t *testing.T) {
	old := contentsOf(t, nil, extendsProfile("x", "a", `"issues": "s"`, ""))
	new := contentsOf(t, nil, extendsProfile("x", "b", `"issues": "u"`, ""))
	want := []string{
		"~ organisation x  extends a -> b",
		"~ organisation x  roles issues=s -> issues=u",
	}
	if got := changeLines(Diff(old, new)); !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Roles are said in role order, and an extends dropped or a role list
	// emptied reads as (none).
	old = contentsOf(t, nil, extendsProfile("x", "", `"code": "t", "issues": "s"`, ""))
	new = contentsOf(t, nil, extendsProfile("x", "a", ``, ""))
	want = []string{
		"~ organisation x  extends (none) -> a",
		"~ organisation x  roles issues=s code=t -> (none)",
	}
	if got := changeLines(Diff(old, new)); !reflect.DeepEqual(got, want) {
		t.Fatalf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A new organisation says what it extends, and its trace, on one line.
	got := changeLines(Diff(nil, contentsOf(t, nil, extendsProfile("y", "a", ``, "tracked"))))
	if len(got) < 3 || got[2] != "+ organisation y  extends a, trace tracked" {
		t.Fatalf("Diff(nil, y) = %q", got)
	}
}

// Ruling 19: an update widening what a project reads with the person's
// credentials is said before the person says yes. [] is printed for none.
func TestAnAlsoChangeIsADiffLine(t *testing.T) {
	file := func(also string) string {
		return `{"schema": "3.3", "name": "widgets", "organisations": {"primary": "example-org"` + also + `}}`
	}
	old := contentsOf(t, nil, diffBase)
	old.Projects = []*config.ProjectConfig{projectConfigOf(t, "widgets", file(``))}
	new := contentsOf(t, nil, diffBase)
	new.Projects = []*config.ProjectConfig{projectConfigOf(t, "widgets", file(`, "also": ["public"]`))}
	if got, want := changeLines(Diff(old, new)), []string{"~ project widgets  also [] -> [public]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("widened: Diff = %q, want %q", got, want)
	}
	if got, want := changeLines(Diff(new, old)), []string{"~ project widgets  also [public] -> []"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("narrowed: Diff = %q, want %q", got, want)
	}
	two := contentsOf(t, nil, diffBase)
	two.Projects = []*config.ProjectConfig{projectConfigOf(t, "widgets", file(`, "also": ["public", "other"]`))}
	if got, want := changeLines(Diff(new, two)), []string{"~ project widgets  also [public] -> [public, other]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added a second: Diff = %q, want %q", got, want)
	}
	if got := changeLines(Diff(new, new)); len(got) != 0 {
		t.Fatalf("unchanged: Diff = %q, want nothing", got)
	}
}

// A project added or removed says what it binds under "also" too (queue E):
// a new project binding a second organisation reads with the person's
// credentials there as much as a widened one does. Nothing is added for a
// project binding one.
func TestAnAddedOrRemovedProjectSaysItsAlso(t *testing.T) {
	old := contentsOf(t, nil, diffBase)
	new := contentsOf(t, nil, diffBase)
	new.Projects = []*config.ProjectConfig{projectConfigOf(t, "widgets",
		`{"schema": "3.3", "name": "widgets", "organisations": {"primary": "example-org", "also": ["public", "other"]}}`)}
	if got, want := changeLines(Diff(old, new)), []string{"+ project widgets  example-org  roots (none)  also [public, other]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added: Diff = %q, want %q", got, want)
	}
	if got, want := changeLines(Diff(new, old)), []string{"- project widgets  example-org  roots (none)  also [public, other]"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed: Diff = %q, want %q", got, want)
	}
	one := contentsOf(t, nil, diffBase)
	one.Projects = []*config.ProjectConfig{projectConfigOf(t, "widgets",
		`{"schema": "3.3", "name": "widgets", "organisations": {"primary": "example-org"}}`)}
	if got, want := changeLines(Diff(old, one)), []string{"+ project widgets  example-org  roots (none)"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("one organisation: Diff = %q, want %q", got, want)
	}
}
