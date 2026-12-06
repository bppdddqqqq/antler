package version

import (
	"regexp"
	"runtime/debug"
	"testing"
)

func TestStringFallsBackToTheConstantWhenUnstamped(t *testing.T) {
	old := value
	t.Cleanup(func() { value = old })
	value = ""
	if got := String(); got != Number {
		t.Fatalf("got %q, want the constant %q", got, Number)
	}
}

func TestStringUsesStampedValue(t *testing.T) {
	old := value
	t.Cleanup(func() { value = old })
	value = "2.17.0-go"
	if got := String(); got != "2.17.0-go" {
		t.Fatalf("got %q, want 2.17.0-go", got)
	}
}

// The number reaches `antler --version`, plugin.json and an update prompt, so a
// value that is not a version is a user-visible defect rather than a typo.
func TestTheNumberIsASemver(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(Number) {
		t.Fatalf("version.Number is %q, which is not a semver", Number)
	}
}

// A binary names its commit, so two builds months apart no longer both read
// "antler 2.22.0" (2026-09-25). Graded on the settings rather than on a stamped
// binary, because a test binary carries no vcs.* settings at all.
func TestBuildNamesTheCommitItsDateAndADirtyTree(t *testing.T) {
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "aca2ac4f1e0b9d8c7a6b5c4d3e2f1a0b9c8d7e6f"}
	when := debug.BuildSetting{Key: "vcs.time", Value: "2026-09-24T11:08:01Z"}
	for _, tc := range []struct {
		name     string
		settings []debug.BuildSetting
		want     string
	}{
		{"clean", []debug.BuildSetting{rev, when, {Key: "vcs.modified", Value: "false"}}, "aca2ac4, 2026-09-24"},
		{"dirty", []debug.BuildSetting{rev, when, {Key: "vcs.modified", Value: "true"}}, "aca2ac4+dirty, 2026-09-24"},
		{"no time", []debug.BuildSetting{rev}, "aca2ac4"},
		// Nothing recorded is nothing printed, never a made-up "unknown"
		// that reads like a commit.
		{"unstamped", []debug.BuildSetting{{Key: "GOOS", Value: "darwin"}}, ""},
	} {
		if got := describe(tc.settings); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
