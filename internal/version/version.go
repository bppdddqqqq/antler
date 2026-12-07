// Package version carries the toolchain's version number.
//
// Number is the source of truth, and it is bumped by hand when behaviour
// changes -- the job the Python implementation's __version__ did until the Python
// implementation was deleted. It lives here rather than in a build flag because
// a version only a build script knows is one that `go run` and `go test` cannot
// see, and because there is no second implementation left to keep in step.
//
// value is still injected by ldflags so a build can override it (a nightly, a
// fork, a bisect); unset, it is Number. What changed is which way round the
// default runs: the stamp used to be the only source and "dev" the fallback.
package version

import "runtime/debug"

// Number is the toolchain's version. .claude-plugin/plugin.json carries the
// same number, and TestThePluginVersionIsTheToolchainVersion fails the build
// when the two disagree -- so bumping it means editing both.
const Number = "2.38.0"

var value = ""

func String() string {
	if value != "" {
		return value
	}
	return Number
}

// Build says which commit this binary was built from, as `antler --version`
// prints it after the number: "aca2ac4, 2026-09-24", with "+dirty" on the
// commit when the tree had uncommitted changes. It is "" when nothing was
// recorded -- a test binary, `go run` of a file, -buildvcs=false, or a build
// outside a checkout.
//
// It exists because Number changes only when somebody bumps it, so two
// binaries months apart both answered "antler 2.22.0" and a stale bin/antler behind
// the PATH symlink could not be told from a fresh one (2026-09-25). The commit
// is the Go toolchain's own stamp (runtime/debug's vcs.* settings), not an
// ldflag, so a bare `go build` carries it exactly as dev/build-go.sh does.
//
// The date is the COMMIT's, not the build's: Go records no build time, which
// is what keeps a build reproducible. Two builds of one dirty tree therefore
// read alike, and "+dirty" is the signal to trust neither.
func Build() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return describe(info.Settings)
}

// describe is Build over a given set of settings, so a test can grade it
// without a stamped binary.
func describe(settings []debug.BuildSetting) string {
	var rev, when string
	dirty := false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.time":
			when = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return ""
	}
	// Seven characters, the length `git log --oneline` prints, so the line
	// can be compared with it by eye.
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "+dirty"
	}
	if len(when) >= len("2006-01-02") {
		return rev + ", " + when[:len("2006-01-02")]
	}
	return rev
}
