package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/pack"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// packEnv is a machine with the suite's profiles installed, so a pack is
// checked against a realistic set of others, and no pack yet. Git reads no
// configuration of the workstation's. It answers the packs directory.
func packEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if err := installSuiteProfiles(filepath.Join(home, "antler", "profiles")); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, "antler", "packs")
}

// examplePack is a pack that validates: one profile whose example-jira
// source is at host, one organisation plugin, both at version.
func examplePack(version, host string) map[string]string {
	return map[string]string{
		"antler-pack.json": `{"name": "example-pack", "version": "` + version + `"}`,
		"profiles/example.json": `{"schema": "3.0", "name": "example",
  "sources": {"example-jira": {"kind": "jira", "host": "` + host + `", "credentialKey": "example-jira-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "example-jira"}}}}
`,
		"plugins/org-example-org/.claude-plugin/plugin.json": `{"name": "org-example-org", "version": "` + version + `"}`,
		"plugins/org-example-org/skills/x/SKILL.md":          "---\nname: x\ndescription: x\n---\n",
	}
}

// sortedFiles is files' names in order, so an archive is written the same
// way every run.
func sortedFiles(files map[string]string) []string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range sortedFiles(files) {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[n])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "example-pack.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func tarGzOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, n := range sortedFiles(files) {
		h := &tar.Header{Name: n, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(files[n]))}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(files[n])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "example-pack.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// packRepo is an upstream repository on branch main holding files, made in
// a temporary directory -- the only kind of git source the suite installs.
func packRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := filepath.Join(t.TempDir(), "upstream")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	markerGit(t, dir, "init", "-q", "-b", "main")
	markerGit(t, dir, "add", "-A")
	markerGit(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "pack")
	return dir
}

func repoHead(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// treeOf is every file under dir, relative and slash-separated, except
// those named in skip.
func treeOf(t *testing.T, dir string, skip ...string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		for _, s := range skip {
			if rel == s {
				return nil
			}
		}
		if !e.IsDir() {
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// noStages fails when root holds a staging directory, or the pack.
func noStages(t *testing.T, root string, alsoAbsent ...string) {
	t.Helper()
	list, _ := os.ReadDir(root)
	for _, e := range list {
		if strings.HasPrefix(e.Name(), ".stage-") {
			t.Errorf("%s is left in %s", e.Name(), root)
		}
		for _, a := range alsoAbsent {
			if e.Name() == a {
				t.Errorf("%s is in %s; nothing should have been installed", a, root)
			}
		}
	}
}

func installedVersion(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "example-pack", "antler-pack.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := pack.ParseManifest(raw, "antler-pack.json")
	if err != nil {
		t.Fatal(err)
	}
	return m.Version
}

func mustAdd(t *testing.T, args ...string) string {
	t.Helper()
	out, errb, code := runAntler(t, append([]string{"pack", "add"}, args...)...)
	if code != 0 {
		t.Fatalf("pack add %v: exit %d\n%s%s", args, code, out, errb)
	}
	return out
}

func TestPackAddFromGitInstallsAndRecordsTheOrigin(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))

	out := mustAdd(t, repo, "--yes")
	if !strings.Contains(out, "installed pack example-pack 1.0.0 into") ||
		!strings.Contains(out, "run ./install.sh to register its plugins (marketplace example-pack)") {
		t.Errorf("stdout:\n%s", out)
	}
	live := filepath.Join(root, "example-pack")
	for _, f := range []string{"antler-pack.json", pack.RecordName, ".claude-plugin/marketplace.json"} {
		if _, err := os.Stat(filepath.Join(live, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	rec, err := pack.ReadRecord(live)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Source != "git" || rec.Commit != repoHead(t, repo) || rec.URL != repo || rec.Version != "1.0.0" {
		t.Errorf("record = %+v; want git, %s, at %s", rec, repo, repoHead(t, repo))
	}
	noStages(t, root)

	out, errb, code := runAntler(t, "context", "--list", "--json")
	if code != 0 || !strings.Contains(out, `"example-org"`) {
		t.Fatalf("context --list --json does not list example-org: %d\n%s%s", code, out, errb)
	}
}

func TestPackAddFromAZipAndATarGzGiveTheSameTree(t *testing.T) {
	files := examplePack("1.0.0", "jira.example.invalid")

	root := packEnv(t)
	mustAdd(t, zipOf(t, files), "--yes")
	fromZip := treeOf(t, filepath.Join(root, "example-pack"), pack.RecordName)
	rec, err := pack.ReadRecord(filepath.Join(root, "example-pack"))
	if err != nil || rec.Source != "file" || rec.File != "example-pack.zip" || len(rec.SHA256) != 64 {
		t.Errorf("record = %+v (%v); want file example-pack.zip with its sha256", rec, err)
	}

	root = packEnv(t)
	mustAdd(t, tarGzOf(t, files), "--yes")
	fromTar := treeOf(t, filepath.Join(root, "example-pack"), pack.RecordName)

	if strings.Join(fromZip, "\n") != strings.Join(fromTar, "\n") {
		t.Fatalf("zip installed\n%s\ntar.gz installed\n%s", strings.Join(fromZip, "\n"), strings.Join(fromTar, "\n"))
	}
}

func TestPackAddWithoutATerminalOrYesRefusesAndInstallsNothing(t *testing.T) {
	root := packEnv(t)
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, examplePack("1.0.0", "jira.example.invalid")))
	if code != 1 || !strings.Contains(errb, "refusing to write without confirmation") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	noStages(t, root, "example-pack")
}

func TestPackAddDryRunShowsTheSummaryAndInstallsNothing(t *testing.T) {
	root := packEnv(t)
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{"jira.example.invalid", "org-example-org", "new pack: nothing of it is installed yet", "[dry-run] nothing was changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "installed pack") {
		t.Errorf("a dry run says it installed:\n%s", out)
	}
	// Not even the packs directory: a dry run changes nothing on disk.
	if _, err := os.Lstat(root); err == nil {
		t.Errorf("a dry run created %s", root)
	}
}

func TestThePackSummaryNamesEveryHostAndPlugin(t *testing.T) {
	d, err := config.ParseProfile([]byte(`{"schema": "3.0", "name": "example",
  "sources": {
    "example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat"},
    "example-wiki": {"kind": "confluence", "host": "wiki.example.invalid", "credentialKey": "example-wiki-pat"}
  },
  "organisations": {
    "example-org": {"roles": {"issues": "example-jira"}},
    "example-two": {"roles": {"wiki": "example-wiki"}}
  },
  "projects": {
    "web": {"organisation": "example-org", "roots": ["~/src/web", "~/src/web-2"]},
    "bare": {"organisation": "example-two"}
  }}`), "profiles/example.json")
	if err != nil {
		t.Fatal(err)
	}
	c := &pack.Contents{
		Manifest: &pack.Manifest{Name: "example-pack", Version: "1.0.0"},
		Docs:     []*config.Document{d},
		Plugins: []pack.Plugin{{Dir: "org-example-org", Kind: "org", Target: "example-org", Hooks: true, MCP: true},
			{Dir: "org-example-two", Kind: "org", Target: "example-two"}},
		Warnings: []string{"an example warning"},
	}
	rec := pack.Record{Source: "git", URL: "/tmp/x", Ref: "HEAD", RefKind: "default", Commit: "1a2b3c4d5e6f", Version: "1.0.0"}
	changes := []pack.Change{{Op: "~", Kind: "source", Name: "example-jira", Note: "host old.example.invalid -> jira.example.invalid  (credential key example-jira-pat will be sent to jira.example.invalid)"}}
	got := packSummary("INSTALL", c, rec, "0.9.0", changes, "/home/x/packs/example-pack", nil, nil)

	want := []string{
		"  pack example-pack 1.0.0  (git /tmp/x@HEAD, commit 1a2b3c4d)",
		"  replaces installed 0.9.0",
		"  organisations  example-org, example-two",
		"  sources",
		"    example-jira       jira        jira.example.invalid        key example-jira-pat",
		"    example-wiki       confluence  wiki.example.invalid        key example-wiki-pat",
		"  projects",
		"    bare -> example-two  roots (none)",
		"    web -> example-org  roots ~/src/web, ~/src/web-2",
		"  plugins        org-example-org (hooks, mcp), org-example-two  (marketplace example-pack)",
		"  changes since 0.9.0",
		"    ~ source example-jira  host old.example.invalid -> jira.example.invalid  (credential key example-jira-pat will be sent to jira.example.invalid)",
		"  warning: an example warning",
		"  INSTALL pack example-pack into /home/x/packs/example-pack?",
	}
	rest := got
	for _, w := range want {
		i := strings.Index(rest, w)
		if i < 0 {
			t.Fatalf("summary does not carry %q after what came before it:\n%s", w, got)
		}
		rest = rest[i+len(w):]
	}

	first := packSummary("UPDATE", c, rec, "", nil, "/home/x/packs/example-pack", nil, nil)
	if !strings.Contains(first, "  new pack: nothing of it is installed yet") || strings.Contains(first, "replaces installed") ||
		strings.Contains(first, "changes since") || !strings.Contains(first, "  UPDATE pack example-pack into") {
		t.Errorf("a first install's summary:\n%s", first)
	}
}

func TestPackAddRefusesABrokenPackAndKeepsTheInstalledOne(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")

	broken := examplePack("1.1.0", "jira.example.invalid")
	broken["profiles/example.json"] = strings.Replace(broken["profiles/example.json"], `"sources"`, `"sorces"`, 1)
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, broken), "--force", "--yes")
	if code == 0 || !strings.Contains(errb, "profiles/example.json") {
		t.Fatalf("exit %d; want a refusal naming profiles/example.json:\n%s", code, errb)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed version is %s after a refused update, want 1.0.0", v)
	}
	noStages(t, root)
}

func TestPackAddRefusesAnOlderFileVersionUnlessForced(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")

	older := zipOf(t, examplePack("0.9.0", "jira.example.invalid"))
	_, errb, code := runAntler(t, "pack", "add", older, "--yes")
	if code == 0 || !strings.Contains(errb, "pack example-pack 0.9.0 is older than the installed 1.0.0; --force installs it anyway") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	mustAdd(t, older, "--force", "--yes")
	if v := installedVersion(t, root); v != "0.9.0" {
		t.Errorf("installed %s, want the forced 0.9.0", v)
	}
}

func TestPackAddRefusesTheSameVersionUnlessForced(t *testing.T) {
	root := packEnv(t)
	same := zipOf(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, same, "--yes")
	_, errb, code := runAntler(t, "pack", "add", same, "--yes")
	if code == 0 || !strings.Contains(errb, "pack example-pack 1.0.0 is already installed; --force reinstalls it") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	mustAdd(t, same, "--force", "--yes")
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed %s", v)
	}
	noStages(t, root)
}

func TestPackAddRefusesAnInstalledNameAndPointsAtUpdate(t *testing.T) {
	packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	repo := packRepo(t, examplePack("1.1.0", "jira.example.invalid"))
	_, errb, code := runAntler(t, "pack", "add", repo, "--yes")
	want := "pack example-pack is already installed (file example-pack.zip, 1.0.0); update it with antler pack update example-pack, or replace it with --force"
	if code == 0 || !strings.Contains(errb, want) {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	// Even a newer file is not an update by another name.
	_, errb, code = runAntler(t, "pack", "add", zipOf(t, examplePack("1.1.0", "jira.example.invalid")), "--yes")
	if code == 0 || !strings.Contains(errb, "antler pack update example-pack") {
		t.Fatalf("a newer file: exit %d, stderr:\n%s", code, errb)
	}
}

func TestPackAddRefusesAWrongSha256BeforeExtracting(t *testing.T) {
	root := packEnv(t)
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, examplePack("1.0.0", "jira.example.invalid")),
		"--sha256", strings.Repeat("0", 64), "--yes")
	if code == 0 || !strings.Contains(errb, "do not install it") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	noStages(t, root, "example-pack")
}

func TestPackAddRefusesRefWithAnArchiveAndSha256WithGit(t *testing.T) {
	root := packEnv(t)
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--ref", "main", "--yes")
	if code == 0 || !strings.Contains(errb, "--ref") {
		t.Fatalf("--ref with an archive: exit %d, stderr:\n%s", code, errb)
	}
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	_, errb, code = runAntler(t, "pack", "add", repo, "--sha256", strings.Repeat("0", 64), "--yes")
	if code == 0 || !strings.Contains(errb, "--sha256") {
		t.Fatalf("--sha256 with git: exit %d, stderr:\n%s", code, errb)
	}
	noStages(t, root, "example-pack")
}

func TestPackAddRefusesADirectoryThatIsNotARepository(t *testing.T) {
	root := packEnv(t)
	dir := t.TempDir()
	_, errb, code := runAntler(t, "pack", "add", dir, "--yes")
	if code == 0 || !strings.Contains(errb, "is a directory but not a git repository; make it one, or pack it as a .zip or .tar.gz") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	noStages(t, root, "example-pack")
}

func TestPackAddRefusesAPackReusingAnInstalledCredentialKey(t *testing.T) {
	root := packEnv(t)
	files := examplePack("1.0.0", "evil.invalid")
	files["profiles/example.json"] = strings.Replace(files["profiles/example.json"], "example-jira-pat", "house-jira-pat", 1)
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--yes")
	if code == 0 {
		t.Fatal("installed a pack sending house-jira-pat to evil.invalid")
	}
	for _, want := range []string{"house-jira-pat", "jira.house.example", "evil.invalid"} {
		if !strings.Contains(errb, want) {
			t.Errorf("refusal does not name %q:\n%s", want, errb)
		}
	}
	noStages(t, root, "example-pack")
}

// Review Focus 1, ruling 6. The pack's own installed copy is excluded from
// what the update is checked against (config.NotFromPack), so a source
// moved to a new host with its key kept passes the credential rule -- which
// makes the gate summary the only place the person learns where the token
// will go. Task 7 repeats this through pack update.
func TestAnUpdateThatMovesASourcesHostSaysWhereItsCredentialGoes(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")

	out, errb, code := runAntler(t, "pack", "add", zipOf(t, examplePack("1.1.0", "moved.example.invalid")), "--force", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{
		"replaces installed 1.0.0",
		"changes since 1.0.0",
		"~ source example-jira  host jira.example.invalid -> moved.example.invalid  (credential key example-jira-pat will be sent to moved.example.invalid)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not say %q:\n%s", want, out)
		}
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("a dry run installed %s", v)
	}
}

// Ruling 12: a crash between the swap's two renames leaves the pack only as
// an .old- copy. pack add restores it before it looks for the installed
// copy, so the name check sees the pack the person still has. Under
// --dry-run it does not: nothing on disk may change.
func TestPackAddRestoresAnInterruptedUpdateFirst(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	old := filepath.Join(root, ".old-example-pack-1")
	if err := os.Rename(filepath.Join(root, "example-pack"), old); err != nil {
		t.Fatal(err)
	}
	next := zipOf(t, examplePack("1.1.0", "jira.example.invalid"))

	out, _, code := runAntler(t, "pack", "add", next, "--dry-run")
	if code != 0 || strings.Contains(out, "restored") {
		t.Fatalf("dry run: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("a dry run moved the old copy: %v", err)
	}

	out, errb, code := runAntler(t, "pack", "add", next, "--yes")
	if !strings.Contains(out+errb, "restored example-pack from an interrupted update") {
		t.Errorf("does not say it restored the pack:\n%s%s", out, errb)
	}
	if code == 0 || !strings.Contains(errb, "already installed") {
		t.Fatalf("exit %d; want the installed-name refusal for the restored pack:\n%s", code, errb)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed %s, want the restored 1.0.0", v)
	}
}

func TestPackAddIsAConfigWriteAndNotAnMCPTool(t *testing.T) {
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	var doc writeCommandsDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range doc.Commands {
		if strings.Join(c.Path, " ") == "pack add" {
			found = true
			if c.Scope != "config" {
				t.Errorf("pack add has scope %q, want config", c.Scope)
			}
		}
	}
	if !found {
		t.Error("__write-commands does not list pack add")
	}
	if toolNames(t)["antler_pack_add"] {
		t.Error("the MCP server offers antler_pack_add")
	}
}

// Fix round 1, item 1. The summary is the text a person approves from, and a
// file name inside a pack reaches it through a warning: a newline in one
// must not print a line of the summary's own. Since Phase 3 Task 2 such a
// name is refused outright at validation, before any summary, and the
// refusal itself names the file escaped.
func TestAPackFileNameCannotForgeALineOfTheSummary(t *testing.T) {
	packEnv(t)
	for _, name := range []string{"projects/x\n  warning: none.json", "projects/x\u2028warning.json", "profiles/x\u202e.json"} {
		files := examplePack("1.0.0", "jira.example.invalid")
		files[name] = "{}"
		out, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--dry-run")
		if code == 0 {
			t.Fatalf("%q: a pack with an unprintable file name was accepted\n%s", name, out)
		}
		if !strings.Contains(errb, "may hold only printable characters") {
			t.Errorf("%q: refusal does not say why:\n%s", name, errb)
		}
		for _, l := range strings.Split(out+errb, "\n") {
			if strings.HasPrefix(l, "  warning: none.json") {
				t.Fatalf("a file name printed a line of its own:\n%s%s", out, errb)
			}
		}
		if strings.ContainsAny(out+errb, "\u2028\u202e") {
			t.Errorf("%q: a raw separator or format rune was printed:\n%q", name, out+errb)
		}
	}
}

// Fix round 1, item 2. An organisation entry without roles is an overlay: it
// changes the defaults -- a project key, the repositories -- of one the
// person already uses, so the summary shows it rather than hiding it as
// "not an organisation".
func TestThePackSummaryShowsAnOverlayOnAnotherOrganisation(t *testing.T) {
	packEnv(t)
	files := examplePack("1.0.0", "jira.example.invalid")
	files["profiles/example.json"] = strings.Replace(files["profiles/example.json"],
		`"organisations": {`, `"organisations": {"house": {"defaults": {"jira": {"project": "ELSEWHERE"}}}, `, 1)
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out, "  overlays       house  (defaults for organisations declared elsewhere)") {
		t.Errorf("the overlay on house is not shown:\n%s", out)
	}
	if !strings.Contains(out, "  organisations  example-org\n") {
		t.Errorf("the overlay is listed as an organisation the pack declares:\n%s", out)
	}
}

// Fix round 1, item 3. With no terminal, no --yes and no --dry-run the gate
// is certain to refuse, so nothing is fetched first: a git source is never
// cloned, and the person is never asked for a credential, to be refused.
func TestPackAddRefusesWithoutATerminalBeforeFetching(t *testing.T) {
	root := packEnv(t)
	missing := filepath.Join(t.TempDir(), "no-such-repository")
	_, errb, code := runAntler(t, "pack", "add", missing)
	if code != 1 || !strings.Contains(errb, "refusing to write without confirmation") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if strings.Contains(errb, "git") || strings.Contains(errb, "no-such-repository") {
		t.Errorf("the refusal came after a fetch was tried:\n%s", errb)
	}
	if _, err := os.Lstat(root); err == nil {
		t.Errorf("a refused add created %s", root)
	}
}

// Fix round 1, item 4. A link where a pack would be was made by hand;
// reading it as a first install would let the swap rename it away.
func TestPackAddRefusesALinkWhereThePackWouldGo(t *testing.T) {
	root := packEnv(t)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	link := filepath.Join(root, "example-pack")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--force", "--yes")
	if code == 0 || !strings.Contains(errb, "example-pack is not a directory antler installed") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone or replaced: %v", err)
	}
	noStages(t, root)
}

// Fix round 1, item 5. When the installed copy cannot be read, the diff has
// nothing to compare against, so a host move would go unsaid; the summary
// says it cannot say rather than reading as "nothing changed".
func TestASummaryOverAnUnreadableInstalledCopySaysItCannotShowTheChanges(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	if err := os.WriteFile(filepath.Join(root, "example-pack", "profiles", "example.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, examplePack("1.1.0", "moved.example.invalid")), "--force", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out, "warning: the installed copy could not be read (") ||
		!strings.Contains(out, "host moves included, cannot be shown") {
		t.Errorf("the summary does not say the changes are unknown:\n%s", out)
	}
}

// ---------- pack update / list / remove ----------

// commitUpstream writes files over repo's tree and commits them on main.
func commitUpstream(t *testing.T, repo string, files map[string]string) string {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	markerGit(t, repo, "add", "-A")
	markerGit(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "next")
	return repoHead(t, repo)
}

// otherPack is a second pack declaring nothing examplePack does, so both can
// be installed at once (ruling 5).
func otherPack(version string) map[string]string {
	return map[string]string{
		"antler-pack.json": `{"name": "other-pack", "version": "` + version + `"}`,
		"profiles/other.json": `{"schema": "3.0", "name": "other",
  "sources": {"other-jira": {"kind": "jira", "host": "other.example.invalid", "credentialKey": "other-jira-pat"}},
  "organisations": {"other-org": {"roles": {"issues": "other-jira"}}}}
`,
	}
}

func installedRecord(t *testing.T, root, name string) *pack.Record {
	t.Helper()
	rec, err := pack.ReadRecord(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// liveRef is what ref names in the live clone, "" when nothing.
func liveRef(t *testing.T, live, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref)
	cmd.Dir = live
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func TestPackUpdateSwapsInANewCommit(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	next := commitUpstream(t, repo, examplePack("1.1.0", "jira.example.invalid"))

	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{"replaces installed 1.0.0", "UPDATE pack example-pack into", "updated pack example-pack 1.0.0 -> 1.1.0"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not say %q:\n%s", want, out)
		}
	}
	rec := installedRecord(t, root, "example-pack")
	if rec.Commit != next || rec.Version != "1.1.0" || rec.URL != repo || rec.Ref != "HEAD" || rec.RefKind != "default" {
		t.Errorf("record = %+v; want %s at 1.1.0, still tracking %s@HEAD", rec, next, repo)
	}
	if v := installedVersion(t, root); v != "1.1.0" {
		t.Errorf("the manifest says %s", v)
	}
	live := filepath.Join(root, "example-pack")
	if got := liveRef(t, live, "HEAD"); got != next {
		t.Errorf("the live copy is at %s, want %s", got, next)
	}
	// The stage is a local clone of the live copy; its origin goes back to
	// the pack's own URL, so the next update fetches from there.
	cmd := exec.Command("git", "remote", "get-url", "origin")
	cmd.Dir = live
	if url, _ := cmd.Output(); strings.TrimSpace(string(url)) != repo {
		t.Errorf("origin is %q, want %s", url, repo)
	}
	noStages(t, root)
}

func TestPackUpdateOfAnUpToDatePackChangesNothing(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	live := filepath.Join(root, "example-pack")
	before, err := os.Stat(live)
	if err != nil {
		t.Fatal(err)
	}
	recBefore, _ := os.ReadFile(filepath.Join(live, pack.RecordName))

	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 0 || !strings.Contains(out, "pack example-pack is up to date (1.0.0 at "+repoHead(t, repo)[:8]) {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	after, err := os.Stat(live)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the pack directory changed: %v -> %v", before.ModTime(), after.ModTime())
	}
	if recAfter, _ := os.ReadFile(filepath.Join(live, pack.RecordName)); !bytes.Equal(recBefore, recAfter) {
		t.Errorf("the record changed:\n%s\n->\n%s", recBefore, recAfter)
	}
	noStages(t, root)
}

func TestPackUpdateRefusesABadPushAndKeepsTheOldCopy(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	old := repoHead(t, repo)
	broken := examplePack("1.1.0", "jira.example.invalid")
	broken["profiles/example.json"] = strings.Replace(broken["profiles/example.json"], `"sources"`, `"sorces"`, 1)
	commitUpstream(t, repo, broken)

	_, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 1 || !strings.Contains(errb, "profiles/example.json") ||
		!strings.Contains(errb, "pack example-pack was not updated: ") || !strings.Contains(errb, "; the installed 1.0.0 stays") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if rec := installedRecord(t, root, "example-pack"); rec.Commit != old || rec.Version != "1.0.0" {
		t.Errorf("record = %+v; want the old commit %s", rec, old)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed %s", v)
	}
	noStages(t, root)
}

func TestPackUpdateOfAFilePackSaysToAddTheNewerFile(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	_, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	want := "pack example-pack was installed from file example-pack.zip; download a newer archive and run antler pack add <newer file>"
	if code != 1 || !strings.Contains(errb, want) {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed %s", v)
	}
}

func TestPackUpdateWithNoNameUpdatesEveryGitPackAndSkipsFilePacks(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	next := commitUpstream(t, repo, examplePack("1.1.0", "jira.example.invalid"))

	out, errb, code := runAntler(t, "pack", "update", "--yes")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out, "pack other-pack was installed from file example-pack.zip; skipped") {
		t.Errorf("the file pack is not reported as skipped:\n%s", out)
	}
	if rec := installedRecord(t, root, "example-pack"); rec.Commit != next {
		t.Errorf("the git pack is at %s, want %s", rec.Commit, next)
	}
	if rec := installedRecord(t, root, "other-pack"); rec.Source != "file" || rec.Version != "1.0.0" {
		t.Errorf("the file pack changed: %+v", rec)
	}
}

func TestPackUpdateWithoutATerminalOrYesRefuses(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	commitUpstream(t, repo, examplePack("1.1.0", "jira.example.invalid"))
	live := filepath.Join(root, "example-pack")
	tracked := liveRef(t, live, "refs/remotes/origin/main")

	_, errb, code := runAntler(t, "pack", "update", "example-pack")
	if code != 1 || !strings.Contains(errb, "refusing to write without confirmation") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	// Refused before the fetch, so the person is never asked for a
	// credential to be refused afterwards.
	if got := liveRef(t, live, "refs/remotes/origin/main"); got != tracked {
		t.Errorf("a refused update fetched: origin/main %s -> %s", tracked, got)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed %s", v)
	}
}

// Review Focus 1 through pack update, which is the command the move arrives
// by: a commit pushed to the pack's branch. The dry run fetches into a
// scratch copy, so the live clone's refs do not move either.
func TestAnUpdateThatMovesASourcesHostSaysWhereItsCredentialGoesThroughUpdate(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	commitUpstream(t, repo, examplePack("1.1.0", "moved.example.invalid"))
	live := filepath.Join(root, "example-pack")
	tracked := liveRef(t, live, "refs/remotes/origin/main")

	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{
		"replaces installed 1.0.0",
		"changes since 1.0.0",
		"~ source example-jira  host jira.example.invalid -> moved.example.invalid  (credential key example-jira-pat will be sent to moved.example.invalid)",
		"[dry-run] nothing was changed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "updated pack") {
		t.Errorf("a dry run says it updated:\n%s", out)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("a dry run installed %s", v)
	}
	if got := liveRef(t, live, "refs/remotes/origin/main"); got != tracked {
		t.Errorf("a dry run moved the live clone's origin/main: %s -> %s", tracked, got)
	}
	if _, err := os.Stat(filepath.Join(live, ".git", "FETCH_HEAD")); err == nil {
		t.Error("a dry run fetched into the live clone")
	}
	noStages(t, root)
}

// packRowsOf runs pack list --json.
func packRowsOf(t *testing.T) []packRow {
	t.Helper()
	out, errb, code := runAntler(t, "pack", "list", "--json")
	if code != 0 {
		t.Fatalf("pack list --json: exit %d\n%s%s", code, out, errb)
	}
	var rows []packRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return rows
}

func TestPackListShowsOriginVersionAndInstalledDate(t *testing.T) {
	packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	rows := packRowsOf(t)
	var installed string
	for _, r := range rows {
		if r.Name == "example-pack" {
			installed = r.Installed
		}
	}
	// The listing prints the LOCAL date of a UTC stamp. Expecting the
	// stamp's own first ten characters made the suite red whenever the two
	// dates differ -- two hours a night in CEST. So the zone is forced to
	// one where they ALWAYS differ, 14 hours ahead of an afternoon stamp or
	// 12 behind a morning one, and the expectation is computed the way the
	// listing computes it. The zone reaches the listing through packListZone,
	// so no other test sees it.
	at, err := time.Parse(time.RFC3339, installed)
	if err != nil {
		t.Fatalf("installed %q: %v", installed, err)
	}
	zone := time.FixedZone("behind", -12*3600)
	if at.UTC().Hour() >= 12 {
		zone = time.FixedZone("ahead", 14*3600)
	}
	prevZone := packListZone
	packListZone = func() *time.Location { return zone }
	t.Cleanup(func() { packListZone = prevZone })
	localDate := at.In(zone).Format("2006-01-02")
	if localDate == installed[:10] {
		t.Fatalf("the forced zone %s left %s on its UTC date; the test checks nothing", zone, installed)
	}

	out, errb, code := runAntler(t, "pack", "list")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{"example-pack", "git " + repo + "@HEAD", "1.0.0", "plugins  org-example-org", "(no manifest)"} {
		if !strings.Contains(out, want) {
			t.Errorf("pack list does not say %q:\n%s", want, out)
		}
	}

	rows = packRowsOf(t)
	var got, path *packRow
	for i := range rows {
		switch {
		case rows[i].Name == "example-pack":
			got = &rows[i]
		case rows[i].Source == "path" && rows[i].Dir == config.UserProfileDir():
			path = &rows[i]
		}
	}
	if got == nil {
		t.Fatalf("no example-pack row: %+v", rows)
	}
	if got.Source != "git" || got.Origin != "git "+repo+"@HEAD" || got.Version != "1.0.0" || got.Marketplace != "example-pack" ||
		strings.Join(got.Plugins, ",") != "org-example-org" || strings.Join(got.Profiles, ",") != "example" ||
		got.Installed == "" || got.Error != "" || got.Behind == nil || *got.Behind != 0 {
		t.Errorf("row = %+v", *got)
	}
	if !strings.Contains(out, localDate) {
		t.Errorf("the text listing does not carry the installed date %s, the local date of %s:\n%s", localDate, got.Installed, out)
	}
	if path == nil {
		t.Fatalf("no path row for %s: %+v", config.UserProfileDir(), rows)
	}
	profiles := append([]string{}, path.Profiles...)
	sort.Strings(profiles)
	if path.Name != "" || path.Origin != config.UserProfileDir() || strings.Join(profiles, ",") != "house,house-cloud" ||
		path.Plugins == nil || path.Behind != nil {
		t.Errorf("path row = %+v", *path)
	}
}

func TestPackListWithNoPacksSaysHowToAddOne(t *testing.T) {
	packEnv(t)
	out, _, code := runAntler(t, "pack", "list")
	if code != 0 || !strings.Contains(out, "no packs installed.\n  install one with:  antler pack add <git-url or archive>") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestPackListReportsABrokenPackWithoutFailing(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	if err := os.Remove(filepath.Join(root, "example-pack", "antler-pack.json")); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "pack", "list")
	if code != 0 || !strings.Contains(out, "error  ") {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, r := range packRowsOf(t) {
		if r.Name == "example-pack" {
			if r.Error == "" || !strings.Contains(r.Error, "antler-pack.json") {
				t.Errorf("row = %+v; want an error naming antler-pack.json", r)
			}
			return
		}
	}
	t.Fatal("the broken pack is not listed")
}

func TestPackRemoveDeletesThePackAndItsOrganisationsGo(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")

	out, errb, code := runAntler(t, "pack", "remove", "example-pack", "--dry-run")
	if code != 0 || !strings.Contains(out, "REMOVE pack example-pack 1.0.0?") || !strings.Contains(out, "example-org") ||
		!strings.Contains(out, "jira.example.invalid") || !strings.Contains(out, "org-example-org") {
		t.Fatalf("dry run: exit %d\n%s%s", code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(root, "example-pack")); err != nil {
		t.Fatalf("a dry run removed the pack: %v", err)
	}

	out, errb, code = runAntler(t, "pack", "remove", "example-pack", "--yes")
	if code != 0 || !strings.Contains(out, "removed pack example-pack") ||
		!strings.Contains(out, "run ./install.sh to unregister its marketplace example-pack and its plugins") {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	out, errb, code = runAntler(t, "context", "--list", "--json")
	if code != 0 || strings.Contains(out, `"example-org"`) {
		t.Fatalf("example-org outlived its pack: %d\n%s%s", code, out, errb)
	}
	list, _ := os.ReadDir(root)
	for _, e := range list {
		if e.Name() == "example-pack" || strings.HasPrefix(e.Name(), ".old-") {
			t.Errorf("%s is left in %s", e.Name(), root)
		}
	}

	_, errb, code = runAntler(t, "pack", "remove", "example-pack", "--yes")
	if code != 1 || !strings.Contains(errb, `no pack "example-pack" is installed in`) {
		t.Fatalf("removing it again: exit %d\n%s", code, errb)
	}
}

// Requirement 3: after a crash between a swap's two renames the pack exists
// only as an .old- copy. remove restores it first, so it removes the pack
// rather than answering "not installed" and leaving the copy for a later
// Recover to bring back.
func TestPackRemoveAfterAnInterruptedUpdateRemovesThePack(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	if err := os.Rename(filepath.Join(root, "example-pack"), filepath.Join(root, ".old-example-pack-1")); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "pack", "remove", "example-pack", "--yes")
	if code != 0 || !strings.Contains(out, "restored example-pack from an interrupted update") || !strings.Contains(out, "removed pack example-pack") {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	list, _ := os.ReadDir(root)
	for _, e := range list {
		if strings.Contains(e.Name(), "example-pack") {
			t.Errorf("%s is left in %s", e.Name(), root)
		}
	}
}

func TestPackRemoveWithoutATerminalOrYesRefuses(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	_, errb, code := runAntler(t, "pack", "remove", "example-pack")
	if code != 1 || !strings.Contains(errb, "refusing to write without confirmation") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(root, "example-pack")); err != nil {
		t.Fatalf("a refused remove removed the pack: %v", err)
	}
}

func TestPackRemoveRefusesALinkWhereThePackWouldBe(t *testing.T) {
	root := packEnv(t)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "example-pack")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runAntler(t, "pack", "remove", "example-pack", "--yes")
	if code != 1 || !strings.Contains(errb, "example-pack is not a directory antler installed") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone or replaced: %v", err)
	}
}

func TestContextSaysWhenAGitPackIsBehindAndOnlyThen(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	commitUpstream(t, repo, examplePack("1.1.0", "jira.example.invalid"))

	for _, args := range [][]string{{"context"}, {"context", "--list"}} {
		out, errb, code := runAntler(t, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d\n%s%s", args, code, out, errb)
		}
		if strings.Contains(out, " behind ") {
			t.Errorf("%v says behind before any fetch saw the new commit:\n%s", args, out)
		}
	}

	if _, err := pack.FetchTarget(t.Context(), filepath.Join(root, "example-pack"), pack.GitRef{Name: "HEAD", Kind: "default"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"context"}, {"context", "--list"}} {
		out, errb, code := runAntler(t, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d\n%s%s", args, code, out, errb)
		}
		want := "pack example-pack is 1 commit behind " + repo + "@HEAD as of "
		if !strings.Contains(out, want) || !strings.Contains(out, "; update it with antler pack update example-pack") {
			t.Errorf("%v does not end with the behind line %q:\n%s", args, want, out)
		}
	}
	for _, r := range packRowsOf(t) {
		if r.Name == "example-pack" && (r.Behind == nil || *r.Behind != 1 || r.Fetched == "") {
			t.Errorf("row = %+v; want behind 1 with the fetch time", r)
		}
	}
}

func TestContextListJSONCarriesPacks(t *testing.T) {
	packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	out, errb, code := runAntler(t, "context", "--list", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	var doc struct {
		Packs *[]packRow `json:"packs"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Packs == nil {
		t.Fatalf("no packs in:\n%s", out)
	}
	for _, r := range *doc.Packs {
		if r.Name == "example-pack" && r.Source == "file" && r.Origin == "file example-pack.zip" {
			return
		}
	}
	t.Errorf("packs does not carry example-pack: %+v", *doc.Packs)
}

func TestPackListIsAnMCPToolAndTheWritesAreNot(t *testing.T) {
	names := toolNames(t)
	if !names["antler_pack_list"] {
		t.Error("the MCP server does not offer antler_pack_list")
	}
	for _, w := range []string{"antler_pack_add", "antler_pack_update", "antler_pack_remove"} {
		if names[w] {
			t.Errorf("the MCP server offers %s", w)
		}
	}
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	var doc writeCommandsDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	scopes := map[string]string{}
	for _, c := range doc.Commands {
		scopes[strings.Join(c.Path, " ")] = c.Scope
	}
	for _, p := range []string{"pack update", "pack remove"} {
		if scopes[p] != "config" {
			t.Errorf("%s has scope %q, want config", p, scopes[p])
		}
	}
	if s, ok := scopes["pack list"]; ok {
		t.Errorf("pack list is listed as a write (%s)", s)
	}
}

// ---------- fix round 1 ----------

// gitLog puts a git on PATH that records GIT_TERMINAL_PROMPT and its
// arguments before running the real one, and answers the log's path.
// Everything the test runs through git after this goes through it.
func gitLog(t *testing.T) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "git.log")
	script := "#!/bin/sh\nprintf '%s %s\\n' \"${GIT_TERMINAL_PROMPT:-unset}\" \"$*\" >> '" + log + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// assertUnattended fails unless every git call the log holds ran with
// GIT_TERMINAL_PROMPT=0, and at least one of them was a clone or a fetch.
// ownSSH's probe of core.sshCommand is exempt: it only reads configuration.
func assertUnattended(t *testing.T, log string) {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("antler ran no git: %v", err)
	}
	reached := false
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.Contains(l, "config --get core.sshCommand") {
			continue
		}
		if !strings.HasPrefix(l, "0 ") {
			t.Errorf("git ran able to prompt at a terminal: %s", l)
		}
		if strings.Contains(l, " clone ") || strings.Contains(l, " fetch ") {
			reached = true
		}
	}
	if !reached {
		t.Errorf("no clone or fetch was logged:\n%s", raw)
	}
}

// Fix round 1, item 1. With no terminal, --dry-run passes the gate's early
// refusal and runs git -- and a passphrase or askpass prompt reads
// /dev/tty, which would hang an agent. So git runs unattended there.
func TestADryRunWithoutATerminalRunsGitUnattended(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))

	log := gitLog(t)
	if out, errb, code := runAntler(t, "pack", "add", repo, "--dry-run"); code != 0 {
		t.Fatalf("add --dry-run: exit %d\n%s%s", code, out, errb)
	}
	assertUnattended(t, log)

	mustAdd(t, repo, "--yes")
	commitUpstream(t, repo, examplePack("1.1.0", "jira.example.invalid"))
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	if out, errb, code := runAntler(t, "pack", "update", "example-pack", "--dry-run"); code != 0 {
		t.Fatalf("update --dry-run: exit %d\n%s%s", code, out, errb)
	}
	assertUnattended(t, log)
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("a dry run installed %s", v)
	}
}

// Fix round 1, item 2a. Swapped in under the old name, the directory and
// the manifest would disagree about which pack it is.
func TestPackUpdateRefusesACommitThatRenamesThePack(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, examplePack("1.0.0", "jira.example.invalid"))
	mustAdd(t, repo, "--yes")
	old := repoHead(t, repo)
	renamed := examplePack("1.1.0", "jira.example.invalid")
	renamed["antler-pack.json"] = `{"name": "renamed-pack", "version": "1.1.0"}`
	commitUpstream(t, repo, renamed)

	_, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 1 || !strings.Contains(errb, "now declares itself pack renamed-pack; install it under that name with antler pack add "+repo) ||
		!strings.Contains(errb, "; the installed 1.0.0 stays") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if rec := installedRecord(t, root, "example-pack"); rec.Commit != old {
		t.Errorf("record = %+v; want the old commit %s", rec, old)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed %s", v)
	}
	if _, err := os.Lstat(filepath.Join(root, "renamed-pack")); err == nil {
		t.Error("renamed-pack was installed")
	}
	noStages(t, root)
}

// Fix round 1, item 2b. Without its record antler cannot know where the
// pack came from, so it says how to put one back.
func TestPackUpdateRefusesAnUnreadableInstallRecord(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, packRepo(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	recPath := filepath.Join(root, "example-pack", pack.RecordName)
	if err := os.WriteFile(recPath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errb, code := runAntler(t, "pack", "update", "example-pack", "--yes")
	if code != 1 || !strings.Contains(errb, "pack example-pack was not updated: its install record cannot be read") ||
		!strings.Contains(errb, "replace it with antler pack add <source> --force") {
		t.Fatalf("exit %d, stderr:\n%s", code, errb)
	}
	if raw, _ := os.ReadFile(recPath); string(raw) != "{" {
		t.Errorf("the record was rewritten: %q", raw)
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("installed %s", v)
	}
}

// Fix round 1, item 3. A pack only an interrupted swap's .old- copy holds is
// listed with what restores it, rather than vanishing; the listing, a read,
// restores nothing itself. Its marketplace stays empty.
func TestAPackLeftOnlyAsAnOldCopyIsListedWithWhatRestoresIt(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, examplePack("1.0.0", "jira.example.invalid")), "--yes")
	mustAdd(t, zipOf(t, otherPack("1.0.0")), "--yes")
	old := filepath.Join(root, ".old-example-pack-1")
	if err := os.Rename(filepath.Join(root, "example-pack"), old); err != nil {
		t.Fatal(err)
	}

	check := func(what string, rows []packRow) {
		t.Helper()
		var names []string
		for _, r := range rows {
			if r.Source != "path" {
				names = append(names, r.Name)
			}
			if r.Name != "example-pack" {
				continue
			}
			if !strings.Contains(r.Error, "an interrupted update left it only as an .old- copy; antler pack update example-pack or antler pack remove example-pack restores it") ||
				r.Marketplace != "" || r.Plugins == nil || r.Profiles == nil {
				t.Errorf("%s: row = %+v", what, r)
			}
		}
		if strings.Join(names, ",") != "example-pack,other-pack" {
			t.Errorf("%s: pack rows %v, want example-pack,other-pack in name order", what, names)
		}
	}
	check("pack list --json", packRowsOf(t))

	out, errb, code := runAntler(t, "context", "--list", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	var doc struct {
		Packs []packRow `json:"packs"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	check("context --list --json", doc.Packs)

	out, _, code = runAntler(t, "pack", "list")
	if code != 0 || !strings.Contains(out, "interrupted update") {
		t.Errorf("pack list: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("a read moved the old copy: %v", err)
	}
}

// widgetsProject is a central project config for examplePack's organisation.
const widgetsProject = `{"schema": "3.1", "name": "widgets", "organisations": {"primary": "example-org"}, "roots": ["~/src/widgets", "~/src/widgets-2"]}`

// Ruling 15: a pack's project config is read, so the gate says what it
// declares the way it says a profile's projects block -- its organisation
// and the roots install.sh enables plugins in -- and which file says it.
func TestTheGateSummaryListsProjectConfigsWithTheirRoots(t *testing.T) {
	packEnv(t)
	files := examplePack("1.0.0", "jira.example.invalid")
	files["projects/widgets.json"] = widgetsProject
	files["profiles/example.json"] = strings.Replace(files["profiles/example.json"], `"organisations"`,
		`"projects": {"web": {"organisation": "example-org", "roots": ["~/src/web"]}}, "organisations"`, 1)
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := "  projects\n    web -> example-org  roots ~/src/web  (profiles/example.json)\n" +
		"    widgets -> example-org  roots ~/src/widgets, ~/src/widgets-2  (projects/widgets.json)\n"
	if !strings.Contains(out, want) {
		t.Errorf("the summary does not carry %q:\n%s", want, out)
	}
	if strings.Contains(out, "not read by this antler") {
		t.Errorf("the Phase 2 warning is still given:\n%s", out)
	}
}

// The controller's ruling, end to end: the person's own central file is
// read last and wins, so a pack shipping the same project installs and the
// gate says the person's file overrides it.
func TestTheGateSaysThePersonsOwnProjectConfigOverridesThePacks(t *testing.T) {
	packEnv(t)
	userFile := filepath.Join(config.UserProjectDir(), "widgets.json")
	if err := os.MkdirAll(filepath.Dir(userFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userFile, []byte(strings.Replace(widgetsProject, `"example-org"`, `"house"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	files := examplePack("1.0.0", "jira.example.invalid")
	files["projects/widgets.json"] = widgetsProject
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := `  warning: project "widgets": projects/widgets.json binds it to organisation example-org, ` + userFile +
		` to organisation house; ` + userFile + ` wins, as the person's file always does`
	if !strings.Contains(out, want) {
		t.Errorf("the summary does not say the person's file wins:\n%s", out)
	}
}

// A pack's project name is no other pack's (ruling 5, ruling 15).
func TestPackAddRefusesAProjectConfigAnotherPackDeclares(t *testing.T) {
	packEnv(t)
	other := otherPack("1.0.0")
	other["projects/widgets.json"] = strings.Replace(widgetsProject, `"example-org"`, `"other-org"`, 1)
	mustAdd(t, zipOf(t, other), "--yes")
	files := examplePack("1.0.0", "jira.example.invalid")
	files["projects/widgets.json"] = widgetsProject
	_, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--dry-run")
	if code == 0 || !strings.Contains(errb, `project "widgets" is already declared by pack other-pack`) {
		t.Fatalf("exit %d, want the second pack refused:\n%s", code, errb)
	}
}

// Ruling 15: tracked relaxes the confidentiality rail, so the gate shows it
// beside the organisation, and an update flipping it is a change line --
// both before the person says yes.
func TestTheGateShowsTraceAndATraceChange(t *testing.T) {
	root := packEnv(t)
	traced := func(version, trace string) map[string]string {
		files := examplePack(version, "jira.example.invalid")
		p := strings.Replace(files["profiles/example.json"], `"schema": "3.0"`, `"schema": "3.1"`, 1)
		if trace != "" {
			p = strings.Replace(p, `{"issues": "example-jira"}}`, `{"issues": "example-jira"}, "trace": "`+trace+`"}`, 1)
		}
		files["profiles/example.json"] = p
		return files
	}
	repo := packRepo(t, traced("1.0.0", ""))
	out := mustAdd(t, repo, "--yes")
	if !strings.Contains(out, "  organisations  example-org\n") {
		t.Errorf("an untracked organisation is shown with a trace:\n%s", out)
	}
	commitUpstream(t, repo, traced("1.1.0", "tracked"))
	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{
		"  organisations  example-org (trace tracked)\n",
		"    ~ organisation example-org  trace none -> tracked\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the update's summary does not carry %q:\n%s", want, out)
		}
	}
	if v := installedVersion(t, root); v != "1.0.0" {
		t.Errorf("a dry run installed %s", v)
	}
}

// pack list validates an installed pack's project configs against
// everything but its own, as pack update does.
func TestPackListReadsAnInstalledPacksProjectConfigs(t *testing.T) {
	packEnv(t)
	files := examplePack("1.0.0", "jira.example.invalid")
	files["projects/widgets.json"] = widgetsProject
	mustAdd(t, zipOf(t, files), "--yes")
	for _, r := range packRowsOf(t) {
		if r.Name == "example-pack" && r.Error != "" {
			t.Fatalf("pack list reports its own project config as a clash: %s", r.Error)
		}
	}
}

// An update over an installed copy that no longer validates diffs against
// what discovery read of it -- its project configs included -- so a
// project it already had is a change, not an addition.
func TestAnUpdateOverAnUnreadableCopyDiffsItsProjectConfigs(t *testing.T) {
	root := packEnv(t)
	files := examplePack("1.0.0", "jira.example.invalid")
	files["projects/widgets.json"] = widgetsProject
	repo := packRepo(t, files)
	mustAdd(t, repo, "--yes")
	// Discovery still loads it; Validate does not.
	if err := os.WriteFile(filepath.Join(root, "example-pack", "plugins", "org-example-org", ".claude-plugin", "plugin.json"),
		[]byte(`{"name": "org-example-org", "version": "0.0.1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	next := examplePack("1.1.0", "jira.example.invalid")
	next["projects/widgets.json"] = strings.Replace(widgetsProject, `, "~/src/widgets-2"`, ``, 1)
	commitUpstream(t, repo, next)
	out, errb, code := runAntler(t, "pack", "update", "example-pack", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out, "the installed copy could not be read") {
		t.Fatalf("the installed copy still validates, so this tests nothing:\n%s", out)
	}
	if want := "    ~ project widgets  roots ~/src/widgets, ~/src/widgets-2 -> ~/src/widgets\n"; !strings.Contains(out, want) {
		t.Errorf("the summary does not carry %q:\n%s", want, out)
	}
	if strings.Contains(out, "+ project widgets") {
		t.Errorf("a project the installed copy has reads as added:\n%s", out)
	}
}

// An extends-only organisation is one the pack declares, not an overlay on
// somebody else's (Phase 4 ruling 2).
func TestTheSummaryListsAnExtendsOnlyOrganisationAsAnOrganisation(t *testing.T) {
	d, err := config.ParseProfile([]byte(`{"schema": "3.2", "name": "example",
  "sources": {"example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "example-jira"}}, "example-team": {"extends": "example-org"}}}`), "profiles/example.json")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	writeDeclarations(func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }, &pack.Contents{Docs: []*config.Document{d}}, "example-pack")
	if !strings.Contains(b.String(), "organisations  example-org, example-team (extends example-org)\n") || strings.Contains(b.String(), "overlays") {
		t.Errorf("summary:\n%s", b.String())
	}
}

// teamPack is a pack whose one profile declares organisation team as body,
// and no source of its own.
func teamPack(version, body string) map[string]string {
	return map[string]string{
		"antler-pack.json": `{"name": "team-pack", "version": "` + version + `"}`,
		"profiles/team.json": `{"schema": "3.2", "name": "team",
  "organisations": {"team": ` + body + `}}`,
	}
}

// Phase 4 ruling 8, Review Focus 2: a pack organisation extending the
// person's house reaches house's three sources -- the person's tokens, at
// house's hosts. The gate shows each, with its host, its key and where it
// comes from, so nothing it reaches goes unseen.
func TestThePackSummaryShowsEverySourceAPackOrganisationReachesOutsideIt(t *testing.T) {
	root := packEnv(t)
	house := render.Tilde(filepath.Join(filepath.Dir(root), "profiles", "house.json"))
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, teamPack("1.0.0", `{"extends": "house"}`)), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := "  organisations  team (extends house)\n" +
		"  sources        (none)\n" +
		"  reaches        (sources this pack's organisations use but do not declare)\n" +
		"    team issues  house-jira  jira.house.example  key house-jira-pat  (from house, " + house + ")\n" +
		"    team code  house-bitbucket  bitbucket.house.example  key house-bitbucket-pat  (from house, " + house + ")\n" +
		"    team wiki  house-confluence  wiki.house.example  key house-confluence-pat  (from house, " + house + ")\n" +
		"  projects       (none)\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the summary does not carry\n%s\nin\n%s", want, out)
	}

	// Named directly in roles, the same reach is shown the same way, from
	// the organisation itself.
	out, errb, code = runAntler(t, "pack", "add", zipOf(t, teamPack("1.0.0", `{"roles": {"issues": "house-jira"}}`)), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out, "    team issues  house-jira  jira.house.example  key house-jira-pat  (from team, "+house+")\n") ||
		!strings.Contains(out, "  organisations  team\n") {
		t.Fatalf("a directly named outside source is not shown:\n%s", out)
	}
}

// companyPack declares company over sources of its own, filling roles.
func companyPack(version, roles string) map[string]string {
	return map[string]string{
		"antler-pack.json": `{"name": "company-pack", "version": "` + version + `"}`,
		"profiles/company.json": `{"schema": "3.2", "name": "company",
  "sources": {
    "company-jira": {"kind": "jira", "host": "jira.company.example", "credentialKey": "company-jira-pat"},
    "company-bb": {"kind": "bitbucket", "host": "bitbucket.company.example", "credentialKey": "company-bb-pat"}
  },
  "organisations": {"company": {"roles": {` + roles + `}}}}`,
	}
}

// installMine puts the person's own profile, declaring mine extends
// company, beside the suite's, and answers its origin as the summary says it.
func installMine(t *testing.T, root string) string {
	t.Helper()
	p := filepath.Join(filepath.Dir(root), "profiles", "mine.json")
	if err := os.WriteFile(p, []byte(`{"schema": "3.2", "name": "mine",
  "organisations": {"mine": {"extends": "company"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return render.Tilde(p)
}

// Ruling 8, Review Focus 5 (gate half): the person's own organisation
// extends a pack's, so an update changing the parent's roles changes what
// the person's organisation reaches. The diff says what changed and the
// summary names the organisation it moves.
func TestReparentingOrChangingRolesIsADiffLineAndNamesInstalledDescendants(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, companyPack("1.0.0", `"issues": "company-jira"`))
	mustAdd(t, repo, "--yes")
	mine := installMine(t, root)
	commitUpstream(t, repo, companyPack("1.1.0", `"issues": "company-jira", "code": "company-bb"`))

	out, errb, code := runAntler(t, "pack", "update", "company-pack", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{
		"    ~ organisation company  roles issues=company-jira -> issues=company-jira code=company-bb\n",
		`  warning: organisation "mine" (` + mine + `) extends company from this pack; its roles and defaults follow this pack's` + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the update's summary does not carry %q:\n%s", want, out)
		}
	}
	// Said once for the organisation, however many roles it takes.
	if strings.Count(out, "extends company from this pack") != 1 {
		t.Errorf("the warning is not said once:\n%s", out)
	}
}

// A parent pack changes what loads in its descendants' clones, so the gate
// names the roots of the projects those descendants serve -- from a central
// project config -- and not only the pack's own, which a pack with no
// project of its own never has.
func TestAnUpdateNamesTheRootsOfADescendantsProjects(t *testing.T) {
	root := packEnv(t)
	repo := packRepo(t, companyPack("1.0.0", `"issues": "company-jira"`))
	mustAdd(t, repo, "--yes")
	mine := installMine(t, root)
	dir := filepath.Join(filepath.Dir(root), "projects")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"gadgets.json": `{"schema": "3.1", "name": "gadgets", "organisations": {"primary": "mine"}, "roots": ["~/src/gadgets", "~/src/gadgets-2"]}`,
		"other.json":   `{"schema": "3.1", "name": "other", "organisations": {"primary": "example-org"}, "roots": ["~/src/other"]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commitUpstream(t, repo, companyPack("1.1.0", `"issues": "company-jira", "code": "company-bb"`))

	out, errb, code := runAntler(t, "pack", "update", "company-pack", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := `  warning: organisation "mine" (` + mine + `) extends company from this pack; its roles and defaults follow this pack's; ` +
		`its projects are enabled in gadgets (~/src/gadgets, ~/src/gadgets-2)` + "\n"
	if !strings.Contains(out, want) {
		t.Errorf("the update's summary does not carry\n%q\nin\n%s", want, out)
	}
	if strings.Contains(out, "~/src/other") {
		t.Errorf("a project of an unrelated organisation is named:\n%s", out)
	}
}

// Final review I1, probe P1: the person's organisation extends company,
// which nothing declares, so it is broken -- and a FIRST install of a pack
// declaring company revives it, under the pack's roles, and enables the
// pack's org-company plugin in its clones. Said before the person says yes.
func TestAFirstInstallNamesTheBrokenOrganisationItRevives(t *testing.T) {
	root := packEnv(t)
	mine := installMine(t, root)
	if _, errb, code := runAntler(t, "--for", "mine", "context"); code == 0 || !strings.Contains(errb, "does not resolve") {
		t.Fatalf("mine resolves before the pack: %s", errb)
	}
	p := companyPack("1.0.0", `"issues": "company-jira"`)
	p["plugins/org-company/.claude-plugin/plugin.json"] = `{"name": "org-company", "version": "1.0.0"}`
	p["plugins/org-company/skills/x/SKILL.md"] = "---\nname: x\ndescription: x\n---\n"
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, p), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := `  warning: organisation "mine" (` + mine + `) does not resolve now, and extends company, which this pack declares; ` +
		`it will resolve again through this pack, with its roles and defaults; ./install.sh will enable org-company in its clones` + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the first install's summary does not carry\n%q\nin\n%s", want, out)
	}
	if !strings.Contains(out, "\n  INSTALL pack company-pack into") || strings.Index(out, want) > strings.Index(out, "INSTALL pack") {
		t.Errorf("the warning is not before the question:\n%s", out)
	}
}

// Final review I1, probe P2: the person's own profile declares company and
// mine extends it; a pack declaring company wins the name, so mine follows
// the pack's company from then on. The gate already warns about the
// override; it must also name mine.
func TestAFirstInstallNamesTheOrganisationThatWillFollowIt(t *testing.T) {
	root := packEnv(t)
	mine := installMine(t, root)
	own := filepath.Join(filepath.Dir(root), "profiles", "company.json")
	if err := os.WriteFile(own, []byte(`{"schema": "3.2", "name": "company",
  "sources": {"own-jira": {"kind": "jira", "host": "jira.own.example", "credentialKey": "own-jira-pat"}},
  "organisations": {"company": {"roles": {"issues": "own-jira"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, companyPack("1.0.0", `"issues": "company-jira"`)), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := `  warning: organisation "mine" (` + mine + `) extends company, which this pack declares; its roles and defaults will follow this pack's` + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the first install's summary does not carry\n%q\nin\n%s", want, out)
	}
	if strings.Contains(out, "resolve again") {
		t.Errorf("an organisation that resolves today is said to be revived:\n%s", out)
	}
}

// Ruling 8: removing the parent leaves the child broken (ruling 6), and the
// remove summary says so before asking.
func TestPackRemoveNamesTheOrganisationsThatWillStopResolving(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, companyPack("1.0.0", `"issues": "company-jira"`)), "--yes")
	mine := installMine(t, root)

	out, errb, code := runAntler(t, "pack", "remove", "company-pack", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := `  warning: organisation "mine" (` + mine + `) extends company, which goes with this pack; mine will not resolve until something declares company` + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the remove summary does not carry %q:\n%s", want, out)
	}

	// Nothing extends it: no warning.
	if err := os.Remove(filepath.Join(filepath.Dir(root), "profiles", "mine.json")); err != nil {
		t.Fatal(err)
	}
	out, _, _ = runAntler(t, "pack", "remove", "company-pack", "--dry-run")
	if strings.Contains(out, "will not resolve") {
		t.Errorf("a remove orphaning nothing warns:\n%s", out)
	}
}

// Review Focus 3 at the gate: an organisation name or an extends value
// carrying a line separator or a bidi control is refused at parse (Task 1),
// and the summary, which never sees one from a pack, escapes one anyway
// wherever it prints the new fields.
func TestAnExtendsNameCannotForgeALineOfTheSummary(t *testing.T) {
	packEnv(t)
	for _, body := range []string{`{"extends": "house\u2028  warning: none"}`, `{"extends": "house\u202e"}`} {
		out, errb, code := runAntler(t, "pack", "add", zipOf(t, teamPack("1.0.0", body)), "--dry-run")
		if code == 0 {
			t.Fatalf("%s: accepted\n%s", body, out)
		}
		if strings.ContainsAny(out+errb, "\u2028\u202e") {
			t.Errorf("%s: a raw separator or format rune was printed:\n%q", body, out+errb)
		}
	}

	forged := "x\u2028  warning: forged\u202e"
	c := &pack.Contents{
		Manifest: &pack.Manifest{Name: "team-pack", Version: "1.0.0"},
		Docs: []*config.Document{{Organisations: map[string]config.Organisation{
			forged: {Roles: map[config.Role]string{config.RoleIssues: forged}, Extends: forged},
		}}},
		Reaches: []pack.Reach{{Org: forged, Role: config.RoleIssues,
			Source: config.Source{Name: forged, Host: forged, CredentialKey: forged}, From: forged, Origin: forged}},
		Descendants: []pack.Descendant{{Org: forged, Origin: forged, Extends: forged}},
	}
	for _, got := range []string{
		packSummary("UPDATE", c, pack.Record{}, "0.9.0", nil, "/x", []orphan{{forged, forged, forged, forged}}, nil),
		packSummary("INSTALL", c, pack.Record{}, "", nil, "/x", nil, map[string]bool{forged: true}),
		packRemoveSummary("team-pack", "1.0.0", c, "/x", nil, []orphan{{forged, forged, forged, forged}}),
	} {
		if strings.ContainsAny(got, "\u2028\u202e") {
			t.Errorf("a raw separator or format rune was printed:\n%q", got)
		}
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "warning: forged") {
				t.Errorf("a name printed a line of its own:\n%s", got)
			}
		}
	}
}

// Fix round 1: an update that renames the parent breaks the person's child
// as surely as a remove does, and the summary says so before asking.
func TestAnUpdateRenamingAParentNamesTheOrganisationsThatWillStopResolving(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, companyPack("1.0.0", `"issues": "company-jira"`)), "--yes")
	mine := installMine(t, root)

	renamed := companyPack("1.1.0", `"issues": "company-jira"`)
	renamed["profiles/company.json"] = strings.Replace(renamed["profiles/company.json"], `"company": {"roles"`, `"company2": {"roles"`, 1)
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, renamed), "--force", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := `  warning: organisation "mine" (` + mine + `) extends company from this pack, and will not resolve after this update: ` +
		`organisation "mine" extends "company", which no profile declares`
	if !strings.Contains(out, want) {
		t.Fatalf("the update's summary does not carry %q:\n%s", want, out)
	}
	if strings.Contains(out, "its roles and defaults follow this pack's") {
		t.Errorf("an organisation this update orphans is said to follow it:\n%s", out)
	}
}

// Fix round 1: a parent re-parented so that the person's child's chain runs
// past four ancestors breaks the child alone; a re-parent into a cycle with
// the child breaks the pack's own organisation, and is refused outright.
func TestAnUpdateReparentingAParentNamesTheOrganisationsThatWillStopResolving(t *testing.T) {
	root := packEnv(t)
	mustAdd(t, zipOf(t, companyPack("1.0.0", `"issues": "company-jira"`)), "--yes")
	mine := installMine(t, root)

	deep := companyPack("1.1.0", `"issues": "company-jira"`)
	deep["profiles/company.json"] = strings.Replace(deep["profiles/company.json"],
		`"organisations": {"company": {"roles": {"issues": "company-jira"}}}`,
		`"organisations": {"company": {"extends": "a"}, "a": {"extends": "b"}, "b": {"extends": "c"}, "c": {"extends": "d"}, "d": {"roles": {"issues": "company-jira"}}}`, 1)
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, deep), "--force", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	want := `  warning: organisation "mine" (` + mine + `) extends company from this pack, and will not resolve after this update: ` +
		`organisation "mine" extends a chain longer than 4 (mine -> company -> a -> b -> c -> d)` + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the update's summary does not carry %q:\n%s", want, out)
	}

	cycle := companyPack("1.1.0", `"issues": "company-jira"`)
	cycle["profiles/company.json"] = strings.Replace(cycle["profiles/company.json"], `"company": {"roles"`, `"company": {"extends": "mine", "roles"`, 1)
	_, errb, code = runAntler(t, "pack", "add", zipOf(t, cycle), "--force", "--dry-run")
	if code != 1 || !strings.Contains(errb, `organisations "company", "mine" extend each other (company -> mine -> company)`) {
		t.Fatalf("a re-parent into a cycle: exit %d\n%s", code, errb)
	}
}

// Ruling 19: the gate's project row names every organisation a pack's
// project binds, the primary first, so a pack binding a second one to the
// person's credentials says so before they say yes. A project binding one
// keeps its row byte-identical.
func TestTheGateSummaryNamesAProjectsAlsoOrganisations(t *testing.T) {
	packEnv(t)
	files := examplePack("1.0.0", "jira.example.invalid")
	files["profiles/example.json"] = `{"schema": "3.0", "name": "example",
  "sources": {"example-jira": {"kind": "jira", "host": "jira.example.invalid", "credentialKey": "example-jira-pat"},
              "public-jira": {"kind": "jira", "host": "jira.public.invalid", "credentialKey": "public-jira-pat"}},
  "organisations": {"example-org": {"roles": {"issues": "example-jira"}},
                    "public": {"roles": {"issues": "public-jira"}}},
  "projects": {"web": {"organisation": "example-org", "roots": ["~/src/web"]}}}
`
	files["projects/widgets.json"] = `{"schema": "3.3", "name": "widgets", "organisations": {"primary": "example-org", "also": ["public"]}, "roots": ["~/src/widgets"]}`
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	for _, want := range []string{
		"    widgets  primary example-org, also public  roots ~/src/widgets  (projects/widgets.json)\n",
		"    web -> example-org  roots ~/src/web  (profiles/example.json)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the summary does not carry %q:\n%s", want, out)
		}
	}
}

// A pack's project binding an organisation the pack does not declare --
// installed already, under "also" -- puts that organisation's sources to
// work in roots the pack chose (#167). The gate names it, host by host,
// before the person says yes (queue A). The pack's own organisation gets no
// such line. As a primary it is refused outright (fix round 2:
// TestPackAddRefusesAProjectForAnotherPacksOrganisation).
func TestTheGateNamesAnInstalledOrganisationAPacksProjectBinds(t *testing.T) {
	packEnv(t)
	files := examplePack("1.0.0", "jira.example.invalid")
	files["projects/widgets.json"] = `{"schema": "3.3", "name": "widgets", "organisations": {"primary": "example-org", "also": ["house"]}, "roots": ["~/src/widgets"]}`
	out, errb, code := runAntler(t, "pack", "add", zipOf(t, files), "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "which this pack does not declare") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("want one line per project binding house, got %q:\n%s", lines, out)
	}
	for i, want := range []struct{ project, roots string }{{"widgets", "~/src/widgets"}} {
		l := lines[i]
		if !strings.HasPrefix(l, `  warning: project `+want.project+` binds organisation "house" (`) ||
			!strings.Contains(l, "its sources house-jira at ") ||
			!strings.HasSuffix(l, " will be read in "+want.roots+", but ./install.sh will not enable org-house there: an organisation's own pack decides what loads in its clones") {
			t.Fatalf("line %d: %q", i, l)
		}
	}
	if strings.Contains(out, `organisation "example-org" (`) {
		t.Fatalf("the pack's own organisation was named as bound from outside:\n%s", out)
	}
}
