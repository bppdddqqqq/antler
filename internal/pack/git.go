package pack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitRef says what --ref named. Kind is "branch", "tag", or "default" -- the
// remote's HEAD, when no --ref was given.
type GitRef struct{ Name, Kind string }

// String is the ref as a person would type it: "main", "v4", or "HEAD" for
// the default.
func (r GitRef) String() string {
	if r.Kind == "default" {
		return "HEAD"
	}
	return r.Name
}

// CheckGitURL refuses a source git would read as an option or a remote
// helper. A pack URL is text somebody sent the person, so both are an
// arbitrary command away: `--upload-pack=<cmd>` is an option even after a
// subcommand, and `ext::<cmd>` runs <cmd> as the transport. Every refusal
// names the source as DisplayURL prints it.
func CheckGitURL(url string) error {
	if strings.HasPrefix(url, "-") {
		return fmt.Errorf("pack source %q starts with '-'; git would read it as an option", DisplayURL(url))
	}
	if helper, ok := remoteHelper(url); ok {
		return fmt.Errorf("pack source %q uses a git remote helper (%s::); antler only clones over file, git, http(s) and ssh", DisplayURL(url), helper)
	}
	if userinfo, _, _, ok := splitUserinfo(url); ok && strings.Contains(userinfo, ":") {
		// Recorded, it would be printed by pack list, context --list and
		// every gate summary, and git keeps it in the clone's own
		// .git/config. The refusal names the URL without it.
		return fmt.Errorf("pack source %s carries a password in its URL, which antler would record and print; "+
			"remove it and let a git credential helper supply it (git help credentials)", DisplayURL(url))
	}
	return nil
}

// DisplayURL is url as antler prints it: without any user name or password
// a URL spelled scheme://user:password@host carries. An scp-style
// user@host:path cannot carry a password and is left alone, as is anything
// that is not a URL. Every origin antler prints goes through it, so a record
// written before CheckGitURL refused a password, or edited by hand, still
// never shows one.
func DisplayURL(url string) string {
	if _, before, after, ok := splitUserinfo(url); ok {
		return before + after
	}
	return url
}

// splitUserinfo finds the userinfo of a URL spelled with "://": the
// authority runs from after the first "://" to the next '/' (or the end),
// and the userinfo is everything in it before its LAST '@'. It answers the
// userinfo and url with it (and its '@') cut out as the text before and
// after the cut.
//
// By string, not by net/url, and that is the point: net/url refuses a '^'
// or a space in a password, a bad %-escape anywhere, a port that is not a
// number -- git accepts several of those, and a check that only looked when
// net/url parsed would let the password through to the record and every
// print of it. The last '@' rather than the first, so a password holding
// one is cut whole.
func splitUserinfo(url string) (userinfo, before, after string, ok bool) {
	i := strings.Index(url, "://")
	if i < 0 {
		return "", "", "", false
	}
	start := i + len("://")
	authority := url[start:]
	if slash := strings.IndexByte(authority, '/'); slash >= 0 {
		authority = authority[:slash]
	}
	at := strings.LastIndexByte(authority, '@')
	if at < 0 {
		return "", "", "", false
	}
	return authority[:at], url[:start], url[start+at+1:], true
}

// remoteHelper answers the <transport> of a <transport>::<address> URL,
// recognised by the same character rule git's transport_get applies
// (is_urlschemechar): a run of letters and digits, then also '+', '-' and
// '.' after the first, directly followed by "::". Every such URL is
// refused, not only ext::, because each names a program git will run. An
// unknown scheme spelled "foo://" is not a helper URL here; it is
// GIT_ALLOW_PROTOCOL in git() that stops it.
func remoteHelper(url string) (string, bool) {
	i := 0
	for i < len(url) {
		c := url[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !(alnum || i > 0 && (c == '+' || c == '-' || c == '.')) {
			break
		}
		i++
	}
	if i > 0 && strings.HasPrefix(url[i:], "::") {
		return url[:i], true
	}
	return "", false
}

type unattendedKey struct{}

// Unattended marks ctx as belonging to a caller nobody is watching -- a
// timed check, doctor.sh's fetch -- so git fails rather than asks. It is
// opt-in, not the default: `pack add` and `pack update` run at a terminal,
// behind the write gate, and fetch with the person's own credentials, which
// for an https remote without a helper means a password prompt and for ssh
// a passphrase. Refusing those there would make a private pack
// uninstallable for exactly the person it was sent to.
func Unattended(ctx context.Context) context.Context {
	return context.WithValue(ctx, unattendedKey{}, true)
}

func unattended(ctx context.Context) bool {
	on, _ := ctx.Value(unattendedKey{}).(bool)
	return on
}

// git runs git with the person's own configuration and credentials (it is
// their fetch), but never through a remote helper: ext:: runs an arbitrary
// command, and a pack URL is text somebody sent them. Under Unattended,
// GIT_TERMINAL_PROMPT=0 keeps git from asking at the terminal (a credential
// helper still answers) and ssh runs in BatchMode, so a call that would wait
// for a password fails instead of hanging the process that made it.
//
// Every clone, fetch and checkout also passes --no-recurse-submodules: by
// naming file, GIT_ALLOW_PROTOCOL overrides git's protocol.file.allow=user
// default (its CVE-2022-39253 mitigation), so a person whose configuration
// sets submodule.recurse would otherwise let a pack's .gitmodules point a
// submodule at any local repository on their disk.
//
// And every call turns core.fsmonitor off for itself. A person who enables
// it has git start a daemon on a checkout, which leaves a socket in .git/;
// Validate refuses anything in a pack that is not a file or a directory, so
// with their setting honoured no git pack could install, and an installed
// one would stop listing as valid. Nothing here needs the speed it buys.
func git(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=file:git:http:https:ssh")
	if unattended(ctx) {
		cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
		if !ownSSH(ctx, dir) {
			cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
		}
	}
	return cmd
}

// ownSSH reports whether the person has said how git runs ssh -- through
// GIT_SSH_COMMAND, GIT_SSH, or core.sshCommand as git reads it in dir --
// in which case BatchMode is not imposed: GIT_SSH_COMMAND outranks all
// three, so setting it would replace a wrapper, a key or a jump host they
// configured, and the fetch would fail for a reason that is ours. Asking
// git rather than reading a file is what makes includes, a repository's own
// config and GIT_CONFIG_GLOBAL count exactly as they will for the call.
func ownSSH(ctx context.Context, dir string) bool {
	if os.Getenv("GIT_SSH_COMMAND") != "" || os.Getenv("GIT_SSH") != "" {
		return true
	}
	cmd := exec.CommandContext(ctx, "git", "config", "--get", "core.sshCommand")
	cmd.Dir = dir
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out)) != ""
}

// maxStderrLines bounds how much of git's own complaint a refusal carries.
const maxStderrLines = 20

// run runs a git command and answers its trimmed stdout. On failure the
// error carries git's stderr, trimmed to maxStderrLines.
func run(cmd *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := fmt.Sprintf("git %s: %v", cmd.Args[1], err)
		if tail := trimLines(stderr.String(), maxStderrLines); tail != "" {
			msg += "\n" + tail
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func trimLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append(lines[:n], fmt.Sprintf("(%d more lines)", len(lines)-n))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// commitOf answers the commit spec names in dir, or "" when it names none.
func commitOf(ctx context.Context, dir, spec string) string {
	out, err := run(git(ctx, dir, "rev-parse", "--verify", "--quiet", spec+"^{commit}"))
	if err != nil {
		return ""
	}
	return out
}

// target is the local ref r names after a fetch: the remote-tracking branch,
// the tag, or the remote's HEAD.
func target(r GitRef) string {
	switch r.Kind {
	case "branch":
		return "refs/remotes/origin/" + r.Name
	case "tag":
		return "refs/tags/" + r.Name
	}
	return "refs/remotes/origin/HEAD"
}

// resolve finds what ref names in a clone of url: a branch, then a tag. An
// empty ref is the remote's HEAD. A ref that is not a valid ref name at all
// (main~1, a@{1}) is refused like one that names nothing, because rev-parse
// would otherwise resolve it to a commit and record it as a branch.
func resolve(ctx context.Context, dir, url, ref string) (string, GitRef, error) {
	if ref == "" {
		r := GitRef{Kind: "default"}
		if c := commitOf(ctx, dir, target(r)); c != "" {
			return c, r, nil
		}
		return "", r, fmt.Errorf("%s has no default branch; name one with --ref", DisplayURL(url))
	}
	if _, err := run(git(ctx, dir, "check-ref-format", "refs/heads/"+ref)); err == nil {
		for _, r := range []GitRef{{ref, "branch"}, {ref, "tag"}} {
			if c := commitOf(ctx, dir, target(r)); c != "" {
				return c, r, nil
			}
		}
	}
	return "", GitRef{}, fmt.Errorf("no branch or tag %q in %s", ref, DisplayURL(url))
}

// Clone clones url into dest (absent or empty), resolves ref (branch, then
// tag, then refused) and checks the commit out detached.
func Clone(ctx context.Context, url, ref, dest string) (commit string, r GitRef, err error) {
	if err := CheckGitURL(url); err != nil {
		return "", GitRef{}, err
	}
	if _, err := run(git(ctx, "", "clone", "--quiet", "--no-checkout", "--no-recurse-submodules", "--", url, dest)); err != nil {
		return "", GitRef{}, err
	}
	commit, r, err = resolve(ctx, dest, url, ref)
	if err != nil {
		return "", GitRef{}, err
	}
	if _, err := run(git(ctx, dest, "checkout", "--quiet", "--no-recurse-submodules", "--detach", commit, "--")); err != nil {
		return "", GitRef{}, err
	}
	return commit, r, nil
}

// FetchTarget fetches origin in the live clone (remote-tracking refs and
// tags only; the working tree is untouched) and answers the commit r now
// names.
func FetchTarget(ctx context.Context, live string, r GitRef) (string, error) {
	if _, err := run(git(ctx, live, "fetch", "--quiet", "--no-recurse-submodules", "--tags", "--force", "origin")); err != nil {
		return "", err
	}
	if c := commitOf(ctx, live, target(r)); c != "" {
		return c, nil
	}
	return "", fmt.Errorf("%s no longer names a commit in %s's origin", r, live)
}

// Head is the live clone's checked-out commit.
func Head(ctx context.Context, dir string) (string, error) {
	if c := commitOf(ctx, dir, "HEAD"); c != "" {
		return c, nil
	}
	return "", fmt.Errorf("%s has no checked-out commit", dir)
}

// objectID is a full SHA-1 or SHA-256 commit id, the only thing CloneLocal
// will put on a command line ahead of "--".
var objectID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// CloneLocal makes dest a copy of live at commit, with origin set back to
// url. A local clone copies the whole object store, so a commit live has
// only fetched -- on no branch of its own -- is there to check out.
//
// The clone alone would leave dest's origin/* describing live's LOCAL
// branches -- only the one Clone created -- so a pack tracking any other
// branch would answer "names no commit" from Behind until its next fetch.
// So live's remote-tracking refs are copied over the top, from the local
// directory and with no network, and origin/HEAD is made the symbolic ref
// live has rather than the plain value a fetch would copy, which would
// otherwise stop following the remote's default branch.
func CloneLocal(ctx context.Context, live, dest, commit, url string) error {
	if err := CheckGitURL(url); err != nil {
		return err
	}
	if !objectID.MatchString(commit) {
		return fmt.Errorf("%q is not a commit id", commit)
	}
	steps := [][]string{
		{"clone", "--quiet", "--no-checkout", "--no-recurse-submodules", "--no-hardlinks", "--", live, dest},
		{"-C", dest, "fetch", "--quiet", "--no-recurse-submodules", "--no-tags", "--prune", "--", live, "+refs/remotes/origin/*:refs/remotes/origin/*"},
		{"-C", dest, "checkout", "--quiet", "--no-recurse-submodules", "--detach", commit, "--"},
	}
	for _, args := range steps {
		if _, err := run(git(ctx, "", args...)); err != nil {
			return err
		}
	}
	if head, err := run(git(ctx, live, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")); err == nil && head != "" {
		if _, err := run(git(ctx, dest, "symbolic-ref", "refs/remotes/origin/HEAD", head)); err != nil {
			return err
		}
	} else if _, err := run(git(ctx, dest, "update-ref", "-d", "refs/remotes/origin/HEAD")); err != nil {
		return err
	}
	if err := keepFetchTime(ctx, live, dest); err != nil {
		return err
	}
	_, err := run(git(ctx, dest, "remote", "set-url", "origin", "--", url))
	return err
}

// keepFetchTime gives dest's FETCH_HEAD live's time, or removes it when live
// was never fetched. The ref copy above wrote a fresh one, and Behind reads
// its mtime as when origin was last asked, which the copy never did.
func keepFetchTime(ctx context.Context, live, dest string) error {
	from, err := fetchHead(ctx, live)
	if err != nil {
		return err
	}
	to, err := fetchHead(ctx, dest)
	if err != nil {
		return err
	}
	fi, err := os.Stat(from)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Remove(to); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err != nil {
		return err
	}
	return os.Chtimes(to, fi.ModTime(), fi.ModTime())
}

// fetchHead is the path of dir's FETCH_HEAD, as git names it.
func fetchHead(ctx context.Context, dir string) (string, error) {
	p, err := run(git(ctx, dir, "rev-parse", "--git-path", "FETCH_HEAD"))
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p, nil
}

// Behind counts the commits between HEAD and what r named at the last
// fetch, and when that fetch was (FETCH_HEAD's mtime; zero when never
// fetched). It reads only the clone: it never fetches, so a read cannot
// block on a credential prompt.
func Behind(ctx context.Context, live string, r GitRef) (n int, fetched time.Time, err error) {
	if commitOf(ctx, live, target(r)) == "" {
		return 0, time.Time{}, fmt.Errorf("%s names no commit in %s", r, live)
	}
	out, err := run(git(ctx, live, "rev-list", "--count", "HEAD.."+target(r), "--"))
	if err != nil {
		return 0, time.Time{}, err
	}
	n, err = strconv.Atoi(out)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("git rev-list --count answered %q", out)
	}
	p, err := fetchHead(ctx, live)
	if err != nil {
		return 0, time.Time{}, err
	}
	if fi, err := os.Stat(p); err == nil {
		fetched = fi.ModTime()
	}
	return n, fetched, nil
}
