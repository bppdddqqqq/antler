// Opening an adapter for a source: the half of the command line's roles.go
// that decides something about a host from configuration alone.
//
// What stays behind in internal/cli is what carries its state: which source
// fills a role (its refusals name `antler context`), the gate and the
// gateSender, the ci adapters, and every refusal that names a command or a
// flag. pkg/client ships no Sender: a writer is opened with a send function
// its caller supplies, so whoever opens one decides how its mutations are
// confirmed, and pkg/ holds no opinion that could be mistaken for a gate.
package client

import (
	"errors"
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// Opener opens the adapters for a source.
//
// It takes a client BUILDER rather than a store, so that whatever a caller
// does between building a client and wrapping it in an adapter stays the
// caller's: the command line's NewClient wraps its vault so that it judges an
// unbound credential, and applies its test seam. Dial is the builder for a
// caller with nothing to add.
type Opener struct {
	// Effective is the configuration Projects reads. Nil reads as empty.
	Effective *config.Effective
	// NewClient is how a client is built. It is called only once the contract
	// is known to have an adapter for what was asked, because building one
	// reads a credential.
	NewClient func(config.Target) (*transport.Client, error)
	// Contracts is the registry the opener resolves through; nil is
	// Contracts(). It exists so a test can plant a contract the shipped
	// registry lacks -- no shipped contract is readable and not writable, so
	// that refusal is reachable no other way.
	Contracts []Contract
}

// Dial is the NewClient for a caller with a store and options and nothing to
// add between building a client and using it.
func Dial(s transport.SecretStore, o transport.Options) func(config.Target) (*transport.Client, error) {
	return func(t config.Target) (*transport.Client, error) { return transport.New(t, s, o) }
}

func (o Opener) registry() []Contract {
	if o.Contracts == nil {
		return Contracts()
	}
	return o.Contracts
}

// Code builds the code-host adapter for a source.
//
// The registry is an explicit table rather than init()-time registration:
// the command registry is one flat slice for the same reason, and wiring
// somebody can grep for serves a codebase whose ordering is load-bearing
// better than discovery does.
//
// The contract is decided BEFORE NewClient is called, not after: building a
// client reads a credential, and a kind nothing implements should never pay
// for a read it is about to refuse anyway. A source with no adapter is
// nil, nil, so its caller produces the one refusal for the role.
func (o Opener) Code(s config.Source) (forge.Code, error) {
	ct, err := adapterContract(o.registry(), s)
	if err != nil {
		return nil, err
	}
	if ct.Code == nil {
		return nil, nil
	}
	c, err := o.NewClient(o.target(s))
	if err != nil {
		return nil, err
	}
	return ct.Code(o.Deps(c, s)), nil
}

// Issues builds the tracker adapter for a source. It mirrors Code exactly,
// the contract decided before the client is built included.
func (o Opener) Issues(s config.Source) (tracker.Issues, error) {
	ct, err := adapterContract(o.registry(), s)
	if err != nil {
		return nil, err
	}
	if ct.Issues == nil {
		return nil, nil
	}
	c, err := o.NewClient(o.target(s))
	if err != nil {
		return nil, err
	}
	return ct.Issues(o.Deps(c, s)), nil
}

// Wiki builds the wiki adapter for a source. It mirrors Code exactly.
func (o Opener) Wiki(s config.Source) (wiki.Wiki, error) {
	ct, err := adapterContract(o.registry(), s)
	if err != nil {
		return nil, err
	}
	if ct.Wiki == nil {
		return nil, nil
	}
	c, err := o.NewClient(o.target(s))
	if err != nil {
		return nil, err
	}
	return ct.Wiki(o.Deps(c, s)), nil
}

// CodeWriter builds the writing code-host adapter for a source filling role,
// on one client: send is called with the client that was built, and the
// Sender it returns is what the adapter sends every mutating request through.
// One build, one client, shared by the writer and its sender; a second would
// let a request leave through a client the sender never saw.
//
// The "can be read but not written" refusal comes AFTER the client is built,
// because it is decided by asking what the writer constructor returned. That
// is how the command line has always done it, and issueWriter refuses before
// the build; the asymmetry is kept rather than fixed, since a fix is a
// behaviour change (one fewer credential read) and this move is not one.
func (o Opener) CodeWriter(s config.Source, role config.Role, send func(*transport.Client) forge.Sender) (forge.CodeWriter, error) {
	reg := o.registry()
	ct, err := adapterContract(reg, s)
	if err != nil {
		return nil, err
	}
	if ct.Code == nil {
		return nil, unimplementedRoleErr(reg, s, role)
	}
	c, err := o.NewClient(o.target(s))
	if err != nil {
		return nil, err
	}
	sender := send(c)
	var code forge.Code
	if ct.CodeWriter != nil {
		code = ct.CodeWriter(o.Deps(c, s), sender)
	}
	w, ok := code.(forge.CodeWriter)
	if !ok {
		return nil, fmt.Errorf("source %q is kind %q under contract %q, which can be read but not written in this build",
			s.Name, s.Kind, ct.ID)
	}
	return w, nil
}

// IssueWriter is CodeWriter's issues-role sibling, with the same one-client
// rule. Readable but not writable is refused BEFORE the client is built: a
// source about to be refused never pays for a credential read it would
// discard.
func (o Opener) IssueWriter(s config.Source, role config.Role, send func(*transport.Client) tracker.Sender) (tracker.IssueWriter, error) {
	reg := o.registry()
	ct, err := adapterContract(reg, s)
	if err != nil {
		return nil, err
	}
	if ct.Issues == nil {
		return nil, unimplementedRoleErr(reg, s, role)
	}
	if ct.IssuesWriter == nil {
		return nil, fmt.Errorf("source %q is kind %q under contract %q, whose issues can be read but not written in this build",
			s.Name, s.Kind, ct.ID)
	}
	c, err := o.NewClient(o.target(s))
	if err != nil {
		return nil, err
	}
	return ct.IssuesWriter(o.Deps(c, s), send(c)), nil
}

// Deps gathers what an adapter constructor may need. It is the one place the
// projects list is attached, so a constructor never reaches for configuration
// itself.
func (o Opener) Deps(c *transport.Client, s config.Source) Deps {
	ct, _, _ := contractFor(o.registry(), s)
	return Deps{Client: c, Source: s, Contract: ct, Projects: Projects(o.Effective, s)}
}

// Target builds the client-facing view of a source WITH its deployment filled
// in from the contract.
//
// Every client an Opener builds is aimed through it. Source.Target() alone
// leaves Deployment empty, which reads as Data Center -- correct for a plain
// Target built in a test, wrong for a Cloud source in production, and the
// difference is the auth scheme.
func Target(s config.Source) config.Target {
	return target(Contracts(), s)
}

func (o Opener) target(s config.Source) config.Target { return target(o.registry(), s) }

func target(reg []Contract, s config.Source) config.Target {
	t := s.Target()
	if ct, _, err := contractFor(reg, s); err == nil {
		t.Deployment = ct.Deployment
		t.Contract = ct.ID
		t.BasePath = ct.BasePath
	}
	return t
}

// Projects is the configured project list for a source, in configuration
// order.
//
// It reads the `repos` setting of the source's own KIND section, which is the
// same list the code role reads, and that is the point: a GitLab project is
// the container for issues, code and the wiki at once, so the issues and wiki
// roles address the same projects with no new configuration key. Settings are
// keyed by kind rather than by role, which is what makes one lookup answer
// for all three.
//
// The adapters take the list rather than reaching for it themselves because
// an adapter that read configuration would be a second place resolution
// happens, and this is what a bare "#42" resolves against and what the wiki's
// Spaces lists.
func Projects(eff *config.Effective, s config.Source) []string {
	return eff.Strings(s.Kind, "repos")
}

// KindHasCustomFields reports whether this kind's tracker has custom fields
// at all, and therefore whether a field NAME has anything to resolve against.
//
// It is a table rather than each caller asking "is this Jira" in its own
// words. GitLab has no custom fields, so every name a caller asks for is
// ABSENT -- which is already what the contract means when a name does not
// resolve, and is why this is not an error (the GitLab tracker's FieldMap
// says the same thing from the other side).
func KindHasCustomFields(kind string) bool { return kind == "jira" }

// UnimplementedRoleErr is the refusal for a configured source whose contract
// cannot fill the role it was given.
//
// It names the kind, the contract and the role, because "this cannot be a
// wiki" and "no client implements this kind at all" send a reader to
// different places, and collapsing them would make somebody think a working
// source was unusable. The CONTRACT is named because it is what selects an
// adapter: a Bitbucket Cloud source is kind "bitbucket", which Data Center
// serves, and blaming the kind told its owner the wrong thing was missing. A
// kind with no contract at all has nothing to name, so it gets
// UnimplementedKindErr's wording instead.
func UnimplementedRoleErr(s config.Source, role config.Role) error {
	return unimplementedRoleErr(Contracts(), s, role)
}

func unimplementedRoleErr(reg []Contract, s config.Source, role config.Role) error {
	ct, _, err := contractFor(reg, s)
	if errors.Is(err, ErrNoContractForKind) {
		return UnimplementedKindErr(s)
	}
	if err != nil {
		// A pinned contract nobody has is the user's typo to see, not "no
		// client". Every caller today has already asked AdapterContract,
		// which returns this first; this keeps a caller that did not honest.
		return err
	}
	return fmt.Errorf("source %q is kind %q under contract %q, which cannot fill the %s role in this build",
		s.Name, s.Kind, ct.ID, role)
}
