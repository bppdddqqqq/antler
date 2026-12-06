package pack

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitEnv is markerGit's environment (internal/cli): no global or system
// configuration, and an identity for the commits a test makes.
var gitEnv = []string{
	"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
	"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
	"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
}

// isolateGit skips without git and gives antler's own git calls the same
// isolation the helpers use, so nothing in the suite reads the workstation's
// configuration.
func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// tgit runs git in dir for a test and answers its trimmed stdout.
func tgit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitEnv...)
	out, err := cmd.Output()
	if err != nil {
		stderr := ""
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("git %v: %v\n%s", args, err, stderr)
	}
	return strings.TrimSpace(string(out))
}

// commitFiles writes files into repo and commits them, answering the commit.
func commitFiles(t *testing.T, repo string, files map[string]string) string {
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
	tgit(t, repo, "add", "-A")
	tgit(t, repo, "commit", "-q", "-m", "commit")
	return tgit(t, repo, "rev-parse", "HEAD")
}

// packRepo is an upstream repository on branch main holding files, made in
// a temporary directory -- the only kind of source the suite clones.
func packRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	isolateGit(t)
	dir := filepath.Join(t.TempDir(), "upstream")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tgit(t, dir, "init", "-q", "-b", "main")
	commitFiles(t, dir, files)
	return dir
}

func TestCloneChecksOutTheDefaultBranchDetached(t *testing.T) {
	up := packRepo(t, map[string]string{"antler-pack.json": "{}"})
	dest := filepath.Join(t.TempDir(), "live")
	commit, r, err := Clone(context.Background(), up, "", dest)
	if err != nil {
		t.Fatal(err)
	}
	if want := tgit(t, up, "rev-parse", "main"); commit != want {
		t.Errorf("commit = %s, want %s", commit, want)
	}
	if r.Kind != "default" || r.String() != "HEAD" {
		t.Errorf("ref = %+v (%s), want the default", r, r)
	}
	if head := tgit(t, dest, "rev-parse", "HEAD"); head != commit {
		t.Errorf("HEAD = %s, want %s", head, commit)
	}
	if sym := exec.Command("git", "-C", dest, "symbolic-ref", "-q", "HEAD"); sym.Run() == nil {
		t.Error("HEAD is on a branch, want it detached")
	}
	if _, err := os.Stat(filepath.Join(dest, "antler-pack.json")); err != nil {
		t.Errorf("working tree not checked out: %v", err)
	}
}

func TestCloneResolvesABranchThenATag(t *testing.T) {
	up := packRepo(t, map[string]string{"a": "1"})
	tgit(t, up, "checkout", "-q", "-b", "next")
	next := commitFiles(t, up, map[string]string{"a": "2"})
	tgit(t, up, "checkout", "-q", "main")
	v1 := commitFiles(t, up, map[string]string{"a": "3"})
	tgit(t, up, "tag", "-a", "-m", "v1", "v1")
	commitFiles(t, up, map[string]string{"a": "4"})

	for _, c := range []struct{ ref, kind, want string }{
		{"next", "branch", next},
		{"v1", "tag", v1},
	} {
		dest := filepath.Join(t.TempDir(), "live")
		commit, r, err := Clone(context.Background(), up, c.ref, dest)
		if err != nil {
			t.Fatalf("%s: %v", c.ref, err)
		}
		if commit != c.want {
			t.Errorf("%s: commit = %s, want %s", c.ref, commit, c.want)
		}
		if r.Kind != c.kind || r.Name != c.ref || r.String() != c.ref {
			t.Errorf("%s: ref = %+v, want kind %s", c.ref, r, c.kind)
		}
	}
}

func TestCloneRefusesARefThatIsNeither(t *testing.T) {
	up := packRepo(t, map[string]string{"a": "1"})
	for _, ref := range []string{"nope", "main~1"} {
		_, _, err := Clone(context.Background(), up, ref, filepath.Join(t.TempDir(), "live"))
		if err == nil || !strings.Contains(err.Error(), "no branch or tag \""+ref+"\" in "+up) {
			t.Errorf("%s: err = %v, want the refusal naming it", ref, err)
		}
	}
}

func TestAGitSourceThatIsAnOptionOrARemoteHelperIsRefused(t *testing.T) {
	isolateGit(t)
	work := t.TempDir()
	marker := filepath.Join(work, "marker")
	for _, c := range []struct{ url, want string }{
		{"--upload-pack=touch " + marker, "starts with '-'; git would read it as an option"},
		{"-oProxyCommand=touch " + marker, "starts with '-'; git would read it as an option"},
		{"ext::sh -c touch% " + marker, "uses a git remote helper (ext::)"},
		{"EXT::x", "uses a git remote helper (EXT::)"},
		{"1x::y", "uses a git remote helper (1x::)"},
	} {
		err := CheckGitURL(c.url)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("CheckGitURL(%q) = %v, want %q", c.url, err, c.want)
		}
		_, _, err = Clone(context.Background(), c.url, "", filepath.Join(work, "live"))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Clone(%q) = %v, want %q", c.url, err, c.want)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("%q ran its payload", c.url)
		}
	}
	// An unknown scheme is not helper syntax, so CheckGitURL lets it by;
	// GIT_ALLOW_PROTOCOL is what stops git handing it to git-remote-foo.
	if _, _, err := Clone(context.Background(), "foo://x", "", filepath.Join(work, "foo")); err == nil ||
		!strings.Contains(err.Error(), "transport 'foo' not allowed") {
		t.Errorf("Clone(foo://x) = %v, want GIT_ALLOW_PROTOCOL's refusal", err)
	}
	for _, ok := range []string{"/srv/pack.git", "https://git.example.invalid/p.git", "ssh://git@git.example.invalid/p.git", "git@git.example.invalid:p.git", "file:///srv/a::b"} {
		if err := CheckGitURL(ok); err != nil {
			t.Errorf("CheckGitURL(%q) = %v, want accepted", ok, err)
		}
	}
}

// fetchedClone is a clone of a fresh upstream with one more commit made
// upstream after it, answering the upstream, the live clone and both commits.
func fetchedClone(t *testing.T) (up, live, old, upNew string) {
	t.Helper()
	up = packRepo(t, map[string]string{"a": "old"})
	live = filepath.Join(t.TempDir(), "live")
	old, _, err := Clone(context.Background(), up, "", live)
	if err != nil {
		t.Fatal(err)
	}
	upNew = commitFiles(t, up, map[string]string{"a": "new"})
	return up, live, old, upNew
}

func TestFetchTargetSeesANewCommitWithoutTouchingTheLiveTree(t *testing.T) {
	_, live, old, upNew := fetchedClone(t)
	ctx := context.Background()
	got, err := FetchTarget(ctx, live, GitRef{Kind: "default"})
	if err != nil {
		t.Fatal(err)
	}
	if got != upNew {
		t.Errorf("FetchTarget = %s, want %s", got, upNew)
	}
	if head, err := Head(ctx, live); err != nil || head != old {
		t.Errorf("Head = %s, %v; want %s untouched", head, err, old)
	}
	if b, _ := os.ReadFile(filepath.Join(live, "a")); string(b) != "old" {
		t.Errorf("working tree = %q, want it untouched", b)
	}
}

func TestCloneLocalCarriesAFetchedCommitAndTheOriginalURL(t *testing.T) {
	up, live, _, upNew := fetchedClone(t)
	ctx := context.Background()
	tgit(t, up, "branch", "next", "main")
	if _, err := FetchTarget(ctx, live, GitRef{Kind: "default"}); err != nil {
		t.Fatal(err)
	}
	// Live was fetched an hour ago; the stage's own ref copy must not make
	// that read as just now.
	hourAgo := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(live, ".git", "FETCH_HEAD"), hourAgo, hourAgo); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "stage")
	if err := CloneLocal(ctx, live, dest, upNew, up); err != nil {
		t.Fatal(err)
	}
	if _, fetched, err := Behind(ctx, dest, GitRef{Kind: "default"}); err != nil || !fetched.Equal(hourAgo) {
		t.Errorf("stage fetched %v, %v; want live's %v", fetched, err, hourAgo)
	}
	if head := tgit(t, dest, "rev-parse", "HEAD"); head != upNew {
		t.Errorf("stage HEAD = %s, want %s", head, upNew)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "a")); string(b) != "new" {
		t.Errorf("stage tree = %q, want the fetched commit's", b)
	}
	if got := tgit(t, dest, "remote", "get-url", "origin"); got != up {
		t.Errorf("origin = %s, want %s", got, up)
	}
	// The stage carries live's remote-tracking refs, so a pack on another
	// branch -- or on the default -- reads as up to date with no fetch.
	for _, r := range []GitRef{{"next", "branch"}, {Kind: "default"}} {
		if n, _, err := Behind(ctx, dest, r); err != nil || n != 0 {
			t.Errorf("Behind(stage, %s) = %d, %v; want 0", r, n, err)
		}
	}
	// origin/HEAD is still symbolic, so the default follows the next fetch.
	newer := commitFiles(t, up, map[string]string{"a": "newer"})
	if got, err := FetchTarget(ctx, dest, GitRef{Kind: "default"}); err != nil || got != newer {
		t.Errorf("FetchTarget(stage) = %s, %v; want %s", got, err, newer)
	}
}

func TestCloneLocalOfANeverFetchedCloneIsNeverFetched(t *testing.T) {
	_, live, old, _ := fetchedClone(t)
	ctx := context.Background()
	dest := filepath.Join(t.TempDir(), "stage")
	if err := CloneLocal(ctx, live, dest, old, live); err != nil {
		t.Fatal(err)
	}
	if _, fetched, err := Behind(ctx, dest, GitRef{Kind: "default"}); err != nil || !fetched.IsZero() {
		t.Errorf("stage fetched %v, %v; want never", fetched, err)
	}
}

func TestCloneLocalRefusesACommitThatIsNotAnObjectID(t *testing.T) {
	_, live, _, _ := fetchedClone(t)
	for _, c := range []string{"--orphan=x", "main", "HEAD~1", ""} {
		err := CloneLocal(context.Background(), live, filepath.Join(t.TempDir(), "stage"), c, live)
		if err == nil || !strings.Contains(err.Error(), "is not a commit id") {
			t.Errorf("CloneLocal(commit %q) = %v, want refused", c, err)
		}
	}
}

func TestOnlyAnUnattendedCallerStopsGitFromPrompting(t *testing.T) {
	isolateGit(t)
	unsetenv(t, "GIT_SSH_COMMAND")
	unsetenv(t, "GIT_SSH")
	// A harness that exports GIT_TERMINAL_PROMPT=0 (agent shells do) would
	// otherwise put it in the attended call's environment too.
	unsetenv(t, "GIT_TERMINAL_PROMPT")
	ctx := context.Background()
	const noPrompt, batch = "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes"
	attended := git(ctx, "", "fetch")
	if has(attended, noPrompt) || has(attended, batch) {
		t.Error("an interactive call refuses prompts; pack add must be able to ask for a credential")
	}
	quiet := git(Unattended(ctx), "", "fetch")
	if !has(quiet, noPrompt) || !has(quiet, batch) {
		t.Errorf("an unattended call can still prompt: %v", quiet.Env)
	}
	for _, cmd := range []*exec.Cmd{attended, quiet} {
		if !has(cmd, "GIT_ALLOW_PROTOCOL=file:git:http:https:ssh") {
			t.Error("GIT_ALLOW_PROTOCOL missing")
		}
	}
}

// has reports whether cmd's environment carries kv.
func has(cmd *exec.Cmd, kv string) bool {
	for _, e := range cmd.Env {
		if e == kv {
			return true
		}
	}
	return false
}

// sshCommands lists every GIT_SSH_COMMAND entry in cmd's environment; Go
// passes the last of several, so one is the only safe count.
func sshCommands(cmd *exec.Cmd) []string {
	var out []string
	for _, e := range cmd.Env {
		if strings.HasPrefix(e, "GIT_SSH_COMMAND=") {
			out = append(out, e)
		}
	}
	return out
}

// unsetenv removes key for the test and restores it afterwards. Setting it
// empty is not the same: git reads an empty GIT_SSH_COMMAND as set.
func unsetenv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	os.Unsetenv(key)
}

func TestAnUnattendedCallLeavesThePersonsOwnSSHAlone(t *testing.T) {
	isolateGit(t)
	unsetenv(t, "GIT_SSH")
	// A harness that exports GIT_TERMINAL_PROMPT=0 (agent shells do) would
	// otherwise put it in the attended call's environment too.
	unsetenv(t, "GIT_TERMINAL_PROMPT")
	ctx := Unattended(context.Background())

	t.Run("GIT_SSH_COMMAND", func(t *testing.T) {
		t.Setenv("GIT_SSH_COMMAND", "ssh -i /k/id_example")
		cmd := git(ctx, "", "fetch")
		if got := sshCommands(cmd); len(got) != 1 || got[0] != "GIT_SSH_COMMAND=ssh -i /k/id_example" {
			t.Errorf("GIT_SSH_COMMAND entries = %v, want only the person's", got)
		}
		if !has(cmd, "GIT_TERMINAL_PROMPT=0") {
			t.Error("GIT_TERMINAL_PROMPT=0 missing")
		}
	})
	t.Run("GIT_SSH", func(t *testing.T) {
		t.Setenv("GIT_SSH_COMMAND", "")
		t.Setenv("GIT_SSH", "/k/ssh-wrapper")
		if has(git(ctx, "", "fetch"), "GIT_SSH_COMMAND=ssh -o BatchMode=yes") {
			t.Error("BatchMode would outrank the person's GIT_SSH")
		}
	})
	t.Run("core.sshCommand", func(t *testing.T) {
		unsetenv(t, "GIT_SSH_COMMAND")
		cfg := filepath.Join(t.TempDir(), "gitconfig")
		if err := os.WriteFile(cfg, []byte("[core]\n\tsshCommand = ssh -i /k/id_example\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIT_CONFIG_GLOBAL", cfg)
		cmd := git(ctx, t.TempDir(), "fetch")
		if got := sshCommands(cmd); len(got) != 0 {
			t.Errorf("GIT_SSH_COMMAND entries = %v, want none so core.sshCommand applies", got)
		}
		if !has(cmd, "GIT_TERMINAL_PROMPT=0") {
			t.Error("GIT_TERMINAL_PROMPT=0 missing")
		}
	})
	t.Run("neither", func(t *testing.T) {
		unsetenv(t, "GIT_SSH_COMMAND")
		if !has(git(ctx, t.TempDir(), "fetch"), "GIT_SSH_COMMAND=ssh -o BatchMode=yes") {
			t.Error("BatchMode missing with no ssh configured")
		}
	})
}

func TestBehindCountsFromTheLastFetchOnly(t *testing.T) {
	_, live, _, _ := fetchedClone(t)
	ctx := context.Background()
	r := GitRef{Kind: "default"}
	n, fetched, err := Behind(ctx, live, r)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 || !fetched.IsZero() {
		t.Errorf("before a fetch: behind %d, fetched %v; want 0 and never", n, fetched)
	}
	if _, err := FetchTarget(ctx, live, r); err != nil {
		t.Fatal(err)
	}
	n, fetched, err = Behind(ctx, live, r)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("after a fetch: behind %d, want 1", n)
	}
	if since := time.Since(fetched); since < 0 || since > time.Minute {
		t.Errorf("fetched %v, want within the last minute", fetched)
	}
}

// Final review finding 3: a password in a pack URL would be recorded,
// printed by pack list, context --list and the gate, and kept in the live
// clone's .git/config. It is refused, without echoing it.
func TestAGitSourceCarryingAPasswordIsRefusedWithoutEchoingIt(t *testing.T) {
	for _, c := range passwordURLs {
		err := CheckGitURL(c.url)
		if err == nil || !strings.Contains(err.Error(), "credential helper") {
			t.Errorf("CheckGitURL(%q) = %v, want a refusal pointing at a credential helper", c.url, err)
			continue
		}
		if strings.Contains(err.Error(), c.secret) {
			t.Errorf("the refusal echoes the password: %v", err)
		}
	}
	for _, ok := range []string{"https://me@git.example.invalid/p.git", "https://me@host:notaport/x", "me@host:path:with:colons"} {
		if err := CheckGitURL(ok); err != nil {
			t.Errorf("CheckGitURL(%q): a user name alone is not a secret: %v", ok, err)
		}
	}
	// The other two refusals name the source too, and never its password.
	for _, u := range []string{"--upload-pack=x https://me:s3cr3t-token@h/x", "ext::https://me:s3cr3t-token@h/x"} {
		if err := CheckGitURL(u); err == nil || strings.Contains(err.Error(), "s3cr3t-token") {
			t.Errorf("CheckGitURL(%q) = %v, want a refusal without the password", u, err)
		}
	}
}

// passwordURLs is every spelling of a password the residual review found,
// with the password each carries. Several are URLs net/url refuses to parse
// -- a '^', a space, a bad escape in the password or in the path, a port
// that is not a number -- and git accepts some of them, so a check that
// asked net/url let them through to the record and every print of it.
var passwordURLs = []struct{ url, secret, display string }{
	{"https://me:s3cr3t-token@git.example.invalid/p.git", "s3cr3t-token", "https://git.example.invalid/p.git"},
	{"ssh://git:s3cr3t-token@git.example.invalid/p.git", "s3cr3t-token", "ssh://git.example.invalid/p.git"},
	{"https://:s3cr3t-token@git.example.invalid/p.git", "s3cr3t-token", "https://git.example.invalid/p.git"},
	{"https://me:to^k@host/p.git", "to^k", "https://host/p.git"},
	{"https://me:a b@host/x", "a b", "https://host/x"},
	{"https://me:p%zz@host/x", "p%zz", "https://host/x"},
	{"https://me:s3cr3t-token@host/p%zz.git", "s3cr3t-token", "https://host/p%zz.git"},
	{"https://me:s3cr3t-token@host:notaport/x", "s3cr3t-token", "https://host:notaport/x"},
	{"https://me:p@ss@host/x", "p@ss", "https://host/x"},
	{"https://me:s3cr3t-token@host", "s3cr3t-token", "https://host"},
}

// And a record written before the refusal, or by hand, never prints one.
func TestAnOriginNeverPrintsAURLsUserinfo(t *testing.T) {
	r := Record{Source: "git", URL: "https://me:s3cr3t-token@git.example.invalid/p.git", Ref: "main"}
	if got, want := r.Origin(), "git https://git.example.invalid/p.git@main"; got != want {
		t.Errorf("Origin() = %q, want %q", got, want)
	}
	for in, want := range map[string]string{
		"/srv/pack.git":                       "/srv/pack.git",
		"git@git.example.invalid:p.git":       "git@git.example.invalid:p.git",
		"ssh://git@git.example.invalid/p.git": "ssh://git.example.invalid/p.git",
		"https://me@host:notaport/x":          "https://host:notaport/x",
		"file:///srv/a@b/p.git":               "file:///srv/a@b/p.git",
		"me@host:path:with:colons":            "me@host:path:with:colons",
	} {
		if got := DisplayURL(in); got != want {
			t.Errorf("DisplayURL(%q) = %q, want %q", in, got, want)
		}
	}
	for _, c := range passwordURLs {
		if got := DisplayURL(c.url); got != c.display {
			t.Errorf("DisplayURL(%q) = %q, want %q", c.url, got, c.display)
		}
	}
}
