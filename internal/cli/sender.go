package cli

import (
	"bytes"
	"context"
	"net/url"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// gateSender is forge.Sender over internal/write.Call.
//
// This is the whole of the CLI's side of the Sender port: the adapter decides
// what requests a write is made of, and every one of them arrives here, where
// the gate decides whether it may be sent and prints it when it may not. Both
// halves of that sentence matter -- write.Call stays the single mutation
// funnel, so "can this tool write without the user confirming" is still
// answerable by reading one call site, and the --dry-run line keeps the exact
// shape dev/parity.py diffs.
type gateSender struct {
	client *transport.Client
	gate   write.Gate
	host   string
	// last is the body of the most recent mutating response, kept for
	// --json-raw. The adapter returns a domain type and nothing else, which
	// is the point of it; the server's own payload is still owed to anyone
	// who asked for it by name, and the sender is the only thing that sees
	// it. "Most recent" is exact rather than loose: every write here is one
	// mutating request, and a write that became several would have to say
	// which one it meant.
	last []byte
	// approval is the token write.Confirm minted for this command, carried
	// here because the adapter never sees one: it states what requests a
	// write is made of, and consent is not one of them. A sender nobody
	// approved holds the zero value, and write.Call refuses that -- which is
	// how a write that forgot to ask fails here instead of on the server.
	approval write.Approval
}

// approve hands the sender the token the command's own write.Confirm returned.
// One call per command, right after the confirmation, and nothing else may
// mint one.
func (s *gateSender) approve(a write.Approval) { s.approval = a }

func (s *gateSender) Send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	res, err := write.Call(ctx, s.client, s.gate, s.approval, s.host, method, path, q, body)
	if err != nil {
		return nil, false, err
	}
	// Asked of the gate rather than inferred from a nil body: a 204 returns
	// nil too, and an adapter that could not tell the difference would report
	// a successful write as a preview.
	if s.gate.DryRun {
		return nil, false, nil
	}
	s.last = res
	return res, true, nil
}

// SendReply is Send for a CI write, whose answer is its status and Location
// rather than a JSON body. Same gate, same approval, same --dry-run line:
// write.CallReply shares Call's admission step.
func (s *gateSender) SendReply(ctx context.Context, method, path string, q url.Values, body any) (ci.Reply, bool, error) {
	res, err := write.CallReply(ctx, s.client, s.gate, s.approval, s.host, method, path, q, body)
	if err != nil {
		return ci.Reply{}, false, err
	}
	if s.gate.DryRun {
		return ci.Reply{}, false, nil
	}
	s.last = res.Body
	return ci.Reply{Status: res.Status, Location: res.Header.Get("Location"), Body: res.Body}, true, nil
}

var _ forge.Sender = (*gateSender)(nil)
var _ ci.Sender = (*gateSender)(nil)

// emitWrite is a write command's --json and --json-raw output.
//
// The split is the one P1 established for the seven code-host reads: --json is
// the normalised model the adapter returned, --json-raw is the server's own
// payload. On a write only the sender ever sees that payload, which is why it
// keeps the last one.
//
// A --dry-run sends nothing, so there is no server payload to hand back and
// --json-raw would print "null". The command's own dry-run lines have already
// said what would be sent, so this reports nothing handled and lets the text
// path finish.
func emitWrite(env *Env, sender *gateSender, model any) (bool, error) {
	return emitWriteAfter(env, sender, func() (any, error) { return model, nil })
}

// emitWriteAfter is emitWrite for a write whose reply carries nothing to
// normalise -- an assign, a watch, a vote, a transition, which Jira and
// Bitbucket answer with 204 and no body. --json emits the model after() reads
// back, which is the state the write produced rather than the one asked for;
// it is only called under --json, so the text path pays for no extra read.
//
// --json-raw emits the server's own reply, and an EMPTY reply prints nothing:
// there is no document to hand back, and falling through to the text path
// put prose on stdout where a document was promised.
func emitWriteAfter(env *Env, sender *gateSender, after func() (any, error)) (bool, error) {
	asJSON, raw := env.jsonMode()
	if !asJSON {
		return false, nil
	}
	if raw {
		if sender.gate.DryRun {
			return false, nil
		}
		if len(bytes.TrimSpace(sender.last)) == 0 {
			return true, nil
		}
		return render.EmitRaw(env.Stdout, sender.last, true)
	}
	model, err := after()
	if err != nil {
		return true, err
	}
	return render.Emit(env.Stdout, model, true)
}
