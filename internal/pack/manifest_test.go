package pack

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func TestPackNames(t *testing.T) {
	for _, ok := range []string{"example-pack", "a", "pack2", strings.Repeat("a", 63)} {
		if err := CheckName(ok); err != nil {
			t.Errorf("CheckName(%q): %v", ok, err)
		}
	}
	for _, reserved := range []string{"antler"} {
		if err := CheckName(reserved); err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf(`CheckName(%q) = %v, want a refusal saying "reserved"`, reserved, err)
		}
	}
	for _, bad := range []string{"Example", "../x", ".hidden", "a/b", "-a", "", strings.Repeat("a", 64)} {
		err := CheckName(bad)
		if err == nil || !strings.Contains(err.Error(), "is not usable") {
			t.Errorf("CheckName(%q) = %v, want a refusal saying it is not usable", bad, err)
		}
	}
}

func TestAManifestWithAnUnknownKeyIsRefused(t *testing.T) {
	for _, raw := range []string{
		`{"name":"p","version":"1.0.0","requries":{}}`,
		// Go's decoder matches keys case-insensitively, so "Name" would
		// otherwise load as name with nobody told.
		`{"Name":"p","name":"p","version":"1.0.0"}`,
		`{"name":"p","version":"1.0.0","requires":{"antlr":">=2.0"}}`,
	} {
		_, err := ParseManifest([]byte(raw), "antler-pack.json")
		if err == nil {
			t.Errorf("%s: want a refusal", raw)
			continue
		}
		if !strings.Contains(err.Error(), "unknown key") || !strings.Contains(err.Error(), "requires.antler") {
			t.Errorf("%s: %v, want an unknown-key refusal naming requires.antler", raw, err)
		}
	}
	_, err := ParseManifest([]byte(`{"name":"p","version":"1.0.0","requries":{}}`), "antler-pack.json")
	if err == nil || !strings.Contains(err.Error(), `"requries"`) {
		t.Errorf("want the unknown key named, got %v", err)
	}
}

func TestAManifestNeedsANameAndASemverVersion(t *testing.T) {
	m, err := ParseManifest([]byte(`{"name":"example-pack","version":"4.2.0","description":"d","requires":{"antler":">=2.0","schema":"3.0"}}`), "antler-pack.json")
	if err != nil {
		t.Fatalf("a good manifest: %v", err)
	}
	if m.Name != "example-pack" || m.Parsed.String() != "4.2.0" || m.Requires.Antler != ">=2.0" || m.Requires.Schema != "3.0" || m.Description != "d" {
		t.Errorf("decoded %+v", m)
	}

	cases := map[string]string{
		`{"version":"1.0.0"}`:                          "is not usable",
		`{"name":"Bad","version":"1.0.0"}`:             "is not usable",
		`{"name":"antler","version":"1.0.0"}`:          "reserved",
		`{"name":"p"}`:                                 `version "" is not semver`,
		`{"name":"p","version":"4.2"}`:                 `version "4.2" is not semver (MAJOR.MINOR.PATCH, such as "4.2.0")`,
		`{"name":"p","version":4}`:                     "antler-pack.json",
		`not json`:                                     "antler-pack.json",
		`{"name":"p","version":"1.0.0"} {}`:            "antler-pack.json",
		`["name"]`:                                     "antler-pack.json",
		`{"name":"p","version":"1.0.0","requires":[]}`: "antler-pack.json",
	}
	for raw, want := range cases {
		_, err := ParseManifest([]byte(raw), "antler-pack.json")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error containing %q", raw, err, want)
		}
	}
}

func manifest(t *testing.T, antler, schema string) *Manifest {
	t.Helper()
	return &Manifest{Name: "example-pack", Version: "1.0.0", Requires: Requires{Antler: antler, Schema: schema}}
}

func TestRequiresAntler(t *testing.T) {
	schema := config.SchemaVersion{Major: 3, Minor: 0}
	for _, ok := range []string{">=2.0", ">=2.23.0", ">=2.23", ">=1.99.99", ""} {
		warnings, err := CheckRequires(manifest(t, ok, ""), "2.23.0", schema)
		if err != nil || len(warnings) != 0 {
			t.Errorf("requires.antler %q against 2.23.0: %v %v, want a pass", ok, warnings, err)
		}
	}
	for _, old := range []string{">=2.24", ">=3.0", ">=2.23.1"} {
		_, err := CheckRequires(manifest(t, old, ""), "2.23.0", schema)
		want := "pack example-pack needs antler " + old + "; this is 2.23.0 -- update antler"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("requires.antler %q: %v, want %q", old, err, want)
		}
	}
	for _, bad := range []string{"<3", ">=x", "~2.0", ">=2", "2.0", ">= 2.0", ">=02.0"} {
		_, err := CheckRequires(manifest(t, bad, ""), "2.23.0", schema)
		want := `requires.antler "` + bad + `": write it as ">=MAJOR.MINOR", such as ">=3.0"`
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("requires.antler %q: %v, want %q", bad, err, want)
		}
	}
}

func TestRequiresSchema(t *testing.T) {
	current := config.SchemaVersion{Major: 3, Minor: 0}
	for _, ok := range []string{"3.0", "2.0", ""} {
		warnings, err := CheckRequires(manifest(t, "", ok), "2.23.0", current)
		if err != nil || len(warnings) != 0 {
			t.Errorf("requires.schema %q: %v %v, want a clean pass", ok, warnings, err)
		}
	}

	warnings, err := CheckRequires(manifest(t, "", "3.1"), "2.23.0", current)
	want := "pack example-pack is written for profile schema 3.1 and this antler reads up to 3.0; keys it does not know will be ignored with a warning"
	if err != nil || len(warnings) != 1 || warnings[0] != want {
		t.Errorf("requires.schema 3.1: %q %v, want one warning %q", warnings, err, want)
	}

	_, err = CheckRequires(manifest(t, "", "4.0"), "2.23.0", current)
	if err == nil || !strings.Contains(err.Error(), "pack example-pack needs profile schema 4.0; this antler reads up to 3.0 -- update antler") {
		t.Errorf("requires.schema 4.0: %v", err)
	}

	_, err = CheckRequires(manifest(t, "", "3"), "2.23.0", current)
	if err == nil || !strings.Contains(err.Error(), `schema "3" is not a version; write it as "major.minor"`) {
		t.Errorf("requires.schema 3: %v, want config.ParseSchemaVersion's own refusal", err)
	}
}
