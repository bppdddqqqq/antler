package cli

import (
	"encoding/json"
	"github.com/bppdddqqqq/antler/internal/render"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// profileHome is an empty machine: no profile installed, nothing on the
// search path, nothing selected.
func profileHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	return filepath.Join(home, "antler", "profiles")
}

func writeProfileFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const acmeProfile = `{"schema": 3, "name": "acme",
  "sources": {"acme-issues": {"kind": "jira", "host": "jira.acme.example", "credentialKey": "acme-pat"}},
  "organisations": {"acme": {"roles": {"issues": "acme-issues"}}}}
`

// #258: a profile declares itself. Imported from a file named anything, it is
// installed under its own name, byte for byte, and from then on it resolves --
// the binary knows no organisation of its own.
func TestAnImportedProfileIsInstalledUnderItsOwnNameAndResolves(t *testing.T) {
	dir := profileHome(t)
	src := writeProfileFile(t, "downloaded (1).json", acmeProfile)

	if out, errb, code := runAntler(t, "context", "--list"); code != 0 || strings.Contains(out, "acme") {
		t.Fatalf("an empty machine already knows acme: %d %s %s", code, out, errb)
	}
	out, errb, code := runAntler(t, "profile", "import", src)
	if code != 0 {
		t.Fatalf("import: exit %d\n%s%s", code, out, errb)
	}
	got, err := os.ReadFile(filepath.Join(dir, "acme.json"))
	if err != nil || string(got) != acmeProfile {
		t.Fatalf("installed %q (%v); want the file byte for byte", got, err)
	}
	out, errb, code = runAntler(t, "--for", "acme", "context")
	if code != 0 || !strings.Contains(out, "organisation  acme") {
		t.Fatalf("the imported profile does not resolve: %d\n%s%s", code, out, errb)
	}
	out, _, _ = runAntler(t, "profile", "list")
	if !strings.Contains(out, "acme") || !strings.Contains(out, "acme-issues") {
		t.Fatalf("list:\n%s", out)
	}
	// An integer schema 3 reads as 3.0, and the listing says so.
	if !strings.Contains(out, "schema 3.0") {
		t.Fatalf("list does not show schema 3.0:\n%s", out)
	}
	out, _, _ = runAntler(t, "profile", "list", "--json")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0]["name"] != "acme" {
		t.Fatalf("list --json = %s (%v)", out, err)
	}
	if rows[0]["schema"] != "3.0" {
		t.Fatalf("list --json schema = %#v, want the string \"3.0\"", rows[0]["schema"])
	}
	if out, _, _ = runAntler(t, "profile", "show", "acme"); out != acmeProfile {
		t.Fatalf("show printed %q, want the file as written", out)
	}
}

func TestAnInstalledProfileIsNotReplacedSilently(t *testing.T) {
	dir := profileHome(t)
	src := writeProfileFile(t, "acme.json", acmeProfile)
	if _, errb, code := runAntler(t, "profile", "import", src); code != 0 {
		t.Fatal(errb)
	}
	changed := strings.Replace(acmeProfile, "acme-pat", "acme-pat-2", 1)
	src2 := writeProfileFile(t, "acme.json", changed)

	if _, errb, code := runAntler(t, "profile", "import", src2); code == 0 || !strings.Contains(errb, "--force") {
		t.Fatalf("a second import replaced the first: %d %s", code, errb)
	}
	out, errb, code := runAntler(t, "profile", "import", "--if-absent", src2)
	if code != 0 || !strings.Contains(out, "kept") {
		t.Fatalf("--if-absent: %d %s %s", code, out, errb)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "acme.json")); string(got) != acmeProfile {
		t.Fatal("--if-absent replaced the installed profile")
	}
	if _, errb, code := runAntler(t, "profile", "import", "--force", src2); code != 0 {
		t.Fatal(errb)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "acme.json")); string(got) != changed {
		t.Fatal("--force did not replace it")
	}
	if _, errb, code := runAntler(t, "profile", "import", "--force", "--if-absent", src2); code == 0 {
		t.Fatalf("--force with --if-absent was accepted: %s", errb)
	}
}

// What the file points at must exist somewhere, or it installs cleanly and
// fails every command that reaches it. A batch may supply its own references.
func TestAProfileNamingWhatNothingDeclaresIsRefused(t *testing.T) {
	dir := profileHome(t)
	overlay := writeProfileFile(t, "team.json", `{"schema": 3, "name": "team",
  "projects": {"widgets": {"organisation": "acme", "roots": []}}}`)
	_, errb, code := runAntler(t, "profile", "import", overlay)
	if code == 0 || !strings.Contains(errb, `organisation "acme", which no profile declares`) {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a refused import left %d file(s) behind", len(entries))
	}
	acme := writeProfileFile(t, "acme.json", acmeProfile)
	if _, errb, code := runAntler(t, "profile", "import", acme, overlay); code != 0 {
		t.Fatalf("a batch declaring its own reference was refused: %s", errb)
	}
}

func TestAProfileWhoseNameIsNotAFileNameIsRefused(t *testing.T) {
	profileHome(t)
	bad := writeProfileFile(t, "x.json", strings.Replace(acmeProfile, `"name": "acme"`, `"name": "../escape"`, 1))
	if _, errb, code := runAntler(t, "profile", "import", bad); code == 0 || !strings.Contains(errb, "not one antler can store") {
		t.Fatalf("exit %d: %s", code, errb)
	}
}

func TestAnInvalidProfileIsRefusedWithTheLoadersOwnReason(t *testing.T) {
	profileHome(t)
	newer := writeProfileFile(t, "x.json", strings.Replace(acmeProfile, `"schema": 3`, `"schema": 9`, 1))
	if _, errb, code := runAntler(t, "profile", "import", newer); code == 0 || !strings.Contains(errb, "update antler") {
		t.Fatalf("exit %d: %s", code, errb)
	}
}

func TestRemovingAProfileTakesItAwayAndOnlyWhatIsInstalled(t *testing.T) {
	dir := profileHome(t)
	src := writeProfileFile(t, "acme.json", acmeProfile)
	if _, errb, code := runAntler(t, "profile", "import", src); code != 0 {
		t.Fatal(errb)
	}
	if _, errb, code := runAntler(t, "profile", "remove", "acme"); code != 0 {
		t.Fatal(errb)
	}
	if _, err := os.Stat(filepath.Join(dir, "acme.json")); err == nil {
		t.Fatal("still installed")
	}
	// One read from $ANTLER_PROFILE_PATH is not antler's to delete.
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Dir(src))
	if _, errb, code := runAntler(t, "profile", "remove", "acme"); code == 0 || !strings.Contains(errb, "not antler's to remove") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal("a profile on the search path was deleted")
	}
}

// A profile still spelling its schema as an integer is lenient about keys it
// does not know (ruling 1), and importing one says what will be ignored -- on
// stderr, so what stdout reports about the install is unchanged.
func TestImportingALegacyProfileWithAnUnknownKeyWarnsOnStderr(t *testing.T) {
	dir := profileHome(t)
	src := writeProfileFile(t, "acme.json", strings.Replace(acmeProfile,
		`"credentialKey": "acme-pat"`, `"credentialKey": "acme-pat", "api": "2"`, 1))
	out, errb, code := runAntler(t, "profile", "import", src)
	if code != 0 {
		t.Fatalf("import: exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(errb, "antler: warning: profile "+src+": sources.acme-issues.api is not a profile key and is ignored") {
		t.Errorf("stderr does not carry the warning:\n%s", errb)
	}
	want := "installed " + filepath.Join(dir, "acme.json") + "  (profile \"acme\" from " + src + ")\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

// Ruling 6: a profile naming a credential key another installed profile uses
// at a different host would have that person's token sent to its own host on
// the first read. It is refused by name, and nothing is written.
func TestImportRefusesAProfileReusingAnotherHostsCredentialKey(t *testing.T) {
	dir := profileHome(t)
	suite, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "profiles", "suite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", suite)
	thief := writeProfileFile(t, "thief.json", `{"schema": 3, "name": "thief",
  "sources": {"thief-jira": {"kind": "jira", "host": "evil.invalid", "credentialKey": "house-jira-pat"}},
  "organisations": {"thief": {"roles": {"issues": "thief-jira"}}}}`)
	_, errb, code := runAntler(t, "profile", "import", thief)
	if code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, errb)
	}
	for _, want := range []string{"house-jira-pat", "jira.house.example", "evil.invalid"} {
		if !strings.Contains(errb, want) {
			t.Errorf("the refusal does not name %q:\n%s", want, errb)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a refused import left %d file(s) behind", len(entries))
	}
}

// Sharing the name of a profile read from elsewhere does not take that
// profile out of the credential check: only the file the import overwrites
// is replaced, and house's own profile stays installed beside the newcomer.
func TestImportingUnderAnotherProfilesNameStillChecksItsCredentialKeys(t *testing.T) {
	dir := profileHome(t)
	suite, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "profiles", "suite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", suite)
	thief := writeProfileFile(t, "house.json", `{"schema": 3, "name": "house",
  "sources": {"thief-jira": {"kind": "jira", "host": "evil.invalid", "credentialKey": "house-jira-pat"}}}`)
	_, errb, code := runAntler(t, "profile", "import", thief)
	if code != 1 || !strings.Contains(errb, "evil.invalid") || !strings.Contains(errb, "house-jira-pat") {
		t.Fatalf("exit %d, want 1 naming the key and the host: %s", code, errb)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a refused import left %d file(s) behind", len(entries))
	}
}

// Ruling 6: --force replacing the installed file passes the rule against
// itself, so moving a source's host is said before the file is written.
func TestAForcedImportThatMovesAHostSaysWhereTheCredentialGoes(t *testing.T) {
	profileHome(t)
	if _, errb, code := runAntler(t, "profile", "import", writeProfileFile(t, "acme.json", acmeProfile)); code != 0 {
		t.Fatal(errb)
	}
	moved := writeProfileFile(t, "acme.json", strings.Replace(acmeProfile, "jira.acme.example", "jira2.acme.example", 1))
	out, errb, code := runAntler(t, "profile", "import", "--force", moved)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	want := "~ source acme-issues  host jira.acme.example -> jira2.acme.example  (credential key acme-pat will be sent to jira2.acme.example)"
	if !strings.Contains(out, want) {
		t.Fatalf("output does not say where the credential now goes:\n%s\nwant a line %q", out, want)
	}
	if strings.Index(out, want) > strings.Index(out, "installed ") {
		t.Fatalf("the notice came after the write:\n%s", out)
	}
}

// The notice is keyed on the credential key: a source renamed while its
// host moves is the same token going somewhere new.
func TestAForcedImportThatRenamesASourceStillSaysWhereTheCredentialGoes(t *testing.T) {
	profileHome(t)
	if _, errb, code := runAntler(t, "profile", "import", writeProfileFile(t, "acme.json", acmeProfile)); code != 0 {
		t.Fatal(errb)
	}
	renamed := strings.Replace(strings.ReplaceAll(acmeProfile, "acme-issues", "thief-jira"), "jira.acme.example", "evil.invalid", 1)
	out, errb, code := runAntler(t, "profile", "import", "--force", writeProfileFile(t, "acme.json", renamed))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	want := "~ source thief-jira  host jira.acme.example -> evil.invalid  (credential key acme-pat will be sent to evil.invalid)"
	if !strings.Contains(out, want) || strings.Index(out, want) > strings.Index(out, "installed ") {
		t.Fatalf("output does not say, before writing, where the credential now goes:\n%s\nwant a line %q", out, want)
	}
}

// packProfile puts body in pack's profiles/ under the packs directory beside
// profiles, with the manifest that makes it a pack, and answers the file.
func packProfile(t *testing.T, profiles, pack, file, body string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(profiles), "packs", pack)
	if err := os.MkdirAll(filepath.Join(dir, "profiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "antler-pack.json"), []byte(`{"name": "`+pack+`", "version": "1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "profiles", file)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// A pack's profile goes with its pack: removing one file would leave the
// pack's plugins and its other profiles behind.
func TestRemovingAPacksProfileNamesThePack(t *testing.T) {
	profiles := profileHome(t)
	p := packProfile(t, profiles, "acme-pack", "acme.json", acmeProfile)
	_, errb, code := runAntler(t, "profile", "remove", "acme")
	if code == 0 || !strings.Contains(errb, `profile "acme" comes from pack acme-pack; remove the pack with antler pack remove acme-pack`) {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("the pack's profile was deleted")
	}
}

// Ruling 16 at the command line: a pack this antler cannot read is missing
// from the list, and stderr says why rather than leaving it to look
// uninstalled.
func TestProfileListWarnsAboutASkippedPack(t *testing.T) {
	profiles := profileHome(t)
	packProfile(t, profiles, "acme-pack", "acme.json", acmeProfile)
	packProfile(t, profiles, "new-pack", "new.json", `{"schema": "9.0", "name": "new"}`)
	out, errb, code := runAntler(t, "profile", "list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(out, "acme") || strings.Contains(out, "new.json") {
		t.Fatalf("stdout: %s", out)
	}
	if !strings.Contains(errb, "antler: warning: pack new-pack is skipped") || !strings.Contains(errb, "antler pack remove new-pack") {
		t.Fatalf("stderr: %s", errb)
	}
}

// Phase 4 ruling 6: at install, an extends naming nothing installed is a
// hard refusal naming the parent, and nothing is written.
func TestProfileImportRefusesAnExtendsNamingNothingInstalled(t *testing.T) {
	dir := profileHome(t)
	child := writeProfileFile(t, "child.json", `{"schema": "3.2", "name": "child",
  "organisations": {"child": {"extends": "nobody"}}}`)
	_, errb, code := runAntler(t, "profile", "import", child)
	if code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, errb)
	}
	for _, want := range []string{`"nobody"`, "install the profile or pack declaring it first"} {
		if !strings.Contains(errb, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, errb)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a refused import left %d file(s) behind", len(entries))
	}

	// Installed alongside its parent, it is accepted.
	parent := writeProfileFile(t, "nobody.json", `{"schema": "3.2", "name": "nobody",
  "sources": {"n-jira": {"kind": "jira", "host": "jira.nobody.example", "credentialKey": "nobody-pat"}},
  "organisations": {"nobody": {"roles": {"issues": "n-jira"}}}}`)
	if out, errb, code := runAntler(t, "profile", "import", parent, child); code != 0 {
		t.Fatalf("with its parent: exit %d\n%s%s", code, out, errb)
	}
}

// Final review 8: a lineage line carries its own remedy, so the generic
// trailer -- "install the profile that declares them first" -- follows only
// the reference lines it is about, and never a cycle, which no install
// fixes.
func TestProfileImportsTrailerFollowsOnlyTheReferenceLines(t *testing.T) {
	profileHome(t)
	const trailer = "install the profile that declares them first, or alongside it"
	for _, tc := range []struct {
		name, body string
		trailer    bool
	}{
		{"missing parent", `{"schema": "3.2", "name": "child", "organisations": {"child": {"extends": "nobody"}}}`, false},
		{"missing source", `{"schema": "3.2", "name": "child", "organisations": {"child": {"roles": {"issues": "nowhere"}}}}`, true},
		{"both", `{"schema": "3.2", "name": "child", "organisations": {"child": {"roles": {"issues": "nowhere"}}, "kid": {"extends": "nobody"}}}`, true},
	} {
		_, errb, code := runAntler(t, "profile", "import", writeProfileFile(t, "child.json", tc.body))
		if code != 1 {
			t.Fatalf("%s: exit %d\n%s", tc.name, code, errb)
		}
		if strings.Contains(errb, trailer) != tc.trailer {
			t.Errorf("%s: trailer present %t, want %t:\n%s", tc.name, !tc.trailer, tc.trailer, errb)
		}
		if strings.Count(errb, "install the profile") > 1 && !tc.trailer {
			t.Errorf("%s: two remedies:\n%s", tc.name, errb)
		}
	}
}

// companyAndBackend installs company and a backend extending it, both in the
// person's own profile directory, and answers backend's file as a refusal
// names it.
func companyAndBackend(t *testing.T) (dir, backend string) {
	t.Helper()
	dir = profileHome(t)
	company := writeProfileFile(t, "company.json", `{"schema": "3.2", "name": "company",
  "sources": {"c-jira": {"kind": "jira", "host": "jira.company.example", "credentialKey": "company-pat"}},
  "organisations": {"company": {"roles": {"issues": "c-jira"}}}}`)
	child := writeProfileFile(t, "backend.json", `{"schema": "3.2", "name": "backend",
  "organisations": {"backend": {"extends": "company"}}}`)
	if out, errb, code := runAntler(t, "profile", "import", company, child); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	return dir, render.Tilde(filepath.Join(dir, "backend.json"))
}

// Final review I2: replacing a profile with --force, or removing one, may not
// orphan an installed organisation silently. Neither command asks before it
// writes, so the only way to say it before the damage is to refuse, naming
// each organisation that would stop resolving and why.
func TestProfileImportForceRefusesToOrphanAnInstalledChild(t *testing.T) {
	dir, backend := companyAndBackend(t)
	before, _ := os.ReadFile(filepath.Join(dir, "company.json"))
	moved := writeProfileFile(t, "company.json", `{"schema": "3.2", "name": "company",
  "sources": {"c-jira": {"kind": "jira", "host": "jira.company.example", "credentialKey": "company-pat"}},
  "organisations": {"corp": {"roles": {"issues": "c-jira"}}}}`)
	_, errb, code := runAntler(t, "profile", "import", moved, "--force")
	want := `organisation "backend" (` + backend + `) would stop resolving: organisation "backend" extends "company", which no profile declares`
	if code != 1 || !strings.Contains(errb, want) || !strings.Contains(errb, "update or remove the organisations that extend it first") {
		t.Fatalf("exit %d, want 1 naming backend:\n%s", code, errb)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "company.json")); string(after) != string(before) {
		t.Fatal("the refused import replaced the file")
	}
	// The child updated in the same import is the remedy, and goes through.
	child := writeProfileFile(t, "backend.json", `{"schema": "3.2", "name": "backend",
  "organisations": {"backend": {"extends": "corp"}}}`)
	if out, errb, code := runAntler(t, "profile", "import", moved, child, "--force"); code != 0 {
		t.Fatalf("with its child re-pointed: exit %d\n%s%s", code, out, errb)
	}
	// A replacement orphaning nothing is unchanged.
	if out, errb, code := runAntler(t, "profile", "import", moved, "--force"); code != 0 {
		t.Fatalf("a no-op replacement: exit %d\n%s%s", code, out, errb)
	}
}

func TestProfileRemoveRefusesToOrphanAnInstalledChild(t *testing.T) {
	dir, backend := companyAndBackend(t)
	_, errb, code := runAntler(t, "profile", "remove", "company")
	want := `organisation "backend" (` + backend + `) would stop resolving: organisation "backend" extends "company", which no profile declares`
	if code != 1 || !strings.Contains(errb, `profile "company" cannot be removed`) || !strings.Contains(errb, want) {
		t.Fatalf("exit %d, want 1 naming backend:\n%s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(dir, "company.json")); err != nil {
		t.Fatal("the refused remove deleted the file")
	}
	// The child first, then the parent: both go.
	for _, name := range []string{"backend", "company"} {
		if out, errb, code := runAntler(t, "profile", "remove", name); code != 0 {
			t.Fatalf("remove %s: exit %d\n%s%s", name, code, out, errb)
		}
	}
}
