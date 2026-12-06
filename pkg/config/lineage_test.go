package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// lineageSources declares every source the lineage fixtures name, in a
// document of its own: a role may name a source another profile declares.
const lineageSources = `{"schema":"3.2","name":"srcs","sources":{
  "c-jira":{"kind":"jira","host":"jira.company.invalid","credentialKey":"c-jira-key"},
  "c-bb":{"kind":"bitbucket","host":"bb.company.invalid","credentialKey":"c-bb-key"},
  "b-gl":{"kind":"gitlab","host":"gl.backend.invalid","credentialKey":"b-gl-key"},
  "h-jira":{"kind":"jira","host":"jira.house.invalid","credentialKey":"h-jira-key"}},
  "organisations":{"house":{"roles":{"issues":"h-jira"},"trace":"tracked"}}}`

const companyDoc = `{"schema":"3.2","name":"company","organisations":{"company":{
  "roles":{"issues":"c-jira","code":"c-bb"},"alwaysShowFields":["AC"],"trace":"tracked",
  "defaults":{"jira":{"project":"CO"}}}},
  "projects":{"p1":{"organisation":"company","settings":{"jira":{"project":"P1"}}}}}`

const backendDoc = `{"schema":"3.2","name":"backend","organisations":{"backend":{
  "extends":"company","roles":{"code":"b-gl"},"defaults":{"jira":{"project":"BE"}}}}}`

const teamDoc = `{"schema":"3.2","name":"team","organisations":{"team":{"extends":"backend"}}}`

// orgsDoc is a 3.2 profile named name declaring orgs, a JSON fragment.
func orgsDoc(name, orgs string) string {
	return `{"schema":"3.2","name":"` + name + `","organisations":{` + orgs + `}}`
}

// lineageCatalog parses lineageSources and then each document in order, and
// builds the catalog Assemble would.
func lineageCatalog(t *testing.T, docs ...string) (*Catalog, []*Document) {
	t.Helper()
	var parsed []*Document
	for i, body := range append([]string{lineageSources}, docs...) {
		d, err := parseDocument([]byte(body), fmt.Sprintf("doc%d.json", i))
		if err != nil {
			t.Fatalf("doc%d: %v", i, err)
		}
		parsed = append(parsed, d)
	}
	return BuildCatalog(parsed), parsed
}

func TestAChildInheritsItsParentsRolesAndOverridesByRole(t *testing.T) {
	cat, docs := lineageCatalog(t, companyDoc, backendDoc)
	b := cat.Organisations["backend"]
	if b.Roles[RoleIssues] != "c-jira" || b.Roles[RoleCode] != "b-gl" {
		t.Fatalf("roles = %v", b.Roles)
	}
	if _, ok := b.Roles[RoleWiki]; ok {
		t.Errorf("roles = %v; nobody declares wiki", b.Roles)
	}
	if b.RoleFrom[RoleIssues] != "company" || b.RoleFrom[RoleCode] != "backend" {
		t.Errorf("roleFrom = %v", b.RoleFrom)
	}
	if strings.Join(b.Lineage, ",") != "company" {
		t.Errorf("lineage = %v", b.Lineage)
	}
	if strings.Join(b.AlwaysShowFields, ",") != "AC" {
		t.Errorf("alwaysShowFields = %v", b.AlwaysShowFields)
	}
	if b.Broken != "" || cat.Resolvable("backend") != nil {
		t.Errorf("backend is broken: %q / %v", b.Broken, cat.Resolvable("backend"))
	}
	// The documents are not flattened: the pack gate and the diff read declarations.
	if _, ok := docs[2].Organisations["backend"].Roles[RoleIssues]; ok {
		t.Error("the document was mutated")
	}
	if docs[2].Organisations["backend"].AlwaysShowFields != nil {
		t.Error("the document's alwaysShowFields was mutated")
	}
	// The resolution answers with the inherited source.
	r, err := cat.Resolve(ResolveInput{For: "backend", SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Roles[RoleIssues].Host != "jira.company.invalid" || r.Roles[RoleCode].Host != "gl.backend.invalid" {
		t.Errorf("resolved roles = %v", r.Roles)
	}
	// An organisation that extends nothing has every role from itself.
	c := cat.Organisations["company"]
	if len(c.Lineage) != 0 || c.RoleFrom[RoleIssues] != "company" || c.RoleFrom[RoleCode] != "company" {
		t.Errorf("company = lineage %v, roleFrom %v", c.Lineage, c.RoleFrom)
	}
}

func TestAnEmptyAlwaysShowFieldsClearsTheInheritedOne(t *testing.T) {
	cat, _ := lineageCatalog(t, companyDoc,
		orgsDoc("backend", `"backend":{"extends":"company","alwaysShowFields":[]}`))
	b := cat.Organisations["backend"]
	if b.AlwaysShowFields == nil || len(b.AlwaysShowFields) != 0 {
		t.Errorf("alwaysShowFields = %#v, want an empty, non-nil list", b.AlwaysShowFields)
	}
}

func TestAThreeLevelChainInheritsNearestFirst(t *testing.T) {
	cat, _ := lineageCatalog(t, companyDoc, backendDoc, teamDoc)
	tm := cat.Organisations["team"]
	if tm.Roles[RoleIssues] != "c-jira" || tm.RoleFrom[RoleIssues] != "company" {
		t.Errorf("issues = %q from %q", tm.Roles[RoleIssues], tm.RoleFrom[RoleIssues])
	}
	if tm.Roles[RoleCode] != "b-gl" || tm.RoleFrom[RoleCode] != "backend" {
		t.Errorf("code = %q from %q", tm.Roles[RoleCode], tm.RoleFrom[RoleCode])
	}
	if strings.Join(tm.Lineage, " ") != "backend company" {
		t.Errorf("lineage = %v", tm.Lineage)
	}
	if strings.Join(tm.AlwaysShowFields, ",") != "AC" {
		t.Errorf("alwaysShowFields = %v, want the nearest declaring ancestor's", tm.AlwaysShowFields)
	}
	var names []string
	for _, l := range cat.Layers("team") {
		names = append(names, l.Name)
	}
	if strings.Join(names, " ") != "team backend company" {
		t.Errorf("layers = %v", names)
	}
	if cat.Layers("nobody") != nil {
		t.Error("an unknown name has layers")
	}
	if got := strings.Join(cat.ExtendedBy("company"), " "); got != "backend team" {
		t.Errorf("ExtendedBy(company) = %q", got)
	}
	if got := cat.ExtendedBy("team"); len(got) != 0 {
		t.Errorf("ExtendedBy(team) = %q", got)
	}
}

// Review Focus 1, catalog half.
func TestAChildIsTrackedOnlyWhenItAndEveryAncestorDeclareIt(t *testing.T) {
	trace := func(v string) string {
		if v == "" {
			return ""
		}
		return `,"trace":"` + v + `"`
	}
	for _, tc := range []struct{ parent, child, want string }{
		{"tracked", "tracked", TraceTracked},
		{"tracked", "", TraceNone},     // a child never becomes tracked because its parent is
		{"none", "tracked", TraceNone}, // nor escapes its parent's none
		{"", "tracked", TraceNone},
	} {
		t.Run(tc.parent+"/"+tc.child, func(t *testing.T) {
			cat, _ := lineageCatalog(t,
				orgsDoc("company", `"company":{"roles":{"issues":"c-jira"}`+trace(tc.parent)+`}`),
				orgsDoc("backend", `"backend":{"extends":"company"`+trace(tc.child)+`}`))
			if got := cat.TraceOf([]string{"backend"}); got != tc.want {
				t.Errorf("TraceOf(backend) = %s, want %s", got, tc.want)
			}
			cat.Projects["bp"] = Project{Name: "bp", Organisation: "backend"}
			if got := cat.TraceFor("bp", ""); got != tc.want {
				t.Errorf("TraceFor(bp) = %s, want %s", got, tc.want)
			}
		})
	}
	// Two ancestors: one none anywhere up the chain is enough.
	cat, _ := lineageCatalog(t,
		orgsDoc("company", `"company":{"roles":{"issues":"c-jira"}}`),
		orgsDoc("backend", `"backend":{"extends":"company","trace":"tracked"}`),
		orgsDoc("team", `"team":{"extends":"backend","trace":"tracked"}`))
	if got := cat.TraceOf([]string{"team"}); got != TraceNone {
		t.Errorf("TraceOf(team) = %s under an undeclared grandparent", got)
	}
}

// Review Focus 4.
func TestABrokenLineageRefusesOnlyItsOwnOrganisations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		docs   []string
		broken map[string]string // name -> what its refusal names
		line   string            // the root cause's clash line
	}{
		{"missing",
			[]string{orgsDoc("b", `"backend":{"extends":"nobody","roles":{"code":"b-gl"}}`)},
			map[string]string{"backend": `organisation "backend" does not resolve: organisation "backend" extends "nobody", which no profile declares (an overlay or a skipped pack's claim declares nothing)`},
			`organisation "backend" extends "nobody", which no profile declares`},
		{"overlay parent",
			[]string{
				orgsDoc("co", `"company":{"defaults":{"jira":{"project":"CO"}}}`),
				orgsDoc("b", `"backend":{"extends":"company"}`)},
			map[string]string{"backend": `extends "company", which no profile declares`},
			`which no profile declares (an overlay`},
		{"cycle over two documents",
			[]string{orgsDoc("one", `"a":{"extends":"b"}`), orgsDoc("two", `"b":{"extends":"a"}`)},
			map[string]string{
				"a": `organisation "a" does not resolve: organisations "a", "b" extend each other (a -> b -> a)`,
				"b": `organisation "b" does not resolve: organisations "a", "b" extend each other (a -> b -> a)`},
			`extend each other (a -> b -> a)`},
		{"cycle of three entered from outside",
			[]string{orgsDoc("one", `"c":{"extends":"a"},"a":{"extends":"b"},"b":{"extends":"c"},"t":{"extends":"b"}`)},
			map[string]string{
				"a": `organisations "a", "b", "c" extend each other (a -> b -> c -> a)`,
				"b": `(a -> b -> c -> a)`,
				"c": `(a -> b -> c -> a)`,
				"t": `organisation "t" extends "b", which does not resolve: organisations "a", "b", "c" extend each other (a -> b -> c -> a)`},
			`extend each other (a -> b -> c -> a); none of them resolves`},
		{"too deep",
			[]string{orgsDoc("deep", `"t":{"extends":"a"},"a":{"extends":"b"},"b":{"extends":"c"},`+
				`"c":{"extends":"d"},"d":{"extends":"e"},"e":{"roles":{"issues":"c-jira"}}`)},
			map[string]string{"t": `organisation "t" does not resolve: organisation "t" extends a chain longer than 4 (t -> a -> b -> c -> d -> e)`},
			`a chain longer than 4 (t -> a -> b -> c -> d -> e)`},
		{"descendant of broken",
			[]string{orgsDoc("x", `"x":{"extends":"nobody"},"y":{"extends":"x"},"z":{"extends":"y"}`)},
			map[string]string{
				"x": `organisation "x" extends "nobody", which no profile declares`,
				// A descendant names the ROOT cause, however far up it is,
				// rather than only the next link (final review 5).
				"y": `organisation "y" extends "x", which does not resolve: organisation "x" extends "nobody", which no profile declares (an overlay or a skipped pack's claim declares nothing)`,
				"z": `organisation "z" extends "y", which does not resolve: organisation "x" extends "nobody", which no profile declares (an overlay or a skipped pack's claim declares nothing)`},
			`organisation "y" extends "x", which does not resolve: organisation "x" extends "nobody", which no profile declares (an overlay or a skipped pack's claim declares nothing); y does not resolve`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cat, _ := lineageCatalog(t, tc.docs...)
			for name, cause := range tc.broken {
				err := cat.Resolvable(name)
				if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("organisation %q does not resolve", name)) ||
					!strings.Contains(err.Error(), cause) {
					t.Errorf("Resolvable(%s) = %v, want it to say it does not resolve and name %q", name, err, cause)
				}
				// Said once: the refusal wraps the reason, and a reason
				// ending "; <name> does not resolve" would say it twice.
				if err != nil && strings.Count(err.Error(), "does not resolve")+strings.Count(err.Error(), "none of them resolves") != 1+strings.Count(cause, "which does not resolve") {
					t.Errorf("Resolvable(%s) = %v, which says it does not resolve more than once", name, err)
				}
				if got := cat.TraceOf([]string{name}); got != TraceNone {
					t.Errorf("TraceOf(%s) = %s", name, got)
				}
				if len(cat.Layers(name)) != 1 {
					t.Errorf("Layers(%s) = %d layers; a broken organisation's layers are itself alone", name, len(cat.Layers(name)))
				}
				_, rerr := cat.Resolve(ResolveInput{For: name, SkipMarker: true})
				if rerr == nil || rerr.Error() != err.Error() {
					t.Errorf("Resolve(--for %s) = %v, want %v", name, rerr, err)
				}
				// A project bound to it is refused the same way.
				cat.Projects["bp"] = Project{Name: "bp", Organisation: name}
				if _, perr := cat.Resolve(ResolveInput{For: "project:bp", SkipMarker: true}); perr == nil || perr.Error() != err.Error() {
					t.Errorf("Resolve(--for project:bp -> %s) = %v, want %v", name, perr, err)
				}
				delete(cat.Projects, "bp")
			}
			if err := cat.Resolvable("house"); err != nil {
				t.Errorf("an unrelated organisation does not resolve: %v", err)
			}
			if _, err := cat.Resolve(ResolveInput{For: "house", SkipMarker: true}); err != nil {
				t.Errorf("an unrelated organisation does not resolve: %v", err)
			}
			n := 0
			for _, l := range cat.Clashes {
				if strings.Contains(l, tc.line) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%d clash lines contain %q, want 1:\n%s", n, tc.line, strings.Join(cat.Clashes, "\n"))
			}
		})
	}
}

// Resolvable's not-found case, and the existing project message for it.
func TestAnUnknownOrganisationIsNotResolvable(t *testing.T) {
	cat, _ := lineageCatalog(t)
	if err := cat.Resolvable("nobody"); err == nil || err.Error() != `no organisation named "nobody"` {
		t.Errorf("Resolvable(nobody) = %v", err)
	}
	cat.Projects["bp"] = Project{Name: "bp", Organisation: "nobody"}
	_, err := cat.Resolve(ResolveInput{For: "project:bp", SkipMarker: true})
	if err == nil || err.Error() != `project "bp" names organisation "nobody", which no profile declares` {
		t.Errorf("Resolve(project:bp) = %v", err)
	}
}

// A skipped pack's claim (Document.Unloaded) declares nothing a parent can be.
func TestAParentOnlyASkippedPackClaimsDoesNotResolve(t *testing.T) {
	// Through BuildCatalog directly: a claim handed to it is not unioned.
	cat, docs := lineageCatalog(t, backendDoc)
	claim := &Document{Name: "claim", Origin: "claim.json", Unloaded: true,
		Organisations: map[string]Organisation{"company": {Name: "company", Roles: map[Role]string{RoleIssues: ""}}}}
	cat = BuildCatalog(append([]*Document{claim}, docs...))
	if _, ok := cat.Organisations["company"]; ok {
		t.Error("a skipped pack's claim reached the catalog")
	}
	if err := cat.Resolvable("backend"); err == nil || !strings.Contains(err.Error(), `extends "company", which no profile declares`) {
		t.Errorf("Resolvable(backend) = %v", err)
	}

	// Through discovery: the parent is in a pack an older antler skips.
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("ANTLER_PROJECT", "")
	installPack(t, "co-pack", map[string]string{"company.json": `{"schema":"9.0","name":"company",
  "sources":{"c-jira":{"kind":"jira","host":"jira.company.invalid","credentialKey":"c-jira-key"}},
  "organisations":{"company":{"roles":{"issues":"c-jira"}},"alias":{"extends":"company"}}}`})
	putFile(t, filepath.Join(UserProfileDir(), "backend.json"),
		`{"schema":"3.2","name":"backend","organisations":{"backend":{"extends":"company"}}}`)
	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Skipped) != 1 || len(found.Skipped[0].Claims) != 1 {
		t.Fatalf("skipped = %+v", found.Skipped)
	}
	// The claim reads extends, so an extends-only entry is still claimed (ruling 5).
	if a := found.Skipped[0].Claims[0].Organisations["alias"]; a.Extends != "company" || !a.Declares() {
		t.Errorf("the claim's alias = %+v; want it read as a declaration extending company", a)
	}
	cfg, err := Assemble(ResolveInput{For: "backend", SkipMarker: true})
	if err != nil {
		t.Fatalf("a broken lineage is not fatal to the configuration: %v", err)
	}
	if cfg.ResolutionErr == nil || !strings.Contains(cfg.ResolutionErr.Error(), `organisation "backend" does not resolve`) {
		t.Errorf("Assemble(--for backend) resolution error = %v, want backend refused", cfg.ResolutionErr)
	}
}

// Ruling 7.
func TestALaterFullDeclarationReplacesExtendsWithIt(t *testing.T) {
	cat, _ := lineageCatalog(t, companyDoc, backendDoc,
		orgsDoc("backend2", `"backend":{"roles":{"code":"b-gl"}}`))
	b := cat.Organisations["backend"]
	if len(b.Lineage) != 0 || b.Extends != "" {
		t.Errorf("backend = lineage %v, extends %q; the later declaration wins whole", b.Lineage, b.Extends)
	}
	if _, ok := b.Roles[RoleIssues]; ok {
		t.Errorf("roles = %v; nothing is inherited any more", b.Roles)
	}
	found := false
	for _, l := range cat.Clashes {
		if strings.Contains(l, `organisation "backend" defined in doc2.json and doc3.json`) {
			found = true
		}
	}
	if !found {
		t.Errorf("no clash line names both documents:\n%s", strings.Join(cat.Clashes, "\n"))
	}
}

// An overlay folds into an extends-only declaration, wherever it arrives.
func TestAnOverlayLandsOnAnExtendsOnlyDeclaration(t *testing.T) {
	for _, order := range [][]string{
		{companyDoc, teamDoc, orgsDoc("team-fields", `"team":{"defaults":{"jira":{"fields":{"x":"customfield_1"}}}}`)},
		{companyDoc, orgsDoc("team-fields", `"team":{"defaults":{"jira":{"fields":{"x":"customfield_1"}}}}`), teamDoc},
	} {
		cat, _ := lineageCatalog(t, append([]string{backendDoc}, order...)...)
		tm := cat.Organisations["team"]
		if len(tm.Overlays) != 1 {
			t.Errorf("team overlays = %d, want 1", len(tm.Overlays))
		}
		for _, l := range cat.Clashes {
			if strings.Contains(l, "overlaid by") {
				t.Errorf("the overlay was orphaned: %s", l)
			}
		}
	}
}

func TestRegisteredStringsWalksAncestorsDefaultsButNotTheirProjects(t *testing.T) {
	cat, _ := lineageCatalog(t, companyDoc, backendDoc)
	if got := strings.Join(cat.RegisteredStrings("backend", "jira", "project"), " "); got != "BE CO" {
		t.Errorf("RegisteredStrings(backend) = %q, want %q", got, "BE CO")
	}
	if got := strings.Join(cat.RegisteredStrings("company", "jira", "project"), " "); got != "CO P1" {
		t.Errorf("RegisteredStrings(company) = %q, want %q", got, "CO P1")
	}
}

func repoFileBinding(primary string) *RepoProject {
	return &RepoProject{Dir: "/r", Path: "/r/.antler/project.json",
		Config: &ProjectConfig{Name: "rp", Organisations: ProjectOrganisations{Primary: primary}}}
}

// Review Focus 1, repository half: Phase 3's check 6 sees the lineage.
func TestARepositoryFileBindingAChildOfANoneOrganisationIsRefused(t *testing.T) {
	for _, tc := range []struct{ parent, want string }{
		{"none", "trace: none"},
		{"tracked", ""}, // the control: the same child under a tracked parent is accepted
	} {
		cat, _ := lineageCatalog(t,
			orgsDoc("company", `"company":{"roles":{"issues":"c-jira"},"trace":"`+tc.parent+`"}`),
			orgsDoc("backend", `"backend":{"extends":"company","trace":"tracked"}`))
		err := cat.checkRepoProject(repoFileBinding("backend"))
		if tc.want == "" {
			if err != nil {
				t.Errorf("parent %s: %v", tc.parent, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), `organisation "backend"`) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("parent %s: err = %v", tc.parent, err)
		}
	}
}

func TestARepositoryFileBindingABrokenOrganisationIsRefused(t *testing.T) {
	cat, _ := lineageCatalog(t,
		orgsDoc("one", `"a":{"extends":"b","trace":"tracked"}`),
		orgsDoc("two", `"b":{"extends":"a","trace":"tracked"}`))
	err := cat.checkRepoProject(repoFileBinding("a"))
	// Installed, and broken: said apart from "not installed here", which
	// would send the reader looking for a profile that is already there.
	if err == nil || strings.Contains(err.Error(), "not installed") ||
		!strings.Contains(err.Error(), `is refused: organisation "a" does not resolve: organisations "a", "b" extend each other (a -> b -> a)`) {
		t.Errorf("err = %v", err)
	}
	err = cat.checkRepoProject(repoFileBinding("nobody"))
	if err == nil || strings.Contains(err.Error(), "does not resolve") || !strings.HasSuffix(err.Error(), "may only name an installed organisation") {
		t.Errorf("not installed: err = %v, want today's message unchanged", err)
	}
}

// RolesOf names the organisation an inherited dangling role came from.
func TestAnInheritedDanglingRoleNamesItsOrigin(t *testing.T) {
	cat, _ := lineageCatalog(t,
		orgsDoc("company", `"company":{"roles":{"issues":"c-jira","wiki":"gone"}}`),
		orgsDoc("backend", `"backend":{"extends":"company"}`))
	_, warnings := cat.RolesOf(cat.Organisations["backend"])
	want := `organisation "backend" fills role "wiki" with source "gone", which no profile declares (inherited from "company")`
	if len(warnings) != 1 || warnings[0] != want {
		t.Errorf("warnings = %q, want %q", warnings, want)
	}
	_, warnings = cat.RolesOf(cat.Organisations["company"])
	if len(warnings) != 1 || strings.Contains(warnings[0], "inherited") {
		t.Errorf("company's own warning = %q", warnings)
	}
}
