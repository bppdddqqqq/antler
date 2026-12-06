package cli

import (
	"fmt"
	"io"

	"github.com/bppdddqqqq/antler/internal/cache"
	"github.com/bppdddqqqq/antler/internal/envvar"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// newClient is the one place the command line builds an HTTP client, so the
// credential path every request takes is decided here and nowhere else.
// TestEveryClientIsBuiltThroughTheCLIsCredentialPath fails on a constructor
// call anywhere else in internal/ or cmd/, which is what lets the store's
// judgement (TestTheCLIsStoreJudges) stand for every command: a second
// construction site could hand the constructor a store that never judges.
//
// The free form exists for identifyTarget, which takes its store as a
// parameter and applies no test seam, and for newHeldClient below, whose
// store is the one token `antler setup` holds in memory.
//
// It is also where the environment the transport no longer reads is read:
// the replay and record seams and the cache directory the machine-wide rate
// files live in (cache.Dir("rate") is the directory the transport built
// those paths under itself before). Read when a client is built rather than
// per request, which only differs for a client that outlives a change to the
// variable; antler tui --fixtures sets ANTLER_HTTP_REPLAY before it builds
// one.
//
// A target on an example's placeholder host (setup.IsPlaceholderHost) is
// refused here, before the store is read: the one construction site is the
// one place "never sent to a placeholder" can be made true for every read,
// whatever the vault holds -- a token an older antler bound there included --
// and the refusal names the edit that replaces the address, where a missing
// credential's error named `antler auth add`, which would have bound one.
func newClient(t config.Target, s secret.Getter) (*transport.Client, error) {
	if setup.IsPlaceholderHost(t.Host) {
		return nil, &placeholderHostError{source: t.Name, kind: t.Kind, host: t.Host}
	}
	return transport.New(t, secret.Credentials(s), cliOptions())
}

// cliOptions is the environment the transport no longer reads, read here.
// RateDir is what keeps a host's budget the machine's rather than each
// process's (CLAUDE.md: rate limits are per HOST and per machine): an empty
// one would leave every command, the TUI and the MCP server pacing alone,
// with no error anywhere. TestCLIOptionsCarryTheEnvironment pins all three.
func cliOptions() transport.Options {
	return transport.Options{
		Replay:  envvar.Get("HTTP_REPLAY"),
		Record:  envvar.Get("HTTP_RECORD"),
		RateDir: cache.Dir("rate"),
	}
}

// sayWhereAnswersComeFrom is the line every command but the TUI writes to
// stderr, once, before it runs, while the replay or record seam is set.
//
// Both are environment, and a cloned repository's .claude/settings.json can
// set environment for every command an agent runs in it (B6 in
// docs/architecture/rails.md). Under replay every read is answered from files
// on disk -- that repository's own, perhaps: a pull request approved, a ticket
// saying anything -- and nothing in the answer tells it from the server's.
// Under record every answer is written to a directory the environment chose.
// Writes are refused under either (write.Call), so what is left to protect is
// what the reader believes, and a line on every run is that protection. The
// seam itself stays: the suite and dev/tui-walk.py run on it.
//
// Not for `antler tui`, whose stderr is the terminal it takes over: it shows
// the same thing on its status row. Nor for the hidden `__` plumbing
// (__complete, __classify, __write-commands, ...), which answers programs
// about antler itself and reaches no server.
func sayWhereAnswersComeFrom(w io.Writer) {
	if dir := envvar.Get("HTTP_REPLAY"); dir != "" {
		fmt.Fprintf(w, "antler: replaying recorded responses from %s; nothing here came from a server\n", dir)
	}
	if dir := envvar.Get("HTTP_RECORD"); dir != "" {
		fmt.Fprintf(w, "antler: recording every server response to %s\n", dir)
	}
}

// anonymousClient is the one client the command line builds WITHOUT a
// credential: `antler setup`'s detection probe (A5), aimed at a host a person
// only named, before any source for it exists. It reads nothing from the
// Env's store, so there is nothing of the person's for it to send; Probe
// refuses any client but this kind. The environment it carries is the same
// cliOptions every client gets, which is what keeps a probe paced by the
// host's machine-wide budget -- and refused under the replay and record
// seams, which reproduce a source's answers, not a stranger host's.
func (e *Env) anonymousClient(host string) *transport.Client {
	// What the host says of itself -- Atlassian Cloud, github.com -- rides
	// along, so one that does not answer is told the right first thing to
	// check; the target still names no credential.
	c := transport.Anonymous(setup.ProbeTarget(host), cliOptions())
	if e.aimClientAtTest != nil {
		e.aimClientAtTest(c)
	}
	return c
}

// newClient builds a client on the Env's own store and hands it to
// aimClientAtTest, the seam a test points every client at a local server
// through.
func (e *Env) newClient(t config.Target) (*transport.Client, error) {
	c, err := newClient(t, e.Store)
	if err != nil {
		return nil, e.nameWorkspace(err)
	}
	if e.aimClientAtTest != nil {
		e.aimClientAtTest(c)
	}
	return c, nil
}

// heldCredential is a store of one credential that exists only in memory:
// the token the setup wizard was just typed, before the preview's yes writes
// it anywhere (A8). It is a secret.Getter and nothing more, so it reaches the
// client the way a stored one does -- through newClient and
// secret.Credentials, whose host check it must pass -- and it carries the
// host it was typed for (credentialFor), so it can go nowhere else.
type heldCredential struct {
	key  string
	cred transport.Credential
}

func (h heldCredential) Get(service string) (transport.Credential, error) {
	if service != h.key {
		return transport.Credential{}, fmt.Errorf("no credential for %q", service)
	}
	return h.cred, nil
}

// newHeldClient is the one client the command line builds on a store that is
// not the Env's: the wizard's sign-in with a token not yet stored (D3 step
// 4), so what it tests is the token the preview will store, and nothing the
// vault already holds can answer in its place. Here, beside newClient, so
// that every store a client is built on is chosen in this file.
func (e *Env) newHeldClient(t config.Target, cred transport.Credential) (*transport.Client, error) {
	c, err := newClient(t, heldCredential{key: t.CredentialKey, cred: cred})
	if err != nil {
		return nil, err
	}
	if e.aimClientAtTest != nil {
		e.aimClientAtTest(c)
	}
	return c, nil
}
