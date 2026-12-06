package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func defaultOrganisation(t *testing.T) (string, bool) {
	t.Helper()
	out, _, code := runAntler(t, "config", "get", "defaultOrganisation")
	if code != 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &s); err != nil {
		t.Fatalf("defaultOrganisation is %q", out)
	}
	return s, true
}

// The anti-goal: removing the default never chooses its successor for the
// person.
func TestSetupRemoveRefusesTheDefaultWithoutASuccessor(t *testing.T) {
	profiles, _, _ := setupHome(t)
	mustAntler(t, "setup", "add", "acme", "--github", "--yes")
	mustAntler(t, "setup", "add", "other", "--gitlab", "gitlab.com", "--yes")
	path := filepath.Join(profiles, "acme.json")

	_, errb, code := runAntler(t, "setup", "remove", "acme", "--yes")
	if code == 0 || !strings.Contains(errb, "acme is the default workspace; say what replaces it with --default <other> or --no-default") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("the profile went anyway")
	}

	out := mustAntler(t, "setup", "remove", "acme", "--no-default", "--yes")
	if !strings.Contains(out, "removed ") || !strings.Contains(out, "removed defaultOrganisation from ") {
		t.Errorf("stdout:\n%s", out)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the profile is still there")
	}
	if d, ok := defaultOrganisation(t); ok {
		t.Fatalf("defaultOrganisation is still %q", d)
	}

	mustAntler(t, "setup", "add", "acme", "--github", "--default", "--yes")
	mustAntler(t, "setup", "remove", "acme", "--default", "other", "--yes")
	if d, _ := defaultOrganisation(t); d != "other" {
		t.Fatalf("defaultOrganisation is %q, want other", d)
	}

	// The successor must outlive the removal and be installed.
	mustAntler(t, "setup", "add", "third", "--github", "--yes")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"setup", "remove", "third", "--default", "third", "--yes"}, "goes with it"},
		{[]string{"setup", "remove", "third", "--default", "nosuch", "--yes"}, `no organisation "nosuch" is installed`},
		{[]string{"setup", "remove", "third", "--default", "x", "--no-default", "--yes"}, "not allowed with argument"},
	} {
		if _, errb, code := runAntler(t, c.args...); code == 0 || !strings.Contains(errb, c.want) {
			t.Errorf("%v: exit %d %s", c.args, code, errb)
		}
	}
}

// It never deletes a credential as a by-product (the anti-goal): the token
// stays, and the step that removes it is named.
func TestSetupRemoveKeepsTheTokenAndSaysSo(t *testing.T) {
	_, _, store := setupHome(t)
	if err := store.Put("acme-atlassian-net", transport.Credential{Token: "NOTAREALTOKEN", Account: "a@example.com",
		Kind: transport.KindBasic, Host: "https://acme.atlassian.net"}); err != nil {
		t.Fatal(err)
	}
	mustAntler(t, "setup", "add", "acme", "--jira", "acme.atlassian.net", "--confluence", "acme.atlassian.net",
		"--deployment", "cloud", "--yes")
	out := mustAntler(t, "setup", "remove", "acme", "--no-default", "--yes")
	if !strings.Contains(out, "still in the vault: acme-atlassian-net; remove it with antler auth remove acme-atlassian-net") {
		t.Errorf("stdout:\n%s", out)
	}
	if n := strings.Count(out, "still in the vault"); n != 1 {
		t.Errorf("%d vault lines for one shared key:\n%s", n, out)
	}
	v, ok := store.(vaultStore)
	if !ok {
		t.Fatal("the in-memory store is not a vault")
	}
	if host, held := vaultHolds(v, "acme-atlassian-net"); !held || host != "https://acme.atlassian.net" {
		t.Fatalf("after the removal the vault holds %v at %q", held, host)
	}
}

// A key another installed source still uses is not named: removing it would
// break that source.
func TestSetupRemoveNamesOnlyAKeyNothingElseUses(t *testing.T) {
	_, _, store := setupHome(t)
	if err := store.Put("api-github-com", transport.Credential{Token: "NOTAREALTOKEN", Host: "https://api.github.com"}); err != nil {
		t.Fatal(err)
	}
	mustAntler(t, "setup", "add", "acme", "--github", "--yes")
	mustAntler(t, "setup", "add", "other", "--github", "--yes")
	out := mustAntler(t, "setup", "remove", "other", "--yes")
	if strings.Contains(out, "still in the vault") {
		t.Errorf("named a key acme still uses:\n%s", out)
	}
}

func TestSetupRemoveRefusesAPacksProfile(t *testing.T) {
	profiles, configPath, _ := setupHome(t)
	xdg := filepath.Dir(filepath.Dir(profiles))
	pack := filepath.Join(xdg, "antler", "packs", "p")
	writeProfile(t, pack, "antler-pack.json", `{"name": "p", "version": "1.0.0"}`)
	writeProfile(t, filepath.Join(pack, "profiles"), "x.json", `{"schema":"3.7","name":"x",
	  "sources":{"x-jira":{"kind":"jira","host":"jira.x.example.invalid","credentialKey":"x-pat"}},
	  "organisations":{"x":{"roles":{"issues":"x-jira"}}}}`)
	before := snapshot(t, xdg, filepath.Dir(configPath))
	_, errb, code := runAntler(t, "setup", "remove", "x", "--yes")
	if code == 0 || !strings.Contains(errb, "remove the pack with antler pack remove p") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	sameFiles(t, before, snapshot(t, xdg, filepath.Dir(configPath)))
}

// D8: remove reaches any profile in the person's directory, one setup could
// never edit included.
func TestSetupRemoveTakesAProfileSetupCannotEdit(t *testing.T) {
	profiles, _, _ := setupHome(t)
	src := filepath.Join(t.TempDir(), "two.json")
	if err := os.WriteFile(src, []byte(`{"schema":"3.7","name":"two",
	  "sources":{"two-jira":{"kind":"jira","host":"jira.two.example.invalid","credentialKey":"two-pat","requestsPerSecond":2}},
	  "organisations":{"two":{"roles":{"issues":"two-jira"}},"second":{"roles":{"issues":"two-jira"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mustAntler(t, "profile", "import", src)
	out := mustAntler(t, "setup", "remove", "two", "--yes")
	for _, want := range []string{"SETUP REMOVE two", "  remove  ", "jira  jira.two.example.invalid  unpinned  as two-jira, credential two-pat",
		"second: issues two-jira", "two: issues two-jira"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(profiles, "two.json")); err == nil {
		t.Fatal("still there")
	}
}

func TestSetupDefaultSetsOnlyThatKey(t *testing.T) {
	_, configPath, _ := setupHome(t)
	mustAntler(t, "setup", "add", "acme", "--github", "--yes")
	mustAntler(t, "setup", "add", "other", "--gitlab", "gitlab.com", "--yes")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range []struct {
		key   string
		value string
	}{{"tui", `{"mouse": true}`}, {"reviewers", `{}`}} {
		if raw, err = config.SetKey(raw, []string{kv.key}, json.RawMessage(kv.value)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mustAntler(t, "setup", "default", "other", "--yes")
	after, _ := os.ReadFile(configPath)
	if d, _ := defaultOrganisation(t); d != "other" {
		t.Fatalf("defaultOrganisation is %q", d)
	}
	withoutBefore, _, _ := config.UnsetKey(raw, []string{"defaultOrganisation"})
	withoutAfter, _, _ := config.UnsetKey(after, []string{"defaultOrganisation"})
	if string(withoutBefore) != string(withoutAfter) {
		t.Errorf("more than defaultOrganisation changed:\n%s\nwas\n%s", after, raw)
	}
	if !strings.Contains(string(after), `"tui": {`) || !strings.Contains(string(after), `"reviewers": {}`) {
		t.Errorf("config.json:\n%s", after)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"setup", "default", "nosuch", "--yes"}, `no organisation "nosuch" is installed`},
		{[]string{"setup", "default", "other", "--yes"}, "nothing to change: other is already the default"},
	} {
		_, errb, _ := runAntler(t, c.args...)
		if !strings.Contains(errb, c.want) {
			t.Errorf("%v: %s", c.args, errb)
		}
	}
	// A dry run shows the key and writes nothing.
	out := mustAntler(t, "setup", "default", "acme", "--dry-run")
	if !strings.Contains(out, `defaultOrganisation = "acme"`) || !strings.Contains(out, "[dry-run] nothing was changed.") {
		t.Errorf("stdout:\n%s", out)
	}
	if d, _ := defaultOrganisation(t); d != "other" {
		t.Fatalf("a dry run moved the default to %q", d)
	}
}

// A9: defaultProject outranks defaultOrganisation, so setting the default
// workspace while it is set says so.
func TestSetupDefaultWarnsAboutDefaultProject(t *testing.T) {
	_, configPath, _ := setupHome(t)
	mustAntler(t, "setup", "add", "acme", "--github", "--yes")
	raw, _ := os.ReadFile(configPath)
	raw, err := config.SetKey(raw, []string{"defaultProject"}, json.RawMessage(`"elsewhere"`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mustAntler(t, "setup", "add", "other", "--github", "--yes")
	out := mustAntler(t, "setup", "default", "other", "--yes")
	if !strings.Contains(out, `defaultProject "elsewhere" is set and selects before defaultOrganisation; unset it with antler config unset defaultProject`) {
		t.Errorf("stdout:\n%s", out)
	}
	after, _ := os.ReadFile(configPath)
	if !strings.Contains(string(after), `"defaultProject": "elsewhere"`) {
		t.Error("defaultProject was touched")
	}
}
