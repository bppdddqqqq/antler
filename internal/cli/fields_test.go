package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The server map is keyed lowercased WITH SPACES; the config override map that
// jira.Fields.ID consults is keyed with UNDERSCORES (internal/jira/fields.go:66).
// An export emitting the server form validates, merges cleanly, and then never
// matches a lookup -- a mapping that silently does nothing. This is the one
// thing in the command that can be wrong without any error.
func TestFragmentUsesTheUnderscoreKeyForm(t *testing.T) {
	got := fragmentFrom(map[string]string{
		"acceptance criteria": "customfield_11001",
		"sprint":              "customfield_11002",
	}, "acme", "acme-fields")

	fields := got.Organisations["acme"].Defaults.Jira.Fields
	if _, ok := fields["acceptance_criteria"]; !ok {
		t.Errorf("key was not underscored: %v", fields)
	}
	for k := range fields {
		if strings.Contains(k, " ") {
			t.Errorf("key %q still contains a space", k)
		}
	}
}

// Custom fields only, by decision 2 of the spec. A system field resolves by its
// own name on every deployment and was never per-deployment; exporting one
// invites somebody to pin an id that did not need pinning.
func TestFragmentKeepsOnlyCustomFields(t *testing.T) {
	got := fragmentFrom(map[string]string{
		"summary":   "summary",
		"status":    "status",
		"my thing":  "customfield_11003",
		"issuetype": "issuetype",
	}, "acme", "acme-fields")

	fields := got.Organisations["acme"].Defaults.Jira.Fields
	if len(fields) != 1 {
		t.Fatalf("want exactly the custom field, got %v", fields)
	}
	if fields["my_thing"] != "customfield_11003" {
		t.Errorf("wrong mapping: %v", fields)
	}
}

// Two distinct server names can underscore-collide -- "a b" and "a_b" both
// become the key "a_b" -- and fragmentFrom used to visit a Go map in its
// randomised iteration order, so which id survived varied from run to run
// against the very same deployment. Visiting server names sorted makes the
// outcome deterministic: "a b" < "a_b" lexicographically (a space sorts
// before an underscore), so "a b" is written first and "a_b" -- already in
// its final form -- is written second and wins. This test pins that outcome
// so a regression to map order shows up as a flake here, not as a silently
// wrong mapping on someone's export.
func TestFragmentCollisionIsDeterministic(t *testing.T) {
	for i := 0; i < 20; i++ {
		got := fragmentFrom(map[string]string{
			"a b": "customfield_11010",
			"a_b": "customfield_11020",
		}, "acme", "acme-fields")
		fields := got.Organisations["acme"].Defaults.Jira.Fields
		if len(fields) != 1 {
			t.Fatalf("want exactly one collided key, got %v", fields)
		}
		if fields["a_b"] != "customfield_11020" {
			t.Fatalf("run %d: collision winner changed: got %v", i, fields)
		}
	}
}

// The document has to be a schema-2 profile, because that is the whole reason
// it needs no new loader: import drops it on the search path and #35's
// discovery reads it.
func TestFragmentIsASchemaTwoProfileDocument(t *testing.T) {
	raw, err := json.Marshal(fragmentFrom(
		map[string]string{"a thing": "customfield_11004"}, "acme", "acme-fields"))
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Schema        int `json:"schema"`
		Name          string
		Organisations map[string]struct {
			Defaults struct {
				Jira struct {
					Fields map[string]string
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Schema != 2 {
		t.Errorf("schema %d, want 2", back.Schema)
	}
	if back.Name != "acme-fields" {
		t.Errorf("name %q", back.Name)
	}
	if back.Organisations["acme"].Defaults.Jira.Fields["a_thing"] != "customfield_11004" {
		t.Errorf("the mapping did not survive a round trip: %s", raw)
	}
}

// With nothing resolved there is no organisation to write the block under, so
// the command refuses instead of inventing one. runContext already handles the
// same state the same way, and points at the same next command.
//
// Clearing ANTLER_PROJECT is what reaches that state: TestMain installs two
// suite organisations (house and house-cloud), so with nothing selected the
// catalog is ambiguous and env.Cfg.Resolution stays nil. The acme profile
// below adds more candidates; it does not depend on there being exactly
// these, only on there never being one alone -- with a sole organisation,
// Catalog.Resolve's rule 7 would pick it and the command would go on to make
// a real network call instead.
//
// The assertion below deliberately checks for "no name to write the block
// under" rather than just "antler context --list": that second phrase is also
// what internal/cli/roles.go:30 prints for the SAME ResolutionErr once
// env.jiraClient() is reached, so a test that only grepped for it would keep
// passing even with runFieldsExport's own org check deleted outright -- it
// would just be exercising roles.go's refusal instead of this command's. The
// phrase asserted here exists only in runFieldsExport.
func TestExportRefusesWhenNothingResolved(t *testing.T) {
	// Nothing resolving is the subject, so the organisation TestMain names for
	// the rest of the package is cleared here.
	t.Setenv("ANTLER_PROJECT", "")
	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	awayFromAnyMarker(t)

	out, errb, code := runAntler(t, "fields", "export", "--org", "")
	if code == 0 {
		t.Fatalf("exit 0, want a refusal\nstdout: %s", out)
	}
	if !strings.Contains(errb, "no name to write the block under") {
		t.Errorf("the refusal is not this command's own -- want the org-check message:\n%s", errb)
	}
	if !strings.Contains(errb, "--org") {
		t.Errorf("the refusal does not name the flag that would fix it:\n%s", errb)
	}
}

// Import validates before it writes. Each of these refusals exists because the
// alternative is a file that lands, merges, and does nothing an operator can
// see -- the same silent-orphan failure mode the anchor code exists to prevent.
func TestValidateFragmentRefusals(t *testing.T) {
	known := map[string]bool{"acme": true}

	for _, tc := range []struct {
		name string
		doc  string
		want string
	}{
		{
			"a value that is not a custom field id",
			`{"schema":2,"name":"x","organisations":{"acme":{"defaults":{"jira":{"fields":{"summary":"summary"}}}}}}`,
			"summary",
		},
		{
			"an empty value",
			`{"schema":2,"name":"x","organisations":{"acme":{"defaults":{"jira":{"fields":{"a_thing":""}}}}}}`,
			"a_thing",
		},
		{
			"an organisation nothing declares",
			`{"schema":2,"name":"x","organisations":{"nope":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"nope",
		},
		{
			"a fragment that also sets something else",
			`{"schema":2,"name":"x","sources":{"s":{"kind":"jira","host":"h"}},"organisations":{"acme":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"sources",
		},
		{
			"the wrong schema",
			`{"schema":1,"name":"x","organisations":{"acme":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"schema",
		},
		{
			"no name to file it under",
			`{"schema":2,"organisations":{"acme":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"name",
		},
		{
			"a name that escapes the profile directory",
			`{"schema":2,"name":"../../../.config/antler/config","organisations":{"acme":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"name",
		},
		{
			"a name with a bare separator that would stay inside the directory",
			`{"schema":2,"name":"sub/x","organisations":{"acme":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"name",
		},
		{
			"a name with a newline in it",
			`{"schema":2,"name":"x\ny","organisations":{"acme":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"name",
		},
		{
			"a name with a NUL in it",
			`{"schema":2,"name":"x\u0000y","organisations":{"acme":{"defaults":{"jira":{"fields":{"a":"customfield_1"}}}}}}`,
			"name",
		},
		{
			"an empty mapping key",
			`{"schema":2,"name":"x","organisations":{"acme":{"defaults":{"jira":{"fields":{"":"customfield_1"}}}}}}`,
			"empty",
		},
		{
			"an uppercase mapping key, which jira.Fields.ID lowercases before it ever looks at an override",
			`{"schema":2,"name":"x","organisations":{"acme":{"defaults":{"jira":{"fields":{"Some_Field":"customfield_1"}}}}}}`,
			"Some_Field",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateFragment([]byte(tc.doc), known)
			if err == nil {
				t.Fatalf("accepted: %s", tc.doc)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the refusal does not name %q:\n%v", tc.want, err)
			}
		})
	}
}

func TestValidateFragmentAcceptsAGoodOne(t *testing.T) {
	doc := `{"schema":2,"name":"acme-fields","organisations":{"acme":{"defaults":{"jira":{"fields":{"a_thing":"customfield_11005"}}}}}}`
	got, err := validateFragment([]byte(doc), map[string]bool{"acme": true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Organisations["acme"].Defaults.Jira.Fields["a_thing"] != "customfield_11005" {
		t.Errorf("lost the mapping: %+v", got)
	}
}

// The file lands on the profile search path under the document's own name, so
// the next antler run discovers it with no further step. --force is required to
// replace one, matching antler context --init.
func TestImportWritesOntoTheProfileSearchPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	// The organisation the fragment names has to be installed, as it would
	// be on a real machine; nothing is embedded to declare it (#258).
	if err := installSuiteProfiles(filepath.Join(home, "antler", "profiles")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	// Pinned so a developer or CI environment with ANTLER_PROFILE_PATH already
	// set cannot inject extra profiles onto the search path this test relies
	// on being exactly {home}/antler/profiles.
	t.Setenv("ANTLER_PROFILE_PATH", "")

	src := filepath.Join(t.TempDir(), "frag.json")
	doc := `{"schema":2,"name":"house-fields","organisations":{"house":{"defaults":{"jira":{"fields":{"a_thing":"customfield_11006"}}}}}}`
	if err := os.WriteFile(src, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	out, errb, code := runAntler(t, "fields", "import", src)
	if code != 0 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errb)
	}
	landed := filepath.Join(home, "antler", "profiles", "house-fields.json")
	if _, err := os.Stat(landed); err != nil {
		t.Fatalf("nothing at %s: %v", landed, err)
	}

	// Second import, no --force: refused, and the existing file is untouched.
	_, errb, code = runAntler(t, "fields", "import", src)
	if code == 0 {
		t.Error("a second import overwrote without --force")
	}
	if !strings.Contains(errb, "--force") {
		t.Errorf("the refusal does not name the flag that would allow it:\n%s", errb)
	}
}

// TestImportWritesOntoTheProfileSearchPath proves only that the file landed.
// The consumer is pkg/config's Discover -> parseDocument, and a broken
// profile on the search path fails the WHOLE run, not just this command --
// so a drift between the shape runFieldsImport writes and the shape the
// loader accepts would brick every subsequent antler invocation while that test
// stayed green. This proves the landed file is actually read back in on the
// next invocation, folded into the resolved organisation, and that the name
// the fragment mapped resolves to the id it named -- not merely that
// something is sitting on disk under the right name.
func TestImportedFragmentActuallyResolves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	// The organisation the fragment names has to be installed, as it would
	// be on a real machine; nothing is embedded to declare it (#258).
	if err := installSuiteProfiles(filepath.Join(home, "antler", "profiles")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	// Pinned for the same reason as TestImportWritesOntoTheProfileSearchPath:
	// an ambient ANTLER_PROFILE_PATH would inject extra profiles and could make
	// resolution ambiguous, failing this test for a reason unrelated to the
	// code under test.
	t.Setenv("ANTLER_PROFILE_PATH", "")

	src := filepath.Join(t.TempDir(), "frag.json")
	doc := `{"schema":2,"name":"house-fields","organisations":{"house":{"defaults":{"jira":{"fields":{"a_thing":"customfield_11006"}}}}}}`
	if err := os.WriteFile(src, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errb, code := runAntler(t, "fields", "import", src); code != 0 {
		t.Fatalf("import itself failed: %s", errb)
	}

	// A fresh process would re-discover every profile from scratch; a fresh
	// ExecuteTTY call is the closest thing to that available in-process, and
	// exercises the exact path config.Assemble -> Discover -> parseDocument
	// runs on every real invocation. If the landed fragment could not be
	// parsed, config.Assemble would fail before this command even started
	// (internal/cli/root.go's ExecuteTTY prints "antler: <err>" and exits 1 for
	// every command, not only this one), so a non-zero exit here is the
	// "bricked every invocation" failure this test exists to catch.
	out, errb, code := runAntler(t, "config", "--json")
	if code != 0 {
		t.Fatalf("a later command could not even start after the import: exit %d\n%s", code, errb)
	}

	var got struct {
		Effective struct {
			Jira struct {
				Fields map[string]string `json:"fields"`
			} `json:"jira"`
		} `json:"effective"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("antler config --json did not parse: %v\n%s", err, out)
	}
	if got.Effective.Jira.Fields["a_thing"] != "customfield_11006" {
		t.Errorf("the imported mapping did not resolve: %+v\nfull output: %s", got.Effective.Jira.Fields, out)
	}
}

// Config layers merge one level deep, so a jira.fields block in the user's
// own config file -- more specific than any profile -- replaces an imported
// fragment's whole field map rather than merging into it. import cannot
// prevent that (fixing it is a config.Effective change, not this command's),
// but it can and does warn: this proves the warning fires, names the config
// file and the shadowing key, and that the shadowing it warns about is real,
// not just a message that reads well.
func TestImportWarnsWhenTheUserConfigShadowsFields(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	// The organisation the fragment names has to be installed, as it would
	// be on a real machine; nothing is embedded to declare it (#258).
	if err := installSuiteProfiles(filepath.Join(home, "antler", "profiles")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", "")

	configPath := filepath.Join(t.TempDir(), "config.json")
	userConfig := `{"jira":{"fields":{"a_thing":"customfield_99999"}}}`
	if err := os.WriteFile(configPath, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", configPath)

	src := filepath.Join(t.TempDir(), "frag.json")
	doc := `{"schema":2,"name":"house-fields","organisations":{"house":{"defaults":{"jira":{"fields":{"a_thing":"customfield_11006"}}}}}}`
	if err := os.WriteFile(src, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	_, errb, code := runAntler(t, "fields", "import", src)
	if code != 0 {
		t.Fatalf("import itself failed: %s", errb)
	}
	if !strings.Contains(errb, configPath) {
		t.Errorf("the warning does not name the shadowing config file:\n%s", errb)
	}
	if !strings.Contains(errb, "a_thing") {
		t.Errorf("the warning does not name the shadowing key:\n%s", errb)
	}

	out, errb, code := runAntler(t, "config", "--json")
	if code != 0 {
		t.Fatalf("a later command could not even start after the import: exit %d\n%s", code, errb)
	}
	var got struct {
		Effective struct {
			Jira struct {
				Fields map[string]string `json:"fields"`
			} `json:"jira"`
		} `json:"effective"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("antler config --json did not parse: %v\n%s", err, out)
	}
	// The warning is about a real effect, not a hypothetical one: the user
	// config's own value survives, and the import that just reported success
	// resolves nowhere.
	if got.Effective.Jira.Fields["a_thing"] != "customfield_99999" {
		t.Errorf("the user config's value did not win as the warning says it would: %+v",
			got.Effective.Jira.Fields)
	}
}
