// Package secret holds the credentials antler authenticates with.
//
// Rails, carried from the Python implementation and pinned by tests: a
// credential is never written to disk in plaintext, never passed as a process
// argument, never printed, never logged, and there is no environment-variable
// fallback. A fallback would mean a token in a shell history or a CI log, which
// is the failure a credential store exists to prevent.
//
// Since the vault (docs/superpowers/specs/2026-09-20-credential-vault-design.md)
// "never written to disk in plaintext" is the precise claim rather than "never
// written to disk": the vault IS a file, and what protects it is AES-256-GCM
// under a key the operating system holds. See vault.go.
package secret

import (
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Getter is the read half of a credential store, and the whole of what a
// client needs: a client only ever asks for one credential (#258). Credentials
// turns one into the transport.SecretStore transport.New takes, with the host check
// between them.
type Getter interface {
	Get(service string) (transport.Credential, error)
}

// Store is the credential store. Get is the only method a read path uses; the
// other three exist for `antler auth` and for migration.
type Store interface {
	Getter
	Put(service string, c transport.Credential) error
	Delete(service string) error
	// List names every service the store holds, sorted. It never returns a
	// secret -- `antler auth list` is built on it.
	List() ([]string, error)
}

// Fake is the test double. It exists so no test needs a real keychain.
//
// It stays a map[string]string, and that is deliberate rather than lazy: the
// package is constructed as `secret.Fake{"svc": "tok"}` in 35 places across 23
// files, and a map literal does not care that its type grew methods. Rewriting
// it as a struct would have been the same behaviour and a 23-file diff burying
// the change the vault phase was actually making.
//
// Get returns an EMPTY Kind, so a faked credential leaves the scheme decision
// with the source's kind. A Fake that claimed "bearer" would make every GitLab
// test send the wrong header.
type Fake map[string]string

func (f Fake) Get(service string) (transport.Credential, error) {
	if v, ok := f[service]; ok {
		return transport.Credential{Token: v}, nil
	}
	return transport.Credential{}, fmt.Errorf("no credential for %q", service)
}

func (f Fake) Put(service string, c transport.Credential) error {
	f[service] = c.Token
	return nil
}

func (f Fake) Delete(service string) error {
	delete(f, service)
	return nil
}

func (f Fake) List() ([]string, error) {
	return sortedKeys(f), nil
}
