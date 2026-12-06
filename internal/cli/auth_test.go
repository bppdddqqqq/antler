package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// authEnv builds an Env over an in-memory vault and a two-source catalogue.
//
// The sources are fixture-shaped on purpose: TestNoCompanySpecificValueInGoSource
// derives its terms from every confidential profile the binary ships, so a real
// host or credential key here would fail the build.
func authEnv(t *testing.T) (*Env, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	env := &Env{
		Opts:   &Options{},
		Stdout: &out,
		Stderr: &out,
		Store:  secret.OpenInMemory(filepath.Join(t.TempDir(), "credentials.enc")),
		Cfg: &config.Config{
			Catalog: &config.Catalog{
				Sources: map[string]config.Source{
					"example-issues": {Name: "example-issues", Kind: "jira",
						Host: "jira.example.invalid", CredentialKey: "example-jira-pat"},
					"example-code": {Name: "example-code", Kind: "bitbucket",
						Host: "code.example.invalid", CredentialKey: "example-code-pat"},
				},
			},
		},
	}
	return env, &out
}

// flagsFor builds a flagLookup the way the command tree would, so a test drives
// the same accessor the body reads rather than a parallel one.
func flagsFor(t *testing.T, set map[string]any) flagLookup {
	t.Helper()
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	for _, name := range []string{"dry-run", "verify", "prune", "json", "force", "all"} {
		fs.Bool(name, false, "")
	}
	for _, name := range []string{"account", "output"} {
		fs.String(name, "", "")
	}
	for name, value := range set {
		switch v := value.(type) {
		case bool:
			if v {
				if err := fs.Set(name, "true"); err != nil {
					t.Fatal(err)
				}
			}
		case string:
			if err := fs.Set(name, v); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("flagsFor does not know how to set %q", name)
		}
	}
	return flagLookup{fs: fs}
}

// Every credential the catalogue declares is listed, sorted, and deduplicated
// on the KEY -- two organisations may share one credential, and prompting twice
// for it would be a second chance to paste a different token.
func TestAuthServicesComeFromTheCatalogue(t *testing.T) {
	env, _ := authEnv(t)
	got := authServices(env, true)
	if len(got) != 2 {
		t.Fatalf("got %d services, want 2: %+v", len(got), got)
	}
	if got[0].Source != "example-code" || got[1].Source != "example-issues" {
		t.Fatalf("not sorted by source name: %+v", got)
	}

	// A second source sharing a key is one credential, not two.
	env.Cfg.Catalog.Sources["example-other"] = config.Source{
		Name: "example-other", Kind: "jira", Host: "jira.example.invalid",
		CredentialKey: "example-jira-pat",
	}
	if got := authServices(env, true); len(got) != 2 {
		t.Fatalf("a shared credential key produced %d services, want 2", len(got))
	}
}

// Where a credential lives is the question the vault made askable, and the one
// doctor.sh turns into a pending-migration hint.
func TestAuthListReportsWhereEachCredentialLives(t *testing.T) {
	env, out := authEnv(t)
	secret.Seed(env.Store, "example-jira-pat", "legacy-token")
	if err := env.Store.Put("example-code-pat", transport.Credential{Token: "vault-token"}); err != nil {
		t.Fatal(err)
	}

	if err := runAuthList(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"example-code", "vault", "example-issues", "legacy", "antler auth migrate"} {
		if !strings.Contains(text, want) {
			t.Errorf("listing does not mention %q:\n%s", want, text)
		}
	}
}

// Nothing in the credential surface ever prints a credential. This is asserted
// on the BYTES rather than by reading the format strings, because a later edit
// adding a field is exactly how this stops being true.
func TestAuthListNeverPrintsACredential(t *testing.T) {
	env, out := authEnv(t)
	const legacy = "legacy-token-must-not-appear"
	const stored = "vault-token-must-not-appear"
	secret.Seed(env.Store, "example-jira-pat", legacy)
	if err := env.Store.Put("example-code-pat", transport.Credential{Token: stored}); err != nil {
		t.Fatal(err)
	}
	for _, json := range []bool{false, true} {
		out.Reset()
		if err := runAuthList(env, Spec{}, flagsFor(t, map[string]any{"json": json}), nil); err != nil {
			t.Fatal(err)
		}
		for _, secretValue := range []string{legacy, stored} {
			if strings.Contains(out.String(), secretValue) {
				t.Fatalf("auth list (json=%v) printed a credential:\n%s", json, out.String())
			}
		}
	}
}

// Migration copies. The originals are what a reader falls back to, and leaving
// them is what makes a migration that went wrong survivable by doing nothing.
func TestMigrateCopiesAndLeavesTheOriginals(t *testing.T) {
	env, out := authEnv(t)
	secret.Seed(env.Store, "example-jira-pat", "jira-token")
	secret.Seed(env.Store, "example-code-pat", "code-token")

	if err := runAuthMigrate(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	v := env.Store.(vaultStore)
	for _, key := range []string{"example-jira-pat", "example-code-pat"} {
		if !v.InVault(key) {
			t.Errorf("%s was not copied into the vault", key)
		}
		if _, err := v.LegacyGet(key); err != nil {
			t.Errorf("%s was removed from the OS store; migrate must never delete", key)
		}
	}
	if !strings.Contains(out.String(), "originals were left alone") {
		t.Errorf("migrate did not say the originals survive:\n%s", out.String())
	}
}

// A credential the OS store does not hold is reported and skipped, never
// invented.
func TestMigrateSkipsWhatIsNotThere(t *testing.T) {
	env, out := authEnv(t)
	secret.Seed(env.Store, "example-jira-pat", "jira-token")

	if err := runAuthMigrate(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "skipped") {
		t.Errorf("the absent credential was not reported as skipped:\n%s", out.String())
	}
	if env.Store.(vaultStore).InVault("example-code-pat") {
		t.Error("a credential that was not in the OS store ended up in the vault")
	}
}

func TestMigrateDryRunChangesNothing(t *testing.T) {
	env, out := authEnv(t)
	secret.Seed(env.Store, "example-jira-pat", "jira-token")

	if err := runAuthMigrate(env, Spec{}, flagsFor(t, map[string]any{"dry-run": true}), nil); err != nil {
		t.Fatal(err)
	}
	if env.Store.(vaultStore).Exists() {
		t.Error("--dry-run created a vault file")
	}
	if !strings.Contains(out.String(), "Nothing was changed") {
		t.Errorf("--dry-run did not say so:\n%s", out.String())
	}
}

// --prune deletes the only other copy of every credential, so it may not run on
// an unchecked assumption.
func TestPruneRequiresVerifyInTheSameRun(t *testing.T) {
	env, _ := authEnv(t)
	secret.Seed(env.Store, "example-jira-pat", "jira-token")

	err := runAuthMigrate(env, Spec{}, flagsFor(t, map[string]any{"prune": true}), nil)
	if err == nil || !strings.Contains(err.Error(), "--verify") {
		t.Fatalf("--prune without --verify must refuse, got %v", err)
	}
	if _, legacyErr := env.Store.(vaultStore).LegacyGet("example-jira-pat"); legacyErr != nil {
		t.Error("the refusal still deleted the original")
	}
}

func TestVerifyComparesTheCopyToTheOriginal(t *testing.T) {
	env, out := authEnv(t)
	secret.Seed(env.Store, "example-jira-pat", "jira-token")
	secret.Seed(env.Store, "example-code-pat", "code-token")

	err := runAuthMigrate(env, Spec{}, flagsFor(t, map[string]any{"verify": true}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "matches the original") {
		t.Errorf("verify did not report a match:\n%s", out.String())
	}
	// ...and it is a real comparison: a vault entry that does not match the
	// original has to fail, or --prune would delete on the strength of nothing.
	if err := env.Store.Put("example-jira-pat", transport.Credential{Token: "something-else"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = runAuthMigrate(env, Spec{}, flagsFor(t, map[string]any{"verify": true}), nil)
	if err == nil || !strings.Contains(err.Error(), "did not verify") {
		t.Fatalf("a mismatched copy must fail verification, got %v", err)
	}
	if strings.Contains(out.String(), "jira-token") || strings.Contains(out.String(), "something-else") {
		t.Errorf("a verification failure printed a credential:\n%s", out.String())
	}
}

// Rail: no verb takes a token as an argument. Asserted against the registry
// rather than by reading the file, so a flag added later is caught.
func TestNoAuthVerbAcceptsASecretAsAFlag(t *testing.T) {
	// "token" and friends are matched as substrings; "pat" is matched WHOLE,
	// because it is a substring of "path" and `auth import <path>` names a
	// file rather than a credential. A check that fires on the safe case is a
	// check somebody loosens.
	substrings := []string{"token", "secret", "password", "passphrase"}
	exact := []string{"pat", "credential"}
	forbids := func(name string) bool {
		name = strings.ToLower(name)
		for _, e := range exact {
			if name == e {
				return true
			}
		}
		for _, sub := range substrings {
			if strings.Contains(name, sub) {
				return true
			}
		}
		return false
	}
	found := 0
	for _, r := range registry(config.Builtin()) {
		if r.group != "auth" {
			continue
		}
		found++
		for _, f := range r.spec.Flags {
			if forbids(strings.TrimPrefix(f.Long, "--")) {
				t.Errorf("auth %s takes %s, which would put a secret in argv", r.spec.Name, f.Long)
			}
		}
		for _, a := range r.spec.Args {
			if forbids(a.Name) {
				t.Errorf("auth %s takes a positional %q, which would put a secret in argv", r.spec.Name, a.Name)
			}
		}
	}
	if found < 8 {
		t.Fatalf("only %d auth verbs found; the check would pass by not looking", found)
	}
}

// An export is wrapped under a passphrase rather than under the vault's own
// key, so it can be opened on a machine whose OS store holds a different one.
func TestExportRoundTripsThroughAPassphrase(t *testing.T) {
	src, _ := authEnv(t)
	if err := src.Store.Put("example-jira-pat", transport.Credential{Token: "tok", Account: "someone@example.invalid"}); err != nil {
		t.Fatal(err)
	}
	blob, err := src.Store.(interface{ Export(string) ([]byte, error) }).Export("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("tok")) || bytes.Contains(blob, []byte("someone@example.invalid")) {
		t.Fatal("the export holds its contents in the clear")
	}

	dst := secret.OpenInMemory(filepath.Join(t.TempDir(), "credentials.enc"))
	im := dst.(interface {
		Import([]byte, string) ([]string, error)
	})
	if _, err := im.Import(blob, "wrong passphrase"); err == nil {
		t.Fatal("a wrong passphrase must not open the export")
	}
	names, err := im.Import(blob, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "example-jira-pat" {
		t.Fatalf("imported %v", names)
	}
	got, err := dst.Get("example-jira-pat")
	if err != nil || got.Token != "tok" || got.Account != "someone@example.invalid" {
		t.Fatalf("round-tripped %+v, %v", got, err)
	}
}

// An import MERGES. Replacing would make it an unannounced delete of whatever
// this machine held and the file did not.
func TestImportMergesRatherThanReplaces(t *testing.T) {
	src, _ := authEnv(t)
	if err := src.Store.Put("example-jira-pat", transport.Credential{Token: "from-export"}); err != nil {
		t.Fatal(err)
	}
	blob, err := src.Store.(interface{ Export(string) ([]byte, error) }).Export("pw")
	if err != nil {
		t.Fatal(err)
	}

	dst := secret.OpenInMemory(filepath.Join(t.TempDir(), "credentials.enc"))
	if err := dst.Put("example-code-pat", transport.Credential{Token: "already-here"}); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.(interface {
		Import([]byte, string) ([]string, error)
	}).Import(blob, "pw"); err != nil {
		t.Fatal(err)
	}
	if got, err := dst.Get("example-code-pat"); err != nil || got.Token != "already-here" {
		t.Fatalf("the import dropped a credential the file did not carry: %+v %v", got, err)
	}
}

// The file an export lands in is private: it is the one artefact here that can
// be copied off the machine.
func TestAnExportFileIsPrivate(t *testing.T) {
	env, _ := authEnv(t)
	if err := env.Store.Put("example-jira-pat", transport.Credential{Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	blob, err := env.Store.(interface{ Export(string) ([]byte, error) }).Export("pw")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "export.bin")
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("export mode %04o, want 0600", perm)
	}
}

// A Fake is not a vault, and an auth command handed one says so rather than
// panicking.
func TestAnAuthCommandWithoutAVaultSaysSo(t *testing.T) {
	env := &Env{Opts: &Options{}, Stdout: &bytes.Buffer{}, Store: secret.Fake{}}
	if _, err := env.vault(); err == nil {
		t.Fatal("a non-vault store must be refused by name")
	}
}

// A source that shares a credential with another must still resolve by its
// own name.
//
// `antler auth list` shows one row per CREDENTIAL, so only the first source
// using a key is named there -- and findService searched that list, so
// `antler auth add <the other one>` answered "no source named ...", about a
// source the profile plainly declares. One Atlassian Cloud API token serves
// both Jira and Confluence on the same site, so sharing a key is the
// ordinary case rather than an oddity.
func TestASourceSharingACredentialStillResolvesByName(t *testing.T) {
	env := &Env{Opts: &Options{}, Cfg: &config.Config{Catalog: &config.Catalog{
		Sources: map[string]config.Source{
			"site-jira":       {Name: "site-jira", Kind: "jira", Host: "example.atlassian.net", CredentialKey: "shared"},
			"site-confluence": {Name: "site-confluence", Kind: "confluence", Host: "example.atlassian.net", CredentialKey: "shared"},
			"other":           {Name: "other", Kind: "gitlab", Host: "gitlab.example", CredentialKey: "its-own"},
		},
	}}}
	for _, want := range []string{"site-jira", "site-confluence", "shared", "other"} {
		if _, err := findService(env, want); err != nil {
			t.Errorf("findService(%q): %v", want, err)
		}
	}
	if _, err := findService(env, "not-a-source"); err == nil {
		t.Error("an unknown name must still be refused")
	}
}

// The token a Cloud site wants is an API token minted on the account, not a
// PAT minted on the site -- and `antler auth add` is where somebody reads that,
// so it has to be right there rather than in a document.
// The hint follows the DEPLOYMENT the source declared, not its hostname.
// This used to pass a *.atlassian.net host and let the guess do the work;
// the guess is gone, and a source that declares nothing is Data Center.
func TestTheTokenHintFollowsTheDeployment(t *testing.T) {
	dc := tokenURL(authService{Kind: "jira", Host: "jira.example.invalid", Deployment: "dc"})
	if !strings.Contains(dc, "jira.example.invalid") || strings.Contains(dc, "id.atlassian.com") {
		t.Errorf("Data Center hint is %q", dc)
	}
	cloud := tokenURL(authService{Kind: "jira", Host: "example.atlassian.net", Deployment: "cloud"})
	if !strings.Contains(cloud, "id.atlassian.com") || !strings.Contains(cloud, "--account") {
		t.Errorf("Cloud hint is %q", cloud)
	}
	// A Cloud site that declares nothing gets the Data Center hint, which is
	// the honest consequence of not being told: the alternative is guessing
	// from the hostname, and that guess is what this design removed.
	undeclared := tokenURL(authService{Kind: "jira", Host: "example.atlassian.net"})
	if strings.Contains(undeclared, "id.atlassian.com") {
		t.Errorf("an undeclared source got a Cloud hint from its hostname: %q", undeclared)
	}
}

// twoProfiles puts example.json and a second, unrelated organisation on the
// search path, so "every profile" and "the resolved organisation" differ.
func twoProfiles(t *testing.T) string {
	t.Helper()
	dir := fixtureProfileDir(t, "example.json")
	other := `{
	  "schema": 2, "name": "other",
	  "description": "Second placeholder profile.",
	  "sources": {"other-issues": {"kind": "jira", "host": "jira.other.example", "credentialKey": "other-jira-pat"}},
	  "organisations": {"other": {"roles": {"issues": "other-issues"}}},
	  "projects": {"other-project": {"organisation": "other", "roots": ["/nowhere/other"]}}
	}`
	if err := os.WriteFile(filepath.Join(dir, "other.json"), []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// flagsFrom parses argv against a flag set carrying every flag an auth verb
// declares -- the same names flagsFor declares explicitly, but read from argv
// the way a real invocation would, so "--all" and "--all=false" both parse.
func flagsFrom(t *testing.T, argv ...string) flagLookup {
	t.Helper()
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	for _, name := range []string{"dry-run", "verify", "prune", "json", "force", "all"} {
		fs.Bool(name, false, "")
	}
	for _, name := range []string{"account", "output"} {
		fs.String(name, "", "")
	}
	if err := fs.Parse(argv); err != nil {
		t.Fatal(err)
	}
	return flagLookup{fs: fs}
}

// authTestEnv assembles a real two-profile configuration the way ANTLER_CONFIG,
// ANTLER_PROFILE_PATH and ANTLER_PROJECT would (the caller sets those), then
// re-aims every RESOLVED source at srv -- both in the catalogue (what
// authServices reads) and in the resolution (what a caller reading it back
// would see) -- so the one credential the resolution actually uses reaches a
// server that can answer, while a credential outside the resolution keeps its
// unreachable placeholder host and is left to fail on the missing credential
// alone.
func authTestEnv(t *testing.T, srv *httptest.Server, store secret.Store) *Env {
	t.Helper()
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Resolution != nil {
		host := strings.TrimPrefix(srv.URL, "http://")
		for role, s := range cfg.Resolution.Roles {
			s.Host = host
			cfg.Resolution.Roles[role] = s
			if src, ok := cfg.Catalog.Sources[s.Name]; ok {
				src.Host = host
				cfg.Catalog.Sources[s.Name] = src
			}
		}
	}
	var out, errOut bytes.Buffer
	return &Env{
		Cfg: cfg, Opts: &Options{},
		Stdout: &out, Stderr: &errOut,
		Stdin: strings.NewReader(""), Store: store,
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
}

// config-security 6: `--for acme auth test` exited 1 on a healthy machine
// because every verb iterated every profile. The resolved organisation is the
// default; --all is the inventory.
func TestAuthListMarksWhichCredentialsTheResolutionUses(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", twoProfiles(t))
	t.Setenv("ANTLER_PROJECT", "example-project")
	out, errOut, code := runAntler(t, "auth", "list", "--json", "--all")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var doc struct {
		Credentials []struct {
			Source  string `json:"source"`
			InScope bool   `json:"inScope"`
		} `json:"credentials"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, c := range doc.Credentials {
		got[c.Source] = c.InScope
	}
	if !got["example-issues"] || got["other-issues"] {
		t.Fatalf("inScope wrong: %v", got)
	}
	// Without --all only the resolved organisation's rows are listed.
	out, _, _ = runAntler(t, "auth", "list", "--json")
	if strings.Contains(out, "other-issues") {
		t.Fatalf("auth list without --all shows another organisation's credential:\n%s", out)
	}
}

// auth test exits 0 when every credential the RESOLVED organisation needs
// works, even though another profile's credential is missing.
func TestAuthTestExitCodeCoversOnlyTheResolvedOrganisation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"name":"a.dev","displayName":"A Dev"}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", twoProfiles(t))
	t.Setenv("ANTLER_PROJECT", "example-project")
	env := authTestEnv(t, srv, secret.Fake{"example-jira-pat": "NOTAREALTOKEN"}) // other-jira-pat deliberately absent
	if err := runAuthTest(env, authTestRegistration().spec, flagsFrom(t, "--all=false"), nil); err != nil {
		t.Fatalf("auth test failed on a missing credential outside the resolution: %v", err)
	}
	if err := runAuthTest(env, authTestRegistration().spec, flagsFrom(t, "--all"), nil); err == nil {
		t.Fatal("auth test --all passed with another organisation's credential missing")
	}
}

// `auth test` asked a Confluence Cloud source /rest/api/user/current -- the
// Data Center path, a 404 on Cloud -- because identifyService built its
// target from the authService row, which carries neither the contract's base
// path nor (for Jira) its deployment. The server here answers only under
// /wiki, as a Cloud site does; the target must come from the contract the
// source declares, the way the setup menu's "Test sign-in" builds it.
func TestAuthTestAsksAConfluenceCloudSourceItsOwnBasePath(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/wiki/rest/api/user/current" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"accountId":"557058:x","displayName":"Jane Doe","email":"jane@example.com"}`)
	}))
	t.Cleanup(srv.Close)
	// The source's host is the test server's own, so nothing leaves the
	// machine; the contract is declared, not derived from the host.
	env, out := authEnv(t)
	env.Cfg.Catalog.Sources = map[string]config.Source{
		"example-wiki": {Name: "example-wiki", Kind: "confluence", Host: strings.TrimPrefix(srv.URL, "http://"),
			Contract: "confluence-cloud", CredentialKey: "example-cloud-token"},
	}
	env.Store = secret.Fake{"example-cloud-token": "NOTAREALTOKEN"}
	env.aimClientAtTest = func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) }
	if err := runAuthTest(env, authTestRegistration().spec, flagsFrom(t), nil); err != nil {
		t.Fatalf("auth test: %v\nrequests %v\n%s", err, paths, out)
	}
	if len(paths) != 1 || paths[0] != "/wiki/rest/api/user/current" {
		t.Errorf("requests %v", paths)
	}
}

// sharedSiteEnv is setupEnv with one Cloud credential two sources share, the
// way an Atlassian site's Jira and Confluence do, and nothing else.
func sharedSiteEnv(t *testing.T, secrets []string) (*Env, *bytes.Buffer) {
	t.Helper()
	env, out := setupEnv(t, secrets, nil)
	cloudOnly(env)
	env.Cfg.Catalog.Sources["site-jira"] = config.Source{Name: "site-jira", Kind: "jira",
		Host: "example.atlassian.net", Contract: "jira-cloud", CredentialKey: "site-token"}
	env.Cfg.Catalog.Sources["site-confluence"] = config.Source{Name: "site-confluence", Kind: "confluence",
		Host: "example.atlassian.net", Contract: "confluence-cloud", CredentialKey: "site-token"}
	return env, out
}

// One credential, one name (W2). `auth add site-jira` introduced itself as
// site-confluence (confluence) -- the first source on the shared key, which is
// the one `auth list` names -- and stored under that name, so the person met a
// third name for what they had just typed. It now answers in the name typed,
// and says once which other sources the credential serves.
func TestAuthAddNamesTheSourceTypedAndTheCredentialItShares(t *testing.T) {
	env, out := sharedSiteEnv(t, []string{"tok"})
	if err := runAuthAdd(env, Spec{}, flagsFor(t, map[string]any{"account": "you@example.invalid"}), []string{"site-jira"}); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"site-jira (jira)\n  site-jira uses the credential it shares with site-confluence\n  for example.atlassian.net; issue a token at",
		"stored site-jira (site-token) in the vault",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "site-confluence (confluence)") {
		t.Errorf("introduced itself as the other source:\n%s", text)
	}
	if strings.Count(text, "shares with") != 1 {
		t.Errorf("the shared credential is named %d times:\n%s", strings.Count(text, "shares with"), text)
	}
}

// The source auth list names says the same about the other, and a credential
// no other source uses says nothing about sharing.
func TestTheSharedCredentialLineNamesEveryOtherSource(t *testing.T) {
	env, out := sharedSiteEnv(t, []string{"tok"})
	env.Cfg.Catalog.Sources["site-jira-two"] = config.Source{Name: "site-jira-two", Kind: "jira",
		Host: "example.atlassian.net", Contract: "jira-cloud", CredentialKey: "site-token"}
	if err := runAuthAdd(env, Spec{}, flagsFor(t, map[string]any{"account": "you@example.invalid"}), []string{"site-confluence"}); err != nil {
		t.Fatal(err)
	}
	if want := "site-confluence uses the credential it shares with site-jira and site-jira-two\n"; !strings.Contains(out.String(), want) {
		t.Errorf("missing %q:\n%s", want, out)
	}

	env, out = setupEnv(t, []string{"tok"}, nil)
	if err := runAuthAdd(env, Spec{}, flagsFor(t, nil), []string{"example-code"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "shares with") {
		t.Errorf("a credential of its own says it is shared:\n%s", out)
	}
}

// M-4. A credential key two sources name at two hosts -- refused at install,
// only a warning at load ($ANTLER_PROFILE_PATH, a hand-copied file) -- cannot
// be shared: a token is sent only to the host it is stored for. `auth add`
// said the source typed shared it, and stored it for that source's host,
// which took the key from the other: from then on every read of it was
// refused. It refuses now, naming both hosts and the fix, and stores nothing.
func TestAuthAddRefusesAKeyTwoSourcesNameAtTwoHosts(t *testing.T) {
	for _, typed := range []string{"site-jira", "other-wiki"} {
		t.Run(typed, func(t *testing.T) {
			env, out := sharedSiteEnv(t, []string{"tok"})
			env.Cfg.Catalog.Sources["other-wiki"] = config.Source{Name: "other-wiki", Kind: "confluence",
				Host: "other.example.net", Contract: "confluence-cloud", CredentialKey: "site-token"}
			err := runAuthAdd(env, Spec{}, flagsFor(t, map[string]any{"account": "you@example.invalid"}), []string{typed})
			if err == nil {
				t.Fatalf("auth add %s stored a token sources at two hosts name:\n%s", typed, out)
			}
			for _, want := range []string{`"site-token"`, "other-wiki at other.example.net", "example.atlassian.net",
				"a credential key of its own"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q: %v", want, err)
				}
			}
			if strings.Contains(out.String(), "shares with") || strings.Contains(out.String(), "stored") {
				t.Errorf("said shared, or stored:\n%s", out)
			}
			if c, err := env.Store.Get("site-token"); err == nil && c.Token != "" {
				t.Errorf("a token was stored: %+v", c)
			}
		})
	}
}

// The header `auth setup` prints says the same plainly: a source at another
// host cannot use the credential, and only one at the same host shares it.
func TestTheSharedCredentialLineSaysASourceAtAnotherHostCannotUseIt(t *testing.T) {
	env, out := sharedSiteEnv(t, nil)
	env.Cfg.Catalog.Sources["other-wiki"] = config.Source{Name: "other-wiki", Kind: "confluence",
		Host: "other.example.net", Contract: "confluence-cloud", CredentialKey: "site-token"}
	printServiceHeader(env, serviceOf("site-jira", env.Cfg.Catalog.Sources["site-jira"]))
	for _, want := range []string{
		"site-jira uses the credential it shares with site-confluence\n",
		"other-wiki, at another host (other.example.net), cannot use it\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

// `auth test site-jira` tests the credential as Jira does, and says so under
// that name: it was tested as the first source on the shared key, Confluence,
// and reported as site-confluence.
func TestAuthTestOfASourceSharingACredentialAsksThatSource(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"accountId":"557058:x","displayName":"Jane Doe"}`)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	env, out := authEnv(t)
	env.Cfg.Catalog.Sources = map[string]config.Source{
		"site-jira": {Name: "site-jira", Kind: "jira", Host: host, Contract: "jira-cloud", CredentialKey: "site-token"},
		"site-confluence": {Name: "site-confluence", Kind: "confluence", Host: host,
			Contract: "confluence-cloud", CredentialKey: "site-token"},
	}
	env.Store = secret.Fake{"site-token": "NOTAREALTOKEN"}
	env.aimClientAtTest = func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) }
	if err := runAuthTest(env, authTestRegistration().spec, flagsFrom(t), []string{"site-jira"}); err != nil {
		t.Fatalf("auth test: %v\n%s", err, out)
	}
	if len(paths) != 1 || strings.HasPrefix(paths[0], "/wiki/") {
		t.Errorf("requests %v, want Jira's one", paths)
	}
	if !strings.HasPrefix(out.String(), "site-jira ") {
		t.Errorf("reported under another name:\n%s", out)
	}
}
