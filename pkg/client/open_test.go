package client

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// replayClient builds a real client that reads no credential and sends
// nothing: the replay directory is what lets a test hold a *transport.Client
// without a store.
func replayClient(t *testing.T, s config.Source) *transport.Client {
	t.Helper()
	c, err := transport.New(s.Target(), nil, transport.Options{Replay: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The contract is decided BEFORE a client is built: a kind nothing serves
// never costs a credential read (roles.go's rule, kept). jenkins has a
// registry row with no pkg constructor, and gerrit has no row at all; both are
// "no adapter", which is nil, nil, so the caller produces the one refusal.
func TestOpeningAKindNothingServesBuildsNoClient(t *testing.T) {
	o := Opener{NewClient: func(config.Target) (*transport.Client, error) {
		t.Fatal("a client was built for a source no adapter serves")
		return nil, nil
	}}
	for _, kind := range []string{"jenkins", "gerrit"} {
		s := config.Source{Name: "src-" + kind, Kind: kind, Host: "ci.example.invalid"}
		if c, err := o.Code(s); c != nil || err != nil {
			t.Errorf("Code(%s) = %v, %v; want nil, nil", kind, c, err)
		}
		if i, err := o.Issues(s); i != nil || err != nil {
			t.Errorf("Issues(%s) = %v, %v; want nil, nil", kind, i, err)
		}
		if w, err := o.Wiki(s); w != nil || err != nil {
			t.Errorf("Wiki(%s) = %v, %v; want nil, nil", kind, w, err)
		}
	}
}

type fakeCodeWriter struct {
	forge.CodeWriter
	deps   Deps
	sender forge.Sender
}

type fakeIssueWriter struct {
	tracker.IssueWriter
	deps   Deps
	sender tracker.Sender
}

type fakeSender struct{ c *transport.Client }

func (fakeSender) Send(context.Context, string, string, url.Values, any) ([]byte, bool, error) {
	return nil, false, nil
}

// One construction path per writer: the client the writer is handed is the
// one its sender was given, and only one is built. A second build would be a
// second credential read, and a writer and sender holding different clients
// would let a request leave through the one the gate never saw.
func TestAWriterIsBuiltOnTheOneClientItsSenderIsGiven(t *testing.T) {
	planted := Contract{ID: "rw-1", Kind: "rwkind",
		Code:       func(Deps) forge.Code { return nil },
		CodeWriter: func(d Deps, s forge.Sender) forge.Code { return &fakeCodeWriter{deps: d, sender: s} },
		Issues:     func(Deps) tracker.Issues { return nil },
		IssuesWriter: func(d Deps, s tracker.Sender) tracker.IssueWriter {
			return &fakeIssueWriter{deps: d, sender: s}
		},
	}
	s := config.Source{Name: "s", Kind: "rwkind", Contract: "rw-1", Host: "rw.example.invalid"}
	var built []*transport.Client
	o := Opener{
		Contracts: []Contract{planted},
		NewClient: func(config.Target) (*transport.Client, error) {
			c := replayClient(t, s)
			built = append(built, c)
			return c, nil
		},
	}

	var given *transport.Client
	var sent forge.Sender
	cw, err := o.CodeWriter(s, config.RoleCode, func(c *transport.Client) forge.Sender {
		given = c
		sent = fakeSender{c}
		return sent
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(built) != 1 {
		t.Fatalf("CodeWriter built %d clients; want exactly one", len(built))
	}
	fw := cw.(*fakeCodeWriter)
	if given != built[0] || fw.deps.Client != built[0] || fw.sender != sent {
		t.Errorf("the code writer and its sender do not share the one client built")
	}

	built = nil
	var tgiven *transport.Client
	var tsent tracker.Sender
	iw, err := o.IssueWriter(s, config.RoleIssues, func(c *transport.Client) tracker.Sender {
		tgiven = c
		tsent = fakeSender{c}
		return tsent
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(built) != 1 {
		t.Fatalf("IssueWriter built %d clients; want exactly one", len(built))
	}
	fi := iw.(*fakeIssueWriter)
	if tgiven != built[0] || fi.deps.Client != built[0] || fi.sender != tsent {
		t.Errorf("the issue writer and its sender do not share the one client built")
	}
}

// No shipped contract is readable and not writable today. bitbucket-cloud has
// no Code constructor and confluence-cloud has no Issues one, so both get
// UnimplementedRoleErr. The test therefore plants its own contract through
// Opener.Contracts.
//
// The two refusals sit on opposite sides of the client build, as they did in
// roles.go: the code writer's is decided by asserting on what the writer
// constructor returned, so the client exists first; the issue writer's reads
// the contract alone. The asymmetry is pinned rather than fixed, because a
// fix is a behaviour change.
func TestAReadOnlyContractRefusesAWriterByName(t *testing.T) {
	planted := Contract{ID: "ro-1", Kind: "rokind",
		Code:   func(Deps) forge.Code { return nil },
		Issues: func(Deps) tracker.Issues { return nil },
	}
	s := config.Source{Name: "s", Kind: "rokind", Contract: "ro-1", Host: "ro.example.invalid"}
	builds := 0
	o := Opener{
		Contracts: []Contract{planted},
		NewClient: func(config.Target) (*transport.Client, error) {
			builds++
			return replayClient(t, s), nil
		},
	}

	_, err := o.CodeWriter(s, config.RoleCode, func(c *transport.Client) forge.Sender { return fakeSender{c} })
	want := `source "s" is kind "rokind" under contract "ro-1", which can be read but not written in this build`
	if err == nil || err.Error() != want {
		t.Errorf("CodeWriter refusal:\n got %v\nwant %q", err, want)
	}
	if builds != 1 {
		t.Errorf("CodeWriter built %d clients before refusing; roles.go built one", builds)
	}

	builds = 0
	_, err = o.IssueWriter(s, config.RoleIssues, func(c *transport.Client) tracker.Sender { return fakeSender{c} })
	want = `source "s" is kind "rokind" under contract "ro-1", whose issues can be read but not written in this build`
	if err == nil || err.Error() != want {
		t.Errorf("IssueWriter refusal:\n got %v\nwant %q", err, want)
	}
	if builds != 0 {
		t.Errorf("IssueWriter built %d clients before refusing; roles.go refused first", builds)
	}
}

// A role the planted contract has no reader for is refused as unimplemented,
// against the Opener's registry: the shipped one has never heard of the
// contract, and would have answered with an unknown-contract refusal instead.
func TestAWriterForARoleNothingReadsIsUnimplemented(t *testing.T) {
	o := Opener{
		Contracts: []Contract{{ID: "none-1", Kind: "nonekind"}},
		NewClient: func(config.Target) (*transport.Client, error) {
			t.Fatal("a client was built for a role the contract cannot fill")
			return nil, nil
		},
	}
	s := config.Source{Name: "s", Kind: "nonekind", Contract: "none-1"}
	want := `source "s" is kind "nonekind" under contract "none-1", which cannot fill the code role in this build`
	if _, err := o.CodeWriter(s, config.RoleCode, nil); err == nil || err.Error() != want {
		t.Errorf("CodeWriter:\n got %v\nwant %q", err, want)
	}
	want = `source "s" is kind "nonekind" under contract "none-1", which cannot fill the issues role in this build`
	if _, err := o.IssueWriter(s, config.RoleIssues, nil); err == nil || err.Error() != want {
		t.Errorf("IssueWriter:\n got %v\nwant %q", err, want)
	}
}

type askedStore struct {
	t     *testing.T
	asked []string
	fatal bool
}

func (a *askedStore) Credential(key, origin string) (transport.Credential, error) {
	if a.fatal {
		a.t.Fatalf("a credential was read under replay: %s for %s", key, origin)
	}
	a.asked = append(a.asked, key+"@"+origin)
	return transport.Credential{Token: "placeholder", Host: origin}, nil
}

// Dial is the facade's NewClient: it builds on the store and options it is
// given, and nothing else. Under replay that means no credential read at all;
// otherwise it asks that store, for the target's key, for the target's origin.
func TestDialBuildsThroughTheStoreItIsGiven(t *testing.T) {
	target := config.Target{Name: "s", Kind: "jira", Host: "jira.example.invalid", CredentialKey: "cred-key"}

	replay := &askedStore{t: t, fatal: true}
	if c, err := Dial(replay, transport.Options{Replay: t.TempDir()})(target); err != nil || c == nil {
		t.Fatalf("Dial under replay = %v, %v", c, err)
	}

	store := &askedStore{t: t}
	if _, err := Dial(store, transport.Options{})(target); err != nil {
		t.Fatal(err)
	}
	if len(store.asked) != 1 || store.asked[0] != "cred-key@"+transport.Origin(target.Host) {
		t.Errorf("Dial asked its store %v; want one read of cred-key for the target's origin", store.asked)
	}

	failing := errors.New("no such credential")
	if _, err := Dial(errStore{failing}, transport.Options{})(target); !errors.Is(err, failing) {
		t.Errorf("Dial did not pass the store's refusal through: %v", err)
	}
}

type errStore struct{ err error }

func (e errStore) Credential(string, string) (transport.Credential, error) {
	return transport.Credential{}, e.err
}

// Opener.Deps attaches the projects from the Opener's own configuration and
// the contract from its own registry, so a constructor never reaches for
// either.
func TestDepsCarryTheOpenersProjectsAndContract(t *testing.T) {
	o := Opener{Contracts: []Contract{{ID: "p-1", Kind: "pkind"}}}
	s := config.Source{Name: "s", Kind: "pkind", Contract: "p-1"}
	d := o.Deps(nil, s)
	if d.Contract.ID != "p-1" || d.Source.Name != "s" || len(d.Projects) != 0 {
		t.Errorf("Deps = %+v", d)
	}
}
