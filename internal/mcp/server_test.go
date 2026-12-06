package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Every test here drives the server the way a host does: bytes in, bytes out.
// A test that called dispatch directly would grade the part that was never in
// doubt and miss the framing, which is where a protocol actually goes wrong.
func run(t *testing.T, s *Server, lines ...string) []map[string]any {
	t.Helper()
	var out strings.Builder
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var msgs []map[string]any
	for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("emitted a line that is not JSON: %q (%v)", line, err)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

func demoServer() *Server {
	return &Server{
		Name: "antler", Version: "test", Instructions: "reads only",
		Tools: []Tool{{
			Name:        "antler_issue",
			Description: "read one issue",
			InputSchema: map[string]any{"type": "object"},
		}},
		Call: func(_ context.Context, name string, args map[string]any) (string, []string, error) {
			if args["fail"] == true {
				return "", nil, errors.New("host unreachable. Is the VPN up?")
			}
			if args["partial"] == true {
				return `{"rows":[]}`, []string{"one row failed"}, errors.New("antler exited 1")
			}
			if args["note"] == true {
				return "called " + name, []string{"stopped at -n 15"}, nil
			}
			return "called " + name, nil, nil
		},
	}
}

func TestTheHandshakeAnswersWithAVersionAndTheInstructions(t *testing.T) {
	msgs := run(t, demoServer(), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1", len(msgs))
	}
	res, ok := msgs[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", msgs[0])
	}
	if res["protocolVersion"] != protocolVersion {
		t.Errorf("protocolVersion %v, want %s", res["protocolVersion"], protocolVersion)
	}
	if res["instructions"] != "reads only" {
		t.Errorf("instructions %v", res["instructions"])
	}
	caps, _ := res["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Errorf("the server did not advertise tools: %v", caps)
	}
}

// The id is echoed UNCHANGED. Decoding it to an any and re-encoding turns 1
// into 1 sometimes and 1.0 other times, and a client is entitled to fail on
// that -- which is why it is carried as raw bytes.
func TestTheIDIsEchoedExactly(t *testing.T) {
	for _, id := range []string{`7`, `"abc"`, `0`} {
		msgs := run(t, demoServer(), `{"jsonrpc":"2.0","id":`+id+`,"method":"ping"}`)
		if len(msgs) != 1 {
			t.Fatalf("id %s: got %d messages", id, len(msgs))
		}
		got, err := json.Marshal(msgs[0]["id"])
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != id {
			t.Errorf("echoed id %s, want %s", got, id)
		}
	}
}

// A notification has no id and MUST NOT be answered. Responding to one is a
// protocol violation a host may drop the connection over, and
// notifications/initialized is the very first thing a client sends after the
// handshake -- so getting this wrong breaks every session immediately.
func TestANotificationIsNeverAnswered(t *testing.T) {
	msgs := run(t, demoServer(),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{}}`,
		`{"jsonrpc":"2.0","method":"some/unknown/notification"}`,
	)
	if len(msgs) != 0 {
		t.Fatalf("answered %d notifications: %v", len(msgs), msgs)
	}
}

func TestToolsListReturnsTheTools(t *testing.T) {
	msgs := run(t, demoServer(), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	res := msgs[0]["result"].(map[string]any)
	tools, ok := res["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("tools: %v", res["tools"])
	}
	first := tools[0].(map[string]any)
	if first["name"] != "antler_issue" || first["inputSchema"] == nil {
		t.Fatalf("tool came back malformed: %v", first)
	}
}

// A server with no tools still answers with an empty ARRAY, so a client does
// not have to tell "none" from "field absent".
func TestAnEmptyToolListIsAnArray(t *testing.T) {
	msgs := run(t, &Server{Name: "x"}, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	res := msgs[0]["result"].(map[string]any)
	if tools, ok := res["tools"].([]any); !ok || len(tools) != 0 {
		t.Fatalf("tools is %#v, want an empty array", res["tools"])
	}
}

func TestCallingAToolReturnsItsText(t *testing.T) {
	msgs := run(t, demoServer(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_issue","arguments":{}}}`)
	res := msgs[0]["result"].(map[string]any)
	if res["isError"] == true {
		t.Fatalf("unexpected tool error: %v", res)
	}
	content := res["content"].([]any)[0].(map[string]any)
	if content["type"] != "text" || content["text"] != "called antler_issue" {
		t.Fatalf("content: %v", content)
	}
}

// A tool that fails is a TOOL error, carrying the message the agent needs to
// act on -- not a JSON-RPC error, which says the protocol was used wrongly and
// is read by a different audience.
func TestAFailingToolIsToolContentNotAProtocolError(t *testing.T) {
	msgs := run(t, demoServer(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_issue","arguments":{"fail":true}}}`)
	if _, isRPCError := msgs[0]["error"]; isRPCError {
		t.Fatalf("a failing tool came back as a JSON-RPC error: %v", msgs[0])
	}
	res := msgs[0]["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("isError not set: %v", res)
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "VPN") {
		t.Fatalf("the tool's own message did not reach the agent: %q", text)
	}
}

// A tool that failed after printing its answer -- whoami prints every row,
// then exits non-zero over a failed one -- keeps that answer as its first
// block, as on success, with what it said beside it and its failure last,
// and isError set. Returning the failure alone dropped every row that worked.
func TestAToolThatFailedAfterAnsweringKeepsItsAnswer(t *testing.T) {
	msgs := run(t, demoServer(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_issue","arguments":{"partial":true}}}`)
	res := msgs[0]["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("isError not set: %v", res)
	}
	var got []string
	for _, b := range res["content"].([]any) {
		got = append(got, b.(map[string]any)["text"].(string))
	}
	if want := []string{`{"rows":[]}`, "one row failed", "antler exited 1"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

// Asking for a tool that was never advertised IS a protocol error: the client
// used something it was not given.
func TestAnUnknownToolIsAProtocolError(t *testing.T) {
	msgs := run(t, demoServer(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_nope","arguments":{}}}`)
	e, ok := msgs[0]["error"].(map[string]any)
	if !ok {
		t.Fatalf("no error: %v", msgs[0])
	}
	if int(e["code"].(float64)) != codeInvalidParams {
		t.Errorf("code %v", e["code"])
	}
}

func TestAnUnknownMethodIsMethodNotFound(t *testing.T) {
	msgs := run(t, demoServer(), `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`)
	e := msgs[0]["error"].(map[string]any)
	if int(e["code"].(float64)) != codeMethodNotFound {
		t.Fatalf("code %v, want %d", e["code"], codeMethodNotFound)
	}
}

// A bad frame is answered and the loop continues. A server that exits on one
// takes the session with it, and the frame after it is the one that mattered.
func TestAMalformedLineDoesNotKillTheSession(t *testing.T) {
	msgs := run(t, demoServer(),
		`this is not json`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
	)
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2: %v", len(msgs), msgs)
	}
	e := msgs[0]["error"].(map[string]any)
	if int(e["code"].(float64)) != codeParseError {
		t.Errorf("first message should be a parse error, got %v", msgs[0])
	}
	// The id of an unanswerable frame is null, not absent.
	if _, present := msgs[0]["id"]; !present {
		t.Error("a parse error must still carry a null id")
	}
	if msgs[1]["result"] == nil {
		t.Errorf("the frame after the bad one was not served: %v", msgs[1])
	}
}

func TestBlankLinesAreIgnored(t *testing.T) {
	msgs := run(t, demoServer(), ``, `   `, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1: %v", len(msgs), msgs)
	}
}

// The framing survives content that contains newlines, which every diff and
// most ticket bodies do. If this breaks, the symptom is a client that sees
// half a message and reports a parse error against perfectly good output.
func TestAToolWhoseOutputHasNewlinesStaysOneFrame(t *testing.T) {
	s := demoServer()
	s.Call = func(context.Context, string, map[string]any) (string, []string, error) {
		return "line one\nline two\nline three", nil, nil
	}
	msgs := run(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_issue","arguments":{}}}`)
	if len(msgs) != 1 {
		t.Fatalf("a multi-line body became %d frames", len(msgs))
	}
	text := msgs[0]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"]
	if text != "line one\nline two\nline three" {
		t.Fatalf("the body did not survive: %q", text)
	}
}

// Every frame is exactly one line. This is the transport's whole contract, and
// it is asserted on the raw bytes rather than on the decoded messages, because
// decoding is what would hide a violation.
func TestEveryResponseIsExactlyOneLine(t *testing.T) {
	s := demoServer()
	s.Call = func(context.Context, string, map[string]any) (string, []string, error) {
		return "a\nb\nc\n\nd", nil, nil
	}
	var out strings.Builder
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"antler_issue","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
	}, "\n") + "\n"
	if err := s.Serve(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("3 requests produced %d lines", len(lines))
	}
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Errorf("line %d is not a complete message: %v", i, err)
		}
	}
}

func TestParamsThatAreNotAnObjectAreRefused(t *testing.T) {
	msgs := run(t, demoServer(), `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":[1,2]}`)
	if _, ok := msgs[0]["error"]; !ok {
		t.Fatalf("non-object params were accepted: %v", msgs[0])
	}
}

func TestAServerWithNoHandlerSaysSo(t *testing.T) {
	s := demoServer()
	s.Call = nil
	msgs := run(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_issue"}}`)
	e, ok := msgs[0]["error"].(map[string]any)
	if !ok || int(e["code"].(float64)) != codeInternalError {
		t.Fatalf("got %v", msgs[0])
	}
}

// A note the command printed beside its answer (a listing cut at -n) is a
// second text block, after the answer: the first block stays exactly what
// the command printed, so a caller parsing it as JSON still can.
func TestANoteTravelsAsASecondBlockAfterTheAnswer(t *testing.T) {
	msgs := run(t, demoServer(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"antler_issue","arguments":{"note":true}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"antler_issue","arguments":{}}}`)
	blocks := func(m map[string]any) []any {
		res, _ := m["result"].(map[string]any)
		c, _ := res["content"].([]any)
		return c
	}
	got := blocks(msgs[0])
	if len(got) != 2 || got[0].(map[string]any)["text"] != "called antler_issue" ||
		got[1].(map[string]any)["text"] != "stopped at -n 15" {
		t.Fatalf("content = %v", got)
	}
	if got := blocks(msgs[1]); len(got) != 1 {
		t.Fatalf("no note, but content = %v", got)
	}
}
