package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/mcp"
	"github.com/bppdddqqqq/antler/pkg/config"
)

func toolNames(t *testing.T) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, tool := range mcpTools(config.Builtin()) {
		if names[tool.Name] {
			t.Errorf("two tools are called %q; a host would see one of them", tool.Name)
		}
		names[tool.Name] = true
	}
	return names
}

// The rail this phase exists to hold. No command that writes may be reachable
// over MCP, because neither of the two things that protect a write can work
// here: there is no terminal for the confirmation gate to refuse against, and
// the write guard is a Claude Code mechanism an arbitrary host does not have.
//
// Driven from the same write set `antler __write-commands` emits rather than from
// a list written here, so a write command added later is caught by this test
// without anybody updating it.
func TestNoWriteCommandIsExposedOverMCP(t *testing.T) {
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc struct {
		Commands []struct {
			Path []string `json:"path"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Commands) == 0 {
		t.Fatal("the write set came back empty; this check would pass by not looking")
	}

	names := toolNames(t)
	for _, c := range doc.Commands {
		tool := mcpToolPrefix + strings.ReplaceAll(strings.Join(c.Path, "_"), "-", "_")
		if names[tool] {
			t.Errorf("%s is a write command and is exposed as the tool %q",
				strings.Join(c.Path, " "), tool)
		}
	}
}

// Write-ness is a property of the resolved invocation, not only of the
// command: `antler log --seen` writes the seen marks, `antler context --init` and
// `antler config --init` write files, and none of the three registrations
// carries a writes scope because the bare command reads. The tool schema
// must not offer the parameter, and a call naming it anyway must be refused
// before Execute.
func TestNoExposedToolOffersAMutatingParameter(t *testing.T) {
	// No exception for the attachment downloads any more: they lost --force
	// with --out (B1), and replace their earlier copy without being asked.
	for _, tool := range mcpTools(config.Builtin()) {
		props, _ := tool.InputSchema["properties"].(map[string]any)
		for _, forbidden := range []string{"seen", "init", "force", "yes", "dry_run"} {
			if _, ok := props[forbidden]; ok {
				t.Errorf("%s offers %q, a parameter that makes the call write", tool.Name, forbidden)
			}
		}
	}
}

func TestACallNamingAMutatingFlagIsRefused(t *testing.T) {
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"antler_log", map[string]any{"seen": true}},
		{"antler_context", map[string]any{"init": true}},
		{"antler_config", map[string]any{"init": true, "force": true}},
	} {
		if _, err := mcpArgv(tc.tool, tc.args); err == nil {
			t.Errorf("%s %v built an argv; it must be refused", tc.tool, tc.args)
		}
	}
}

// F7: the dispatcher walks the whole registry, so Server.known() was the only
// thing between a host and `pr approve --yes`. Refuse at lookup as well.
func TestTheDispatcherNeverResolvesAWriteCommand(t *testing.T) {
	if _, err := mcpArgv("antler_pr_approve", map[string]any{"id": "1", "yes": true}); err == nil {
		t.Fatal("a write command resolved through mcpArgv")
	}
}

// The mark test the read rail already has, extended to the flag -- and made
// to actually exercise the write path, which a bare "offline" environment
// does not: runNotif resolves code.Me before it ever reaches the --seen
// block (notif.go:542-547), and without a replay fixture that call fails
// first, so a naive version of this test would pass with or without the
// Mutates refusal in place. tests/fixtures/replay/notif carries an
// X-AUSERNAME header for exactly this, and TestNotifPrintsWhatItAlwaysPrinted
// already proves this profile/replay pair runs `antler log` to completion.
//
// So the control runs FIRST: the plain command, same environment, same
// state file, must actually change the file's bytes -- otherwise the MCP
// assertion that follows would be proving nothing, which is the defect
// being fixed here. Only once that is shown does the MCP call get to claim
// credit for refusing it.
func TestLogSeenWritesDirectlyButMCPRefusesTheFlag(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	statePath := filepath.Join(t.TempDir(), "seen.json")
	t.Setenv("ANTLER_STATE", statePath)
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "log"))
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", "notif"))

	before := `{"version":2,"seen":{},"watch":[],"ping":{}}`
	if err := os.WriteFile(statePath, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}

	// Control: the plain CLI, in this environment, really does write.
	var out, errOut bytes.Buffer
	if code := Execute([]string{"log", "-n", "5", "--seen"}, &out, &errOut); code != 0 {
		t.Fatalf("control: antler log --seen exited %d: %s", code, out.String()+errOut.String())
	}
	afterControl, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterControl) == before {
		t.Fatalf("control: antler log --seen left the state file unchanged in this environment; " +
			"the MCP assertion below would be vacuous, exactly the defect being fixed")
	}

	// Reset the file, then drive the identical environment through MCP: the
	// call must be refused before Execute ever runs, and the file must be
	// byte-for-byte what the control started from.
	//
	// "limit": 5 mirrors the control's "-n", "5" so the argv this call would
	// build, were it not refused, addresses the same recorded request --
	// otherwise a refusal here could be the replay fixture rejecting a
	// mismatched default limit rather than the Mutates gate, which would put
	// this test back where the review found it. Confirmed by hand: with the
	// Mutates check in mcpArgv disabled, this exact call reaches the network
	// layer and fails on an unrelated fixture-hash mismatch instead of
	// writing -- so "limit" has to be pinned for the refusal that follows to
	// mean what it claims.
	if err := os.WriteFile(statePath, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mcpDispatch(context.Background(), "antler_log", map[string]any{"seen": true, "limit": 5}); err == nil {
		t.Fatal("antler_log{seen:true} succeeded over MCP; it must be refused")
	}
	afterMCP, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterMCP) != before {
		t.Fatalf("antler_log seen=true rewrote the state file over MCP:\n%s", afterMCP)
	}
}

// `tui` by name, because this one is not a mistake but a hang: a TUI waits for
// keystrokes an MCP client cannot send, so the call never returns and the
// server is wedged behind it. Both agent-facing files already forbid launching
// it; exposing it as a tool would hand an agent exactly that.
func TestTheTUIIsNotATool(t *testing.T) {
	names := toolNames(t)
	for _, forbidden := range []string{"antler_tui", "antler_completion", "antler_mcp"} {
		if names[forbidden] {
			t.Errorf("%s is exposed as a tool; see excludedFromMCP for why it must not be", forbidden)
		}
	}
}

// Pinned exactly, the same device as exemptFixtures: adding a name here
// switches the surface off for that command, so it should cost a deliberate
// edit and a failing test rather than passing quietly. `setup detect` is the
// setup design's amendment 13.
func TestTheMCPExclusionListIsExactlyWhatWasDecided(t *testing.T) {
	want := map[string]bool{"tui": true, "completion": true, "mcp": true, "setup": true, "setup detect": true}
	if len(excludedFromMCP) != len(want) {
		t.Fatalf("%d exclusions, want %d", len(excludedFromMCP), len(want))
	}
	for name, reason := range excludedFromMCP {
		if !want[name] {
			t.Errorf("%q was added to the MCP exclusions; that is a decision, not a tidy-up", name)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("%q is excluded with no reason recorded", name)
		}
	}
}

// Reads are exposed by DEFAULT, which is the property that makes generating
// from the registry worth doing: a read added later arrives over MCP without
// anybody remembering it.
func TestTheReadsAreExposed(t *testing.T) {
	names := toolNames(t)
	for _, want := range []string{
		"antler_issue", "antler_pr", "antler_pr_list", "antler_pr_diff", "antler_issue_query",
		"antler_mine", "antler_status", "antler_log", "antler_page", "antler_auth_list",
		"antler_board_list", "antler_board_show",
	} {
		if !names[want] {
			t.Errorf("%s is a read and is not exposed", want)
		}
	}
	// ...and D6's own instruction: the write surface is discoverable even
	// though it is not callable.
	if !names[writeCommandsToolName] {
		t.Errorf("%s is missing, so an agent cannot discover what writes", writeCommandsToolName)
	}
}

func TestEveryToolHasAnObjectSchemaAndADescription(t *testing.T) {
	for _, tool := range mcpTools(config.Builtin()) {
		if strings.TrimSpace(tool.Description) == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		if tool.InputSchema["type"] != "object" {
			t.Errorf("%s: schema type is %v, want object", tool.Name, tool.InputSchema["type"])
		}
		if _, ok := tool.InputSchema["properties"].(map[string]any); !ok {
			t.Errorf("%s: schema has no properties object", tool.Name)
		}
	}
}

// The schema is derived from the Spec, so a required positional is required and
// an optional one is not. Getting this backwards means an agent either cannot
// call a tool or calls it with nothing.
func TestTheSchemaFollowsTheSpec(t *testing.T) {
	var issue, prList map[string]any
	for _, tool := range mcpTools(config.Builtin()) {
		switch tool.Name {
		case "antler_issue":
			issue = tool.InputSchema
		case "antler_pr_list":
			prList = tool.InputSchema
		}
	}
	if issue == nil || prList == nil {
		t.Fatal("expected tools are missing")
	}

	req, _ := issue["required"].([]string)
	if !contains(req, "key") {
		t.Errorf("antler_issue does not require its key: %v", req)
	}
	props := issue["properties"].(map[string]any)
	key := props["key"].(map[string]any)
	if key["type"] != "string" {
		t.Errorf("key is %v, want string", key["type"])
	}

	// Every tool gets the root-flag parameters -- all four, except that a
	// Local command's tool has no max_chars or json_raw, which its command
	// refuses (TestAToolForALocalCommandOffersNoServerParameters).
	local := map[string]bool{}
	for _, r := range registry(config.Builtin()) {
		local[mcpToolName(r)] = r.spec.Local
	}
	for _, tool := range mcpTools(config.Builtin()) {
		p := tool.InputSchema["properties"].(map[string]any)
		want := []string{"for", "max_chars", "json", "json_raw"}
		if local[tool.Name] {
			want = []string{"for", "json"}
		}
		for _, w := range want {
			if _, ok := p[w]; !ok {
				t.Errorf("%s has no %q parameter", tool.Name, w)
			}
		}
	}
}

// The argv a tool call becomes. Root flags first, because --for is read by a
// pre-scan of raw argv before cobra parses anything, and the group precedes the
// verb because that is how the command is spelled.
func TestAToolCallBecomesTheCommandLine(t *testing.T) {
	cases := []struct {
		name string
		tool string
		args map[string]any
		want []string
	}{
		{
			name: "a positional and the json default",
			tool: "antler_issue",
			args: map[string]any{"key": "EXAMPLE-1"},
			want: []string{"--json", "issue", "EXAMPLE-1"},
		},
		{
			name: "for becomes --for, ahead of everything",
			tool: "antler_issue",
			args: map[string]any{"key": "EXAMPLE-1", "for": "acme"},
			want: []string{"--for", "acme", "--json", "issue", "EXAMPLE-1"},
		},
		{
			name: "json_raw sends --json-raw in place of --json",
			tool: "antler_issue",
			args: map[string]any{"key": "EXAMPLE-1", "json_raw": true},
			want: []string{"--json-raw", "issue", "EXAMPLE-1"},
		},
		{
			name: "json_raw false is the json default",
			tool: "antler_issue",
			args: map[string]any{"key": "EXAMPLE-1", "json_raw": false},
			want: []string{"--json", "issue", "EXAMPLE-1"},
		},
		{
			name: "json false drops the flag",
			tool: "antler_issue",
			args: map[string]any{"key": "EXAMPLE-1", "json": false},
			want: []string{"issue", "EXAMPLE-1"},
		},
		{
			name: "a grouped command keeps its noun",
			tool: "antler_pr_list",
			args: map[string]any{},
			want: []string{"--json", "pr", "list"},
		},
		{
			name: "max_chars arrives as an integer, not a float",
			tool: "antler_issue",
			args: map[string]any{"key": "EXAMPLE-1", "max_chars": float64(20000)},
			want: []string{"--json", "--max-chars", "20000", "issue", "EXAMPLE-1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mcpArgv(tc.tool, tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("got %v\nwant %v", got, tc.want)
			}
		})
	}
}

// A JSON number is a float64 on the way in. 6000 must not reach the command
// line as "6000.000000", which pflag's own int parsing would reject with a
// message about a value the caller never typed.
// A command's own --project (a Jira or Bitbucket project key) used to be
// shadowed by the root organisation parameter of the same name, so
// issue_fields(project="ITRAMID") was sent as --for ITRAMID and refused, and
// no call could reach another project's key at all.
func TestACommandsOwnProjectFlagReachesTheCommand(t *testing.T) {
	got, err := mcpArgv("antler_issue_fields", map[string]any{"project": "EXAMPLE", "type": "Defect"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "--json issue fields --type Defect --project EXAMPLE" {
		t.Fatalf("got %v", got)
	}
	got, err = mcpArgv("antler_issue_fields", map[string]any{"project": "EXAMPLE", "for": "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "--for acme --json issue fields --project EXAMPLE" {
		t.Fatalf("got %v", got)
	}
	for _, tool := range mcpTools(config.Builtin()) {
		if tool.Name != "antler_issue_fields" {
			continue
		}
		p := tool.InputSchema["properties"].(map[string]any)["project"].(map[string]any)
		if d, _ := p["description"].(string); !strings.Contains(d, "Jira project key") {
			t.Fatalf("project describes %q, not the command's own flag", d)
		}
	}
}

// The root parameters are added after the command's own, so a flag mapping to
// the same name loses its parameter without a word. No registration, read or
// write, may declare one.
func TestNoCommandParameterIsARootParameter(t *testing.T) {
	for _, r := range registry(config.Builtin()) {
		for _, f := range r.spec.allFlags() {
			if _, root := mcpRootParams[mcpParamName(f)]; root {
				t.Errorf("%s: %s maps to the root parameter %q", mcpToolName(r), f.Long, mcpParamName(f))
			}
		}
		for _, a := range r.spec.Args {
			if _, root := mcpRootParams[a.Name]; root {
				t.Errorf("%s: positional %q is a root parameter", mcpToolName(r), a.Name)
			}
		}
	}
}

// A parameter the schema does not list is refused, not dropped: a caller still
// sending the old organisation parameter to a tool with no --project flag would
// otherwise get the default organisation's answer and no warning.
func TestAParameterTheSchemaDoesNotListIsRefused(t *testing.T) {
	_, err := mcpArgv("antler_issue", map[string]any{"key": "EXAMPLE-1", "project": "acme"})
	if err == nil || !strings.Contains(err.Error(), `"project"`) || !strings.Contains(err.Error(), `"for"`) {
		t.Fatalf("project on a tool without --project: got %v", err)
	}
	if _, err := mcpArgv("antler_issue", map[string]any{"key": "EXAMPLE-1", "nonsense": true}); err == nil {
		t.Fatal("an unknown parameter was accepted")
	}
}

func TestANumericFlagIsNotRenderedAsAFloat(t *testing.T) {
	got, ok := numberArg(float64(6000))
	if !ok || got != "6000" {
		t.Fatalf("numberArg(6000.0) = %q, %v", got, ok)
	}
	if got, _ := numberArg(1.5); got != "1.5" {
		t.Fatalf("a real fraction should survive: %q", got)
	}
}

func TestAMissingRequiredArgumentIsRefusedBeforeExecuting(t *testing.T) {
	_, err := mcpArgv("antler_issue", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "key") {
		t.Fatalf("a missing positional must be refused by name, got %v", err)
	}
}

func TestAnUnknownToolIsRefused(t *testing.T) {
	if _, err := mcpArgv("antler_not_a_command", map[string]any{}); err == nil {
		t.Fatal("an unknown tool must be refused")
	}
}

// A tool that exits non-zero comes back as an error carrying what the command
// said, so the agent reads "Is the VPN up?" rather than "exit 1".
func TestAFailingCommandCarriesItsMessage(t *testing.T) {
	_, _, err := mcpDispatch(t.Context(), "antler_issue", map[string]any{"key": ""})
	if err == nil {
		t.Skip("this command succeeded in this environment; nothing to grade")
	}
	if strings.TrimSpace(err.Error()) == "" {
		t.Fatal("a failure came back with no message at all")
	}
}

// I-2. whoami prints every row and then exits non-zero over a failed one. The
// tool returned only stderr then, so one failing role out of three dropped
// every row that worked, every login and the active configuration. The
// document is the first block, as on success, stderr follows as a note, and
// isError says the run failed.
func TestAFailedWhoamiRowKeepsTheWholeDocumentOverMCP(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "replay-github"))
	t.Setenv("ANTLER_PROJECT", "walk-github")
	// A replay directory with no recording: every row fails.
	t.Setenv("ANTLER_HTTP_REPLAY", t.TempDir())
	srv := &mcp.Server{Name: "antler", Version: "test", Tools: mcpTools(config.Builtin()), Call: mcpDispatch}
	var out strings.Builder
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_whoami","arguments":{}}}` + "\n"
	if err := srv.Serve(t.Context(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var called struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out.String()), &called); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if !called.Result.IsError || len(called.Result.Content) < 2 {
		t.Fatalf("isError %v, %d blocks: %+v", called.Result.IsError, len(called.Result.Content), called.Result.Content)
	}
	var doc whoamiDoc
	if err := json.Unmarshal([]byte(called.Result.Content[0].Text), &doc); err != nil {
		t.Fatalf("the first block is not whoami's document: %v\n%s", err, called.Result.Content[0].Text)
	}
	if len(doc.Rows) != 2 || doc.Rows[0].Status != "FAIL" || doc.Organisation == "" || doc.Config == "" {
		t.Errorf("document = %+v, want both rows, the organisation and the configuration", doc)
	}
	notes := called.Result.Content[1].Text
	if !strings.Contains(notes, "2 of 2 roles could not be checked") || !strings.Contains(notes, "has no recording") {
		t.Errorf("stderr is not the second block: %q", notes)
	}
}

// The instructions are what the host shows the model, and they are the only
// place the two refusals are stated to an MCP client.
func TestTheInstructionsCarryBothRefusals(t *testing.T) {
	// The write tools come before the shell: naming --help as the way to learn
	// a write's arguments sent agents to `antler <cmd> --help` every week even
	// where each write had a typed tool.
	for _, want := range []string{"antler tui", "shell out", "READ", writeCommandsToolName, "mcp__antler__<group>_<verb>", "ToolSearch", "mcp__antler__request_writes", "mcp__antler__queue_remove"} {
		if !strings.Contains(mcpInstructions, want) {
			t.Errorf("the server instructions never mention %q", want)
		}
	}
}

// The three pieces together: the tools generated from the registry, the real
// dispatch, and the protocol layer, driven by bytes the way a host drives it.
//
// Each piece is tested on its own above and in internal/mcp. This exists
// because the seam between them is where a wiring mistake lives, and a wiring
// mistake looks like a server that starts, advertises tools and answers
// nothing. `antler_write_commands` is the tool used because it reaches no network,
// so this runs in the same hermetic suite as everything else.
func TestTheGeneratedToolsServeOverTheRealProtocol(t *testing.T) {
	srv := &mcp.Server{
		Name: "antler", Version: "test",
		Instructions: mcpInstructions,
		Tools:        mcpTools(config.Builtin()),
		Call:         mcpDispatch,
	}
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + writeCommandsToolName + `","arguments":{}}}`,
	}, "\n") + "\n"

	var out strings.Builder
	if err := srv.Serve(t.Context(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	// Four frames in, three out: the notification is not answered.
	if len(lines) != 3 {
		t.Fatalf("got %d response frames, want 3:\n%s", len(lines), out.String())
	}

	var listed struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Result.Tools) < 20 {
		t.Fatalf("only %d tools advertised", len(listed.Result.Tools))
	}

	var called struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &called); err != nil {
		t.Fatal(err)
	}
	if called.Result.IsError {
		t.Fatalf("the write-commands tool failed: %s", called.Result.Content[0].Text)
	}
	// It really ran the command: the payload is the write registry.
	var doc struct {
		Version  int `json:"version"`
		Commands []struct {
			Scope string `json:"scope"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(called.Result.Content[0].Text), &doc); err != nil {
		t.Fatalf("the tool's output is not the write document: %v", err)
	}
	if doc.Version != 1 || len(doc.Commands) == 0 {
		t.Fatalf("write document came back as %+v", doc)
	}
}

// A routed key says it takes a ref, over MCP as in --help: the description
// is keyArgHelp's, and an agent that cannot read it has no way to name
// another bound organisation's issue but a bare key, which is refused.
func TestARoutedKeysMCPDescriptionOffersARef(t *testing.T) {
	want := map[string][2]string{
		"antler_issue":            {"key", "; or a <source>:<key> ref"},
		"antler_issue_comments":   {"key", "; or a <source>:<key> ref"},
		"antler_pr":               {"id", "; or a <source>:<repo>#<id> ref"},
		"antler_pr_diff":          {"id", "; or a <source>:<repo>#<id> ref"},
		"antler_pr_comments":      {"id", "; or a <source>:<repo>#<id> ref"},
		"antler_pr_activity":      {"id", "; or a <source>:<repo>#<id> ref"},
		"antler_pr_commits":       {"id", "; or a <source>:<repo>#<id> ref"},
		"antler_pr_checks":        {"id", "; or a <source>:<repo>#<id> ref"},
		"antler_page":             {"id", "; or a <source>:<space>/<id> ref"},
		"antler_page_attachments": {"id", "; or a <source>:<space>/<id> ref"},
	}
	seen := 0
	for _, tool := range mcpTools(config.Builtin()) {
		w, ok := want[tool.Name]
		if !ok {
			continue
		}
		seen++
		p, _ := tool.InputSchema["properties"].(map[string]any)[w[0]].(map[string]any)
		if d, _ := p["description"].(string); !strings.HasSuffix(d, w[1]) {
			t.Errorf("%s %s: description %q does not end %q", tool.Name, w[0], d, w[1])
		}
	}
	if seen != len(want) {
		t.Fatalf("found %d of the %d tools", seen, len(want))
	}
}

// Ruling 11: --all-orgs is a read, so the four listings that take it offer it
// over MCP -- from the flag, not from a list here -- and nothing else does.
// The argv a call becomes carries it, so the parameter reaches the command.
func TestTheFanOutToolsOfferAllOrgsAsARead(t *testing.T) {
	fans := map[string]bool{"antler_issues": true, "antler_mine": true, "antler_pr_list": true, "antler_log": true}
	seen := 0
	for _, tool := range mcpTools(config.Builtin()) {
		p, _ := tool.InputSchema["properties"].(map[string]any)["all_orgs"].(map[string]any)
		switch {
		case fans[tool.Name]:
			seen++
			if p == nil || p["type"] != "boolean" {
				t.Errorf("%s: all_orgs is %v, want a boolean", tool.Name, p)
			}
		case p != nil:
			t.Errorf("%s offers all_orgs, which only the four listings take", tool.Name)
		}
	}
	if seen != len(fans) {
		t.Fatalf("found %d of the %d fan-out tools", seen, len(fans))
	}
	argv, err := mcpArgv("antler_issues", map[string]any{"all_orgs": true})
	if err != nil || !contains(argv, "--all-orgs") {
		t.Fatalf("all_orgs did not reach the command line: %v %v", argv, err)
	}
}

// Listing transitions comes before every Jira move; as only the write tool's
// no-target form it went through the approval queue.
func TestTheTransitionListingIsAReadTool(t *testing.T) {
	for _, tool := range mcpTools(config.Builtin()) {
		if tool.Name == "antler_issue_transitions" {
			req, _ := tool.InputSchema["required"].([]string)
			if !contains(req, "key") {
				t.Fatalf("antler_issue_transitions does not require key: %v", req)
			}
			return
		}
	}
	t.Fatal("no antler_issue_transitions tool")
}

// What a command writes to stderr beside a successful answer reaches the
// caller as a note, not nowhere: pr list's "stopped at -n" is how a caller
// learns a missing pull request may only be past the limit.
func TestADispatchKeepsWhatTheCommandSaidOnStderr(t *testing.T) {
	text, notes := mcpResult("[]", "  (stopped at -n 15, so there may be more)\n")
	if text != "[]" || len(notes) != 1 || !strings.Contains(notes[0], "stopped at -n 15") {
		t.Fatalf("text %q notes %q", text, notes)
	}
	if _, notes := mcpResult("[]", "  \n"); notes != nil {
		t.Fatalf("blank stderr became a note: %q", notes)
	}
}
