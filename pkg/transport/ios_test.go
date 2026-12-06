package transport

import (
	"go/build"
	"slices"
	"testing"
)

// On iOS the machine-wide bucket is off: one process, a sandboxed cache, and
// roadmap D7's "in-process bucket only". go/build picks files as the compiler
// would for the app, with no cross-compile. The reverse is checked for macOS,
// because a tag that dropped shared_unix.go there would turn the shared bucket
// off on the desktop and pass the iOS half.
func TestTheSharedRateFileIsNotBuiltForIOS(t *testing.T) {
	for _, tc := range []struct {
		goos      string
		want, not []string
	}{
		{"ios", []string{"shared_other.go", "shared_ios.go"}, []string{"shared_unix.go", "shared_notios.go"}},
		{"darwin", []string{"shared_unix.go", "shared_notios.go"}, []string{"shared_other.go", "shared_ios.go"}},
	} {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = tc.goos, "arm64", false
		p, err := ctx.ImportDir(".", 0)
		if err != nil {
			t.Fatalf("GOOS=%s: %v", tc.goos, err)
		}
		for _, f := range tc.want {
			if !slices.Contains(p.GoFiles, f) {
				t.Errorf("GOOS=%s does not build %s; files: %v", tc.goos, f, p.GoFiles)
			}
		}
		for _, f := range tc.not {
			if slices.Contains(p.GoFiles, f) {
				t.Errorf("GOOS=%s builds %s; files: %v", tc.goos, f, p.GoFiles)
			}
		}
	}
}
