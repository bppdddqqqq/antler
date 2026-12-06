package mcp

import "encoding/json"

// JSON-RPC 2.0, the subset MCP uses.
//
// ID is json.RawMessage rather than a concrete type because the specification
// allows a string or a number and requires it echoed back UNCHANGED. Decoding
// it into an any and re-encoding turns 1 into 1 sometimes and into 1.0 other
// times, which is a mismatch a client is entitled to fail on. Keeping the raw
// bytes makes the echo exact by construction.
//
// A nil ID means the message is a NOTIFICATION, which must not be answered.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

func result(id json.RawMessage, r any) response {
	return response{JSONRPC: "2.0", ID: id, Result: r}
}

func errorResponse(id json.RawMessage, code int, msg string) response {
	// An error answering an unparseable frame has no id to echo, and the
	// specification says to send null there rather than omitting the field.
	if id == nil {
		id = json.RawMessage("null")
	}
	return response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

// ---- the MCP shapes this server sends ----

type initializeResult struct {
	ProtocolVersion string       `json:"protocolVersion"`
	Capabilities    capabilities `json:"capabilities"`
	ServerInfo      serverInfo   `json:"serverInfo"`
	Instructions    string       `json:"instructions,omitempty"`
}

type capabilities struct {
	Tools *toolsCapability `json:"tools,omitempty"`
}

// toolsCapability is deliberately empty: this server's tool list never changes
// while it runs, so it advertises no listChanged notification.
type toolsCapability struct{}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type toolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError,omitempty"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}
