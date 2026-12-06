package secret

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Export and Import move a vault between machines.
//
// The wrapping is a passphrase rather than the vault's own key, and that is the
// point rather than a convenience: the master key is held by the operating
// system precisely so it never travels, and an export encrypted under it would
// be a file that either cannot be opened anywhere else or has to carry the key
// beside it. So an export is re-wrapped under something the person knows, and
// the key stays where it is.
//
// Its magic predates the rename for the same reason the vault's does: an export
// already written begins with it, and import has to keep reading those.
const (
	exportMagic   = "atlexp"
	exportVersion = 1
	saltLen       = 32
	// 600,000 is OWASP's 2023 floor for PBKDF2-HMAC-SHA256. It is deliberately
	// slow: the file is the one artefact here that can be copied off the
	// machine and attacked offline, so the only defence it has is the cost of
	// a guess.
	kdfIterations = 600_000
)

func wrapKey(passphrase string, salt []byte) ([]byte, error) {
	if passphrase == "" {
		return nil, fmt.Errorf("an empty passphrase would leave the export unprotected")
	}
	return pbkdf2.Key(sha256.New, passphrase, salt, kdfIterations, keyLen)
}

// Export returns the whole vault, encrypted under passphrase.
func (v *vault) Export(passphrase string) ([]byte, error) {
	creds, err := v.load()
	if err != nil {
		return nil, err
	}
	if len(creds) == 0 {
		return nil, fmt.Errorf("the vault is empty, so there is nothing to export")
	}
	plain, err := json.Marshal(creds)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, err := wrapKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(exportMagic)+1+saltLen+nonceLen+len(plain)+gcm.Overhead())
	out = append(out, exportMagic...)
	out = append(out, exportVersion)
	out = append(out, salt...)
	out = append(out, nonce...)
	return gcm.Seal(out, nonce, plain, []byte(exportMagic)), nil
}

// Import merges an export into this vault and returns the service names it
// took. It MERGES rather than replaces: a machine that already holds a
// credential the file does not should not lose it to an import, and the
// alternative -- replace -- makes an import an unannounced delete.
func (v *vault) Import(blob []byte, passphrase string) ([]string, error) {
	head := len(exportMagic) + 1 + saltLen + nonceLen
	if len(blob) < head {
		return nil, fmt.Errorf("that file is too short to be an antler credential export")
	}
	if string(blob[:len(exportMagic)]) != exportMagic {
		return nil, fmt.Errorf("that file is not an antler credential export")
	}
	if ver := blob[len(exportMagic)]; ver != exportVersion {
		return nil, fmt.Errorf("that export is format %d; this antler understands %d", ver, exportVersion)
	}
	off := len(exportMagic) + 1
	salt := blob[off : off+saltLen]
	nonce := blob[off+saltLen : head]
	key, err := wrapKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, blob[head:], []byte(exportMagic))
	if err != nil {
		// A wrong passphrase and a tampered file are indistinguishable to
		// GCM, and saying so is more useful than picking one.
		return nil, fmt.Errorf("could not decrypt that export: the passphrase is wrong, or the file has been altered")
	}
	incoming := map[string]transport.Credential{}
	if err := json.Unmarshal(plain, &incoming); err != nil {
		return nil, fmt.Errorf("that export decrypted but does not hold credentials: %w", err)
	}

	unlock, err := v.lock(writeWait)
	if err != nil {
		return nil, err
	}
	defer unlock()
	existing, err := v.load()
	if err != nil && !isNotExist(err) {
		return nil, err
	}
	if existing == nil {
		existing = map[string]transport.Credential{}
	}
	for name, c := range incoming {
		existing[name] = c
	}
	if err := v.save(existing); err != nil {
		return nil, err
	}
	return sortedKeys(incoming), nil
}
