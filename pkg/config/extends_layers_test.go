package config

import (
	"os"
	"strings"
	"testing"
)

// catalogOf builds a catalog from profile files on disk, in the order given,
// plus any documents already parsed.
func catalogOf(t *testing.T, paths []string, extra ...*Document) *Catalog {
	t.Helper()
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
	return BuildCatalog(append(docs, extra...))
}

var extendsFixtures = []string{
	"../../tests/fixtures/profiles/extends/company.json",
	"../../tests/fixtures/profiles/extends/backend.json",
}

// overlayOn is a roleless entry for org carrying one field mapping: what
// `antler fields export` writes.
func overlayOn(t *testing.T, org, id string) *Document {
	t.Helper()
	raw := `{"schema": 2, "name": "` + org + `-fields", "organisations": {"` + org + `": {
	  "defaults": {"jira": {"fields": {"a": "` + id + `"}}}
	}}}`
	d, err := parseDocument([]byte(raw), org+"-fields.json")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Ruling 4: the child's keys win, the parent's keys it does not mention stay,
// and the order is the farthest ancestor's, then the child's new sections.
func TestAChildsDefaultsWinKeyByKeyOverItsParents(t *testing.T) {
	cat := catalogOf(t, extendsFixtures)
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "backend"}, cat.Organisations["backend"])
	if got := c.Eff.String("jira", "project"); got != "BE" {
		t.Errorf("jira.project = %q, want the child's BE", got)
	}
	if got := c.Eff.Strings("jira", "issueKeyPrefixes"); strings.Join(got, ",") != "CO" {
		t.Errorf("jira.issueKeyPrefixes = %v, want the parent's [CO]", got)
	}
	if got := c.Eff.Strings("bitbucket", "repos"); strings.Join(got, ",") != "co-app" {
		t.Errorf("bitbucket.repos = %v, want the parent's [co-app]", got)
	}
	if got := c.Eff.Strings("gitlab", "repos"); strings.Join(got, ",") != "company/backend" {
		t.Errorf("gitlab.repos = %v", got)
	}
	if got := strings.Join(c.Eff.order, ","); got != "jira,bitbucket,output,gitlab" {
		t.Errorf("order = %s, want jira,bitbucket,output,gitlab", got)
	}
}

// Ruling 4: a parent's overlay reaches the child; the child's own overlay
// outranks both it and the parent's defaults.
func TestAParentsOverlayReachesItsChildAndTheChildsOwnOverlayWins(t *testing.T) {
	for _, tc := range []struct {
		name     string
		overlays []*Document
		want     string
	}{
		{"parent overlay only", []*Document{overlayOn(t, "company", "customfield_1")}, "customfield_1"},
		{"both overlays", []*Document{overlayOn(t, "company", "customfield_1"), overlayOn(t, "backend", "customfield_2")}, "customfield_2"},
		// Discovery order must not decide it: the child's overlay is the
		// more specific layer wherever it was found.
		{"both, child's first", []*Document{overlayOn(t, "backend", "customfield_2"), overlayOn(t, "company", "customfield_1")}, "customfield_2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cat := catalogOf(t, extendsFixtures, tc.overlays...)
			c := &Config{Catalog: cat, Eff: newEffective()}
			c.applyLayers(&Resolution{Org: "backend"}, cat.Organisations["backend"])
			if got := c.Eff.StringMap("jira", "fields")["a"]; got != tc.want {
				t.Errorf("jira.fields.a = %q, want %q", got, tc.want)
			}
			if got := c.Eff.String("jira", "project"); got != "BE" {
				t.Errorf("an overlay clobbered a key it never mentioned: jira.project = %q", got)
			}
		})
	}
}

// The precedence chain above the organisation layers is unchanged: a project
// still beats every inherited default.
func TestAProjectsSettingsStillBeatAnInheritedDefault(t *testing.T) {
	proj, err := parseDocument([]byte(`{
	  "schema": 2,
	  "name": "be-project",
	  "projects": {"be-proj": {
	    "organisation": "backend",
	    "settings": {"jira": {"project": "P"}, "bitbucket": {"project": "PB"}}
	  }}
	}`), "be-project.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := catalogOf(t, extendsFixtures, proj)
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "backend", Project: "be-proj"}, cat.Organisations["backend"])
	if got := c.Eff.String("jira", "project"); got != "P" {
		t.Errorf("jira.project = %q, want the project's P over the child's BE", got)
	}
	if got := c.Eff.String("bitbucket", "project"); got != "PB" {
		t.Errorf("bitbucket.project = %q, want the project's PB over the grandparent-held CO", got)
	}
	if got := c.Eff.Strings("jira", "issueKeyPrefixes"); strings.Join(got, ",") != "CO" {
		t.Errorf("jira.issueKeyPrefixes = %v, want the inherited [CO]", got)
	}
}

// docOf parses one inline profile document.
func docOf(t *testing.T, name, raw string) *Document {
	t.Helper()
	d, err := parseDocument([]byte(raw), name+".json")
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return d
}

// The merge is one level deep, section then key, as overlays have always
// merged: a key whose value is itself a map is replaced WHOLE by the nearer
// layer. A child mapping one field in jira.fields therefore loses every field
// its parent mapped there. That is the decided reading (Phase 4, controller
// ruling on Task 3); a deep merge would make this test fail, and the docs
// that state it would then be wrong.
func TestAChildsMapValueReplacesItsParentsWholeMap(t *testing.T) {
	cat := BuildCatalog([]*Document{
		docOf(t, "parent", `{"schema": "3.2", "name": "parent",
		  "sources": {"p-jira": {"kind": "jira", "host": "jira.parent.example", "credentialKey": "p-jira-pat"}},
		  "organisations": {"parent": {"roles": {"issues": "p-jira"},
		    "defaults": {"jira": {"project": "PA", "fields": {"a": "customfield_1", "b": "customfield_2"}}}}}}`),
		docOf(t, "child", `{"schema": "3.2", "name": "child",
		  "organisations": {"child": {"extends": "parent",
		    "defaults": {"jira": {"fields": {"a": "customfield_9"}}}}}}`),
	})
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "child"}, cat.Organisations["child"])
	got := c.Eff.StringMap("jira", "fields")
	if len(got) != 1 || got["a"] != "customfield_9" {
		t.Errorf("jira.fields = %v, want the child's whole map {a: customfield_9} and nothing of the parent's", got)
	}
	// The sibling key is still merged by key: one level, not zero.
	if got := c.Eff.String("jira", "project"); got != "PA" {
		t.Errorf("jira.project = %q, want the parent's PA", got)
	}
}

// Three levels: sections in the farthest ancestor's order, then each nearer
// layer's new sections in its own order; and inside a section shared by all
// three, the farthest's keys first, then each nearer layer's new keys.
func TestAThreeLevelChainOrdersSectionsAndKeysFarthestFirst(t *testing.T) {
	cat := BuildCatalog([]*Document{
		docOf(t, "grand", `{"schema": "3.2", "name": "grand",
		  "sources": {"g-jira": {"kind": "jira", "host": "jira.grand.example", "credentialKey": "g-jira-pat"}},
		  "organisations": {"grand": {"roles": {"issues": "g-jira"},
		    "defaults": {"output": {"pretty": "auto"}, "jira": {"project": "G", "z": "g"}}}}}`),
		docOf(t, "mid", `{"schema": "3.2", "name": "mid",
		  "organisations": {"mid": {"extends": "grand",
		    "defaults": {"bitbucket": {"project": "M"}, "jira": {"y": "m", "z": "m"}}}}}`),
		docOf(t, "leaf", `{"schema": "3.2", "name": "leaf",
		  "organisations": {"leaf": {"extends": "mid",
		    "defaults": {"gitlab": {"repos": ["l/r"]}, "jira": {"x": "l", "project": "L"}, "output": {"pretty": "never"}}}}}`),
	})
	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "leaf"}, cat.Organisations["leaf"])
	if got := strings.Join(c.Eff.order, ","); got != "output,jira,bitbucket,gitlab" {
		t.Errorf("section order = %s, want output,jira,bitbucket,gitlab", got)
	}
	keys, values, err := decodeOrderedObject(c.Eff.raw["jira"])
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(keys, ","); got != "project,z,y,x" {
		t.Errorf("jira key order = %s, want project,z,y,x", got)
	}
	for k, want := range map[string]string{"project": `"L"`, "z": `"m"`, "y": `"m"`, "x": `"l"`} {
		if string(values[k]) != want {
			t.Errorf("jira.%s = %s, want %s (the nearest layer that names it)", k, values[k], want)
		}
	}
	if got := c.Eff.String("output", "pretty"); got != "never" {
		t.Errorf("output.pretty = %q, want the leaf's never", got)
	}
}
