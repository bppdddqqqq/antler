package cli

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The examples are configuration, never compiled in (TestNoGoFileEmbedsAProfile),
// so "Start from an example" reads them from disk beside the running binary
// (A4): a release archive's examples/profiles, which its workflow ships, and a
// checkout's, one directory above bin/.

// exampleCandidates is where the examples are looked for, existing or not:
// the menu says where it looked when it finds none. The binary's path is read
// through its symlinks, since ~/.local/bin/antler is one into a checkout.
func exampleCandidates() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	return []string{
		filepath.Join(dir, "examples", "profiles"),
		filepath.Join(dir, "..", "examples", "profiles"),
	}
}

// exampleDirs is the candidates that exist. A variable for the one reason
// examplesDirForTest is a field: a test binary has no examples beside it. This
// one is package-wide because the no-profile message that names an example
// (noProfilesNextSteps) is said from commands holding no Env; only a test in
// this package replaces it.
var exampleDirs = func() []string {
	var out []string
	for _, d := range exampleCandidates() {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

// exampleFile is one example the menu offers.
type exampleFile struct{ name, path string }

// examplesIn is every *.json in dirs, by file name, the first directory's
// copy of a name winning.
func examplesIn(dirs []string) []exampleFile {
	seen := map[string]bool{}
	var out []exampleFile
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") && !seen[e.Name()] {
				names = append(names, e.Name())
				seen[e.Name()] = true
			}
		}
		sort.Strings(names)
		for _, n := range names {
			out = append(out, exampleFile{name: n, path: filepath.Join(d, n)})
		}
	}
	return out
}
