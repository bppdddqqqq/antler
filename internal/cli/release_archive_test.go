package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The menu's "Start from an example" reads examples/profiles/ beside the
// binary (setup_examples.go), so a downloaded archive works only if it packs
// that directory next to the executable. dev/dist.sh is what packs every
// archive, go.yml's branch builds and release.yml's releases alike, and
// nothing else reads it, which is how the line could vanish with every test
// green.
func TestTheReleaseArchiveCarriesTheExamples(t *testing.T) {
	read := func(parts ...string) string {
		raw, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, wf := range []string{"go.yml", "release.yml"} {
		if !strings.Contains(read(".github", "workflows", wf), "./dev/dist.sh") {
			t.Errorf("%s no longer packs its archives with dev/dist.sh", wf)
		}
	}
	dist := read("dev", "dist.sh")
	const copyLine = `cp -R examples "$stage/"`
	copied := strings.Index(dist, copyLine)
	if copied < 0 {
		t.Fatalf("dev/dist.sh does not contain %q", copyLine)
	}
	// The binary lands in $stage, the directory the archive holds, so the
	// copy puts the examples beside it, and both happen before it is packed.
	if !strings.Contains(dist, `-o "$stage/$exe"`) || !strings.Contains(dist, `stage="$out/$name"`) {
		t.Error("the binary is no longer built into $stage, the directory the examples are copied into")
	}
	for _, pack := range []string{`tar -czf "$archive" "$name"`, `zip -qr "$archive" "$name"`} {
		if packed := strings.Index(dist, pack); packed < 0 || copied > packed {
			t.Errorf("the examples are copied after %q, or that step moved", pack)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	got := exampleCandidates()
	want := filepath.Join(filepath.Dir(exe), "examples", "profiles")
	if len(got) == 0 || got[0] != want {
		t.Errorf("the first place examples are looked for is %v, want %q: the layout dist/$name/examples/profiles", got, want)
	}
}
