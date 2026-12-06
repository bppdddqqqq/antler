package secret

// keyring is the operating system's own credential store, reduced to the three
// operations the vault needs of it.
//
// The vault keeps exactly ONE item here -- its master key, under
// vaultKeyService. Every credential lives in the encrypted file instead, which
// is what makes this interface small enough to have one honest implementation
// per platform rather than three that each model an account and a scheme.
//
// `get` is nonetheless service-taking rather than argument-free, because
// migration has to read the per-source items an older build wrote, and those are
// named by whatever credentialKey a profile declares. See legacy.go, which is
// the only caller that passes anything but vaultKeyService and exists to be
// deleted with the migration path.
type keyring interface {
	get(service string) (string, error)
	put(service, value string) error
	remove(service string) error
}

// vaultKeyService is the one item name the toolchain owns in the OS store.
const vaultKeyService = "antler-vault-key"
