package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The tool was called atl before it was named antler, and kept its
// configuration in an atl directory and its per-clone pin in .atl.json. No
// release reads either: a directory or a file under the old name is somebody
// else's, and taking it as antler's would hand an unrelated file the
// person's configuration -- profiles, packs, the vault beside them -- or a
// clone's selection.

// Every path under the config directory is under antler/, whatever else the
// base holds.
func TestTheConfigDirectoryIsAntlerWhateverElseIsThere(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("ANTLER_CONFIG", "")
	if err := os.MkdirAll(filepath.Join(base, "atl", "profiles"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{
		"Path":           Path(),
		"UserProfileDir": UserProfileDir(),
		"UserProjectDir": UserProjectDir(),
		"PacksDir":       PacksDir(),
	} {
		if !strings.HasPrefix(got, filepath.Join(base, DirName)+string(filepath.Separator)) {
			t.Errorf("%s() = %q, want a path under %s", name, got, filepath.Join(base, DirName))
		}
	}
}

// The trusted directory, which the environment cannot move, follows the same
// rule: an atl directory under the account's home vouches for nothing.
func TestTheTrustedConfigDirectoryIsAntler(t *testing.T) {
	home := trustedEnv(t)
	putFile(t, filepath.Join(home, ".config", "atl", "profiles", "house.json"),
		pathTestProfile("house", "house-jira", "jira.house.example", "house-pat"))
	if got, want := TrustedConfigDir(), filepath.Join(home, ".config", DirName); got != want {
		t.Fatalf("TrustedConfigDir() = %q, want %q", got, want)
	}
	got, err := TrustedCredentialHosts()
	if err != nil {
		t.Fatal(err)
	}
	if h := HostsFor(got, "house-pat"); len(h) > 0 {
		t.Fatalf("house-pat -> %q; a profile under atl/ vouches for nothing", h)
	}
}

func writeMarkerFile(t *testing.T, dir, name, project string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"project":"`+project+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A clone's pin is .antler.json and nothing else: a .atl.json selects
// nothing, is not removed by --clear, and does not stop the walk up.
func TestOnlyDotAntlerJSONPinsAClone(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	writeMarkerFile(t, parent, ".antler.json", "parent")
	writeMarkerFile(t, child, ".atl.json", "child")
	m, err := FindMarker(child)
	if err != nil || m == nil || m.Name() != "parent" {
		t.Fatalf("FindMarker = %+v, %v; want the parent's .antler.json", m, err)
	}
	if _, err := RemoveMarker(child); err == nil {
		t.Fatal("RemoveMarker found a marker in a directory holding only .atl.json")
	}
	if _, err := os.Stat(filepath.Join(child, ".atl.json")); err != nil {
		t.Fatalf(".atl.json was touched: %v", err)
	}
}

// --init writes only .antler.json, whatever is already there.
func TestWriteMarkerWritesTheNewNameOnly(t *testing.T) {
	dir := t.TempDir()
	writeMarkerFile(t, dir, ".atl.json", "old")
	path, _, err := WriteMarker(dir, "new", false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != ".antler.json" {
		t.Fatalf("WriteMarker wrote %q", path)
	}
	m, _ := FindMarker(dir)
	if m == nil || m.Name() != "new" {
		t.Fatalf("after --init, FindMarker = %+v; want the new marker", m)
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Contains(names, ".atl.json") {
		t.Fatalf("--init removed .atl.json: %q", names)
	}
}
