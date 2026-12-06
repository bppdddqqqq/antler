package guard

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// MCPToolPrefix is how Claude Code names a tool served by this plugin's MCP
// server: `mcp__`, `plugin_<plugin>_<server>`, `__`. Every one of them is a read
// -- `antler mcp` serves no write and refuses a mutating flag by name -- so each
// is approved. TestTheMCPPrefixNamesThisPlugin keeps it in step with
// .claude-plugin/plugin.json and mcp.json.
const MCPToolPrefix = "mcp__plugin_antler_antler__"

const (
	reasonMCP           = "antler's MCP server serves reads only."
	reasonQueue         = "antler's queue asks the person before this write is sent."
	reasonNoCommand     = "This Bash call carried no command to check for `antler` writes."
	reasonErroredFormat = "antler write-guard errored (%s); asking to be safe."
)

// Hook is Claude Code's PreToolUse adapter: everything specific to that
// harness, over the harness-neutral Inspect, Approve and ListWrites. Another
// harness writes its own adapter and reuses everything else.
type Hook struct {
	// WriteSet is the write set to judge against, asked for only once a
	// payload needs one. nil means it cannot be read, and every antler line
	// is asked about. A panic is an error, as it is anywhere in Main.
	WriteSet func() *WriteSet
	// Classify is antler's own parser over an argv.
	Classify Classify
	// IsProgram is Approve's isProgram for a payload's cwd: which first words
	// are the antler whose write set this is (SameBinary).
	IsProgram func(cwd any) func(string) bool
}

// Main reads one PreToolUse payload and writes the decision, if any, the way
// the Python guard did: the same JSON, byte for byte, and exit 0 always. A
// line it cannot read, a payload of an unexpected shape, a panic anywhere --
// each ends in "ask". The cost of being wrong that way is one keystroke; the
// other way, a merged pull request.
func (h Hook) Main(stdin io.Reader, stdout io.Writer) (code int) {
	decision := ""
	defer func() {
		if r := recover(); r != nil {
			decision = decide("ask", fmt.Sprintf(reasonErroredFormat, recovered(r)))
		}
		if decision != "" {
			_, _ = io.WriteString(stdout, decision)
		}
		code = 0
	}()
	decision = h.decide(stdin)
	return 0
}

func (h Hook) decide(stdin io.Reader) string {
	payload, err := readPayload(stdin)
	if err != nil {
		return decide("ask", fmt.Sprintf(reasonErroredFormat, err))
	}
	tool, _ := payload["tool_name"].(string)
	if strings.HasPrefix(tool, MCPToolPrefix) {
		return decide("allow", reasonMCP)
	}
	if strings.HasPrefix(tool, QueueToolPrefix) {
		ws := h.WriteSet()
		if ws == nil {
			return decide("ask", fmt.Sprintf(reasonErroredFormat, "the write set could not be read"))
		}
		// By exact name, from the write set, never by prefix: a prefix would
		// also approve a tool the queue does not serve.
		if QueueToolNames(ws)[tool] {
			return decide("allow", reasonQueue)
		}
		return ""
	}
	if tool != "Bash" {
		return ""
	}
	command, present, err := commandOf(payload)
	if err != nil {
		return decide("ask", fmt.Sprintf(reasonErroredFormat, err))
	}
	if !present {
		return decide("ask", reasonNoCommand)
	}
	text, ok := command.(string)
	if !ok || !MentionsAProgram(text) {
		return ""
	}
	ws := h.WriteSet()
	// Claude Code's Bash tool runs a command with no terminal on stdin
	// (measured: `[ -t 0 ]` is false there), which is what lets antler's own
	// gate refuse a write that lacks --yes.
	if reason := Inspect(text, ws, false, h.Classify); reason != "" {
		return decide("ask", reason)
	}
	// Here, not in Inspect: --list-writes reads Inspect, and the queue refuses
	// a line it calls unreadable, so a commit message naming a command would
	// stop the agent where a question costs the person one keystroke.
	if name := NamesAQueueCommand(text); name != "" {
		return decide("ask", queueCommandReason(name))
	}
	if reason := Approve(text, ws, h.IsProgram(payload["cwd"]), h.Classify); reason != "" {
		return decide("allow", reason)
	}
	return ""
}

// MainListWrites is `--list-writes`: the payload in, one document out, exit 0
// always. Anything that is not a call with a command string reads as
// unreadable, never as an empty list.
func (h Hook) MainListWrites(stdin io.Reader, stdout io.Writer) (code int) {
	result := Writes{Unreadable: true, Writes: []Write{}}
	defer func() {
		if r := recover(); r != nil {
			result = Writes{Unreadable: true, Writes: []Write{}}
		}
		_, _ = io.WriteString(stdout, writesJSON(result)+"\n")
		code = 0
	}()
	payload, err := readPayload(stdin)
	if err != nil {
		return 0
	}
	command, _, err := commandOf(payload)
	if err != nil {
		return 0
	}
	text, isString := command.(string)
	switch {
	case isString && !MentionsAProgram(text):
		result = ListWrites(text, h.Classify, nil)
	case isString:
		result = ListWrites(text, h.Classify, h.WriteSet())
	default:
		h.WriteSet()
		result = Writes{Unreadable: true, Writes: []Write{}}
	}
	return 0
}

// readPayload is the hook's stdin as a JSON object. Text that is not UTF-8 is
// refused rather than repaired: the guard does not judge a line it had to
// change to read.
func readPayload(stdin io.Reader) (map[string]any, error) {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("the payload is not UTF-8")
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	payload, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the payload is not a JSON object")
	}
	return payload, nil
}

// commandOf is tool_input.command, whether it was there at all, and an error
// when tool_input is present but not an object (Python's payload.get("tool_input",
// {}).get("command") raising).
func commandOf(payload map[string]any) (any, bool, error) {
	raw, present := payload["tool_input"]
	if !present {
		return nil, false, nil
	}
	input, ok := raw.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("tool_input is not a JSON object")
	}
	command, present := input["command"]
	if !present || command == nil {
		return nil, false, nil
	}
	return command, true, nil
}

func recovered(r any) string {
	if err, ok := r.(error); ok {
		return err.Error()
	}
	return fmt.Sprint(r)
}

// decide is the decision document, as Python's json.dump wrote it.
func decide(kind, reason string) string {
	return `{"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": ` +
		pyString(kind) + `, "permissionDecisionReason": ` + pyString(reason) + `}}`
}

func writesJSON(w Writes) string {
	var b strings.Builder
	b.WriteString(`{"version": 1, "unreadable": `)
	if w.Unreadable {
		b.WriteString("true")
	} else {
		b.WriteString("false")
	}
	b.WriteString(`, "writes": [`)
	for i, wr := range w.Writes {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(`{"argv": ` + pyStrings(wr.Argv) + `, "path": ` + pyStrings(wr.Path) +
			`, "scope": ` + pyString(wr.Scope) + `}`)
	}
	b.WriteString("]}")
	return b.String()
}

func pyStrings(list []string) string {
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = pyString(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// pyString is json.dumps(s) as Python writes it by default (ensure_ascii):
// printable ASCII as itself, the usual short escapes, everything else as
// \uXXXX in lower-case hex, a character beyond the BMP as a surrogate pair.
// The decision's bytes are what the Python guard's were, so whatever reads
// them reads the same thing.
func pyString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r >= 0x20 && r <= 0x7e:
				b.WriteRune(r)
			case r > 0xffff:
				r -= 0x10000
				fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
			default:
				fmt.Fprintf(&b, `\u%04x`, r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
