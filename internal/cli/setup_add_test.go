package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// memoryVault swaps the store every command opens for an in-memory vault
// under a temporary directory, so a whole command run through runAntler never
// reaches the person's own vault or the OS credential store (precedent:
// credential_binding_test.go).
func memoryVault(t *testing.T) secret.Store {
	t.Helper()
	t.Setenv("ANTLER_VAULT", filepath.Join(t.TempDir(), "credentials.enc"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	store := secret.OpenInMemory(filepath.Join(t.TempDir(), "credentials.enc"))
	prev := openStore
	openStore = func() secret.Store { return store }
	t.Cleanup(func() { openStore = prev })
	return store
}

// setupHome is profileHome with a config.json the test can read back, and
// the vault in memory.
func setupHome(t *testing.T) (profiles, configPath string, store secret.Store) {
	t.Helper()
	profiles = profileHome(t)
	configPath = filepath.Join(t.TempDir(), "config.json")
	t.Setenv("ANTLER_CONFIG", configPath)
	return profiles, configPath, memoryVault(t)
}

// snapshot is every file under the given roots, path to bytes.
func snapshot(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				raw, _ := os.ReadFile(p)
				out[p] = string(raw)
			}
			return nil
		})
	}
	return out
}

func sameFiles(t *testing.T, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Errorf("%d files before, %d after", len(before), len(after))
	}
	for p, b := range before {
		if after[p] != b {
			t.Errorf("%s changed", p)
		}
	}
}

func TestSetupAddWritesAProfileAndTheFirstDefault(t *testing.T) {
	profiles, configPath, _ := setupHome(t)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	err := runOn(env, setupAddRegistration(), "add", "acme",
		"--jira", "https://example.atlassian.net/browse/KEY-1", "--confluence", "example.atlassian.net",
		"--project", "ACME", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	path := filepath.Join(profiles, "acme.json")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	d, err := config.ParseProfile(raw, path)
	if err != nil {
		t.Fatal(err)
	}
	if d.Sources["acme-jira"].Contract != "jira-cloud" || d.Sources["acme-confluence"].Contract != "confluence-cloud" {
		t.Errorf("contracts: %+v", d.Sources)
	}
	if _, err := setup.Editable(raw); err != nil {
		t.Errorf("not editable: %v", err)
	}
	out, errb, code := runAntler(t, "config", "get", "defaultOrganisation")
	if code != 0 || !strings.Contains(out, `"acme"`) {
		t.Fatalf("config get: exit %d %q %q", code, out, errb)
	}
	cfg, _ := os.ReadFile(configPath)
	if !strings.Contains(string(cfg), `"defaultOrganisation"`) {
		t.Errorf("config.json:\n%s", cfg)
	}
	stdout := stdoutOf(env)
	if n := strings.Count(stdout, "next: antler auth add acme-jira --account <email>"); n != 1 {
		t.Errorf("%d next lines for the one shared key:\n%s", n, stdout)
	}
	if strings.Contains(stdout, "antler auth add acme-confluence") {
		t.Errorf("a second next line for a key already named:\n%s", stdout)
	}
	for _, want := range []string{"SETUP ADD acme", `(new profile "acme")`, "wrote ", `set defaultOrganisation = "acme" in `,
		"jira  example.atlassian.net  jira-cloud  as acme-jira, credential example-atlassian-net"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
}

func TestSetupAddDryRunWritesNothing(t *testing.T) {
	profiles, configPath, _ := setupHome(t)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	err := runOn(env, setupAddRegistration(), "add", "acme",
		"--jira", "https://example.atlassian.net/browse/KEY-1", "--confluence", "example.atlassian.net",
		"--project", "ACME", "--dry-run")
	if err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	out := stdoutOf(env)
	for _, want := range []string{"SETUP ADD acme", `defaultOrganisation = "acme"`, "[dry-run] nothing was changed."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	for _, p := range []string{filepath.Join(profiles, "acme.json"), configPath, profiles} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s exists after a dry run", p)
		}
	}
}

// Amendment 13's other doors: the write guard approves every --dry-run
// outright, and the write queue previews a queued setup add with one, at
// queue time and with nobody asked. So a dry run without a terminal asks no
// server anything -- every address flag, an Atlassian Cloud address included
// -- and says when the deployment is decided instead.
func TestADryRunWithoutATerminalAsksNoServer(t *testing.T) {
	for _, c := range []struct {
		name    string
		args    []string
		pending string // the product whose deployment the write decides; "" for a code host
	}{
		{"jira", []string{"--jira", "jira.acme.example.invalid"}, "Jira"},
		{"jira on a cloud address", []string{"--jira", "https://acme.atlassian.net/browse/KEY-1"}, "Jira"},
		{"confluence", []string{"--confluence", "wiki.acme.example.invalid"}, "Confluence"},
		{"gitlab", []string{"--gitlab", "gitlab.acme.example.invalid"}, ""},
		{"bitbucket", []string{"--bitbucket", "bitbucket.acme.example.invalid"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			profiles, _, _ := setupHome(t)
			srv := detectServer(t, map[[2]string]httpAnswer{}) // any request fails the test
			env := workspaceEnv(t, srv)
			err := runOn(env, setupAddRegistration(), append(append([]string{"add", "acme"}, c.args...), "--dry-run")...)
			if err != nil {
				t.Fatalf("%v\n%s", err, stdoutOf(env))
			}
			if n := len(srv.Seen()); n != 0 {
				t.Fatalf("a dry run without a terminal sent %d requests", n)
			}
			out := stdoutOf(env)
			if !strings.Contains(out, "[dry-run] nothing was changed.") {
				t.Errorf("stdout:\n%s", out)
			}
			if c.pending != "" {
				for _, want := range []string{
					c.pending + " at ", "the deployment is detected when this is written",
					"--deployment cloud or --deployment dc says it now", "detected when written  as acme-",
				} {
					if !strings.Contains(out, want) {
						t.Errorf("stdout lacks %q:\n%s", want, out)
					}
				}
			}
			if _, err := os.Stat(filepath.Join(profiles, "acme.json")); err == nil {
				t.Error("a dry run wrote the profile")
			}
		})
	}
}

// The same for setup edit, and the two sides of the rule: --deployment
// decides it with no request either way, and at a terminal -- a person typed
// the dry run -- detection still asks.
func TestSetupEditDryRunWithoutATerminalAsksNoServer(t *testing.T) {
	setupHome(t)
	mustAntler(t, "profile", "import", examplePath("github.json"))
	srv := detectServer(t, map[[2]string]httpAnswer{})
	env := workspaceEnv(t, srv)
	if err := runOn(env, setupEditRegistration(), "edit", "github", "--jira", "jira.acme.example.invalid", "--dry-run"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	if n := len(srv.Seen()); n != 0 {
		t.Fatalf("sent %d requests", n)
	}
	if out := stdoutOf(env); !strings.Contains(out, "Jira at jira.acme.example.invalid: the deployment is detected when this is written") {
		t.Errorf("stdout:\n%s", out)
	}
	env = workspaceEnv(t, srv)
	if err := runOn(env, setupEditRegistration(), "edit", "github", "--jira", "jira.acme.example.invalid",
		"--deployment", "dc", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if out := stdoutOf(env); !strings.Contains(out, "jira-dc-11") || strings.Contains(out, "detected when") {
		t.Errorf("--deployment did not decide it:\n%s", out)
	}

	cloud := detectServer(t, fixtureAnswers(t))
	env = workspaceEnv(t, cloud)
	env.StdinIsTTY = true
	if err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "example.atlassian.net", "--dry-run"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	if len(cloud.Seen()) == 0 || !strings.Contains(stdoutOf(env), "jira-cloud") {
		t.Errorf("a person's dry run at a terminal did not detect:\n%s", stdoutOf(env))
	}
}

// M4: the dry run an agent shows the person carries the step that follows
// the write -- the token is theirs -- marked as following it, not as done.
func TestADryRunSaysWhatWouldFollowTheWrite(t *testing.T) {
	setupHome(t)
	out := mustAntler(t, "setup", "add", "acme", "--jira", "acme.atlassian.net", "--deployment", "cloud", "--dry-run")
	want := "  [dry-run] nothing was changed.\n  [dry-run] after the write: next: antler auth add acme-jira --account <email>\n"
	if !strings.Contains(out, want) {
		t.Errorf("stdout lacks %q:\n%s", want, out)
	}
}

// M13 (W7): the flag commands' output opens on the summary's title. The
// blank line before it was write.Confirm's, which separates a summary from
// what a shared write printed before it; a setup command prints nothing
// before its summary, so there it opened the output on an empty line.
func TestSetupOutputOpensOnTheSummary(t *testing.T) {
	setupHome(t)
	for _, args := range [][]string{
		{"setup", "add", "acme", "--github", "--dry-run"},
		{"setup", "add", "acme", "--jira", "acme.atlassian.net", "--deployment", "cloud", "--dry-run"},
		{"setup", "add", "acme", "--github", "--yes"},
		{"setup", "add", "other", "--gitlab", "gitlab.com", "--yes"},
		{"setup", "default", "other", "--yes"},
		{"setup", "remove", "acme", "--yes"},
	} {
		out := mustAntler(t, args...)
		if !strings.HasPrefix(out, "SETUP ") {
			t.Errorf("%v opens with %q", args, out[:min(len(out), 20)])
		}
	}
}

// Review Focus 1: an agent without a terminal and without --yes writes
// nothing, and is told why.
func TestSetupAddWithoutATerminalOrYesWritesNothing(t *testing.T) {
	profiles, configPath, _ := setupHome(t)
	_, errb, code := runAntler(t, "setup", "add", "acme", "--github")
	if code == 0 || !strings.Contains(errb, "refusing to write without confirmation") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	for _, p := range []string{filepath.Join(profiles, "acme.json"), configPath} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s exists", p)
		}
	}
	// And it is refused before detection asks anybody's server: a write
	// certain to be refused sends nothing first.
	srv := detectServer(t, fixtureAnswers(t))
	env := workspaceEnv(t, srv)
	if err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "example.atlassian.net"); !errors.Is(err, write.ErrNoConfirmation) {
		t.Fatalf("err = %v", err)
	}
	if n := len(srv.Seen()); n != 0 {
		t.Fatalf("%d requests were sent before the refusal", n)
	}
}

// Review Focus 3: a name any installed document already uses is refused,
// naming the file, never suffixed, and every file stays as it was.
func TestSetupAddRefusesANameAlreadyInUse(t *testing.T) {
	for _, c := range []struct {
		name  string
		plant func(t *testing.T, profiles, xdg string) string
	}{
		{"a profile of that name", func(t *testing.T, profiles, _ string) string {
			writeProfile(t, profiles, "acme.json", `{"schema":"3.7","name":"acme",
			  "sources":{"acme-github":{"kind":"github","host":"api.github.com","credentialKey":"api-github-com","public":true}},
			  "organisations":{"acme":{"roles":{"issues":"acme-github","code":"acme-github"}}}}`)
			return "acme.json"
		}},
		{"an organisation of that name", func(t *testing.T, profiles, _ string) string {
			writeProfile(t, profiles, "house.json", `{"schema":"3.7","name":"house",
			  "sources":{"house-jira":{"kind":"jira","host":"jira.house.example.invalid","credentialKey":"house-pat"}},
			  "organisations":{"acme":{"roles":{"issues":"house-jira"}}}}`)
			return "house.json"
		}},
		{"a pack's source of that name", func(t *testing.T, _, xdg string) string {
			pack := filepath.Join(xdg, "antler", "packs", "p")
			writeProfile(t, pack, "antler-pack.json", `{"name": "p", "version": "1.0.0"}`)
			writeProfile(t, filepath.Join(pack, "profiles"), "x.json", `{"schema":"3.7","name":"x",
			  "sources":{"acme":{"kind":"jira","host":"jira.x.example.invalid","credentialKey":"x-pat"}},
			  "organisations":{"x":{"roles":{"issues":"acme"}}}}`)
			return "x.json"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			profiles, configPath, _ := setupHome(t)
			xdg := filepath.Dir(filepath.Dir(profiles))
			file := c.plant(t, profiles, xdg)
			before := snapshot(t, xdg, filepath.Dir(configPath))
			_, errb, code := runAntler(t, "setup", "add", "acme", "--github", "--yes")
			if code == 0 || !strings.Contains(errb, `"acme" is already used`) || !strings.Contains(errb, file) {
				t.Fatalf("exit %d: %s", code, errb)
			}
			sameFiles(t, before, snapshot(t, xdg, filepath.Dir(configPath)))
		})
	}
	// A source name the new workspace would declare counts too.
	profiles, _, _ := setupHome(t)
	writeProfile(t, profiles, "house.json", `{"schema":"3.7","name":"house",
	  "sources":{"acme-github":{"kind":"github","host":"api.github.com","credentialKey":"api-github-com","public":true}},
	  "organisations":{"house":{"roles":{"issues":"acme-github","code":"acme-github"}}}}`)
	_, errb, code := runAntler(t, "setup", "add", "acme", "--github", "--yes")
	if code == 0 || !strings.Contains(errb, `"acme-github" is already used`) {
		t.Fatalf("exit %d: %s", code, errb)
	}
}

func TestASecondWorkspaceLeavesTheDefaultAlone(t *testing.T) {
	setupHome(t)
	for _, args := range [][]string{
		{"setup", "add", "acme", "--github", "--yes"},
		{"setup", "add", "other", "--gitlab", "gitlab.com", "--yes"},
	} {
		if out, errb, code := runAntler(t, args...); code != 0 {
			t.Fatalf("%v: exit %d %s %s", args, code, out, errb)
		}
	}
	if out, _, _ := runAntler(t, "config", "get", "defaultOrganisation"); !strings.Contains(out, `"acme"`) {
		t.Fatalf("the second workspace moved the default: %s", out)
	}
	out, errb, code := runAntler(t, "setup", "add", "third", "--gitlab", "gitlab.example.com", "--default", "--yes")
	if code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errb)
	}
	if out, _, _ := runAntler(t, "config", "get", "defaultOrganisation"); !strings.Contains(out, `"third"`) {
		t.Fatalf("--default did not move it: %s", out)
	}
}

// Review Focus 5: a key the vault holds for another host is refused by name,
// never re-bound; one held for this host is kept, and said.
func TestSetupAddRefusesAKeyBoundToAnotherHost(t *testing.T) {
	profiles, _, store := setupHome(t)
	if err := store.Put("jira-acme-example-invalid", transport.Credential{Token: "NOTAREALTOKEN", Host: "https://other.example.invalid"}); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runAntler(t, "setup", "add", "acme", "--jira", "jira.acme.example.invalid", "--deployment", "dc", "--yes")
	if code == 0 || !strings.Contains(errb, "other.example.invalid") || !strings.Contains(errb, "jira.acme.example.invalid") ||
		!strings.Contains(errb, "antler auth remove jira-acme-example-invalid") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(profiles, "acme.json")); err == nil {
		t.Fatal("a profile was written")
	}
	if c, _ := store.Get("jira-acme-example-invalid"); c.Host != "https://other.example.invalid" {
		t.Fatalf("the credential was re-bound to %s", c.Host)
	}

	if err := store.Put("jira-acme-example-invalid", transport.Credential{Token: "NOTAREALTOKEN", Host: "https://jira.acme.example.invalid"}); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "setup", "add", "acme", "--jira", "jira.acme.example.invalid", "--deployment", "dc", "--yes")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errb)
	}
	if !strings.Contains(out, `credential "jira-acme-example-invalid" is already stored for jira.acme.example.invalid and is kept`) {
		t.Errorf("stdout:\n%s", out)
	}
	if strings.Contains(out, "next:") {
		t.Errorf("a next line for a key already stored:\n%s", out)
	}
}

// A credential stored before antler recorded hosts is kept only where the
// configuration nobody can redirect already vouches for that host.
func TestSetupAddRefusesAnUnboundKeyNothingVouchesFor(t *testing.T) {
	profiles, _, store := setupHome(t)
	if err := store.Put("jira-acme-example-invalid", transport.Credential{Token: "NOTAREALTOKEN"}); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runAntler(t, "setup", "add", "acme", "--jira", "jira.acme.example.invalid", "--deployment", "dc", "--yes")
	if code == 0 || !strings.Contains(errb, "records no host") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(profiles, "acme.json")); err == nil {
		t.Fatal("a profile was written")
	}
}

func TestSetupAddAsksForTheDeploymentWhenDetectionCannotTell(t *testing.T) {
	profiles, _, _ := setupHome(t)
	srv := detectServer(t, map[[2]string]httpAnswer{
		{"example.atlassian.net", "/rest/api/2/serverInfo"}: {Status: 401, ContentType: "application/json", Body: `{"message":"no"}`},
	})
	env := workspaceEnv(t, srv)
	err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "example.atlassian.net", "--yes")
	if err == nil || !strings.Contains(err.Error(), "--deployment cloud or --deployment dc") ||
		!strings.Contains(err.Error(), "could not tell whether Jira at example.atlassian.net is Atlassian Cloud or your company's own server") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(profiles, "acme.json")); err == nil {
		t.Fatal("a profile was written")
	}
	seen := len(srv.Seen())
	env = workspaceEnv(t, srv)
	if err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "example.atlassian.net", "--deployment", "cloud", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	raw, _ := os.ReadFile(filepath.Join(profiles, "acme.json"))
	if !strings.Contains(string(raw), `"contract": "jira-cloud"`) {
		t.Errorf("profile:\n%s", raw)
	}
	if len(srv.Seen()) != seen {
		t.Errorf("--deployment still sent %d requests", len(srv.Seen())-seen)
	}
	// Absent is refused with the detection's why, unless --deployment says.
	srv = detectServer(t, map[[2]string]httpAnswer{
		{"jira.example.com", "/rest/api/2/serverInfo"}: {Status: 404, ContentType: "text/html", Body: "<!DOCTYPE html><html></html>"},
	})
	env = workspaceEnv(t, srv)
	if err := runOn(env, setupAddRegistration(), "add", "other", "--jira", "jira.example.com", "--yes"); err == nil ||
		!strings.Contains(err.Error(), "no Jira answers at jira.example.com") {
		t.Fatalf("absent: %v", err)
	}
}

// D2: nothing downstream can tell a workspace setup wrote from an imported
// profile.
func TestTheWrittenProfileImportsCleanly(t *testing.T) {
	profiles, _, _ := setupHome(t)
	if out, errb, code := runAntler(t, "setup", "add", "acme", "--bitbucket", "bitbucket.example.com",
		"--jira", "jira.example.com", "--deployment", "dc", "--repo", "PROJ/app", "--yes"); code != 0 {
		t.Fatalf("exit %d %s %s", code, out, errb)
	}
	raw, err := os.ReadFile(filepath.Join(profiles, "acme.json"))
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "copy.json")
	if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errb, code := runAntler(t, "profile", "import", copyPath, "--force"); code != 0 {
		t.Fatalf("import: exit %d %s %s", code, out, errb)
	}
	after, _ := os.ReadFile(filepath.Join(profiles, "acme.json"))
	if !bytes.Equal(raw, after) {
		t.Error("the import changed the bytes")
	}
	if !strings.Contains(string(raw), `"project": "PROJ"`) || !strings.Contains(string(raw), `"app"`) {
		t.Errorf("bitbucket defaults:\n%s", raw)
	}
}

// What the flag run refuses before it sends anything or asks.
func TestSetupAddRefusesWhatItCannotWrite(t *testing.T) {
	setupHome(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"setup", "add", "acme", "--yes"}, "--jira, --confluence, --github, --gitlab, --bitbucket or --jenkins"},
		{[]string{"setup", "add", "../x", "--github", "--yes"}, "not one antler can store"},
		{[]string{"setup", "add", "acme", "--github", "--gitlab", "gitlab.com", "--yes"}, "one code host"},
		{[]string{"setup", "add", "acme", "--github", "--deployment", "cloud", "--yes"}, "--deployment"},
		{[]string{"setup", "add", "acme", "--jira", "http://jira.example.com", "--deployment", "dc", "--yes"}, "HTTPS"},
		{[]string{"setup", "add", "acme", "--bitbucket", "bitbucket.org", "--yes"}, "Bitbucket Cloud"},
	} {
		_, errb, code := runAntler(t, c.args...)
		if code == 0 || !strings.Contains(errb, c.want) {
			t.Errorf("%v: exit %d %s", c.args, code, errb)
		}
	}
}

// The example's placeholder site can be a stranger's real Atlassian Cloud
// site: refused by name before any request, so no probe and no token ever
// goes there.
func TestSetupAddRefusesTheExamplesPlaceholderSiteBeforeAnyRequest(t *testing.T) {
	profiles, configPath, store := setupHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env := workspaceEnv(t, srv)
	before := snapshot(t, profiles, filepath.Dir(configPath))
	err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "your-site.atlassian.net", "--yes")
	if err == nil || !strings.Contains(err.Error(), "placeholder") {
		t.Fatalf("err = %v\n%s", err, stdoutOf(env))
	}
	if n := len(srv.Seen()); n != 0 {
		t.Errorf("%d requests sent toward the placeholder site", n)
	}
	sameFiles(t, before, snapshot(t, profiles, filepath.Dir(configPath)))
	if keys, _ := store.List(); len(keys) != 0 {
		t.Errorf("vault holds %v", keys)
	}
}

// parsedProfile is the profile a setup command wrote, parsed as antler reads
// it, with its raw bytes.
func parsedProfile(t *testing.T, dir, name string) (*config.Document, []byte) {
	t.Helper()
	path := filepath.Join(dir, name+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := config.ParseProfile(raw, path)
	if err != nil {
		t.Fatalf("the written profile does not parse: %v\n%s", err, raw)
	}
	return d, raw
}

// The addresses are under .invalid: example.com is the placeholder an example
// profile ships, and setup answers it with "set your own address first"
// rather than the auth step.
func TestSetupAddConnectsJenkins(t *testing.T) {
	profiles, _, _ := setupHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env := workspaceEnv(t, srv)
	err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "jira.example.invalid", "--deployment", "dc",
		"--jenkins", "https://jenkins.example.invalid/job/team/", "--jenkins-folder", "team", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	d, raw := parsedProfile(t, profiles, "acme")
	s := d.Sources["acme-jenkins"]
	if s.Kind != "jenkins" || s.Host != "jenkins.example.invalid" || s.Contract != "jenkins-2" {
		t.Errorf("acme-jenkins: %+v", s)
	}
	if got := d.Organisations["acme"].Roles["ci"]; got != "acme-jenkins" {
		t.Errorf("the ci role is %q", got)
	}
	var defaults struct {
		Jenkins struct{ Folders []string } `json:"jenkins"`
	}
	if err := json.Unmarshal(d.Organisations["acme"].Defaults, &defaults); err != nil || !reflect.DeepEqual(defaults.Jenkins.Folders, []string{"team"}) {
		t.Errorf("defaults %s: %v", d.Organisations["acme"].Defaults, err)
	}
	if _, err := setup.Editable(raw); err != nil {
		t.Errorf("not editable: %v", err)
	}
	if want := "next: antler auth add acme-jenkins --account <your Jenkins user id>"; !strings.Contains(stdoutOf(env), want) {
		t.Errorf("stdout lacks %q:\n%s", want, stdoutOf(env))
	}
	// A Jenkins is never probed by a flag command: --jenkins names one
	// contract, so there is nothing to decide.
	for _, r := range srv.Seen() {
		if r.Host == "jenkins.example.invalid" {
			t.Errorf("a request reached the Jenkins: %s %s", r.Method, r.URL.RequestURI())
		}
	}
}

func TestSetupAddConnectsActionsOnGitHubsToken(t *testing.T) {
	profiles, _, _ := setupHome(t)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	err := runOn(env, setupAddRegistration(), "add", "acme", "--github", "--actions", "--repo", "acme/widgets", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	d, _ := parsedProfile(t, profiles, "acme")
	a, g := d.Sources["acme-actions"], d.Sources["acme-github"]
	if a.CredentialKey != "api-github-com" || a.CredentialKey != g.CredentialKey || a.Contract != setup.ActionsContract {
		t.Errorf("acme-actions %+v, acme-github %+v", a, g)
	}
	out := stdoutOf(env)
	if n := strings.Count(out, "next: antler auth add acme-github"); n != 1 {
		t.Errorf("%d auth lines:\n%s", n, out)
	}
	if strings.Contains(out, "auth add acme-actions") {
		t.Errorf("a line for the shared key's second source:\n%s", out)
	}
	if want := `GitHub Actions reads with the GitHub token (credential "api-github-com")`; !strings.Contains(out, want) {
		t.Errorf("stdout lacks %q:\n%s", want, out)
	}
}

func TestSetupAddRefusesActionsWithoutGitHub(t *testing.T) {
	profiles, configPath, _ := setupHome(t)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	before := snapshot(t, profiles, filepath.Dir(configPath))
	err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "jira.example.com", "--deployment", "dc", "--actions", "--yes")
	if err == nil || !strings.Contains(err.Error(), "GitHub Actions needs GitHub in the same workspace") {
		t.Fatalf("err = %v", err)
	}
	sameFiles(t, before, snapshot(t, profiles, filepath.Dir(configPath)))
}

func TestAJenkinsOnlyWorkspaceSuggestsCIJobs(t *testing.T) {
	setupHome(t)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	// The first workspace is the default and suggests nothing; this one is
	// the second, so it says how to act for it.
	if err := runOn(env, setupAddRegistration(), "add", "other", "--github", "--yes"); err != nil {
		t.Fatal(err)
	}
	if err := runOn(env, setupAddRegistration(), "add", "acme", "--jenkins", "jenkins.example.com", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	if want := "next: antler --for acme ci jobs --all, "; !strings.Contains(stdoutOf(env), want) {
		t.Errorf("stdout lacks %q:\n%s", want, stdoutOf(env))
	}
}

func TestFirstReadForACIOnlyWorkspace(t *testing.T) {
	for folders, want := range map[string]string{"": "ci jobs --all", "team": "ci jobs"} {
		w := &setup.Workspace{Name: "acme",
			Sources: []setup.Source{{Name: "acme-jenkins", Kind: "jenkins", Host: "jenkins.example.com", Contract: "jenkins-2"}},
			Roles:   map[config.Role]string{config.RoleCI: "acme-jenkins"}}
		if folders != "" {
			w.JenkinsFolders = []string{folders}
		}
		if got := firstRead(w); got != want {
			t.Errorf("folders %q: firstRead = %q, want %q", folders, got, want)
		}
	}
}

// --jenkins-folder names folders of a Jenkins that is not being connected: a
// local refusal, so it is made before another product's address is probed.
func TestSetupAddRefusesJenkinsFoldersWithoutJenkinsBeforeAnyRequest(t *testing.T) {
	setupHome(t)
	srv := detectServer(t, fixtureAnswers(t))
	env := workspaceEnv(t, srv)
	err := runOn(env, setupAddRegistration(), "add", "acme", "--jira", "example.atlassian.net", "--jenkins-folder", "team", "--dry-run")
	if err == nil || !strings.Contains(err.Error(), "--jenkins-folder") || !strings.Contains(err.Error(), "--jenkins") {
		t.Fatalf("err = %v", err)
	}
	if n := len(srv.Seen()); n != 0 {
		t.Fatalf("%d requests were sent before the refusal", n)
	}
}
