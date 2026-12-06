package transport

import "fmt"

// fakeStore is this package's test store. secret.Fake cannot be used here:
// internal/secret imports this package for Credential, so a package transport test
// that imported it would be an import cycle.
//
// It answers the way a store that keeps one credential per server does: what
// it holds under key, bound to the origin it was asked for. The absent-key
// wording is secret.Fake's own, so an error a test greps reads the same.
type fakeStore map[string]string

func (f fakeStore) Credential(key, origin string) (Credential, error) {
	v, ok := f[key]
	if !ok {
		return Credential{}, fmt.Errorf("no credential for %q", key)
	}
	return Credential{Token: v, Host: origin}, nil
}
