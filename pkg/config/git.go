package config

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// gitTimeout bounds every git query this package makes. Each is local and
// answers in milliseconds; one that does not is a repository in a state
// nothing here should wait on.
const gitTimeout = 5 * time.Second

// errGitTimeout is a query that was stopped at gitTimeout.
var errGitTimeout = errors.New("git did not answer in time")

// inheritedGitEnv is every variable that makes git answer about a repository
// other than the one -C names, or with configuration other than that
// repository's own. A git hook and `git rebase --exec` both export GIT_DIR,
// and GIT_DIR outranks -C, so a command run from one would be told about the
// repository the hook belongs to. The four *_PATHSPECS variables change what
// a pathspec means -- GIT_LITERAL_PATHSPECS reads gitTracks'
// `:(icase,literal)` magic as part of a file name, which matches nothing and
// makes a committed marker read as untracked. GIT_CONFIG_GLOBAL and
// GIT_CONFIG_NOSYSTEM stay: they choose which of the person's own files are
// read, not which repository answers.
var inheritedGitEnv = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
	"GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM",
	"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	"GIT_TERMINAL_PROMPT",
	"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS",
}

// gitEnv is the environment every git query runs under: the inherited one
// less inheritedGitEnv and any GIT_CONFIG_KEY_<n>/GIT_CONFIG_VALUE_<n>, with
// prompting switched off.
func gitEnv() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		// Windows treats variable names case-insensitively.
		k := strings.ToUpper(key)
		if strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			continue
		}
		drop := false
		for _, name := range inheritedGitEnv {
			if k == name {
				drop = true
				break
			}
		}
		if !drop {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0")
}

// gitOutput runs one git query in dir and returns its standard output. It is
// the only way this package runs git, so that every query is hardened the
// same way:
//
//   - the repository is the one holding dir, whatever the environment names
//     (gitEnv);
//   - core.fsmonitor is off: it is a program a repository's own config can
//     name, and git runs it while reading the index. ls-files and rev-parse,
//     the only subcommands used here, run no hook, filter, pager or alias;
//   - nothing prompts and nothing reads stdin;
//   - it gives up after gitTimeout and answers errGitTimeout.
func gitOutput(dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	full := append([]string{"-c", "core.fsmonitor=false", "-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = gitEnv()
	cmd.Stdin, cmd.Stderr = nil, nil
	// A child that outlives git and holds stdout open must not hold us.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, errGitTimeout
	}
	return out, err
}

// gitTracks reports whether git tracks the file at path. ok is false when git
// could not answer at all.
//
// The question is about the FILE, not the spelling: on a case-folding
// filesystem the `.antler.json` a reader opened may be a committed
// `.Antler.json`, and git compares names case-sensitively even under
// core.ignorecase. So it lists every index entry in path's directory whose
// name matches in any case, and the file is tracked when one of them is the
// same file on disk. On a case-sensitive filesystem a differently-cased
// entry is another file, and does not count.
func gitTracks(path string) (tracked, ok bool) {
	dir, base := filepath.Dir(path), filepath.Base(path)
	out, err := gitOutput(dir, "ls-files", "-z", "--", ":(icase,literal)"+base)
	if err != nil {
		return false, false
	}
	want, err := os.Lstat(path)
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry == "" {
			continue
		}
		if err != nil {
			// Nothing on disk to compare: only the exact name counts.
			if entry == base {
				return true, true
			}
			continue
		}
		if st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(entry))); err == nil && os.SameFile(st, want) {
			return true, true
		}
	}
	return false, true
}
