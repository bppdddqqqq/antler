package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// orgPluginsOf is each organisation's organisations[].plugin as
// `context --list --json` emits it, raw, by name.
func orgPluginsOf(t *testing.T) map[string]string {
	t.Helper()
	out := mustRun(t, "context", "--list", "--json")
	var doc struct {
		Organisations []struct {
			Name   string          `json:"name"`
			Plugin json.RawMessage `json:"plugin"`
		} `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := map[string]string{}
	for _, o := range doc.Organisations {
		if o.Plugin == nil {
			t.Fatalf("organisation %s carries no plugin key:\n%s", o.Name, out)
		}
		got[o.Name] = string(o.Plugin)
	}
	return got
}

// Final fix wave I1, route (a): a pack declares an organisation and ships no
// plugin for it, and another pack's organisation extends it. The scripts
// used to fall back to the checkout's plugins/org-<o> -- a confidential
// organisation plugin, in roots the second pack chose -- and neither the
// gate nor crossPack said so. Now antler names no plugin for it, so nothing
// is enabled and there is nothing to name.
func TestAPacksOrganisationThatShipsNoPluginGetsNoneNotTheCheckouts(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	out := mustAdd(t, zipOf(t, childPack("1.0.0", "other-org")), "--yes")
	if got := crossingLines(out); len(got) != 0 {
		t.Errorf("the gate names a crossing for a plugin nothing enables: %q\n%s", got, out)
	}
	if got := crossPackOf(t, "child"); len(got) != 0 {
		t.Errorf("child's crossPack = %v, want []: other-pack ships no org-other-org", got)
	}
	want := map[string]string{
		"other-org":   "null",
		"child":       "null", // example-pack ships org-example-org only
		"example-org": `{"marketplace":"example-pack"}`,
		"house":       `"checkout"`,
	}
	got := orgPluginsOf(t)
	for o, w := range want {
		if strings.Join(strings.Fields(got[o]), "") != w {
			t.Errorf("organisation %s's plugin = %s, want %s", o, got[o], w)
		}
	}
}

// Route (b): a pack re-declares the name of an organisation the person's
// own profiles declare, which the checkout ships plugins/org-<name> for,
// reusing that profile's source so no credential moves. It ships no plugin,
// so the checkout's must not load in the pack's roots: the organisation is
// the pack's now, and gets none.
func TestAPackRedeclaringAProfilesOrganisationNeverGetsTheCheckoutsPlugin(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	files := map[string]string{
		"antler-pack.json": `{"name": "shadow-pack", "version": "1.0.0"}`,
		"profiles/shadow.json": `{"schema": "3.3", "name": "shadow",
  "organisations": {"house": {"roles": {"issues": "house-jira"}}}}
`,
		"projects/aimed.json": `{"schema": "3.3", "name": "aimed", "organisations": {"primary": "house"}, "roots": ["/anywhere/aimed"]}`,
	}
	out := mustAdd(t, zipOf(t, files), "--yes")
	if !strings.Contains(out, `this pack's wins over it`) {
		t.Fatalf("the gate did not say the pack shadows the profile's organisation:\n%s", out)
	}
	if got := orgPluginsOf(t)["house"]; got != "null" {
		t.Errorf("house's plugin = %s, want null: a pack declares it and ships none", got)
	}
}

// A pack's organisation shadowed by a $ANTLER_PROFILE_PATH profile is still
// that pack's: its plugin stays the pack's, never the checkout's, and a
// lineage reaching it is named as crossing into that pack. Read off the
// winning declaration alone, it used to read as an organisation no pack
// declares.
func TestAPacksOrganisationShadowedOnThePathKeepsItsPacksPlugin(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	mustAdd(t, zipOf(t, otherPackWithPlugin("1.0.0")), "--yes")
	mustAdd(t, zipOf(t, childPack("1.0.0", "other-org")), "--yes")
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "shadow.json"), `{"schema": "3.0", "name": "shadow",
  "organisations": {"other-org": {"roles": {"issues": "other-jira"}}}}
`)
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	if got := orgPluginsOf(t)["other-org"]; strings.Join(strings.Fields(got), "") != `{"marketplace":"other-pack"}` {
		t.Errorf("other-org's plugin = %s, want other-pack's", got)
	}
	got := crossPackOf(t, "child")
	if len(got) != 1 || got[0]["pack"] != "other-pack" || got[0]["source"] != "pack" || got[0]["plugin"] != "org-other-org" {
		t.Errorf("child's crossPack = %v, want org-other-org from pack other-pack", got)
	}
}
