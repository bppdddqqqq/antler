package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/mcp"
	"github.com/bppdddqqqq/antler/internal/version"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// `antler mcp` serves every READ as an MCP tool, over stdio.
//
// The tool list is generated from the same `registry()` the command tree, the
// completions and `antler __write-commands` are built from, which is the whole
// point: a tool cannot describe a command that does not exist, cannot drift
// from the command it is named after, and a read added later arrives here
// without anybody remembering to add it.

// excludedFromMCP names the reads that are NOT tools, each with its reason,
// keyed by the command's full name: "tui", or "setup detect" for a group's
// verb.
//
// It is an explicit map rather than a rule because the reasons have nothing
// in common, and it is pinned exactly by
// TestTheMCPExclusionListIsExactlyWhatWasDecided -- adding a name switches the
// surface off for that command, so it should cost a deliberate edit and a
// failing test.
var excludedFromMCP = map[string]string{
	// The one that matters. `antler tui` waits for keystrokes, and over MCP
	// there is no terminal to press one: the call never returns and the
	// server is wedged behind it. SKILL.md and AGENTS.md both already tell
	// agents never to launch it, so exposing it as a tool would be handing
	// an agent the exact thing both files forbid.
	"tui": "it never returns: a TUI waits for keystrokes an MCP client cannot send",
	// Emits a shell completion script. The one read whose output is meant
	// for a shell rather than for a reader.
	"completion": "its output is a shell script, not something an agent can use",
	// A tool that started a second server on this stdio would deadlock the
	// first.
	"mcp": "it is this server; starting a second one on the same stdio would deadlock",
	// Amendment 13 again. Bare `antler setup` is the wizard: a question at a
	// time, at a terminal, which an MCP call has none of -- it refuses
	// without one, so as a tool it would only ever refuse. An agent setting
	// antler up for someone uses the flag commands, which are write tools.
	"setup": "it asks questions at a terminal, which an MCP client does not have",
	// Amendment 13 of the setup design. Detection sends unauthenticated GETs
	// to whatever host its caller names, and an MCP read runs without a
	// prompt: as a tool it would let an agent probe any host on the person's
	// network unasked. Through the shell, the person's own permission flow
	// decides -- the narrowest permission the task needs.
	"setup detect": "it sends anonymous requests to any host it is given; an agent runs it through the shell, where the person's permission flow applies",
}

// mcpExcluded is whether r is one of excludedFromMCP's, by its full name.
// mcpTools leaves it off the list and mcpLookup refuses it by name, so a host
// that guesses the derived tool name gets "no such tool" rather than the run.
func mcpExcluded(r registration) bool {
	name := r.spec.Name
	if r.group != "" {
		name = r.group + " " + name
	}
	_, skip := excludedFromMCP[name]
	return skip
}

// mcpToolPrefix keeps the tool names unambiguous in a host that has several
// servers loaded, which is the normal case.
const mcpToolPrefix = "antler_"

// writeCommandsToolName is D6's own instruction: an agent can DISCOVER the
// write surface and its scopes without being able to invoke any of it, so the
// instructions' "shell out to antler" has something concrete to name.
const writeCommandsToolName = mcpToolPrefix + "write_commands"

func mcpRegistration() registration {
	const blurb = "serve antler's read commands as MCP tools over stdio"
	return registration{
		spec: Spec{Name: "mcp"},
		help: blurb,
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runMCP)
		},
	}
}

func runMCP(env *Env, spec Spec, flags flagLookup, args []string) error {
	srv := &mcp.Server{
		Name:         "antler",
		Version:      version.String(),
		Instructions: mcpInstructions,
		Tools:        mcpTools(env.Cfg),
		Call:         mcpDispatch,
	}
	// stdin and stdout are the transport, NOT env.Stdin/env.Stdout: those are
	// buffers under test, and a server that served them would answer nobody.
	// Everything a command prints is captured in mcpDispatch instead, so
	// nothing but protocol reaches the real stdout.
	in, out := os.Stdin, os.Stdout
	if f, ok := env.Stdin.(*os.File); ok {
		in = f
	}
	return srv.Serve(context.Background(), in, out)
}

// mcpInstructions is what the host shows the model. Both refusals live here,
// because an agent holding a tool list is exactly the reader who would
// otherwise try the two things this toolchain forbids.
const mcpInstructions = `antler reads Jira, Bitbucket, Confluence, GitLab and Jenkins for whichever servers this machine is configured for, including on-premises Data Center instances an Atlassian Cloud MCP cannot see.

Every tool here is a READ. That is deliberate and not an oversight.

Writes are absent because the two safety rails that protect them cannot work over this transport: antler refuses to write when no terminal is present, and the write guard that asks a human is a Claude Code mechanism this server cannot rely on.

In Claude Code with the antler plugin, every write is a tool of its own, mcp__antler__<group>_<verb> (mcp__antler__pr_comment, mcp__antler__issue_transition): its input schema holds the arguments, so load it with ToolSearch ("select:mcp__antler__pr_comment") rather than running --help. A call queues the write for the person to approve and returns at once. Its sent outcome wakes you only when the call sets "then", saying what you will do next; set it whenever your next step needs the result, which a write typed as a shell line cannot ask for. Writes that must not happen apart go together to mcp__antler__request_writes, and one queued by mistake is taken back with mcp__antler__queue_remove. Where those tools are not available, shell out to the antler command line instead -- run "antler <command> --help" for its arguments, and expect it to ask for confirmation.

Call ` + writeCommandsToolName + ` to see exactly which commands write and how far each one reaches. For a read, the tools here carry their arguments in their schemas too; --help is not needed.

Never run "antler tui". It is an interactive terminal browser that waits for keystrokes, so it will hang whatever runs it until the process is killed, and it can write to pull requests.

Most tools take an optional "for" argument, which selects the project or organisation to resolve against, as --for does on the command line. Without it a call resolves from the directory this server was started in (the session's starting directory), never from the caller's: a subagent in another worktree or clone, or a session that changed directory into another project, should pass "for" on every call or run the read as "antler ..." in a shell, which resolves from its own directory. A "project" argument, where a tool has one, is that command's own project -- a Jira or Bitbucket project key, a GitHub owner or owner/repo, a GitLab group or project path, as its description says -- never the organisation.`

// mcpTools builds the tool list from the registry.
func mcpTools(c *config.Config) []mcp.Tool {
	if c == nil {
		c = config.Builtin()
	}
	tools := []mcp.Tool{}
	for _, r := range registry(c) {
		if r.writes != scopeRead || r.bareless {
			continue
		}
		if mcpExcluded(r) {
			continue
		}
		tools = append(tools, mcp.Tool{
			Name:        mcpToolName(r),
			Description: r.help,
			InputSchema: mcpSchema(r.spec),
		})
	}
	tools = append(tools, mcp.Tool{
		Name: writeCommandsToolName,
		Description: "list every antler command that writes, with how far its write reaches " +
			"(shared, local or config). None of them is callable here; run them on the command line.",
		// Built through mcpSchema like every other tool, so it carries the
		// same three root-flag parameters and a host sees one consistent
		// shape rather than one tool that is special.
		InputSchema: mcpSchema(Spec{Name: writeCommandsName}),
	})
	return tools
}

func mcpToolName(r registration) string {
	name := r.spec.Name
	if r.group != "" {
		name = r.group + "_" + name
	}
	return mcpToolPrefix + strings.ReplaceAll(name, "-", "_")
}

// mcpSchema turns a Spec into JSON Schema.
//
// The mapping is the spec's D5 table. Nothing is invented here: every name,
// type, enum and description comes from the same Spec the CLI's own --help
// renders, so a tool's parameters cannot describe a flag the command does not
// have.
func mcpSchema(spec Spec) map[string]any {
	props := map[string]any{}
	var required []string

	for i, a := range spec.Args {
		help := spec.keyArgHelp(i)
		switch a.Nargs {
		case "+":
			props[a.Name] = map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"minItems":    1,
				"description": help,
			}
			required = append(required, a.Name)
		case "?":
			props[a.Name] = map[string]any{"type": "string", "description": help}
		default:
			props[a.Name] = map[string]any{"type": "string", "description": help}
			required = append(required, a.Name)
		}
	}

	for _, f := range spec.allFlags() {
		// A Mutates flag turns this otherwise-read command into a write --
		// antler log --seen, antler context --init, antler config --force -- and MCP
		// has neither the terminal the write gate needs nor the write guard
		// a host runs. Dropping the parameter here keeps a host from ever
		// discovering it, and mcpArgv refuses it too in case a caller sends
		// it anyway.
		if f.Mutates || f.Endless {
			continue
		}
		name := mcpParamName(f)
		entry := map[string]any{"description": f.Help}
		switch f.Kind {
		case Bool:
			entry["type"] = "boolean"
		case Int:
			entry["type"] = "integer"
		case Float:
			entry["type"] = "number"
		case StringSlice:
			entry["type"] = "array"
			entry["items"] = map[string]any{"type": "string"}
		default:
			entry["type"] = "string"
		}
		if len(f.Choices) > 0 {
			entry["enum"] = f.Choices
		}
		props[name] = entry
		if f.Required {
			required = append(required, name)
		}
	}

	// Four parameters no Spec declares, because they are persistent ROOT
	// flags rather than anything a subcommand owns. Named as the root flag is
	// (`for` is --for): it was once `project`, and silently replaced the
	// --project flag of every command that has one, so a Jira or Bitbucket
	// project key could not be sent at all (TestNoCommandParameterIsARootParameter).
	props["for"] = map[string]any{
		"type": "string",
		"description": "the organisation or project to resolve against, as --for does, when this machine " +
			"has more than one configured. Omit to use the default.",
	}
	// A Local command refuses max_chars and json_raw on the command line, so
	// its tool does not offer them: refuseUnlisted then names either one,
	// rather than the command underneath answering a usage error.
	if !spec.Local {
		props["max_chars"] = map[string]any{
			"type":        "integer",
			"description": "truncate long bodies at this many characters (default 6000; 0 = no limit)",
		}
	}
	// json defaults to TRUE here and to false on the command line. This is the
	// one place the tool surface deliberately differs, and the reason is the
	// consumer: a program wants the normalised model, and a text rendering
	// wrapped in a JSON string is the worst of both.
	props["json"] = map[string]any{
		"type":        "boolean",
		"description": "return the normalised JSON model (default true). Pass false for the human-readable rendering.",
		"default":     true,
	}
	// The server's own payload, where --json's model leaves out what a caller
	// needs back: a description's markup (headings, lists) to edit and write
	// back, or a field the model does not carry. Only a field the server SENT:
	// "fields the model leaves out" read as every field, and a custom field
	// `issue` never asked for was taken for one not set. A command whose raw
	// read is narrower says so in its RawHelp, the sentence its --help adds.
	if !spec.Local {
		desc := "return the server's own JSON instead of the normalised model, as --json-raw does: " +
			"a description's markup as stored, and fields the server sent that the model leaves out."
		if spec.RawHelp != "" {
			desc += " " + spec.RawHelp + "."
		}
		props["json_raw"] = map[string]any{
			"type":        "boolean",
			"description": desc + " Overrides json.",
		}
	}

	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		sort.Strings(required)
		schema["required"] = required
	}
	return schema
}

// mcpRootParams are the parameters mcpSchema adds to every tool for root
// flags. No command's own parameter may share one of these names.
var mcpRootParams = map[string]struct{}{"for": {}, "max_chars": {}, "json": {}, "json_raw": {}}

// refuseUnlisted refuses a parameter the tool's schema does not list. Dropping
// it would answer a different question than the one asked -- `project` sent
// for the organisation to a tool with no --project flag would get the
// default organisation's answer -- so it names the parameter instead.
func refuseUnlisted(name string, schema map[string]any, args map[string]any) error {
	props, _ := schema["properties"].(map[string]any)
	for k := range args {
		if _, ok := props[k]; ok {
			continue
		}
		if k == "project" {
			return fmt.Errorf("%s: no such argument \"project\": this tool has no project key; pass \"for\" to choose the organisation", name)
		}
		return fmt.Errorf("%s: no such argument %q", name, k)
	}
	return nil
}

// mcpParamName is the flag's long name as a parameter: --max-chars becomes
// max_chars, because a hyphen is awkward in most tool-calling clients.
func mcpParamName(f Flag) string {
	return strings.ReplaceAll(strings.TrimPrefix(f.Long, "--"), "-", "_")
}

// mcpDispatch runs one tool by building an argv and handing it to Execute, in
// process.
//
// In process rather than a subprocess: the binary is already here, and this way
// the tool runs the SAME code path the command line runs, so a tool cannot
// answer differently from the command it is named after. isTTY stays false,
// which is not incidental -- rail 14 says the seen marks advance only for an
// interactive human, and an MCP client is exactly the caller that rail was
// written about.
//
// A run that exits non-zero having printed an answer keeps it, for every
// tool: the answer, stderr as a note, and the exit as the error (I-2).
// `whoami` prints every row and then fails over one, and the stderr-only error
// this returned dropped every row that worked, every login and the active
// configuration. A command that fails part-way prints nothing to stdout, so
// it still comes back as stderr alone; and whatever a tool printed, isError
// says the run failed.
func mcpDispatch(_ context.Context, name string, args map[string]any) (string, []string, error) {
	argv, err := mcpArgv(name, args)
	if err != nil {
		return "", nil, err
	}
	var out, errb bytes.Buffer
	code := ExecuteTTY(argv, &out, &errb, false)
	if code != 0 {
		if strings.TrimSpace(out.String()) != "" {
			text, notes := mcpResult(out.String(), errb.String())
			return text, notes, fmt.Errorf("antler exited %d; the first block is what it printed before it failed", code)
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = fmt.Sprintf("antler exited %d with no message", code)
		}
		return "", nil, fmt.Errorf("%s", msg)
	}
	text, notes := mcpResult(out.String(), errb.String())
	return text, notes, nil
}

// mcpResult is a successful call's answer and what the command said beside
// it on stderr. That used to be dropped, and it is where a command says what
// the answer does not carry -- `pr list` that it stopped at -n, so a pull
// request missing from it may only be past the limit.
func mcpResult(stdout, stderr string) (string, []string) {
	if s := strings.TrimSpace(stderr); s != "" {
		return stdout, []string{"antler also said (stderr):\n" + s}
	}
	return stdout, nil
}

// mcpArgv builds the command line a tool call means.
//
// Root flags go first because that is where the CLI takes them, and --for in
// particular is read by a pre-scan of raw argv before cobra parses anything.
func mcpArgv(name string, args map[string]any) ([]string, error) {
	spec, group, verb, ok := mcpLookup(name)
	if !ok {
		return nil, fmt.Errorf("no such tool: %s", name)
	}
	if err := refuseMutatingOrEndless(name, spec, args); err != nil {
		return nil, err
	}
	if err := refuseUnlisted(name, mcpSchema(spec), args); err != nil {
		return nil, err
	}

	argv := []string{}
	if p, ok := stringArg(args["for"]); ok && p != "" {
		argv = append(argv, "--for", p)
	}
	// json defaults to true; only an explicit false turns it off. json_raw
	// implies JSON, as --json-raw does, so it is sent alone.
	if raw, _ := args["json_raw"].(bool); raw {
		argv = append(argv, "--json-raw")
	} else if wantJSON(args) {
		argv = append(argv, "--json")
	}
	if n, ok := intArg(args["max_chars"]); ok {
		argv = append(argv, "--max-chars", strconv.Itoa(n))
	}
	rest, err := specArgv(name, spec, group, verb, args)
	if err != nil {
		return nil, err
	}
	return append(argv, rest...), nil
}

// refuseMutatingOrEndless must run before any argv exists.
//
// A Mutates flag is not in the schema mcpSchema built, but a caller can
// still send the argument by name -- refuse rather than letting it fall
// through to the flag loop and quietly turn this call into a write.
func refuseMutatingOrEndless(name string, spec Spec, args map[string]any) error {
	for _, f := range spec.allFlags() {
		if f.Mutates {
			if _, present := args[mcpParamName(f)]; present {
				return fmt.Errorf("%s: %q makes this call write, and writes are not available here", name, mcpParamName(f))
			}
		}
		if f.Endless {
			if _, present := args[mcpParamName(f)]; present {
				return fmt.Errorf("%s: %q makes this call run until it is stopped, and a tool call has to return", name, mcpParamName(f))
			}
		}
	}
	return nil
}

// specArgv is the half of the mapping the write tools share: the group, the
// verb, then the positionals and the flags in Spec order. It adds no root
// flag, because which of those a caller may send differs between the two
// surfaces. It repeats the Mutates/Endless refusal so no caller can skip it.
func specArgv(name string, spec Spec, group, verb string, args map[string]any) ([]string, error) {
	if err := refuseMutatingOrEndless(name, spec, args); err != nil {
		return nil, err
	}
	argv := []string{}
	if group != "" {
		argv = append(argv, group)
	}
	argv = append(argv, verb)

	// Positionals in the order the Spec declares them, so a command taking
	// two of them cannot receive them swapped.
	for _, a := range spec.Args {
		v, present := args[a.Name]
		if !present {
			if a.Nargs == "" {
				return nil, fmt.Errorf("%s requires %q", name, a.Name)
			}
			continue
		}
		switch a.Nargs {
		case "+":
			items, ok := sliceArg(v)
			if !ok {
				return nil, fmt.Errorf("%s: %q must be an array of strings", name, a.Name)
			}
			for _, it := range items {
				if err := positionalNotAFlag(name, a.Name, it); err != nil {
					return nil, err
				}
			}
			argv = append(argv, items...)
		default:
			s, ok := stringArg(v)
			if !ok {
				return nil, fmt.Errorf("%s: %q must be a string", name, a.Name)
			}
			if err := positionalNotAFlag(name, a.Name, s); err != nil {
				return nil, err
			}
			argv = append(argv, s)
		}
	}

	// Flags in Spec order too, so the argv a given call produces is stable
	// and a test can assert it.
	for _, f := range spec.allFlags() {
		v, present := args[mcpParamName(f)]
		if !present {
			continue
		}
		switch f.Kind {
		case Bool:
			// Refuse anything but a bool: a dropped "true" would run a
			// different command (a non-draft PR for draft:"true").
			b, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf("%s: %q must be a boolean", name, f.Long)
			}
			if b {
				argv = append(argv, f.Long)
			}
		case StringSlice:
			items, ok := sliceArg(v)
			if !ok {
				return nil, fmt.Errorf("%s: %q must be an array of strings", name, f.Long)
			}
			for _, item := range items {
				argv = append(argv, f.Long, item)
			}
		case Int, Float:
			n, ok := numberArg(v)
			if !ok {
				return nil, fmt.Errorf("%s: %q must be a number", name, f.Long)
			}
			argv = append(argv, f.Long, n)
		default:
			s, ok := stringArg(v)
			if !ok {
				return nil, fmt.Errorf("%s: %q must be a string", name, f.Long)
			}
			argv = append(argv, f.Long, s)
		}
	}
	return argv, nil
}

// positionalNotAFlag refuses a positional beginning with a dash. The command
// the argv is handed to would read it as a flag, past the schema-key check that
// keeps yes, dry_run and json out of a call. A flag's value needs no such
// check: pflag takes the next token as the value whatever it starts with
// (TestPflagTakesADashedFlagValueAsTheValue).
func positionalNotAFlag(name, param, v string) error {
	if strings.HasPrefix(v, "-") {
		return fmt.Errorf("%s: %q must not start with \"-\"", name, param)
	}
	return nil
}

// mcpLookup resolves a tool name back to the registration it came from.
func mcpLookup(name string) (Spec, string, string, bool) {
	if name == writeCommandsToolName {
		return Spec{Name: writeCommandsName}, "", writeCommandsName, true
	}
	for _, r := range registry(config.Builtin()) {
		// mcpTools never advertised a write command's name, but the tool
		// name is a derived string a caller can still guess or replay --
		// F7: this is the second and last thing standing between a host and
		// `pr approve --yes` resolving here, so a write registration must
		// refuse by name rather than by remaining merely unlisted.
		if r.writes != scopeRead || mcpExcluded(r) {
			continue
		}
		if mcpToolName(r) == name {
			return r.spec, r.group, r.spec.Name, true
		}
	}
	return Spec{}, "", "", false
}

// wantJSON reads the json parameter, which defaults to true. An absent value
// and an explicit true both mean --json; only false turns it off.
func wantJSON(args map[string]any) bool {
	v, present := args["json"]
	if !present {
		return true
	}
	b, ok := v.(bool)
	return !ok || b
}

func stringArg(v any) (string, bool) {
	switch s := v.(type) {
	case string:
		return s, true
	case nil:
		return "", false
	default:
		return "", false
	}
}

// numberArg renders a JSON number for the command line. JSON has one number
// type, so an integer flag arrives as a float64 and 6000 must not become
// "6000.000000".
func numberArg(v any) (string, bool) {
	switch n := v.(type) {
	case float64:
		if n == float64(int64(n)) {
			return strconv.FormatInt(int64(n), 10), true
		}
		return strconv.FormatFloat(n, 'f', -1, 64), true
	case int:
		return strconv.Itoa(n), true
	case string:
		return n, true
	default:
		return "", false
	}
}

func intArg(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	default:
		return 0, false
	}
}

func sliceArg(v any) ([]string, bool) {
	raw, ok := v.([]any)
	if !ok {
		if s, isString := v.(string); isString {
			return []string{s}, true
		}
		return nil, false
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s, ok := stringArg(item)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}
