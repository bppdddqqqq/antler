// Package mcp speaks the Model Context Protocol over stdio, for a server that
// offers read tools and nothing else.
//
// It knows NOTHING about antler: no registry, no flag, no profile, no command. A
// caller hands it a tool list and a function to call one, and that is the whole
// contract. The separation is what makes this package testable by writing bytes
// in and reading bytes out, which is the only honest way to check a protocol --
// a test that calls the handler directly grades the part that was never in
// doubt.
//
// The official Go SDK was evaluated and refused: it adds eight modules where
// the design allowed two. (It also declared a go directive above the floor of
// the day, which no longer applies.) See the phase 5 spec, D1, and the
// sentence in CLAUDE.md's dependency table.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
)

// protocolVersion is the revision this server implements. A client asking for
// a different one is answered with this: the specification's own negotiation
// rule is that the server replies with a version it supports, and the client
// decides whether to proceed.
const protocolVersion = "2025-06-18"

// Tool is one callable. InputSchema is a JSON Schema object, built by the
// caller -- this package does not generate one, because doing so would mean
// knowing what a tool is made of.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Handler runs one tool. The string it returns is the tool's text content;
// each note follows it as a text block of its own, so the first block is the
// command's answer exactly and a caller parsing it as JSON still can.
//
// An error means the TOOL failed -- the VPN is down, the ticket does not exist
// -- and is reported to the agent as tool content with isError set, not as a
// JSON-RPC error. A JSON-RPC error says the protocol was used wrongly, which is
// a different audience and a different fix. An error beside a non-empty text
// is a tool that failed after answering (whoami prints every row, then fails
// over one): the text stays the first block, the notes follow, the error comes
// last, and isError is set -- the error alone would drop every row that worked.
type Handler func(ctx context.Context, name string, args map[string]any) (string, []string, error)

type Server struct {
	Name    string
	Version string
	// Instructions is what the host shows the model about this server. It is
	// where the two refusals live: writes are absent on purpose, and the TUI
	// must never be launched.
	Instructions string
	Tools        []Tool
	Call         Handler

	// mu guards writes to the output stream. Nothing here is concurrent today
	// -- the loop is serial -- but a response written in two pieces would
	// corrupt the transport, and that is a bad thing to leave to convention.
	mu sync.Mutex
}

// Serve reads newline-delimited JSON-RPC from in and writes responses to out,
// until in is exhausted or ctx is cancelled.
//
// Newline-delimited, NOT Content-Length-framed: that is MCP's stdio transport,
// and the header framing it is most often confused with is LSP's. A server that
// guesses wrong never completes a handshake and gives no clue why.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	// A ticket body or a diff can be large, and the default 64KiB token cap
	// would truncate a line into invalid JSON -- which would look like a
	// protocol bug rather than a size one.
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)

	for sc.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := sc.Bytes()
		if len(trimSpace(line)) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			// Answered, not fatal. A server that exits on one bad frame
			// takes the whole session with it.
			s.write(out, errorResponse(nil, codeParseError, "invalid JSON"))
			continue
		}
		resp, ok := s.dispatch(ctx, req)
		if !ok {
			// A notification. The specification forbids responding to one,
			// and a host may drop the connection over it.
			continue
		}
		s.write(out, resp)
	}
	return sc.Err()
}

func (s *Server) dispatch(ctx context.Context, req request) (any, bool) {
	isNotification := req.ID == nil
	switch req.Method {
	case "initialize":
		if isNotification {
			return nil, false
		}
		return result(req.ID, initializeResult{
			ProtocolVersion: protocolVersion,
			Capabilities:    capabilities{Tools: &toolsCapability{}},
			ServerInfo:      serverInfo{Name: s.Name, Version: s.Version},
			Instructions:    s.Instructions,
		}), true

	case "notifications/initialized", "notifications/cancelled":
		return nil, false

	case "ping":
		if isNotification {
			return nil, false
		}
		return result(req.ID, struct{}{}), true

	case "tools/list":
		if isNotification {
			return nil, false
		}
		// Never nil: a client iterating the list should not have to tell
		// "no tools" from "field absent".
		tools := s.Tools
		if tools == nil {
			tools = []Tool{}
		}
		return result(req.ID, map[string]any{"tools": tools}), true

	case "tools/call":
		if isNotification {
			return nil, false
		}
		return s.callTool(ctx, req), true

	default:
		if isNotification {
			return nil, false
		}
		return errorResponse(req.ID, codeMethodNotFound, "unknown method "+req.Method), true
	}
}

func (s *Server) callTool(ctx context.Context, req request) any {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return errorResponse(req.ID, codeInvalidParams, "params is not an object")
		}
	}
	if params.Name == "" {
		return errorResponse(req.ID, codeInvalidParams, "no tool name given")
	}
	if !s.known(params.Name) {
		// Unknown tool is a PROTOCOL error: the client asked for something
		// that was never advertised, which is a different failure from a
		// tool that ran and did not like its arguments.
		return errorResponse(req.ID, codeInvalidParams, "no such tool: "+params.Name)
	}
	if s.Call == nil {
		return errorResponse(req.ID, codeInternalError, "this server has no handler")
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}
	text, notes, err := s.Call(ctx, params.Name, params.Arguments)
	if err != nil && text == "" {
		return result(req.ID, toolResult{
			Content: []content{{Type: "text", Text: err.Error()}},
			IsError: true,
		})
	}
	blocks := []content{{Type: "text", Text: text}}
	for _, n := range notes {
		blocks = append(blocks, content{Type: "text", Text: n})
	}
	if err != nil {
		blocks = append(blocks, content{Type: "text", Text: err.Error()})
	}
	return result(req.ID, toolResult{Content: blocks, IsError: err != nil})
}

func (s *Server) known(name string) bool {
	for _, t := range s.Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// write emits one message and exactly one newline.
//
// encoding/json escapes control characters, so a body containing newlines
// cannot break the framing -- which is the property the transport depends on
// and the reason nothing here writes raw text.
func (s *Server) write(out io.Writer, msg any) {
	blob, err := json.Marshal(msg)
	if err != nil {
		// Marshalling our own response failed, which means the tool text
		// was not valid UTF-8 or similar. Say so in a frame that IS valid
		// rather than writing nothing and hanging the client.
		blob, _ = json.Marshal(errorResponse(nil, codeInternalError, "could not encode the response"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out.Write(blob)
	out.Write([]byte("\n"))
}

func trimSpace(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}
