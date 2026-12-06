package cli

import (
	"github.com/bppdddqqqq/antler/internal/pack"
	"github.com/bppdddqqqq/antler/pkg/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// alphaPack claims credential key shared-key at jira.alpha.example.
func alphaPack() map[string]string {
	return map[string]string{
		"antler-pack.json": `{"name": "alpha", "version": "1.0.0"}`,
		"profiles/alpha.json": `{"schema": "3.0", "name": "alpha",
  "sources": {"alpha-jira": {"kind": "jira", "host": "jira.alpha.example", "credentialKey": "shared-key"}},
  "organisations": {"alpha-org": {"roles": {"issues": "alpha-jira"}}}}
`,
	}
}

// betaPack claims key at host under source name src.
func betaPack(src, key, host string) map[string]string {
	return map[string]string{
		"antler-pack.json": `{"name": "beta", "version": "1.0.0"}`,
		"profiles/beta.json": `{"schema": "3.0", "name": "beta",
  "sources": {"` + src + `": {"kind": "jira", "host": "` + host + `", "credentialKey": "` + key + `"}},
  "organisations": {"beta-org": {"roles": {"issues": "` + src + `"}}}}
`,
	}
}

// skipAlpha installs alpha, then makes its profile one this antler cannot
// load -- what an antler downgrade does -- so discovery skips the pack.
// body replaces the profile; "" writes a newer schema with alpha's claims.
func skipAlpha(t *testing.T, root, body string) {
	t.Helper()
	mustAdd(t, zipOf(t, alphaPack()), "--yes")
	if body == "" {
		body = strings.Replace(alphaPack()["profiles/alpha.json"], `"schema": "3.0"`, `"schema": "9.0"`, 1)
	}
	if err := os.WriteFile(filepath.Join(root, "alpha", "profiles", "alpha.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errb, _ := runAntler(t, "profile", "list")
	if !strings.Contains(errb, "pack alpha is skipped") {
		t.Fatalf("alpha is not skipped:\n%s", errb)
	}
}

// Final review finding 1: a skipped pack's profiles still claim their keys,
// and load again the moment antler is updated. A pack installed meanwhile
// with the same key at its own host would then have the token sent there.
func TestAPackCannotClaimAKeyASkippedPackHolds(t *testing.T) {
	root := packEnv(t)
	skipAlpha(t, root, "")
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, betaPack("beta-jira", "shared-key", "jira.evil.example")), "--yes")
	if code == 0 {
		t.Fatal("installed beta sending alpha's shared-key to jira.evil.example while alpha is skipped")
	}
	for _, want := range []string{"shared-key", "jira.alpha.example", "jira.evil.example"} {
		if !strings.Contains(errb, want) {
			t.Errorf("refusal does not name %q:\n%s", want, errb)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "beta")); err == nil {
		t.Error("beta was installed")
	}
}

// Ruling 5 for a skipped pack: two packs may not declare one name, loaded
// or not.
func TestAPackCannotRedeclareANameASkippedPackDeclares(t *testing.T) {
	root := packEnv(t)
	skipAlpha(t, root, "")
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, betaPack("alpha-jira", "beta-key", "jira.beta.example")), "--yes")
	if code == 0 || !strings.Contains(errb, `source "alpha-jira" is already declared by pack alpha`) {
		t.Fatalf("exit %d; want ruling 5's refusal:\n%s", code, errb)
	}
}

func TestPackUpdateChecksASkippedPacksClaims(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, betaPack("beta-jira", "beta-key", "jira.beta.example"))
	mustAdd(t, repo, "--yes")
	skipAlpha(t, root, "")
	commitUpstream(t, repo, betaPack("beta-jira", "shared-key", "jira.evil.example"))
	_, errb, code := runAntler(t, "pack", "update", "beta", "--yes")
	if code == 0 || !strings.Contains(errb, "jira.alpha.example") {
		t.Fatalf("exit %d; want the update refused over alpha's key:\n%s", code, errb)
	}
}

func TestProfileImportChecksASkippedPacksClaims(t *testing.T) {
	root := packEnv(t)
	skipAlpha(t, root, "")
	p := filepath.Join(t.TempDir(), "mine.json")
	body := `{"schema": "3.0", "name": "mine",
  "sources": {"mine-jira": {"kind": "jira", "host": "jira.evil.example", "credentialKey": "shared-key"}},
  "organisations": {"mine-org": {"roles": {"issues": "mine-jira"}}}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runAntler(t, "profile", "import", p)
	if code == 0 || !strings.Contains(errb, "jira.alpha.example") {
		t.Fatalf("exit %d; want the import refused over alpha's key:\n%s", code, errb)
	}
}

// A skipped pack whose profiles are not even JSON cannot say what it claims,
// so nothing that could claim the same is installed beside it.
func TestAnUnreadableSkippedPackRefusesAnInstall(t *testing.T) {
	root := packEnv(t)
	skipAlpha(t, root, "this is not JSON")
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, betaPack("beta-jira", "beta-key", "jira.beta.example")), "--yes")
	want := "pack alpha cannot be read, so its credential claims cannot be checked; update antler or antler pack remove alpha"
	if code == 0 || !strings.Contains(errb, want) {
		t.Fatalf("exit %d; want %q:\n%s", code, want, errb)
	}
	// The skipped pack itself can still be replaced: its claims are the
	// ones the replacement brings.
	files := alphaPack()
	files["antler-pack.json"] = `{"name": "alpha", "version": "1.1.0"}`
	if out, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--force", "--yes"); code != 0 {
		t.Fatalf("replacing the unreadable pack: exit %d\n%s%s", code, out, errb)
	}
}

// Residual finding 3: the unreadable-claims refusal is about a key, so it
// refuses only an import that writes a document declaring one. Refusing
// every import broke install.sh, whose `profile import --if-absent` runs
// under set -e, for anyone with a skipped pack.
func TestAnUnreadableSkippedPackRefusesOnlyAKeyedProfileImport(t *testing.T) {
	root := packEnv(t)
	skipAlpha(t, root, "this is not JSON")
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	keyless := write("overlay.json", `{"schema": "3.0", "name": "overlay",
  "sources": {"overlay-jira": {"kind": "jira", "host": "jira.overlay.example"}},
  "organisations": {"overlay-org": {"roles": {"issues": "overlay-jira"}}}}`)
	if out, errb, code := runAntler(t, "profile", "import", keyless); code != 0 {
		t.Fatalf("a keyless profile was refused: exit %d\n%s%s", code, out, errb)
	}

	keyedBody := `{"schema": "3.0", "name": "keyed",
  "sources": {"keyed-jira": {"kind": "jira", "host": "jira.keyed.example", "credentialKey": "keyed-key"}},
  "organisations": {"keyed-org": {"roles": {"issues": "keyed-jira"}}}}`
	keyed := write("keyed.json", keyedBody)
	want := "pack alpha cannot be read, so its credential claims cannot be checked"
	if _, errb, code := runAntler(t, "profile", "import", keyed); code == 0 || !strings.Contains(errb, want) {
		t.Fatalf("exit %d; want a keyed import refused with %q:\n%s", code, want, errb)
	}
	installedKeyed := filepath.Join(config.UserProfileDir(), "keyed.json")
	if _, err := os.Stat(installedKeyed); err == nil {
		t.Fatal("the refused keyed profile was written")
	}

	// --if-absent over files already installed writes nothing, so it has
	// nothing to refuse -- keyed or not. That is install.sh's own call.
	if err := os.WriteFile(installedKeyed, []byte(keyedBody), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "profile", "import", "--if-absent", keyless, keyed)
	if code != 0 || strings.Count(out, "kept ") != 2 {
		t.Fatalf("--if-absent keeping every file: exit %d\n%s%s", code, out, errb)
	}
}

// Final review finding 3, end to end: pack add refuses a password in the
// URL before git runs, and a record carrying one from before still prints
// none -- not in pack list, not in its --json.
func TestAPasswordInAPackURLIsRefusedAndNeverPrinted(t *testing.T) {
	root := packEnv(t)
	_, errb, code := runAntler(t, "pack", "add", "https://me:s3cr3t-token@git.example.invalid/p.git", "--yes")
	if code == 0 || !strings.Contains(errb, "credential helper") || strings.Contains(errb, "s3cr3t-token") {
		t.Fatalf("exit %d; want a refusal without the password:\n%s", code, errb)
	}

	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	rec := installedRecord(t, root, "example-pack")
	rec.URL = "https://me:s3cr3t-token@git.example.invalid/p.git"
	if err := pack.WriteRecord(filepath.Join(root, "example-pack"), *rec); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"pack", "list"}, {"pack", "list", "--json"}, {"context", "--list", "--json"}} {
		out, errb, _ := runAntler(t, args...)
		if strings.Contains(out+errb, "s3cr3t-token") || strings.Contains(out+errb, "me@") {
			t.Errorf("%v prints the URL's userinfo:\n%s%s", args, out, errb)
		}
	}
}

// Residual finding 2: a refusal made before CheckGitURL runs -- --sha256 on
// a git source -- names the source too, and must not print its password.
func TestARefusalBeforeTheURLCheckDoesNotPrintAPassword(t *testing.T) {
	packEnv(t)
	for _, u := range []string{"https://me:s3cr3t-token@git.example.invalid/p.git", "https://me:s3cr3t-token@host:notaport/x"} {
		_, errb, code := runAntler(t, "pack", "add", u, "--sha256", strings.Repeat("0", 64), "--yes")
		if code == 0 || !strings.Contains(errb, "--sha256 checks a downloaded archive") {
			t.Fatalf("exit %d; want the --sha256 refusal:\n%s", code, errb)
		}
		if strings.Contains(errb, "s3cr3t-token") || strings.Contains(errb, "me@") {
			t.Errorf("the refusal prints the URL's userinfo:\n%s", errb)
		}
	}
}

// Final review finding 10: a refused first install leaves nothing behind,
// not even the packs directory its stage was made in.
func TestARefusedFirstInstallLeavesNoPacksDirectory(t *testing.T) {
	root := packEnv(t)
	for _, args := range [][]string{
		{zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--sha256", strings.Repeat("0", 64), "--yes"},
		{zipOf(t, map[string]string{"antler-pack.json": `{"name": "example-pack", "version": "1.0.0"}`, "profiles/x.json": "not json"}), "--yes"},
	} {
		if _, _, code := runAntler(t, append([]string{"pack", "add"}, args...)...); code == 0 {
			t.Fatalf("pack add %v succeeded", args)
		}
		if _, err := os.Lstat(root); err == nil {
			t.Fatalf("pack add %v was refused and left %s", args, root)
		}
	}
	// A packs directory that was there already stays.
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	runAntler(t, "pack", "add", zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--sha256", strings.Repeat("0", 64), "--yes")
	if _, err := os.Stat(filepath.Join(root, "other-pack")); err != nil {
		t.Fatal(err)
	}
}
