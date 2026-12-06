// Package write is the single gated mutation path.
//
// Every mutating command routes through Call. The rails are deliberate: these
// hosts are shared with the whole team, so an accidental merge or a stray ticket
// is visible to everyone and cannot be quietly undone.
package write

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/envvar"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// ErrAborted is a refusal the user asked for, which exits 0 rather than 1: they
// were asked and said no, and nothing went wrong.
var ErrAborted = fmt.Errorf("aborted; nothing was changed.")

// ErrNoConfirmation is the non-interactive refusal. This is the rail that stops
// an agent writing to shared state.
var ErrNoConfirmation = fmt.Errorf("refusing to write without confirmation (stdin is not a terminal).\n" +
	"  Re-run with --yes if you really intend this, or --dry-run to preview it.")

// ErrUnconfirmed is what a write that never asked gets. It names an internal
// error rather than a user mistake because that is what it is: no flag
// produces it, only a call site that reached Call without going through
// Confirm first.
var ErrUnconfirmed = errors.New("internal error: a write reached the funnel without confirmation")

// Approval is the token Confirm mints and Call requires.
//
// It exists because Confirm and Call used to be independent functions, so a
// write that forgot to ask compiled and the suite stayed green -- the funnel
// was call-site discipline and nothing more. The field is unexported and no
// other constructor exists, so the only value a caller outside this package
// can produce on its own is the zero one, and Call refuses that. Passing a
// token is now the only way to send, which is the same rule stated by the
// compiler instead of by review.
type Approval struct{ ok bool }

// Gate carries the answers a mutation needs before it can proceed.
type Gate struct {
	Yes        bool
	DryRun     bool
	StdinIsTTY bool
	Stdout     io.Writer
	Stdin      io.Reader

	// Target names the organisation and host a write reaches when that is not
	// the project's primary, and is empty otherwise (ruling 13). The primary
	// takes every write a person does not aim elsewhere, so a write that goes
	// somewhere else -- by a ref naming another source, or under --for -- says
	// so on the line after the summary, in the prompt, under --dry-run and
	// under --yes alike: an agent passing --yes leaves it in the transcript
	// for the human to read. Empty keeps every existing prompt byte-identical.
	Target string
}

// Confirm asks before a mutation, and refuses outright when stdin is not a
// terminal unless --yes was passed.
//
// That refusal is the safety net that stops an agent writing to shared state;
// do not route around it. --dry-run needs no confirmation because it sends
// nothing.
//
// It is also the only place an Approval is minted, which is what makes Call
// unreachable without it. Every accepting branch returns one; every refusing
// branch returns the zero value beside its error, so a caller that ignored the
// error would still be refused by Call rather than sending.
//
// It no longer prints "--yes given; proceeding." Confirm runs before the
// request, so that line announced an intention in the vocabulary of an
// outcome: anything tailing the output read it as a write that had landed.
// Call says "sent." after the response instead.
func Confirm(g Gate, summary string) (Approval, error) {
	fmt.Fprintf(g.Stdout, "\n%s\n", summary)
	if g.Target != "" {
		fmt.Fprintln(g.Stdout, g.Target)
	}
	if g.DryRun {
		fmt.Fprintln(g.Stdout, "  --dry-run given; no confirmation needed, nothing will be sent.")
		return Approval{ok: true}, nil
	}
	if g.Yes {
		return Approval{ok: true}, nil
	}
	if !g.StdinIsTTY {
		return Approval{}, ErrNoConfirmation
	}
	fmt.Fprint(g.Stdout, "  Type 'yes' to continue: ")
	ans := readLine(g.Stdin)
	switch strings.ToLower(strings.TrimSpace(ans)) {
	case "y", "yes":
		return Approval{ok: true}, nil
	}
	return Approval{}, ErrAborted
}

func readLine(r io.Reader) string {
	if r == nil {
		return ""
	}
	var b []byte
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if buf[0] == '\n' {
				break
			}
			b = append(b, buf[0])
		}
		if err != nil {
			break
		}
	}
	return string(b)
}

// Call is api() for a mutating request. With DryRun it prints the exact request
// and sends nothing.
//
// Every mutating command funnels through here -- Confirm asks permission and
// hands back the token proving it did, this is what actually sends it -- so
// this is the one place that has to hold the fixture-seam line: the seams
// reproduce reads, and must never let anything, not even --dry-run, pass
// itself off as a write while one is set.
func Call(ctx context.Context, c *transport.Client, g Gate, a Approval, host, method, path string,
	q url.Values, body any) ([]byte, error) {
	if send, err := admit(g, a, host, method, path, q, body); err != nil || !send {
		return nil, err
	}
	res, err := c.Send(ctx, method, path, q, body)
	if err != nil {
		return nil, err
	}
	sentLine(g)
	return res, nil
}

// CallReply is Call for a write whose answer is its status and headers rather
// than a JSON body: it sends through transport.Client.SendReply, which hands a
// redirect back instead of following it. The gate in front of it is Call's,
// line for line -- admit is shared so the two cannot drift -- and a --dry-run
// returns the zero Reply with no error.
func CallReply(ctx context.Context, c *transport.Client, g Gate, a Approval, host, method, path string,
	q url.Values, body any) (transport.Reply, error) {
	if send, err := admit(g, a, host, method, path, q, body); err != nil || !send {
		return transport.Reply{}, err
	}
	res, err := c.SendReply(ctx, method, path, q, body)
	if err != nil {
		return transport.Reply{}, err
	}
	sentLine(g)
	return res, nil
}

// sentLine is the report after the response, never before it. --yes is the
// case with nobody watching the request go out, so this line is the only
// report that it did; saying it earlier would make a failed write look like a
// done one.
func sentLine(g Gate) {
	if g.Yes {
		fmt.Fprintln(g.Stdout, "  --yes given; sent.")
	}
}

// admit is the gate every mutating request passes: the approval, the fixture
// seams, and --dry-run, which prints the exact request. send is false when
// nothing may go out and nothing went wrong -- a dry run.
func admit(g Gate, a Approval, host, method, path string, q url.Values, body any) (send bool, err error) {
	// Before the seam check, and deliberately: a write that never asked is
	// wrong under every environment, and reporting the seam first would send
	// whoever met it looking at their shell rather than at the call site.
	if !a.ok {
		return false, ErrUnconfirmed
	}
	if envvar.Get("HTTP_REPLAY") != "" || envvar.Get("HTTP_RECORD") != "" {
		return false, fmt.Errorf("refusing to run a write command under ANTLER_HTTP_REPLAY or " +
			"ANTLER_HTTP_RECORD: the fixture seams cover reads only")
	}
	if g.DryRun {
		u := "https://" + host + path
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		fmt.Fprintf(g.Stdout, "\n  [dry-run] %s %s\n", method, u)
		if m, ok := body.(transport.Multipart); ok {
			keys := make([]string, 0, len(m.Header))
			for k := range m.Header {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(g.Stdout, "  [dry-run] header: %s: %s\n", k, m.Header[k])
			}
		}
		fmt.Fprintf(g.Stdout, "  [dry-run] body: %s\n", dryRunBody(body))
		fmt.Fprintln(g.Stdout, "  [dry-run] nothing was sent.")
		return false, nil
	}
	return true, nil
}

// Local performs a write to this machine's own disk under an Approval, the
// way Call performs one to a server: refused for the zero value, nothing done
// under --dry-run, and a line after success under --yes.
//
// It exists for the writes that change how every later command resolves --
// installing or removing a pack -- which go through Confirm for the same
// reason a server write does, and so need the same funnel at the other end:
// without one, "Confirm mints, the write requires" would hold for a request
// and be call-site discipline for a rename. The fixture seams are not
// checked: they reproduce a server's reads, and this touches no server.
func Local(a Approval, g Gate, do func() error) error {
	if !a.ok {
		return ErrUnconfirmed
	}
	if g.DryRun {
		fmt.Fprintln(g.Stdout, "  [dry-run] nothing was changed.")
		return nil
	}
	if err := do(); err != nil {
		return err
	}
	// After the write, for Call's reason: a line before it would make a
	// failed write look like a done one.
	if g.Yes {
		fmt.Fprintln(g.Stdout, "  --yes given; done.")
	}
	return nil
}

// dryRunBody renders the payload the way json.dumps(body, ensure_ascii=False)
// does: compact with a space after each separator, keys in the order the
// command built them, and no HTML escaping.
//
// The encoder is built by hand because json.Marshal escapes <, > and & even in
// bytes a MarshalJSON already produced -- it re-compacts the result with HTML
// escaping on. A comment or description carrying "<" would then print as
// "\u003c" here and as "<" from the Python implementation, and this line is diffed.
//
// An upload is the exception, and it names each file and its size rather than
// its bytes: an attachment is usually a log or a dump, and marshalling one
// would print it base64-encoded into the terminal -- the whole of it, in a
// line whose job is to say what is about to be sent.
func dryRunBody(body any) string {
	if body == nil {
		return "(none)"
	}
	if m, ok := body.(transport.Multipart); ok {
		parts := make([]string, len(m.Files))
		for i, f := range m.Files {
			parts[i] = fmt.Sprintf("%s=%s (%d bytes)", m.Field, f.Name, len(f.Content))
		}
		return "multipart/form-data: " + strings.Join(parts, ", ")
	}
	// A form is printed as the bytes that go on the wire, which is what this
	// line promises; its JSON marshalling would be a document nobody sends.
	if f, ok := body.(transport.Form); ok {
		return "application/x-www-form-urlencoded: " + url.Values(f).Encode()
	}
	return PyJSON(body)
}

// PyJSON renders a value exactly as json.dumps(v, ensure_ascii=False) does.
// Exported so a test can grade a payload builder against a table dumped from
// the Python implementation without going through a whole command.
func PyJSON(v any) string {
	raw, err := transport.MarshalNoEscape(v)
	if err != nil {
		return "(none)"
	}
	return pySeparators(raw)
}

// pySeparators re-spaces a compact Go document into json.dumps' default
// ", " and ": ". Go writes no spaces at all, and the dry-run line is diffed.
func pySeparators(raw []byte) string {
	var b strings.Builder
	inString := false
	escaped := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		b.WriteByte(c)
		if escaped {
			escaped = false
			continue
		}
		switch {
		case c == '\\' && inString:
			escaped = true
		case c == '"':
			inString = !inString
		case !inString && (c == ',' || c == ':'):
			b.WriteByte(' ')
		}
	}
	return b.String()
}
