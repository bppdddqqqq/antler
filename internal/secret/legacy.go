// This file is the transitional half of the vault, and exists to be deleted.
//
// Before the vault, every source's credential was its own item in the OS
// credential store, named by whatever `credentialKey` its profile declares.
// Those items are what `antler auth migrate` copies, and reading them is the one
// reason the platform keyrings still take a service name at all: the design's
// D5 has the OS store holding exactly one item, and after migration it does.
//
// When `antler auth migrate` is retired -- phase 9 owns that -- this file goes,
// `keyring.get` loses its argument, and the last arbitrary-service read in the
// toolchain goes with it.
package secret

// LegacyGet reads a per-service item straight out of the OS store, bypassing
// the vault entirely. Only migration calls it.
func (v *vault) LegacyGet(service string) (string, error) { return v.kr.get(service) }

// LegacyRemove deletes a per-service item. Only `antler auth migrate --prune`
// calls it, and only after a verify passed in the same invocation -- deleting
// the only copy of a credential on the strength of an unchecked assumption is
// the one mistake this whole path is shaped to avoid.
func (v *vault) LegacyRemove(service string) error { return v.kr.remove(service) }
