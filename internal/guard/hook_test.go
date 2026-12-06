package guard_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
	"github.com/bppdddqqqq/antler/internal/guard/guardtest"
)

func stubWriteSet(t *testing.T) *guard.WriteSet {
	t.Helper()
	ws := guard.FromDocument(guardtest.Load(t).Documents["stub"])
	if ws == nil {
		t.Fatal("the corpus's stub document is not a write set")
	}
	return ws
}

// env is an Environment holding exactly these variables.
func env(vars map[string]string) guard.Environment {
	return guard.Environment{
		LookupEnv: func(k string) (string, bool) { v, ok := vars[k]; return v, ok },
		Getwd:     os.Getwd,
	}
}

func plant(t *testing.T, path string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// A path to antler is approved only when it is a binary the write set could
// have come from; after a cd the shell resolves it somewhere else, so the
// binary that runs is not the one that was checked.
func TestAPathIsApprovedOnlyWhenItIsAKnownBinary(t *testing.T) {
	ws := stubWriteSet(t)
	root := t.TempDir()
	known := plant(t, filepath.Join(root, "known", "antler"), 0o755)
	other := plant(t, filepath.Join(root, "other", "antler"), 0o755)
	isProgram := guard.SameBinary(env(map[string]string{guard.BinOverrideVar: known, "PATH": ""}))(root)
	for _, c := range []struct {
		command  string
		approved bool
	}{
		{known + " mine", true},
		{"./known/antler mine", true},
		{other + " mine", false},
		{"cd other && ./known/antler mine", false},
		{"cd /tmp; ./known/antler mine", false},
		{"cd /tmp && " + known + " mine", false},
		{"cd other && antler mine", true},
	} {
		if got := guard.Approve(c.command, ws, isProgram, nil) != ""; got != c.approved {
			t.Errorf("Approve(%q) approved: %v; want %v", c.command, got, c.approved)
		}
	}
}

// A symlink to the known binary is the known binary; a cwd that is not a
// string is not a directory, and the hook asks rather than guessing.
func TestAPathIsComparedAfterSymlinksAndAgainstTheCwdGiven(t *testing.T) {
	ws := stubWriteSet(t)
	root := t.TempDir()
	known := plant(t, filepath.Join(root, "real", "antler"), 0o755)
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	same := guard.SameBinary(env(map[string]string{guard.BinOverrideVar: known, "PATH": ""}))
	if guard.Approve("./link/antler mine", ws, same(root), nil) == "" {
		t.Error("a symlinked directory to the known binary was not approved")
	}
	if guard.Approve("./link/antler mine", ws, same("/"), nil) != "" {
		t.Error("a relative path was approved against a cwd it does not resolve in")
	}
	h := guard.Hook{
		WriteSet:  func() *guard.WriteSet { return ws },
		IsProgram: same,
	}
	var out strings.Builder
	h.Main(strings.NewReader(`{"tool_name": "Bash", "tool_input": {"command": "./link/antler mine"}, "cwd": 7}`), &out)
	if !strings.Contains(out.String(), `"permissionDecision": "ask"`) {
		t.Errorf("a numeric cwd = %q; want an ask", out.String())
	}
}

// Which binaries a payload's path may name, in the front's order: the
// override, then PATH, then the plugin root. PATH before the plugin root,
// because the guard describes the binary that will run.
func TestCandidatesAreTheOverridePathThenThePluginRoot(t *testing.T) {
	root := t.TempDir()
	onPath := plant(t, filepath.Join(root, "path", "antler"), 0o755)
	inPlugin := plant(t, filepath.Join(root, "plugin", "bin", "antler"), 0o755)
	pathDir, pluginDir := filepath.Dir(onPath), filepath.Join(root, "plugin")
	for _, c := range []struct {
		name string
		vars map[string]string
		want []string
	}{
		{"an explicit override wins", map[string]string{guard.BinOverrideVar: "/opt/antler", "PATH": ""},
			[]string{"/opt/antler"}},
		{"the override's name before antler was named is not read",
			map[string]string{"ATL_WRITE_GUARD_BIN": "/opt/old", "PATH": ""}, nil},
		{"PATH is used when there is no override", map[string]string{"PATH": pathDir}, []string{onPath}},
		{"PATH beats the plugin root", map[string]string{"PATH": pathDir, guard.PluginRootVar: pluginDir},
			[]string{onPath, inPlugin}},
		{"the plugin root is the fallback", map[string]string{"PATH": "", guard.PluginRootVar: pluginDir},
			[]string{inPlugin}},
		{"nothing found is nothing", map[string]string{"PATH": filepath.Join(root, "empty")}, nil},
		{"the same binary twice is one candidate",
			map[string]string{guard.BinOverrideVar: onPath, "PATH": pathDir}, []string{onPath}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := guard.Candidates(env(c.vars)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Candidates = %q; want %q", got, c.want)
			}
		})
	}
}

// A teammate's cached install has no bin/antler (it is built, so gitignored),
// and an archive can drop the execute bit: naming a path that cannot run
// would turn a clean "not found" into a confusing one.
func TestAPluginRootWithoutARunnableBinaryIsNotACandidate(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := guard.Candidates(env(map[string]string{"PATH": "", guard.PluginRootVar: root})); got != nil {
		t.Errorf("an empty bin/ gave %q", got)
	}
	plant(t, filepath.Join(root, "bin", "antler"), 0o644)
	if got := guard.Candidates(env(map[string]string{"PATH": "", guard.PluginRootVar: root})); got != nil {
		t.Errorf("a binary without its execute bit gave %q", got)
	}
}

// #199's other half: a line naming no program gets no decision, and neither
// builds the write set nor asks the parser anything.
func TestALineNamingNoProgramCostsNothingAndSaysNothing(t *testing.T) {
	h := guard.Hook{
		WriteSet: func() *guard.WriteSet { t.Error("the write set was built"); return nil },
		Classify: func([]string) *guard.Classification { t.Error("the parser was asked"); return nil },
		IsProgram: func(any) func(string) bool {
			t.Error("a binary was resolved")
			return guard.IsCurrentProgram
		},
	}
	for _, command := range []string{"ls -la", "git status && git diff --stat", "go test ./... && go vet ./...",
		"cd /tmp && make build", "$EDITOR notes.md", "echo 'nothing to see here'"} {
		payload, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}})
		var out strings.Builder
		if code := h.Main(strings.NewReader(string(payload)), &out); code != 0 || out.String() != "" {
			t.Errorf("%q = %d %q; want 0 and nothing", command, code, out.String())
		}
	}
}

// Claude Code names a plugin's MCP tool `mcp__plugin_<plugin>_<server>__`. A
// rename of either half would leave the prefix approving nothing, and the
// matcher in hooks.json arming the guard for nothing -- silently.
func TestTheMCPPrefixNamesThisPlugin(t *testing.T) {
	read := func(name string) map[string]any {
		data, err := os.ReadFile(filepath.Join("..", "..", ".claude-plugin", name))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	plugin := read("plugin.json")["name"].(string)
	var servers []string
	for name := range read("mcp.json")["mcpServers"].(map[string]any) {
		servers = append(servers, name)
	}
	if len(servers) != 1 || servers[0] != "antler" {
		t.Fatalf("mcp.json serves %q; want one server, antler", servers)
	}
	want := "mcp__plugin_" + plugin + "_" + servers[0] + "__"
	if guard.MCPToolPrefix != want {
		t.Errorf("MCPToolPrefix = %q; the manifests make it %q", guard.MCPToolPrefix, want)
	}
	var matchers []string
	for _, g := range read("hooks.json")["hooks"].(map[string]any)["PreToolUse"].([]any) {
		matchers = append(matchers, g.(map[string]any)["matcher"].(string))
	}
	for _, m := range []string{want + ".*", guard.QueueToolPrefix + ".*", "Bash"} {
		found := false
		for _, have := range matchers {
			found = found || have == m
		}
		if !found {
			t.Errorf("hooks.json arms the guard for %q, not %q", matchers, m)
		}
	}
}

// The decision is the Python guard's bytes: json.dumps with ensure_ascii, so
// whatever reads it reads the same thing.
func TestTheDecisionIsWrittenAsPythonWroteIt(t *testing.T) {
	ws := guard.NewWriteSet([]guard.Command{{Path: []string{"pr", "merge"}, AliasPaths: [][]string{}, Scope: "shared"}}, []string{})
	h := guard.Hook{WriteSet: func() *guard.WriteSet { return ws }, IsProgram: func(any) func(string) bool { return guard.IsCurrentProgram }}
	var out strings.Builder
	h.Main(strings.NewReader(`{"tool_name": "Bash", "tool_input": {"command": "antler pr merge 1 --yes"}}`), &out)
	want := `{"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "ask", ` +
		`"permissionDecisionReason": "` + "`antler pr merge` writes to shared state (Jira/Bitbucket/GitLab). " +
		`Approve this specific action?"}}`
	if out.String() != want {
		t.Errorf("Main wrote\n%s\nwant\n%s", out.String(), want)
	}
	out.Reset()
	h.MainListWrites(strings.NewReader(`{"tool_input": {"command": "antler pr merge 1 -m \"é \U0001F600\""}}`), &out)
	// No classify: the antler invocation is unreadable, and the line with it.
	if want := `{"version": 1, "unreadable": true, "writes": []}` + "\n"; out.String() != want {
		t.Errorf("MainListWrites wrote %q; want %q", out.String(), want)
	}
}

// Text that is not UTF-8 is not repaired and then judged: the hook asks.
func TestAPayloadThatIsNotUTF8IsAskedAbout(t *testing.T) {
	h := guard.Hook{WriteSet: func() *guard.WriteSet { t.Error("judged"); return nil }}
	var out strings.Builder
	h.Main(strings.NewReader("{\"tool_name\": \"Bash\", \"tool_input\": {\"command\": \"antler mine \xff\"}}"), &out)
	if !strings.Contains(out.String(), `"permissionDecision": "ask"`) {
		t.Errorf("an invalid payload = %q; want an ask", out.String())
	}
}
