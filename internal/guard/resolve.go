package guard

import (
	"os"
	"runtime"
	"strings"
)

// The variables the adapter reads to know which antler binaries a payload's
// path may name.
const (
	// BinOverrideVar names the binary, for a machine that installs antler
	// where neither PATH nor the plugin root finds it.
	BinOverrideVar = "ANTLER_WRITE_GUARD_BIN"
	// PluginRootVar is what Claude Code exports to a hook process: the
	// installed plugin's own directory.
	PluginRootVar = "CLAUDE_PLUGIN_ROOT"
)

// Environment is what the adapter reads from the process it runs in.
type Environment struct {
	LookupEnv func(string) (string, bool)
	Getwd     func() (string, error)
}

// OSEnvironment is this process's.
func OSEnvironment() Environment {
	return Environment{LookupEnv: os.LookupEnv, Getwd: os.Getwd}
}

func (e Environment) get(name string) string {
	v, _ := e.LookupEnv(name)
	return v
}

func (e Environment) binOverride() string {
	return e.get(BinOverrideVar)
}

// Candidates is every antler binary a hook resolves, in the order the hook's
// front tries them: the override, then PATH, then the plugin root -- each only
// if it exists, but the override, which is taken as given -- without
// repeats.
//
// PATH before the plugin root, deliberately: the guard describes the binary
// that will run if the command is approved, not one that happens to be
// nearer the hook. The plugin root is a fallback because a plugin's hook does
// not run with the Bash tool's PATH, and without it every antler line would
// be asked about -- noise enough to get the guard switched off.
func Candidates(env Environment) []string {
	var out []string
	add := func(c string) {
		for _, have := range out {
			if have == c {
				return
			}
		}
		out = append(out, c)
	}
	if o := env.binOverride(); o != "" {
		add(o)
	}
	if found := which(CurrentProgram, env); found != "" {
		add(found)
	}
	if root := env.get(PluginRootVar); root != "" {
		candidate := joinPath(joinPath(root, "bin"), CurrentProgram)
		if fi, err := os.Stat(candidate); err == nil && fi.Mode().IsRegular() && executable(candidate) {
			add(candidate)
		}
	}
	return out
}

// SameBinary is Approve's isProgram for this harness: the bare name, or a
// path to a binary the write set could have been read from. A different
// antler -- another checkout's `./bin/antler` -- may have a different write
// set, so it is left to the harness rather than approved on this one's word.
// A relative path is resolved against the payload's cwd.
func SameBinary(env Environment) func(cwd any) func(string) bool {
	return func(cwd any) func(string) bool {
		known := map[string]bool{}
		for _, c := range Candidates(env) {
			known[realpath(c, env)] = true
		}
		return func(token string) bool {
			if token == CurrentProgram {
				return true
			}
			if !strings.Contains(token, "/") || basename(token) != CurrentProgram {
				return false
			}
			return known[realpath(joinPath(cwdOf(cwd), token), env)]
		}
	}
}

// cwdOf is the payload's cwd as a directory to join onto: "" for a missing or
// empty one, as Python's `cwd or ""`. One of another type is not a directory,
// and Main asks.
func cwdOf(cwd any) string {
	switch v := cwd.(type) {
	case string:
		return v
	case nil:
		return ""
	case bool:
		if !v {
			return ""
		}
	case float64:
		if v == 0 {
			return ""
		}
	case []any:
		if len(v) == 0 {
			return ""
		}
	case map[string]any:
		if len(v) == 0 {
			return ""
		}
	}
	panic("the payload's cwd is not a path")
}

// joinPath is posixpath.join of two parts: an absolute second part replaces
// the first.
func joinPath(a, b string) string {
	switch {
	case strings.HasPrefix(b, "/"):
		return b
	case a == "" || strings.HasSuffix(a, "/"):
		return a + b
	default:
		return a + "/" + b
	}
}

// which is shutil.which(cmd) for a bare name on a POSIX system: the first
// PATH entry holding an executable that is not a directory, joined as given
// (an empty entry is the current directory, left relative). PATH set but
// empty finds nothing; PATH unset searches the system's default.
func which(cmd string, env Environment) string {
	path, ok := env.LookupEnv("PATH")
	if !ok {
		path = defaultPath()
	}
	if path == "" {
		return ""
	}
	seen := map[string]bool{}
	for _, dir := range strings.Split(path, ":") {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		name := joinPath(dir, cmd)
		if fi, err := os.Stat(name); err == nil && !fi.IsDir() && executable(name) {
			return name
		}
	}
	return ""
}

// defaultPath is confstr(_CS_PATH), which Python's which searches when PATH
// is unset.
func defaultPath() string {
	if runtime.GOOS == "darwin" {
		return "/usr/bin:/bin:/usr/sbin:/sbin"
	}
	return "/bin:/usr/bin"
}

// realpath is posixpath.realpath(filename) as CPython 3.15 resolves it, not
// strict: absolute from the current directory, every symlink followed, a part
// that cannot be read (missing, a loop) kept as it is, `..` taken off what was
// resolved before it. filepath.EvalSymlinks is not it: it fails on a path
// that does not exist, and the comparison needs the path either way.
func realpath(filename string, env Environment) string {
	if strings.ContainsRune(filename, 0) {
		// Python's lstat refuses it with a ValueError, which Main reports.
		panic("embedded null byte")
	}
	type part struct {
		name     string
		resolved bool // the marker after a symlink: pop the link's own path next
	}
	var rest []part
	pushReversed := func(names []string) {
		for i := len(names) - 1; i >= 0; i-- {
			rest = append(rest, part{name: names[i]})
		}
	}
	pushReversed(strings.Split(strings.TrimRight(filename, "/"), "/"))
	partCount := len(rest)
	path := "/"
	if !strings.HasPrefix(filename, "/") {
		wd, err := env.Getwd()
		if err != nil {
			panic(err)
		}
		path = wd
	}
	seen := map[string]*string{}
	pop := func() part {
		p := rest[len(rest)-1]
		rest = rest[:len(rest)-1]
		return p
	}
	for partCount > 0 {
		p := pop()
		if p.resolved {
			resolved := path
			seen[pop().name] = &resolved
			continue
		}
		partCount--
		name := p.name
		if name == "" || name == "." {
			continue
		}
		if name == ".." {
			path = path[:strings.LastIndex(path, "/")]
			if path == "" {
				path = "/"
			}
			continue
		}
		newpath := path + "/" + name
		if path == "/" {
			newpath = path + name
		}
		fi, err := os.Lstat(newpath)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			path = newpath
			continue
		}
		if cached, ok := seen[newpath]; ok {
			if cached != nil {
				path = *cached
			} else {
				path = newpath // a loop
			}
			continue
		}
		target, err := os.Readlink(newpath)
		if err != nil {
			path = newpath
			continue
		}
		if strings.HasPrefix(target, "/") {
			path = "/"
		}
		seen[newpath] = nil
		rest = append(rest, part{name: newpath}, part{resolved: true})
		parts := strings.Split(target, "/")
		pushReversed(parts)
		partCount += len(parts)
	}
	return path
}
