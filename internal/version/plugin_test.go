package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The plugin's version and version.Number are one fact with two spellings, and
// the number moves when behaviour moves -- which is exactly when a teammate
// should be offered an update. A second, independently maintained number would
// go stale silently, and the staleness would show up as "my skills are old"
// rather than as a failing build.
//
// It was the Python implementation's __version__ that plugin.json was graded against until the
// Python implementation was deleted; the constant took that job over.

func repoPath(parts ...string) string {
	return filepath.Join(append([]string{"..", ".."}, parts...)...)
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return doc
}

// pluginManifests is every plugin.json this repository ships: the root plugin
// and one per organisation under plugins/. Globbed, so a new organisation's
// plugin is graded the moment it exists.
func pluginManifests(t *testing.T) []string {
	t.Helper()
	nested, err := filepath.Glob(repoPath("plugins", "*", ".claude-plugin", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	return append([]string{repoPath(".claude-plugin", "plugin.json")}, nested...)
}

func TestThePluginVersionIsTheToolchainVersion(t *testing.T) {
	manifests := pluginManifests(t)
	// The root plugin is always first. An organisation plugin under plugins/
	// is graded when there is one; a tree with none is the public tree
	// (dev/check-public-tree.sh), not a fault.
	if len(manifests) < 1 || manifests[0] != repoPath(".claude-plugin", "plugin.json") {
		t.Fatalf("the root plugin's manifest is not the first one graded: %v", manifests)
	}
	for _, path := range manifests {
		got, _ := readJSON(t, path)["version"].(string)
		if got != Number {
			t.Errorf("%s version is %q, version.Number is %q -- "+
				"they are one fact; bump both", path, got, Number)
		}
	}
}

// A typo here is not caught by anything until someone tries to install, and
// what they get then is a marketplace that lists a plugin it cannot resolve.
func TestThePluginManifestsAgree(t *testing.T) {
	root := readJSON(t, repoPath(".claude-plugin", "plugin.json"))
	market := readJSON(t, repoPath(".claude-plugin", "marketplace.json"))

	entries, ok := market["plugins"].([]any)
	if !ok {
		t.Fatalf("marketplace.json has no plugins array: %v", market["plugins"])
	}
	want := map[string]string{root["name"].(string): "./"}
	nested, _ := filepath.Glob(repoPath("plugins", "*", ".claude-plugin", "plugin.json"))
	for _, path := range nested {
		dir := filepath.Base(filepath.Dir(filepath.Dir(path)))
		name, _ := readJSON(t, path)["name"].(string)
		if name != dir {
			t.Errorf("%s names %q; a nested plugin is named for its directory", path, name)
		}
		want[dir] = "./plugins/" + dir
	}
	if len(entries) != len(want) {
		t.Fatalf("marketplace.json lists %d plugins, the tree has %d: %v", len(entries), len(want), want)
	}
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		name, _ := entry["name"].(string)
		src, known := want[name]
		if !known {
			t.Errorf("marketplace.json lists %q, which no plugin.json names", name)
			continue
		}
		// "./" is what makes the repo root the root plugin; "./plugins/<name>"
		// is what keeps an organisation's skills out of it. Anything else is a
		// different design and should not arrive by typo.
		if entry["source"] != src {
			t.Errorf("%q's source is %v, want %q", name, entry["source"], src)
		}
	}
}

// The arming is the point of shipping a plugin at all: install.sh installs the
// guard and deliberately does not wire it in, so before this the last step of
// the setup was a hand edit to settings.json that a user could skip and end up
// with no write gating whatsoever. This grades the whole chain -- manifest to
// hook config to an executable file on disk -- because a break anywhere along
// it is silent and looks exactly like being safe.
func TestThePluginArmsTheWriteGuard(t *testing.T) {
	plugin := readJSON(t, repoPath(".claude-plugin", "plugin.json"))
	hooksPath, ok := plugin["hooks"].(string)
	if !ok {
		t.Fatalf("plugin.json declares no hooks path, so nothing is armed: %v", plugin["hooks"])
	}
	// Not under hooks/: install.sh symlinks every file there into
	// ~/.claude/hooks, so a hooks.json would install as a hook named
	// hooks.json. Keeping it beside the other manifests is what lets
	// install.sh stay free of its first exception.
	if hooksPath != "./.claude-plugin/hooks.json" {
		t.Fatalf("hooks path is %q; it must stay out of hooks/, which install.sh "+
			"treats as one-file-one-hook", hooksPath)
	}

	doc := readJSON(t, repoPath(".claude-plugin", "hooks.json"))
	hooks, ok := doc["hooks"].(map[string]any)
	if !ok {
		t.Fatalf("hooks.json has no hooks object: %v", doc)
	}
	pre, ok := hooks["PreToolUse"].([]any)
	if !ok || len(pre) == 0 {
		t.Fatalf("nothing is registered for PreToolUse: %v", hooks["PreToolUse"])
	}
	group, _ := pre[0].(map[string]any)
	if group["matcher"] != "Bash" {
		t.Fatalf("matcher is %v, want Bash -- the guard reads a Bash command line",
			group["matcher"])
	}
	inner, ok := group["hooks"].([]any)
	if !ok || len(inner) == 0 {
		t.Fatalf("the PreToolUse group runs nothing: %v", group["hooks"])
	}
	first, _ := inner[0].(map[string]any)
	cmd, _ := first["command"].(string)
	if !strings.Contains(cmd, "${CLAUDE_PLUGIN_ROOT}") ||
		!strings.Contains(cmd, "hooks/antler-write-guard") {
		t.Fatalf("the hook command is %q; it must run this plugin's own "+
			"hooks/antler-write-guard via ${CLAUDE_PLUGIN_ROOT}", cmd)
	}

	// And the file it names has to be there and runnable, or the arming is a
	// manifest describing a hook that cannot start.
	info, err := os.Stat(repoPath("hooks", "antler-write-guard"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("hooks/antler-write-guard is not executable (mode %v)", info.Mode())
	}
}
