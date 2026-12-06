package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// writeToolsName is hidden for __write-commands' reason: it answers a program.
const writeToolsName = "__write-tools"

// writeToolsVersion is the contract number a consumer checks before trusting
// the shape; one that does not recognise it should fail closed.
const writeToolsVersion = 1

// writeTool is one queued write command described as a tool.
//
// Body names the parameter whose text the queue must send on stdin rather than
// in the argv, when the command has one (see Flag.Body).
type writeTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Path        []string       `json:"path"`
	Scope       string         `json:"scope"`
	Body        string         `json:"body,omitempty"`
	// Args names the positionals in order, and Short maps a one-letter flag to
	// its parameter: a queued command line has neither name, and the card that
	// shows it needs both to label a field.
	Args  []string          `json:"args,omitempty"`
	Short map[string]string `json:"short,omitempty"`
}

type writeToolsDoc struct {
	Version int         `json:"version"`
	Tools   []writeTool `json:"tools"`
}

// writeToolName has no server prefix: the engine that serves the tools adds
// `mcp__antler__`, and a name carrying it here would be doubled.
func writeToolName(path []string) string {
	return strings.ReplaceAll(strings.Join(path, "_"), "-", "_")
}

// writeSchema is the read tools' schema minus what the queue owns. json and
// max_chars shape a read's output; dry_run and yes are the write gate, which
// the queue's own approval replaces -- offering them would let a tool call
// pick its own gate.
func writeSchema(spec Spec) map[string]any {
	schema := mcpSchema(spec)
	props, _ := schema["properties"].(map[string]any)
	drop := map[string]bool{"json": true, "json_raw": true, "max_chars": true, "dry_run": true, "yes": true}
	for k := range drop {
		delete(props, k)
	}
	if req, ok := schema["required"].([]string); ok {
		kept := []string{}
		for _, r := range req {
			if !drop[r] {
				kept = append(kept, r)
			}
		}
		if len(kept) > 0 {
			schema["required"] = kept
		} else {
			delete(schema, "required")
		}
	}
	for _, f := range spec.allFlags() {
		if !f.Body {
			continue
		}
		if p, ok := props[mcpParamName(f)].(map[string]any); ok {
			d, _ := p["description"].(string)
			p["description"] = d + " Pass the text itself, any length; it is sent on stdin, never on the command line."
		}
	}
	return schema
}

// writeToolsOf walks the registry the tree is built from, so a tool cannot
// describe a command that does not exist. It does not consult excludedFromMCP:
// that list is about reads. Local-only `auth` writes (credentials) and the
// hidden names are never offered.
func writeToolsOf(regs []registration) writeToolsDoc {
	doc := writeToolsDoc{Version: writeToolsVersion, Tools: []writeTool{}}
	for _, r := range regs {
		if r.writes == scopeRead || r.bareless || r.spec.Name == "auth" || r.group == "auth" ||
			strings.HasPrefix(r.spec.Name, "__") {
			continue
		}
		e := entryFor(r, nil)
		t := writeTool{
			Name:        writeToolName(e.Path),
			Description: r.help,
			InputSchema: writeSchema(r.spec),
			Path:        e.Path,
			Scope:       e.Scope,
		}
		for _, a := range r.spec.Args {
			t.Args = append(t.Args, a.Name)
		}
		props, _ := t.InputSchema["properties"].(map[string]any)
		for _, f := range r.spec.allFlags() {
			if f.Body {
				t.Body = mcpParamName(f)
			}
			letter := strings.TrimPrefix(f.Short, "-")
			if _, kept := props[mcpParamName(f)]; letter != "" && kept {
				if t.Short == nil {
					t.Short = map[string]string{}
				}
				t.Short[letter] = mcpParamName(f)
			}
		}
		doc.Tools = append(doc.Tools, t)
	}
	return doc
}

func writeToolsCommand(c *config.Config, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:           writeToolsName,
		Hidden:        true,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(*cobra.Command, []string) error {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(writeToolsOf(registry(c)))
		},
	}
}

// writeArgvName is hidden for __write-tools' reason: it answers a program.
const writeArgvName = "__write-argv"

// writeArgvDoc is the command line a write tool call means. Argv has no
// leading `antler`; Stdin is null when the call has no body.
type writeArgvDoc struct {
	Version int      `json:"version"`
	Argv    []string `json:"argv"`
	Stdin   *string  `json:"stdin"`
}

// writeArgv maps a tool call onto an argv through specArgv, the mapping the
// MCP server uses, so the two cannot disagree about what a parameter means.
//
// Only a tool writeToolsOf lists resolves, and only a key its schema lists is
// accepted: that one rule refuses yes, dry_run, json and max_chars (the queue
// owns the gate and the output) and also any Mutates or Endless flag, which
// the schema omits. A body never goes into the argv: its flag gets "-" and the
// text comes back as Stdin, so no quoting can corrupt it.
func writeArgv(regs []registration, tool string, args map[string]any) (writeArgvDoc, error) {
	var wt *writeTool
	doc := writeToolsOf(regs)
	for i := range doc.Tools {
		if doc.Tools[i].Name == tool {
			wt = &doc.Tools[i]
		}
	}
	if wt == nil {
		return writeArgvDoc{}, fmt.Errorf("no such write tool: %s", tool)
	}
	if err := refuseUnlisted(tool, wt.InputSchema, args); err != nil {
		return writeArgvDoc{}, err
	}
	var reg *registration
	for i := range regs {
		if regs[i].writes != scopeRead && writeToolName(entryFor(regs[i], nil).Path) == tool {
			reg = &regs[i]
			break
		}
	}
	if reg == nil {
		return writeArgvDoc{}, fmt.Errorf("no such write tool: %s", tool)
	}

	rest := map[string]any{}
	for k, v := range args {
		if k != "for" {
			rest[k] = v
		}
	}
	var stdin *string
	if wt.Body != "" {
		if v, present := rest[wt.Body]; present {
			s, ok := stringArg(v)
			if !ok {
				return writeArgvDoc{}, fmt.Errorf("%s: %q must be a string", tool, wt.Body)
			}
			stdin = &s
			rest[wt.Body] = "-"
		}
	}
	argv := []string{}
	if p, present := args["for"]; present {
		s, ok := stringArg(p)
		if !ok {
			return writeArgvDoc{}, fmt.Errorf("%s: \"for\" must be a string", tool)
		}
		if s != "" {
			argv = append(argv, "--for", s)
		}
	}
	more, err := specArgv(tool, reg.spec, reg.group, reg.spec.Name, rest)
	if err != nil {
		return writeArgvDoc{}, err
	}
	return writeArgvDoc{Version: writeToolsVersion, Argv: append(argv, more...), Stdin: stdin}, nil
}

// writeArgvCommand sends nothing and reads no stdin. A refusal is exit 2 with
// the message on stderr and nothing on stdout.
func writeArgvCommand(c *config.Config, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:           writeArgvName + " <tool> <json-object>",
		Hidden:        true,
		Args:          cobra.ExactArgs(2),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, a []string) error {
			var args map[string]any
			if err := json.Unmarshal([]byte(a[1]), &args); err != nil || args == nil {
				return &usageError{cmd: cmd, msg: "the arguments must be a JSON object"}
			}
			doc, err := writeArgv(registry(c), a[0], args)
			if err != nil {
				return &usageError{cmd: cmd, msg: err.Error()}
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(doc)
		},
	}
}
