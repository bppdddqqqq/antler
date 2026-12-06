package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// twoOrganisations is the public and inhouse fixture profiles, parsed here by
// the test rather than discovered, so the loader is handed every document it
// sees. Two organisations, so rule 7 ("sole organisation") cannot pick one and
// hide which rule actually decided.
func twoOrganisations(t *testing.T) []*Document {
	t.Helper()
	var docs []*Document
	for _, name := range []string{"public.json", "inhouse.json"} {
		p := filepath.Join("..", "..", "tests", "fixtures", "profiles", "multiorg", name)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		d, err := ParseProfile(raw, p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		docs = append(docs, d)
	}
	return docs
}

// assembledView is what a run acts under: the organisation, the source in
// every role, the effective view and whether resolution failed.
type assembledView struct {
	Org     string
	Rule    Rule
	Sources map[Role]Source
	Eff     string
	ResErr  string
}

func viewOf(t *testing.T, c *Config) assembledView {
	t.Helper()
	v := assembledView{Sources: map[Role]Source{}, Eff: string(c.Eff.JSON())}
	if c.ResolutionErr != nil {
		v.ResErr = c.ResolutionErr.Error()
	}
	if c.Resolution != nil {
		v.Org, v.Rule = c.Resolution.Org, c.Resolution.Rule
	}
	for _, role := range AllRoles {
		if s, ok := c.Resolution.Source(role); ok {
			v.Sources[role] = s
		}
	}
	return v
}

// The explicit loader is what the app calls: everything it reads, it is handed.
//
// Each case runs twice, once in a clean process and once with every variable
// the desktop loader reads pointed somewhere else, and the two must agree.
// Case (b) is the one that bites: --for beats $ANTLER_PROJECT, so a loader
// that read the variable would still pass (a). With For empty, rule 2
// ($ANTLER_PROJECT) outranks rule 6 (DefaultOrg), and a read shows.
func TestTheExplicitLoaderReadsNothingFromTheProcess(t *testing.T) {
	docs := twoOrganisations(t)
	home := t.TempDir()
	cases := map[string]ResolveInput{
		"(a) --for":                {For: "public", SkipMarker: true, HomeDirectory: home},
		"(b) default organisation": {For: "", DefaultOrg: "public", SkipMarker: true, HomeDirectory: home},
	}
	run := func(t *testing.T, in ResolveInput) assembledView {
		t.Helper()
		c, err := AssembleFrom(builtin(), "user.json", &Discovery{Docs: docs}, in)
		if err != nil {
			t.Fatal(err)
		}
		return viewOf(t, c)
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			// Clean: nothing selected, nothing configured, nothing on disk.
			t.Setenv("ANTLER_PROJECT", "")
			t.Setenv("ANTLER_PROFILE_PATH", "")
			t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			clean := run(t, in)
			if clean.Org != "public" || clean.ResErr != "" {
				t.Fatalf("the clean run did not resolve to public: %+v", clean)
			}

			// Poisoned: the other organisation selected by the environment, a
			// user config and a profile directory that each name it, and a
			// working directory the loader has no business looking at.
			junk := t.TempDir()
			putFile(t, filepath.Join(junk, "config.json"), `{"defaultOrganisation":"inhouse"}`)
			putFile(t, filepath.Join(junk, "profiles", "inhouse.json"), "not json")
			t.Setenv("ANTLER_PROJECT", "inhouse")
			t.Setenv("ANTLER_CONFIG", filepath.Join(junk, "config.json"))
			t.Setenv("ANTLER_PROFILE_PATH", filepath.Join(junk, "profiles"))
			t.Setenv("XDG_CONFIG_HOME", junk)
			t.Setenv("HOME", junk)
			t.Chdir(t.TempDir())
			poisoned := run(t, in)
			if !reflect.DeepEqual(clean, poisoned) {
				t.Errorf("the process changed what the explicit loader resolved:\nclean    %+v\npoisoned %+v", clean, poisoned)
			}
		})
	}
}

// Assemble is the desktop wrapper and nothing more: what it reads from the
// process, handed to AssembleFrom, gives the same configuration.
func TestAssembleIsAssembleFromOverWhatItDiscovered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROJECT", "")
	cfg := filepath.Join(t.TempDir(), "config.json")
	putFile(t, cfg, `{"defaultOrganisation":"inhouse"}`)
	t.Setenv("ANTLER_CONFIG", cfg)
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "multiorg"))

	in := ResolveInput{SkipMarker: true, HomeDirectory: home}
	viaWrapper, err := Assemble(in)
	if err != nil {
		t.Fatal(err)
	}

	user, err := Load(Path())
	if err != nil {
		t.Fatal(err)
	}
	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	filled := in
	filled.DefaultOrg = user.DefaultOrganisation
	filled.DefaultProj = user.DefaultProject
	filled.Tracked = GitTracked
	viaExplicit, err := AssembleFrom(user, Path(), found, filled)
	if err != nil {
		t.Fatal(err)
	}

	a, b := viewOf(t, viaWrapper), viewOf(t, viaExplicit)
	if a.Org != "inhouse" {
		t.Fatalf("the wrapper did not take the user's default organisation: %+v", a)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("Assemble and AssembleFrom disagree:\nAssemble     %+v\nAssembleFrom %+v", a, b)
	}
	if !bytes.Equal(viaWrapper.Eff.JSON(), viaExplicit.Eff.JSON()) {
		t.Errorf("effective views differ")
	}
	if !reflect.DeepEqual(viaWrapper.Resolution.Trace, viaExplicit.Resolution.Trace) {
		t.Errorf("traces differ:\n%v\n%v", viaWrapper.Resolution.Trace, viaExplicit.Resolution.Trace)
	}
}
